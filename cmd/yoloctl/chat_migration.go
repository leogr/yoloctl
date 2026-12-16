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
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/openshell"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/vmservice"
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

func migrateChatRoom(ctx context.Context, space string, store managedchat.Store, notice io.Writer) (bool, error) {
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	record, err := readChatMigration(store, room)
	if err != nil {
		return false, err
	}
	if record == nil {
		if !room.Prepared || !room.RuntimeEnabled {
			return false, nil
		}
		if room.Backend.IsService() {
			return false, retireCompletedChatBoxData(ctx, space, store, room)
		}
	}
	client := container.New(space)
	// Stage 1 supplies the Lima runtime without activating legacy migration there.
	if native := spaceenv.Current(); native != nil && native.ServiceManager != "microvm" {
		if record == nil {
			return false, nil
		}
		return false, vmservice.ErrChatServiceUnsupported
	}
	if err := chatServiceSupported(ctx, client); err != nil {
		if record == nil && errors.Is(err, vmservice.ErrChatServiceUnsupported) {
			return false, nil
		}
		return false, err
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return false, errors.New("managed chat is not prepared; inspect chat status before upgrading the room")
	}
	if err := store.Verify(room); err != nil {
		return false, err
	}
	unlock, err := agentbox.LockConfig(space, room.Server.Name)
	if err != nil {
		return false, err
	}
	defer unlock()

	path, err := layout.BoxPath(space, room.Server.Name)
	if err != nil {
		return false, err
	}
	base, _ := layout.ChatRoomRelative(room.ID)
	withdrawn := filepath.Join(store.Disk, base, chatMigrationBoxFile)
	old, err := observeMigrationBox(ctx, client, room)
	if err != nil {
		return false, err
	}
	if record == nil && old != nil {
		// Before the pending record, the writer stop and the declaration
		// withdrawal: a stable refusal to remove the old box leaves the room
		// and ordinary chat as they are.
		if err := admitChatBoxRemoval(ctx, client, room, old.ID); err != nil {
			return false, fmt.Errorf("the chat migration was not started: the old chat box %s could not be removed afterwards: %w. Chat is unchanged", room.Server.Name, err)
		}
	}
	if record == nil {
		if room.Backend != "" {
			return false, errors.New("managed chat has an unexpected migration backend")
		}
		original, err := store.VerifiedManifest()
		if err != nil {
			return false, err
		}
		record = &chatMigrationRecord{DiskID: room.DiskID, RoomID: room.ID, ServerID: room.Server.ID, Generation: room.Generation, OriginalManifest: original}
		if old != nil {
			cfg, err := agentbox.Load(space, room.Server.Name)
			if err != nil {
				return false, err
			}
			if err := agentbox.VerifyChatRuntime(cfg, old); err != nil {
				return false, err
			}
			record.ContainerID, record.WasRunning = old.ID, old.Running
		}
	}
	if old != nil && (old.ID != record.ContainerID || old.Running && record.ServiceMayRun) {
		return false, errors.New("managed chat box changed during migration")
	}
	if err := checkMigrationDeclaration(space, store, room, base, record.ServiceMayRun); err != nil {
		return false, err
	}
	var scope footprint
	scope.write(chatDomain, boxResource(room.Server.Name))
	if err := controller.BeginScopedEffects(ctx, scope.intent("")); err != nil {
		return false, err
	}
	if record.ServiceMayRun {
		info, err := os.Lstat(filepath.Join(store.Disk, base, chatMigrationBackupFile))
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() == 0 {
			return false, errors.New("managed chat migration backup is unavailable")
		}
	} else if err := writeChatMigration(store, room, record); err != nil {
		return false, err
	}
	if record.Restoring {
		if err := rollbackChatBackupFailure(ctx, client, store, room, record, path, withdrawn); err != nil {
			return false, err
		}
		return false, errors.New("the original chat box was restored; run space upgrade again to migrate the room")
	}
	if old != nil && old.Running {
		if err := stopAgentboxRuntimePartsObserved(ctx, client, space, room.Server.Name, notice, true, false, false); err != nil {
			return false, err
		}
		old, err = migrationBox(ctx, client, room)
		if err != nil || old != nil && (old.ID != record.ContainerID || old.Running) {
			return false, errors.Join(err, errors.New("cannot prove the old chat writer stopped"))
		}
	}
	if room.Backend == "" {
		recoverBeforeLaunch := func(cause error) error {
			current, err := store.ReadManifestSnapshot()
			if err != nil {
				return errors.Join(cause, err)
			}
			if current.Backend != "" {
				return errors.Join(cause, agentbox.ErrMigrationPending)
			}
			if _, err := readChatMigration(store, current); err != nil {
				return errors.Join(cause, err)
			}
			return errors.Join(cause, rollbackChatBackupFailure(ctx, client, store, current, record, path, withdrawn))
		}
		if !record.ServiceMayRun {
			if err := backupMigrationChat(ctx, store, room); err != nil {
				return false, recoverBeforeLaunch(fmt.Errorf("back up managed chat: %w", err))
			}
			if err := withdrawChatDeclaration(path, withdrawn); err != nil {
				return false, recoverBeforeLaunch(err)
			}
			record.ServiceMayRun = true
			if err := writeChatMigration(store, room, record); err != nil {
				return false, recoverBeforeLaunch(err)
			}
		}
		promoteMigratedRoom(room)
		raw, err := room.Marshal()
		if err != nil {
			return false, recoverBeforeLaunch(err)
		}
		// The provisional marker admits the fixed guest unit. It is not a
		// postimage of a completed controller operation. Recovery follows
		// the durable migration record and verifies the current writer.
		if err := writeMigratingChatManifest(store.Disk, layout.ChatManifest, raw, 0600); err != nil {
			return false, recoverBeforeLaunch(err)
		}
	}
	// The exact stopped container, if present, was verified above and has no
	// active declaration. Ordinary service start still rejects any box row.
	if err := ensureMigratedChatService(withBackedUpChatAccess(ctx, room), space, store, room, nil); err != nil {
		return false, fmt.Errorf("verify the new chat service; %w: %w", agentbox.ErrMigrationPending, err)
	}
	if err := verifyMigratedChatFn(ctx, space, store, room, notice); err != nil {
		return false, fmt.Errorf("verify authenticated chat readiness; %w: %w", agentbox.ErrMigrationPending, err)
	}
	if err := removeMigratedChatBox(ctx, client, room, record); err != nil {
		return false, describeChatBoxRemovalFailure(room.Server.Name, err)
	}
	if err := retireMigratedChatBoxData(store, room); err != nil {
		return false, fmt.Errorf("retire the old server's box data; %w: %w", agentbox.ErrMigrationPending, err)
	}
	if err := finishChatMigration(store, room); err != nil {
		return false, err
	}
	return true, nil
}

// The VM service and container operations are replaceable in migration tests.
var (
	observeMigrationBox       = migrationBox
	admitChatBoxRemoval       = admitMigratedChatBoxRemoval
	prepareChatBoxRemoval     = prepareLiveChatBoxRemoval
	ensureMigratedChatService = ensureManagedChatService
	verifyMigratedChatFn      = verifyMigratedChat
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

func checkMigrationDeclaration(space string, store managedchat.Store, room *managedchat.Room, base string, mayRun bool) error {
	cfg, err := agentbox.Load(space, room.Server.Name)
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
	cfg, err = agentbox.ParseManifest(raw)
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

func rollbackChatBackupFailure(ctx context.Context, client *container.Client, store managedchat.Store, room *managedchat.Room, record *chatMigrationRecord, active, withdrawn string) error {
	if room.Backend != "" {
		return agentbox.ErrMigrationPending
	}
	old, err := migrationBox(ctx, client, room)
	if err != nil {
		return err
	}
	if old != nil && old.ID != record.ContainerID {
		return errors.New("old chat writer changed during backup")
	}
	if record.WasRunning && old == nil {
		return errors.New("old chat writer disappeared during backup; inspect it before recovery")
	}
	record.ServiceMayRun, record.Restoring = false, true
	if err := writeChatMigration(store, room, record); err != nil {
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
	cfg, err := agentbox.Load(client.Env(), room.Server.Name)
	if err != nil {
		return err
	}
	if err := validateManagedServer(cfg, room); err != nil {
		return err
	}
	if record.WasRunning {
		if err := agentbox.WithChatMigrationRestore(room, func() error {
			if !old.Running {
				if err := startExistingAgentboxContainer(ctx, client, cfg); err != nil {
					return fmt.Errorf("restart the old chat box: %w", err)
				}
			}
			updated := false
			if _, err := ensureAgentSession(ctx, client, client.Env(), room.Server.Name, io.Discard, true, &updated, sessionStartOptions{}); err != nil {
				return fmt.Errorf("restore the old chat writer: %w", err)
			}
			control, observed, err := managedServerControl(ctx, room, cfg)
			if err != nil {
				return err
			}
			if observed.ID != record.ContainerID {
				return errors.New("old chat writer was replaced during recovery")
			}
			applied, err := waitManagedServer(ctx, control)
			if err != nil {
				return err
			}
			expected, err := store.Expected(room)
			if err != nil {
				return err
			}
			if err := applied.Matches(expected); err != nil {
				return err
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return finishChatMigration(store, room)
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
	argv, err := connection.clientArgv(space, header.Nick, false, false)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		err := connection.Run(probe, argv, input, write, notice)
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
