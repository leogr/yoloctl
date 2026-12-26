package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmguest"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

const retainedChatInventoryAction = "chat-upgrade-inventory"

type retainedChatInventoryKey struct{}

type chatUpgradeInventoryRequest struct {
	Space, Disk, DiskUUID, Bundle, Generation, Inspector string
	Participants                                         bool
	MemberBlock                                          bool // the host can say an upgradeMemberBlock
	FinalStops                                           bool
	Approved                                             chatDataUpgradePlan
}

type retainedChatRoom struct {
	ID, Disk   string
	Generation uint64
	// Box-backed rooms omit the backend just as the native room manifest does.
	Backend           managedchat.ServerBackend `json:",omitempty"`
	Enabled, Prepared bool
	LifecyclePending  bool
	// Move reports a room on its old server box or with its move recorded.
	// Its pending work goes to the service instead of being settled first.
	Move         bool
	Schema       int
	Distribution string
	UploadIDs    bool
	Writer       string
}

type chatUpgradeInventory struct {
	Room        *retainedChatRoom
	Plan        chatDataUpgradePlan
	StopTargets []upgradeFinalStopTarget `json:",omitempty"`
	MemberBlock *upgradeMemberBlock      `json:",omitempty"`
}

// One host upgrade keeps an inspector for its original selection. Reads of a
// replacement VM use that VM's selected companion and skip the old copy.
type retainedChatReader struct {
	selected       *spaceconfig.Bootstrap
	binary         string
	cleanup        func()
	reviewed       *spaceconfig.Bootstrap
	room           *retainedChatRoom
	upgradeSource  *spaceconfig.Bootstrap
	upgradeTarget  *spaceconfig.Bootstrap
	upgradeVersion string // of upgradeSource, when that is another build and answered
	upgradeRelease bool
	started        bool // this upgrade started the stopped space for its check
}

// closeOn is called under the host lifecycle lock, while the verified
// selection still names the VM that owns the temporary files.
func (r *retainedChatReader) closeOn(boot *spaceconfig.Bootstrap) {
	cleanup, selected := r.cleanup, r.selected
	r.selected, r.binary, r.cleanup = nil, "", nil
	if cleanup != nil && selected != nil && sameUpgradeVMSelection(selected, boot) {
		cleanup()
	}
}

func (r *retainedChatReader) closeRetained(ctx context.Context) {
	if r.selected == nil || r.cleanup == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	unlock, err := spacelock.Acquire(ctx, r.selected.Name, true)
	if err != nil {
		return
	}
	defer unlock()
	boot, err := spaceconfig.LoadBootstrap(r.selected.Name)
	if err == nil {
		r.closeOn(boot)
	}
}

var readRetainedChatInventory = func(ctx context.Context, reader *retainedChatReader, boot *spaceconfig.Bootstrap, participants bool, approved chatDataUpgradePlan, notice io.Writer) (chatUpgradeInventory, error) {
	var snapshot chatUpgradeInventory
	if err := validateUpgradeVMSelection(boot, boot); err != nil {
		return snapshot, err
	}
	if err := pingDeployedController(ctx, boot, "control.ping", notice); err != nil {
		return snapshot, retainedChatReadError(ctx, boot, err)
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return snapshot, err
	}
	if err := reader.observeSource(ctx, boot, identity); err != nil {
		return snapshot, err
	}
	binary := session.VMBinaryPath
	if boot.Bundle != identity {
		if reader.selected == nil {
			path, cleanup, err := stageRetainedChatInspector(ctx, boot.Name, notice)
			if err != nil {
				return snapshot, err
			}
			selected := *boot
			reader.selected, reader.binary, reader.cleanup = &selected, path, cleanup
		} else if !sameUpgradeVMSelection(reader.selected, boot) {
			return snapshot, fmt.Errorf("the retained space changed before chat inspection; run yoloctl space upgrade %s again", boot.Name)
		}
		binary = reader.binary
	}
	where, program, named := reader.selectedProgram(boot, identity)
	input, err := json.Marshal(chatUpgradeInventoryRequest{
		Space: boot.Name, Disk: boot.DiskID, DiskUUID: boot.DiskUUID, Bundle: boot.Bundle,
		Generation: boot.Generation, Inspector: identity, Participants: participants, MemberBlock: named, Approved: approved, FinalStops: ctx.Value(selectedUpgradeStateKey{}) != nil,
	})
	if err != nil {
		return snapshot, err
	}
	cmd := vmhost.ShellCommand(ctx, boot.Name, "sudo", binary, "controller-internal", retainedChatInventoryAction)
	cmd.Stdin = bytes.NewReader(input)
	var raw bytes.Buffer
	cmd.Stdout = &boundedChatWriter{Out: &raw, Remaining: managedchat.MaxDocument}
	stderr, flush := infraStderr(notice, retainedChatInventoryAction)
	defer flush()
	stop := lima.AttachDiagnosticStderr(ctx, cmd, stderr)
	defer stop()
	if err := cmd.Run(); err != nil {
		return snapshot, fmt.Errorf("inspect retained chat room: %w", err)
	}
	snapshot, err = decodeRetainedChatInventory(&raw, boot.DiskID)
	if err == nil && snapshot.MemberBlock != nil {
		err = reader.memberBlockError(boot.Name, where, program, snapshot.MemberBlock)
	}
	return snapshot, err
}

func decodeRetainedChatInventory(in io.Reader, disk string) (chatUpgradeInventory, error) {
	var snapshot chatUpgradeInventory
	if err := decodeBoundedJSON(in, &snapshot, managedchat.MaxDocument); err != nil {
		return snapshot, fmt.Errorf("decode retained chat inventory: %w", err)
	}
	if snapshot.Plan.Disk != disk || snapshot.Room != nil && snapshot.Room.Disk != disk ||
		snapshot.Plan.Room != "" && (snapshot.Room == nil || snapshot.Plan.Room != snapshot.Room.ID || snapshot.Plan.RoomGeneration != snapshot.Room.Generation) {
		return chatUpgradeInventory{}, errors.New("retained chat inventory reported a different disk or room")
	}
	for _, stop := range snapshot.StopTargets {
		if stop.Participant == nil || stop.Participant.Room != snapshot.Plan.Room || stop.Participant.Generation != snapshot.Plan.RoomGeneration ||
			!slices.ContainsFunc(snapshot.Plan.Targets, func(t chatDataUpgradeTarget) bool {
				return t.Box == stop.Name && t.BoxID == stop.ID && t.Member == stop.Participant.Member && t.Run == stop.Target.Run && t.Running && !t.Retired
			}) {
			return chatUpgradeInventory{}, errors.New("retained chat inventory reported a different final stop target")
		}
	}
	return snapshot, nil
}

func retainedChatReadError(ctx context.Context, boot *spaceconfig.Bootstrap, err error) error {
	if ctx.Err() == nil && controller.RefusedAsOlder(err) {
		return olderChatUpgradeError(boot.Name, err)
	}
	var refused *controller.ExitError
	if ctx.Err() == nil && errors.As(err, &refused) && refused.Message == controller.InMaintenance {
		return &upgradeConnectionAdvice{advice: maintenanceAdvice(boot.Name)}
	}
	return spaceUpgradeConnectionError(ctx, boot, err, true)
}

// The upload and root-owned executable have different directories. Only the
// verified root copy is ever run and nothing replaces the selected companion.
func stageRetainedChatInspector(ctx context.Context, space string, notice io.Writer) (_ string, cleanup func(), result error) {
	arch, err := vmhost.ShellCommand(ctx, space, "uname", "-m").Output()
	if err != nil {
		return "", nil, fmt.Errorf("inspect the retained VM architecture: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	artifact, err := guestbinary.Resolve(self, strings.TrimSpace(string(arch)))
	if err != nil {
		return "", nil, err
	}
	name := "/tmp/yoloctl-chat-upgrade." + rand.Text()
	upload, installed := name+".upload", name+".root"
	run := func(argv ...string) error {
		cmd := vmhost.ShellCommand(ctx, space, argv...)
		cmd.Stderr = notice
		return cmd.Run()
	}
	remove := func(root bool, dir string) {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		args := []string{"sh", "-c", `rm -f -- "$1/inspector" && rmdir -- "$1"`, "cleanup-chat-inspector", dir}
		if root {
			args = append([]string{"sudo"}, args...)
		}
		cmd := vmhost.ShellCommand(cleanCtx, space, args...)
		cmd.Stderr = notice
		if err := cmd.Run(); err != nil {
			_, _ = fmt.Fprintf(notice, "clean up retained chat inspector %s: %v\n", dir, err)
		}
	}
	if err := run("mkdir", "-m", "0700", "--", upload); err != nil {
		return "", nil, fmt.Errorf("stage the retained chat inspector: %w", err)
	}
	defer remove(false, upload)
	if err := vmhost.New().CopyTo(ctx, space, artifact.Path, upload+"/inspector"); err != nil {
		return "", nil, fmt.Errorf("copy the retained chat inspector: %w", err)
	}
	if err := run("sudo", "mkdir", "-m", "0700", "--", installed); err != nil {
		return "", nil, fmt.Errorf("prepare the protected retained chat inspector: %w", err)
	}
	defer func() {
		if result != nil {
			remove(true, installed)
		}
	}()
	binary := installed + "/inspector"
	if err := run("sudo", "sh", "-eu", "-c", `
install -m 0700 -- "$1" "$2"
printf '%s  %s\n' "$3" "$2" | sha256sum -c - >/dev/null
`, "verify-chat-inspector", upload+"/inspector", binary, artifact.Sum); err != nil {
		return "", nil, fmt.Errorf("verify the protected retained chat inspector: %w", err)
	}
	if artifact.Dynamic {
		check, err := vmhost.ShellCommand(ctx, space, "sudo", binary, session.BinaryCheckArgument).Output()
		if err != nil || strings.TrimSpace(string(check)) != session.BinaryCheckResponse {
			return "", nil, fmt.Errorf("the retained VM cannot run its inspection companion; rebuild with CGO_ENABLED=0 or use a complete bundle: %v", err)
		}
	}
	return binary, func() { remove(true, installed) }, nil
}

func (req chatUpgradeInventoryRequest) matches(native spaceenv.Context, inspector string) bool {
	return req.Space == native.Space && req.Disk == native.DiskID && req.DiskUUID == native.DiskUUID &&
		req.Bundle == native.Bundle && req.Generation == native.Generation && req.Inspector == inspector &&
		native.DiskMount == layout.AccountDiskMount(req.Disk) && layout.ValidateIdentity(req.Disk) == nil
}

// This action does not use LoadRuntime: the selected controller and this
// already verified inspector can have different executable identities.
func runRetainedChatInventory(ctx context.Context, in io.Reader, out io.Writer) error {
	var req chatUpgradeInventoryRequest
	if err := decodeBoundedJSON(in, &req, managedchat.MaxDocument); err != nil {
		return err
	}
	native, err := spaceenv.LoadTrusted()
	if err != nil {
		return err
	}
	inspector, err := controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	if !req.matches(native, inspector) {
		return errors.New("selected space, controller, disk or retained chat inspector changed")
	}
	if err := spaceenv.Configure(native); err != nil {
		return err
	}
	if err := controller.VerifyRuntimeStorage(ctx); err != nil {
		return err
	}
	release, err := spacelock.Acquire(ctx, native.Space, true)
	if err != nil {
		return err
	}
	defer release()
	current, err := spaceenv.LoadTrusted()
	if err != nil {
		return err
	}
	if !req.matches(current, inspector) {
		return errors.New("retained chat inventory selection changed before the native read")
	}
	if err := controller.VerifyRuntimeStorage(ctx); err != nil {
		return err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	snapshot, err := readRetainedChatSnapshot(ctx, store, req, native.CatalogDir, spaceenv.RunRoot)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(snapshot)
}

func readRetainedChatSnapshot(ctx context.Context, store managedchat.Store, req chatUpgradeInventoryRequest, source, root string) (chatUpgradeInventory, error) {
	{
		catalogs, _, cleanup, err := controller.CatalogSnapshot(source, root)
		if err != nil {
			return chatUpgradeInventory{}, fmt.Errorf("snapshot catalogs for retained chat inspection: %w", err)
		}
		defer cleanup()
		previous := spaceenv.CatalogDirectory()
		spaceenv.UseCatalogSnapshot(catalogs)
		defer spaceenv.UseCatalogSnapshot(previous)
		if _, err := loadUpgradeFeatures(store.Space); err != nil {
			return chatUpgradeInventory{}, err
		}
	}
	return collectRetainedChatInventory(ctx, store, req)
}

func collectRetainedChatInventory(ctx context.Context, store managedchat.Store, req chatUpgradeInventoryRequest) (chatUpgradeInventory, error) {
	return collectRetainedChatInventoryWithRetirements(ctx, store, req, managedchat.UpgradeRetirements{Dir: spaceenv.RunRoot})
}

func collectRetainedChatInventoryWithRetirements(ctx context.Context, store managedchat.Store, req chatUpgradeInventoryRequest, retirements managedchat.UpgradeRetirements) (chatUpgradeInventory, error) {
	snapshot := chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: store.DiskID}}
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return snapshot, nil
	}
	if err != nil {
		return snapshot, err
	}
	snapshot.Room = &retainedChatRoom{ID: room.ID, Disk: room.DiskID, Generation: room.Generation, Backend: room.Backend, Enabled: room.RuntimeEnabled, Prepared: room.Prepared, Schema: room.Schema, LifecyclePending: room.ChannelLifecyclePending}
	if !room.Prepared || !room.RuntimeEnabled {
		return snapshot, nil
	}
	if err := store.VerifyRetainedRoom(room); err != nil {
		return snapshot, err
	}
	snapshot.Plan.Room, snapshot.Plan.RoomGeneration = room.ID, room.Generation
	record, err := readChatMigration(store, room)
	if err != nil {
		return snapshot, err
	}
	snapshot.Room.Move = legacychat.Is(room) || record != nil
	if snapshot.Room.LifecyclePending && !snapshot.Room.Move {
		return snapshot, nil
	}
	if !req.Participants {
		if err := probeRetainedChatWriter(ctx, room, snapshot.Room); err != nil {
			return snapshot, err
		}
		return snapshot, nil
	}
	if len(room.Members) == 0 {
		return snapshot, nil
	}
	boxes, err := readUpgradeInventory(ctx, store.Space)
	if err != nil {
		return snapshot, err
	}
	if req.MemberBlock {
		if snapshot.MemberBlock = findUpgradeMemberBlock(boxes, room); snapshot.MemberBlock != nil {
			return snapshot, nil
		}
	}
	if _, err := chatUpgradeInventoryFromBoxes(store.Space, boxes, room); err != nil {
		return snapshot, err
	}
	byName := make(map[string]boxstate.Box, len(boxes))
	for _, box := range boxes {
		byName[box.Name] = box
	}
	previous := make(map[string]chatDataUpgradeTarget)
	if req.Approved.matchesRoom(room.DiskID, room.ID, room.Generation) {
		for _, target := range req.Approved.Targets {
			previous[target.Member] = target
		}
	}
	client := container.New(store.Space)
	for _, member := range room.Members {
		if member.Revoked {
			continue
		}
		box := byName[member.Name]
		if box.Config == nil || box.Config.ID != member.BoxID {
			return snapshot, upgradeMemberIdentityRepair(store.Space, member.Name)
		}
		if err := requireUpgradeMemberFeature(box.Config, member.ID); err != nil {
			return snapshot, err
		}
		prior := previous[member.ID]
		resuming := prior.Box == member.Name && prior.BoxID == member.BoxID && snapshot.Plan.verifiesRetirement(prior, retirements.Read(member.BoxID))
		wasAbsent := prior.Box == member.Name && prior.BoxID == member.BoxID && prior.Run.ID == "" && box.Runtime == boxstate.RuntimeMissing
		native, err := store.VerifyRetainedParticipant(room, member)
		if err != nil {
			return snapshot, err
		}
		if native && ((!resuming && !prior.Running && !wasAbsent) || box.Runtime == boxstate.RuntimeRunning || box.Runtime == boxstate.RuntimeStopped) {
			continue
		}
		reuseAbsent := false
		if wasAbsent {
			started, err := store.LegacyFolderMovesStarted(member.Name, prior.ChatFolders)
			if err != nil {
				return snapshot, err
			}
			reuseAbsent = native || started
		}
		target := chatDataUpgradeTarget{Box: member.Name, BoxID: member.BoxID, Member: member.ID}
		switch box.Runtime {
		case boxstate.RuntimeMissing:
			if box.Container != nil {
				return snapshot, fmt.Errorf("box %s has contradictory runtime inventory", member.Name)
			}
			if resuming || reuseAbsent {
				if err := store.VerifyLegacyFolderMoves(room, member, prior.ChatFolders); err != nil {
					return snapshot, err
				}
				target = prior
				target.Retired = resuming
			}
		case boxstate.RuntimeRunning, boxstate.RuntimeStopped:
			details, err := client.Inspect(ctx, member.Name)
			if err != nil {
				return snapshot, err
			}
			if err := retainedChatRunMatches(store.Space, box, details); err != nil {
				return snapshot, err
			}
			if err := agentbox.VerifyChatDataUpgradeRuntime(box.Config, details); err != nil {
				return snapshot, err
			}
			target.Run, target.Running = container.RunOf(details), details.Running
			target.Workload = target.Running && len(box.Config.SessionCommand) > 0 && holderUnitActiveFn(ctx, client, member.Name)
			if req.FinalStops && target.Running {
				stop, err := participantStopTarget(store.Space, box.Config, details, room, member)
				if err != nil {
					return snapshot, err
				}
				snapshot.StopTargets = append(snapshot.StopTargets, stop)
			}
		default:
			return snapshot, fmt.Errorf("box %s runtime inventory is unavailable; rerun space upgrade after it can be inspected", member.Name)
		}
		if !target.Retired && !reuseAbsent {
			moves, err := agentbox.PreviewUpgradeChatFolderPreservation(box.Config)
			if err != nil {
				return snapshot, err
			}
			target.ChatFolders = moves
		}
		snapshot.Plan.Targets = append(snapshot.Plan.Targets, target)
	}
	return snapshot, nil
}

func retainedChatRunMatches(space string, box boxstate.Box, details *container.Details) error {
	if details == nil || container.ValidateContainerID(details.ID) != nil || box.Container == nil || box.Container.ID == "" ||
		!strings.HasPrefix(details.ID, box.Container.ID) || details.Name != box.Name ||
		details.Labels[agentbox.LabelAgentbox] != box.Name || details.Labels[agentbox.LabelSpace] != space ||
		details.Running != (box.Runtime == boxstate.RuntimeRunning) || details.Running && (details.PID <= 0 || details.StartedAt == "") ||
		!details.Running && !agentbox.NativeTaskInactive(details) {
		return fmt.Errorf("box %s runtime changed or cannot be verified; run yoloctl space upgrade %s again when its container can be inspected", box.Name, space)
	}
	return nil
}

var probeRetainedChatWriter = inspectRetainedChatWriter

// The retained inspection's VM observations: the guest's record of its Lima
// chat profile, the installed chat pair and the service unit's process.
var (
	limaChatProvisionState  = vmguest.LimaChatProvisionState
	installedChatFeatures   = vmguest.InstalledChatFeatures
	retainedChatUnitProcess = observeRetainedChatUnit
)

// The installed program can be of an earlier yoloctl, which knows nothing of
// the service that a later one left in this VM. On Lima the inspector therefore
// asks systemd itself, after installedChatFeatures has verified the profile.
func observeRetainedChatUnit(ctx context.Context, c *container.Client, name string) (vmwire.UnitProcess, error) {
	if native := spaceenv.Current(); native != nil && native.ServiceManager != "microvm" {
		return vmguest.LimaChatProcess(ctx, name)
	}
	return vmservice.Process(ctx, c, name)
}

// inspectRetainedChatWriter targets the VM service on either adapter. The old
// server box of a room that moves is read only for ownership and retirement:
// it may be stopped or proven absent, and its socket is never used.
func inspectRetainedChatWriter(ctx context.Context, room *managedchat.Room, fact *retainedChatRoom) error {
	native := spaceenv.Current()
	if native == nil {
		return errors.New("retained chat inspection needs the verified native selection")
	}
	c := container.New(native.Space)
	lima := native.ServiceManager != "microvm"
	media := true
	if lima {
		// A Lima VM provisioned before the chat profile has no service
		// programs; only the VM replacement installs them.
		state, err := limaChatProvisionState()
		if err != nil {
			return err
		}
		media = state != "absent"
	}
	fact.Distribution = "predecessor"
	var distribution vmguest.ChatProgramFeatures
	if media {
		var err error
		distribution, err = installedChatFeatures(ctx, lima)
		// An earlier Firecracker image has no chat programs either.
		media = lima || !errors.Is(err, os.ErrNotExist)
		if media && err != nil {
			return err
		}
	}
	if media {
		fact.UploadIDs = distribution.UploadIDs
		if distribution.Invites {
			fact.Distribution = "invites"
		}
		unit, err := vmwire.ChatServiceUnit(room.DiskID, room.ID)
		if err != nil {
			return err
		}
		observed, err := retainedChatUnitProcess(ctx, c, unit.Name)
		if err != nil {
			return err
		}
		if observed.State != "inactive" && observed.State != "failed" {
			if legacychat.Is(room) {
				return errors.New("a VM chat writer conflicts with the declared chat server box")
			}
			control, err := chatServiceControlForProcess(native, room, observed)
			if err != nil {
				return err
			}
			status, err := control.Call(ctx, "status")
			if err != nil {
				return err
			}
			if distribution.Invites {
				if err := status.RequireInviteAccess(); err != nil {
					return fmt.Errorf("the running chat writer differs from the installed pair: %w", err)
				}
			}
			fact.Writer = status.Incarnation
		} else {
			fact.Writer = observed.State
		}
	}
	if !legacychat.Is(room) {
		return nil
	}
	details, err := observeMigrationBox(ctx, c, room)
	if err != nil {
		return err
	}
	fact.Writer = "absent"
	if details != nil {
		fact.Writer = fmt.Sprintf("box %s started %s running %t", details.ID, details.StartedAt, details.Running)
	}
	return nil
}

func requireSettledRetainedChat(space string, room *retainedChatRoom) error {
	if room != nil && room.LifecyclePending && !room.Move {
		return fmt.Errorf("channel lifecycle application is pending; use yoloctl chat ensure --space %s with this space's selected yoloctl build", space)
	}
	return nil
}

func (r *retainedChatReader) recheckRoom(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) error {
	if r.upgradeSource != nil {
		if err := validateUpgradeVMSelection(r.upgradeSource, boot); err != nil {
			return err
		}
	}
	if r.reviewed == nil {
		_, err := loadUpgradeFeatures(boot.Name)
		return err
	}
	if !sameUpgradeVMSelection(r.reviewed, boot) {
		return fmt.Errorf("the retained VM selection changed. Run yoloctl space upgrade %s again", boot.Name)
	}
	current, err := readRetainedChatInventory(ctx, r, boot, false, chatDataUpgradePlan{}, notice)
	if err != nil {
		return err
	}
	if err := requireSettledRetainedChat(boot.Name, current.Room); err != nil {
		return err
	}
	if (r.room == nil) != (current.Room == nil) || r.room != nil && *r.room != *current.Room {
		return fmt.Errorf("the retained chat room or writer changed. Run yoloctl space upgrade %s again", boot.Name)
	}
	return nil
}
