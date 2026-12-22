package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const chatMigrateMethod = "chat.migrate.upgrade"

var writeMigratingChatManifest = safepath.WriteFile

func runControllerChatMigration(ctx context.Context, req controller.Request, out, notice io.Writer) (result error) {
	if !currentControllerPrincipal(ctx).Admin() || len(req.Args) != 0 || len(req.Flags) != 0 || len(req.Payload) != 0 || req.View || req.Terminal || req.Session != nil {
		return errors.New("managed chat migration requires a host space upgrade")
	}
	release, err := spacelock.Acquire(ctx, req.Space, true)
	if err != nil {
		return err
	}
	defer release()
	defer completeBeforeUnlock(ctx, &result, nil)
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	if err := controller.VerifyRuntimeStorage(ctx); err != nil {
		return err
	}
	upgrade, err := upgradeManagedChat(ctx, store, notice)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(upgrade)
}

// chatMove reports what the upgrade did to a room's backend.
type chatMove int

const (
	chatNotMoved chatMove = iota
	// chatMovedRoom moved a room that ran; its cold backup was kept.
	chatMovedRoom
	// chatMovedReservation converted a room that never ran: no backup.
	chatMovedReservation
)

func migrateChatRoom(ctx context.Context, space string, store managedchat.Store, notice io.Writer) (chatMove, error) {
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return chatNotMoved, nil
	}
	if err != nil {
		return chatNotMoved, err
	}
	// Read the record before branching on the service marker.
	record, err := readChatMigration(store, room)
	if err != nil {
		return chatNotMoved, err
	}
	if record != nil && record.Restoring {
		// An earlier build began to put the old server back. Finish only
		// that file restoration, then move again from the observed source.
		if err := finishInheritedChatRestore(ctx, space, store, room); err != nil {
			return chatNotMoved, err
		}
		record = nil
	}
	if record == nil {
		if room.Backend.IsService() {
			return chatNotMoved, retireCompletedChatBoxData(ctx, space, store, room)
		}
		if !room.Prepared || !room.RuntimeEnabled {
			return moveChatReservation(ctx, space, store, room)
		}
	}
	client := container.New(space)
	portable, err := portableChatSupported(ctx, client)
	if err != nil {
		return chatNotMoved, err
	}
	backend := room.Backend
	if backend == "" {
		backend = managedchat.ServerBackendFirecracker
		if portable {
			backend = managedchat.ServerBackendVM
		}
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return chatNotMoved, errors.New("managed chat is not prepared; inspect chat status before upgrading the room")
	}
	if err := store.Verify(room); err != nil {
		return chatNotMoved, err
	}
	unlock, err := agentbox.LockConfig(space, room.Server.Name)
	if err != nil {
		return chatNotMoved, err
	}
	defer unlock()

	// Check the selected VM before the first record or stop. A provisional
	// service the move already published is its own and resumes.
	if record == nil || !record.ServiceMayRun {
		if err := checkSelectedChatService(ctx, client, room, backend); err != nil {
			return chatNotMoved, err
		}
	}
	path, err := layout.BoxPath(space, room.Server.Name)
	if err != nil {
		return chatNotMoved, err
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	withdrawn := filepath.Join(store.Disk, base, chatMigrationBoxFile)
	old, err := observeMigrationBox(ctx, client, room)
	if err != nil {
		return chatNotMoved, err
	}
	if record == nil && old != nil {
		// Before the pending record, the writer stop and the declaration
		// withdrawal: a stable refusal to remove the old box leaves the room
		// as it is.
		if err := admitChatBoxRemoval(ctx, client, room, old.ID); err != nil {
			return chatNotMoved, fmt.Errorf("the chat migration was not started: the old chat box %s could not be removed afterwards: %w. Chat is unchanged", room.Server.Name, err)
		}
	}
	if record == nil {
		if room.Backend != "" {
			return chatNotMoved, errors.New("managed chat has an unexpected migration backend")
		}
		original, err := store.VerifiedManifest()
		if err != nil {
			return chatNotMoved, err
		}
		record = &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original, NoDeclaration: old == nil}
		if old != nil {
			cfg, err := loadMigrationServer(space, room.Server.Name)
			if err != nil {
				return chatNotMoved, err
			}
			if err := verifyRetiringChatServer(cfg, old, room); err != nil {
				return chatNotMoved, err
			}
			record.ContainerID, record.WasRunning = old.ID, old.Running
		}
	}
	if old != nil && (old.ID != record.ContainerID || old.Running && record.ServiceMayRun) {
		return chatNotMoved, errors.New("managed chat box changed during migration")
	}
	if record.NoDeclaration {
		// Only proven absence keeps it: a new record starts with it when there
		// is no container, and a resumed one looks again.
		record.NoDeclaration, err = migrationDeclarationAbsent(path, withdrawn)
		if err != nil {
			return chatNotMoved, err
		}
	}
	if !record.NoDeclaration {
		if err := checkMigrationDeclaration(space, store, room, base, record.ServiceMayRun); err != nil {
			return chatNotMoved, err
		}
	}
	var scope footprint
	scope.write(chatDomain, boxResource(room.Server.Name))
	if err := controller.BeginScopedEffects(ctx, scope.intent("")); err != nil {
		return chatNotMoved, err
	}
	if record.ServiceMayRun {
		info, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBackupFile))
		if err != nil {
			return chatNotMoved, err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() == 0 {
			return chatNotMoved, errors.New("managed chat migration backup is unavailable")
		}
	} else if err := writeChatMigration(store, room, record); err != nil {
		return chatNotMoved, err
	}
	pending := func(step string, err error) error {
		return fmt.Errorf("%s; %w: %w", step, agentbox.ErrMigrationPending, err)
	}
	if old != nil && old.Running {
		// Stop only the admitted run, through the session-aware teardown.
		stop := container.WithRequiredStopRun(ctx, room.Server.Name, container.RunOf(old), "the chat move")
		if err := stopMigratedChatBox(stop, client, space, room.Server.Name, notice, true, false, false); err != nil {
			return chatNotMoved, pending("stop the old chat server", err)
		}
		old, err = observeMigrationBox(ctx, client, room)
		if err != nil {
			return chatNotMoved, err
		}
	}
	// The cold backup needs proven absence or native inactivity of that run.
	if old != nil && (old.ID != record.ContainerID || old.Running || !agentbox.NativeTaskInactive(old)) {
		return chatNotMoved, errors.New("cannot prove the old chat writer stopped")
	}
	if room.Backend == "" {
		if !record.ServiceMayRun {
			if err := backupMigrationChat(ctx, store, room, old == nil && record.ContainerID == ""); err != nil {
				return chatNotMoved, pending("back up managed chat", err)
			}
			if !record.NoDeclaration {
				if err := withdrawChatDeclaration(path, withdrawn); err != nil {
					return chatNotMoved, pending("withdraw the old chat server declaration", err)
				}
			}
			record.ServiceMayRun = true
			if err := writeChatMigration(store, room, record); err != nil {
				return chatNotMoved, pending("record the chat move", err)
			}
		}
		promoteMigratedRoom(room, backend)
		raw, err := room.Marshal()
		if err != nil {
			return chatNotMoved, err
		}
		// The provisional marker admits the fixed guest unit. It is not a
		// postimage of a completed controller operation. Recovery follows
		// the durable migration record and verifies the current writer.
		if err := writeMigratingChatManifest(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
			return chatNotMoved, pending("publish the chat service marker", err)
		}
	}
	// The exact stopped container, if present, was verified above and has no
	// active declaration. Ordinary service start still rejects any box row.
	if err := ensureMigratedChatService(withBackedUpChatAccess(ctx, room), space, store, room, nil); err != nil {
		return chatNotMoved, pending("verify the new chat service", err)
	}
	// The service may have settled a channel lifecycle carried by the move.
	room, err = store.Load()
	if err != nil {
		return chatNotMoved, err
	}
	if _, err := readChatMigration(store, room); err != nil {
		return chatNotMoved, err
	}
	if err := verifyMigratedChatFn(ctx, space, store, room, notice); err != nil {
		return chatNotMoved, pending("verify authenticated chat readiness", err)
	}
	if err := removeMigratedChatBoxFn(ctx, client, room, record); err != nil {
		return chatNotMoved, describeChatBoxRemovalFailure(room.Server.Name, err)
	}
	if !record.NoDeclaration {
		if err := retireMigratedChatBoxData(store, room); err != nil {
			return chatNotMoved, pending("retire the old server's box data", err)
		}
	}
	if err := finishChatMigration(store, room); err != nil {
		return chatNotMoved, err
	}
	return chatMovedRoom, nil
}

// checkSelectedChatService runs the service start's own checks on the
// selected VM before the old writer is touched: no competing service unit
// and, for a saved 8 MiB cap, the guest's reader.
func checkSelectedChatService(ctx context.Context, c *container.Client, room *managedchat.Room, backend managedchat.ServerBackend) error {
	target := *room
	target.Backend = backend
	observed, err := observeEnsureChatService(ctx, c, &target)
	if err != nil {
		return err
	}
	if observed.State != "inactive" && observed.State != "failed" {
		return fmt.Errorf("the chat service unit is %s before the room moved; inspect it before running yoloctl space upgrade %s again", observed.State, c.Env())
	}
	if room.ArtifactMaxBytes != 0 {
		return requireMigratedChatReader(ctx, c)
	}
	return nil
}

// moveChatReservation sheds the old backend of a room that never ran: it
// keeps the room's flags, starts nothing and creates no missing data. An
// imported room's restored history stays where the import put it.
func moveChatReservation(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room) (chatMove, error) {
	unlock, err := agentbox.LockConfig(space, room.Server.Name)
	if err != nil {
		return chatNotMoved, err
	}
	defer unlock()
	current, err := store.Load()
	if err != nil {
		return chatNotMoved, err
	}
	if !reflect.DeepEqual(current, room) {
		return chatNotMoved, fmt.Errorf("the chat room changed during the upgrade; run yoloctl space upgrade %s again", space)
	}
	client := container.New(space)
	old, err := observeMigrationBox(ctx, client, room)
	if err != nil {
		return chatNotMoved, err
	}
	if old != nil {
		return chatNotMoved, fmt.Errorf("chat room %s has a server container although it never started; inspect box %s in space %s before running space upgrade again", room.ID, room.Server.Name, space)
	}
	// Select the service before any change: a failed selection, like a
	// refused admission below, leaves the disk as it was.
	backend, err := chatServiceSpelling(ctx, client)
	if err != nil {
		return chatNotMoved, err
	}
	path, err := layout.BoxPath(space, room.Server.Name)
	if err != nil {
		return chatNotMoved, err
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	withdrawn := filepath.Join(store.Disk, base, chatMigrationBoxFile)
	declared := true
	if cfg, err := loadMigrationServer(space, room.Server.Name); err == nil {
		if err := validateManagedServer(cfg, room); err != nil {
			return chatNotMoved, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return chatNotMoved, err
	} else if _, err := os.Lstat(withdrawn); errors.Is(err, os.ErrNotExist) {
		declared = false
	} else if err != nil {
		return chatNotMoved, err
	} else if err := checkMigrationDeclaration(space, store, room, base, true); err != nil {
		return chatNotMoved, err
	}
	if err := controller.BeginScopedEffects(ctx, chatIntent("", room.Server.Name)); err != nil {
		return chatNotMoved, err
	}
	if declared {
		// The room directory holds the withdrawn declaration; a reservation
		// without one needs no directory.
		if err := safepath.PrivateDirectory(store.Disk, base, os.Geteuid(), os.Getegid()); err != nil {
			return chatNotMoved, err
		}
		if err := withdrawChatDeclaration(path, withdrawn); err != nil {
			return chatNotMoved, err
		}
		if err := retireMigratedChatBoxData(store, room); err != nil {
			return chatNotMoved, err
		}
	}
	promoteMigratedRoom(room, backend)
	raw, err := room.Marshal()
	if err != nil {
		return chatNotMoved, err
	}
	if err := writeMigratingChatManifest(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
		return chatNotMoved, err
	}
	return chatMovedReservation, nil
}

// finishInheritedChatRestore completes an earlier build's restoration of the
// old server declaration, and only that. It starts nothing.
func finishInheritedChatRestore(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room) error {
	unlock, err := agentbox.LockConfig(space, room.Server.Name)
	if err != nil {
		return err
	}
	defer unlock()
	active, err := layout.BoxPath(space, room.Server.Name)
	if err != nil {
		return err
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	withdrawn := filepath.Join(store.Disk, base, chatMigrationBoxFile)
	if err := controller.BeginScopedEffects(ctx, chatIntent("", room.Server.Name)); err != nil {
		return err
	}
	if _, err := os.Lstat(active); errors.Is(err, os.ErrNotExist) {
		if err := os.Rename(withdrawn, active); err != nil {
			return err
		}
		if err := errors.Join(atomicfile.SyncDir(filepath.Dir(active)), atomicfile.SyncDir(filepath.Dir(withdrawn))); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	cfg, err := loadMigrationServer(space, room.Server.Name)
	if err != nil {
		return err
	}
	if err := validateManagedServer(cfg, room); err != nil {
		return err
	}
	return finishChatMigration(store, room)
}

// The VM service and container operations are replaceable in migration tests.
var (
	observeMigrationBox       = migrationBox
	admitChatBoxRemoval       = admitMigratedChatBoxRemoval
	prepareChatBoxRemoval     = prepareLiveChatBoxRemoval
	ensureMigratedChatService = ensureManagedChatService
	verifyMigratedChatFn      = verifyMigratedChat
	stopMigratedChatBox       = stopAgentboxRuntimePartsObserved
	requireMigratedChatReader = requireChatServiceArtifact8
	verifyRetiringChatServer  = agentbox.VerifyRetiringChatServer
	removeMigratedChatBoxFn   = removeMigratedChatBox
)

// chatBoxRemovalCheck is the part of a prepared removal the admission uses.
type chatBoxRemovalCheck interface {
	ContainerID() string
	Close() error
}

func prepareLiveChatBoxRemoval(ctx context.Context, client *container.Client, name string) (chatBoxRemovalCheck, bool, error) {
	applier := agentbox.LiveApplier{Client: client, VerifyStorage: controller.VerifyRuntimeStorage}
	remove, native, err := applier.PrepareNativeContainerRemoval(ctx, name, false)
	if remove == nil {
		return nil, native, err
	}
	return remove, native, err
}

// admitMigratedChatBoxRemoval runs the removal's read-only admission for the
// exact old chat container the migration observed, and closes it again; it
// changes nothing. A different container under the same name is refused.
func admitMigratedChatBoxRemoval(ctx context.Context, client *container.Client, room *managedchat.Room, cid string) error {
	remove, native, err := prepareChatBoxRemoval(ctx, client, room.Server.Name)
	if err != nil {
		return err
	}
	if !native || remove == nil {
		return errors.New("managed chat box does not have a native removal path")
	}
	if remove.ContainerID() != cid {
		return errors.Join(errors.New("the old chat box changed while it was checked"), remove.Close())
	}
	return remove.Close()
}

func migrationBox(ctx context.Context, client *container.Client, room *managedchat.Room) (*container.Details, error) {
	d, err := client.Inspect(ctx, room.Server.Name)
	if err != nil {
		if isContainerGone(err) && containerAbsenceProven(ctx, room.Server.Name, err) {
			return nil, nil
		}
		return nil, err
	}
	if err := container.ValidateContainerID(d.ID); err != nil {
		return nil, err
	}
	if d.Name != room.Server.Name || d.Labels[agentbox.LabelSpace] != client.Env() ||
		d.Labels[agentbox.LabelAgentbox] != room.Server.Name || d.Labels[managedchat.RoomLabel] != room.ID ||
		d.Labels[managedchat.BoxLabel] != room.Server.ID || d.Labels[managedchat.RoleLabel] != "server" {
		return nil, errors.New("managed chat migration cannot prove ownership of the old server container")
	}
	return d, nil
}

func loadMigrationServer(space, name string) (*agentbox.Config, error) {
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return nil, err
	}
	raw, err := manifestio.Read(path)
	if err != nil {
		return nil, err
	}
	cfg, err := agentbox.ParseUpgradeManifest(raw)
	if err != nil {
		return nil, err
	}
	if cfg.Space != space || cfg.Name != name {
		return nil, fmt.Errorf("box manifest identity does not match %s/%s", space, name)
	}
	return cfg, nil
}

// migrationDeclarationAbsent reports that the old server has neither an active
// nor a withdrawn declaration.
func migrationDeclarationAbsent(active, withdrawn string) (bool, error) {
	for _, path := range []string{active, withdrawn} {
		if _, err := os.Lstat(path); err == nil {
			return false, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

func checkMigrationDeclaration(space string, store managedchat.Store, room *managedchat.Room, base string, mayRun bool) error {
	cfg, err := loadMigrationServer(space, room.Server.Name)
	if err == nil {
		if mayRun {
			return errors.New("managed chat migration found a restored server declaration next to the service")
		}
		return validateManagedServer(cfg, room)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	raw, err := safepath.ReadFile(store.Disk, filepath.Join(base, chatMigrationBoxFile), controller.MaxDocument)
	if err != nil {
		return err
	}
	cfg, err = agentbox.ParseUpgradeManifest(raw)
	if err != nil {
		return err
	}
	if cfg.Space != space {
		return errors.New("withdrawn chat declaration belongs to another space")
	}
	return validateManagedServer(cfg, room)
}

func withdrawChatDeclaration(active, withdrawn string) error {
	if _, err := os.Lstat(active); errors.Is(err, os.ErrNotExist) {
		return errors.Join(atomicfile.SyncDir(filepath.Dir(active)), atomicfile.SyncDir(filepath.Dir(withdrawn)))
	} else if err != nil {
		return err
	}
	if _, err := os.Lstat(withdrawn); err == nil {
		return errors.New("both active and withdrawn chat declarations exist")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(active, withdrawn); err != nil {
		return err
	}
	return errors.Join(atomicfile.SyncDir(filepath.Dir(active)), atomicfile.SyncDir(filepath.Dir(withdrawn)))
}

func removeMigratedChatBox(ctx context.Context, client *container.Client, room *managedchat.Room, record *chatMigrationRecord) error {
	old, err := migrationBox(ctx, client, room)
	if err != nil || old == nil {
		return err
	}
	if old.ID != record.ContainerID || old.Running {
		return errors.New("refusing to retire a different or running chat box")
	}
	applier := agentbox.LiveApplier{Client: client, VerifyStorage: controller.VerifyRuntimeStorage}
	remove, native, err := applier.PrepareNativeContainerRemoval(ctx, room.Server.Name, false)
	if err != nil {
		return err
	}
	if !native {
		return errors.New("managed chat box does not have a native removal path")
	}
	defer func() { _ = remove.Close() }()
	if err := remove.Remove(ctx); err != nil {
		return err
	}
	return remove.Close()
}

func verifyMigratedChat(ctx context.Context, space string, store managedchat.Store, room *managedchat.Room, notice io.Writer) error {
	connection, err := openChatServiceConnection(ctx, space, store, room)
	if err != nil {
		return err
	}
	return verifyChatAuthenticated(ctx, space, room, connection, notice)
}

func verifyChatAuthenticated(ctx context.Context, space string, room *managedchat.Room, connection *managedChatConnection, notice io.Writer) error {
	defer func() { _ = connection.Close() }()
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		return err
	}
	if connection.Connected(header.HumanAccount) {
		return nil
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	input, keepInputOpen, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = input.Close(); _ = keepInputOpen.Close() }()
	read, write := io.Pipe()
	defer func() { _ = read.Close() }()
	stream := vmwire.ChatClientRequest{Operation: vmwire.ChatClientStream, Nick: header.Nick}
	done := make(chan error, 1)
	go func() {
		err := connection.Client(probe, stream, input, write, notice)
		_ = write.CloseWithError(err)
		done <- err
	}()
	line, readErr := bufio.NewReaderSize(read, chatstream.ResponseLimit).ReadSlice('\n')
	cancel()
	_ = read.Close()
	probeErr := <-done
	if readErr != nil {
		return errors.Join(readErr, probeErr)
	}
	var ready struct {
		Event   string `json:"event"`
		Version int    `json:"version"`
		Account string `json:"account"`
		Nick    string `json:"nick"`
	}
	if err := json.Unmarshal(line, &ready); err != nil {
		return err
	}
	if ready.Event != "ready" || ready.Version != 2 || ready.Account != header.SelfAccount || ready.Nick != header.Nick {
		return errors.New("chat service did not authenticate the retained human identity")
	}
	return connection.Verify(ctx)
}

// describeChatBoxRemovalFailure says what a resumed migration's failed
// removal of the old chat box leaves: the migration record stays, so chat
// stays unavailable until space upgrade finishes it.
func describeChatBoxRemovalFailure(name string, err error) error {
	text := "retiring the old chat box %s failed: %w"
	var uncertain *openshell.NativeEffectsUncertain
	if errors.As(err, &uncertain) {
		text = "the result of retiring the old chat box %s is unknown: %w"
	}
	text += ". Chat stays unavailable until the migration finishes; after the cause is fixed, yoloctl space upgrade resumes it"
	var bound *openshell.RemovalInventoryBound
	if errors.As(err, &bound) {
		text += ". On this version it refuses the same way"
	}
	return fmt.Errorf(text, name, err)
}
