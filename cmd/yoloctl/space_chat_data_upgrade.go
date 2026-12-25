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
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

const chatDataUpgradeMethod = "chat.data-mount.upgrade"
const chatDataUpgradeCheckpoint = "chat-data-mount-upgrade.json"

type chatDataUpgradePlan struct {
	Room, Disk     string
	RoomGeneration uint64 `json:",omitempty"`
	Targets        []chatDataUpgradeTarget
	stopTargets    []upgradeFinalStopTarget // never persisted or sent for consent
	blockedModels  map[string]bool          // advisory only, computed from the current inventory
}

type chatDataUpgradeTarget struct {
	Box, BoxID, Member string
	Run                container.Run
	Running            bool
	// Workload is a running session_command, started again in the replacement.
	Workload    bool `json:",omitempty"`
	Retired     bool
	ChatFolders managedchat.ParticipantFolderMoves
}

type chatDataUpgradeRequest struct {
	chatDataUpgradePlan
	RecordVMRetirement bool `json:",omitempty"`
}

// chatAgentNotStarted is a migrated box whose agent did not start.
type chatAgentNotStarted struct {
	Box, Reason string
	// Folder: a shared folder is missing, so there is no new container yet
	// either. Reason says all of it.
	Folder bool `json:",omitempty"`
}

func (b chatAgentNotStarted) outstanding() string {
	if b.Folder {
		return b.Reason
	}
	return fmt.Sprintf("%s (agent session startup failed): %s", b.Box, b.Reason)
}

// withAgentsNotStarted keeps those boxes in an error that ends the upgrade
// before its outstanding list is printed.
func withAgentsNotStarted(err error, boxes []chatAgentNotStarted) error {
	for _, box := range boxes {
		err = errors.Join(err, errors.New(box.outstanding()))
	}
	return err
}

type chatDataUpgradeApproval struct{}

type chatAccessUpgradeKey struct{}

func (p chatDataUpgradePlan) retirement(t chatDataUpgradeTarget) managedchat.UpgradeRetirement {
	return managedchat.UpgradeRetirement{
		DiskID: p.Disk, RoomID: p.Room, MemberID: t.Member, BoxID: t.BoxID,
		Run: t.Run, Running: t.Running, ChatFolders: t.ChatFolders,
	}
}

func (p chatDataUpgradePlan) verifiesRetirement(t chatDataUpgradeTarget, proof *managedchat.UpgradeRetirement) bool {
	return proof != nil && t.Run.ID != "" && *proof == p.retirement(t)
}

var errChatDataUpgradeDeclined = errors.New("chat data migration was declined")

func prepareChatDataUpgrade(cmd *cobra.Command, boot *spaceconfig.Bootstrap) (*chatDataUpgradePlan, error) {
	return prepareChatDataUpgradeOnVM(cmd, boot, false)
}

func prepareChatDataUpgradeOnVM(cmd *cobra.Command, boot *spaceconfig.Bootstrap, retainedRunning bool) (*chatDataUpgradePlan, error) {
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		return nil, err
	}
	var saved chatDataUpgradePlan
	raw, err := safepath.ReadFile(dir, chatDataUpgradeCheckpoint, managedchat.MaxDocument)
	if err == nil {
		if err := decodeBoundedJSON(bytes.NewReader(raw), &saved, managedchat.MaxDocument); err != nil {
			return nil, err
		}
		if saved.Disk != boot.DiskID {
			return nil, errors.New("chat data upgrade checkpoint belongs to a different space disk")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ctx := cmd.Context()
	if proof, ok := ctx.Value(chatAccessUpgradeKey{}).(chatAccessUpgradeProof); ok {
		saved = proof.advanceApproval(saved)
	}
	if retainedRunning {
		ctx = context.WithValue(ctx, retainedInventoryKey{}, true)
	}
	plan, err := readChatDataUpgradePlan(ctx, boot, cmd.ErrOrStderr(), saved)
	if err != nil {
		return nil, err
	}
	if selected, _ := ctx.Value(selectedUpgradeStateKey{}).(*selectedUpgradeState); selected != nil {
		selected.recordParticipants(plan)
		if len(selected.participantStops) > 0 {
			selected.warnStops()
		}
		var blocked []string
		for _, target := range plan.Targets {
			if kept, ok := selected.kept[target.Box]; ok && kept.ID == target.BoxID {
				blocked = append(blocked, target.Box)
			}
		}
		if len(blocked) > 0 {
			return nil, fmt.Errorf("chat conversion is blocked by kept declarations for %s; correct the reported settings and repeat upgrade", strings.Join(blocked, ", "))
		}
	}
	if len(plan.Targets) == 0 {
		if saved.Disk != "" {
			return &plan, removeChatDataUpgradeCheckpoint(dir)
		}
		return &plan, nil
	}
	if saved.covers(plan) {
		return &plan, nil
	}
	var replace, absent, resume []string
	for _, target := range plan.Targets {
		if plan.blockedModels[target.Box] {
			cliNotice(logging.Host, "%s: %s", target.Box, "The replacement box will stay stopped until you start it after correcting the model.")
			if !target.Retired {
				replace = append(replace, target.Box)
			}
		} else if target.Retired && target.Running {
			resume = append(resume, target.Box)
		} else if target.Run.ID == "" || target.Retired {
			absent = append(absent, target.Box)
		} else {
			replace = append(replace, target.Box)
		}
		for _, move := range target.ChatFolders {
			if move.Inode != 0 {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s: Keep the existing contents of %s in %s.\n", target.Box, move.Folder, move.Saved); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(replace) != 0 {
		cliNotice(logging.Host, "Chat participant containers to replace: %s.", strings.Join(replace, ", "))
	}
	if len(absent) != 0 {
		cliNotice(logging.Host, "Chat participants already without a container: %s. They stay stopped.", strings.Join(absent, ", "))
	}
	if len(resume) != 0 {
		cliNotice(logging.Host, "Previously running participants already retired: %s. The upgrade will start their replacements.", strings.Join(resume, ", "))
	}
	cliNotice(logging.Host, "Replacement loses installed tools and files stored only in these containers, including local AIRC joins, cursors and pending deliveries. Reconcile outstanding deliveries before continuing. Membership, room history, host workdirs and account state stay.")
	if !spaceUpgradeVMInteractive(cmd) {
		return nil, fmt.Errorf("chat data migration needs terminal consent; run yoloctl space upgrade %s in a terminal", boot.Name)
	}
	consent, err := readSpaceUpgradeConsent(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), "Move the chat data and replace the listed containers once? [y/N]: ")
	if err != nil {
		return nil, err
	}
	if consent != upgradeAccepted {
		if ctx.Value(selectedUpgradeStateKey{}) != nil && consent != upgradeDeclined {
			return nil, fmt.Errorf("chat data migration consent unanswered; run yoloctl space upgrade %s again", boot.Name)
		}
		return nil, errChatDataUpgradeDeclined
	}
	if err := recheckChatDataUpgrade(cmd.Context(), boot, cmd.ErrOrStderr(), plan, saved); err != nil {
		return nil, err
	}
	raw, err = json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	if err := safepath.WriteFile(dir, chatDataUpgradeCheckpoint, raw, 0600); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (p chatDataUpgradePlan) matchesRoom(disk, room string, generation uint64) bool {
	return p.Disk == disk && p.Room == room && p.RoomGeneration != 0 && p.RoomGeneration == generation
}

func (saved chatDataUpgradePlan) covers(current chatDataUpgradePlan) bool {
	if !saved.matchesRoom(current.Disk, current.Room, current.RoomGeneration) {
		return false
	}
	for _, t := range current.Targets {
		if !slices.ContainsFunc(saved.Targets, func(old chatDataUpgradeTarget) bool {
			old.Retired = old.Retired || t.Retired
			return old == t
		}) {
			return false
		}
	}
	return true
}

func recheckChatDataUpgrade(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer, approved, previous chatDataUpgradePlan) error {
	current, err := readChatDataUpgradePlan(ctx, boot, notice, previous)
	if err != nil {
		return err
	}
	if approved.Disk != current.Disk || approved.Room != current.Room || approved.RoomGeneration != current.RoomGeneration || !slices.Equal(approved.Targets, current.Targets) {
		return fmt.Errorf("chat participant state changed during upgrade review; run yoloctl space upgrade %s again to review the current targets", boot.Name)
	}
	return nil
}

func recreateWithChatDataUpgrade(cmd *cobra.Command, offered *spaceconfig.Bootstrap, selectedReady bool) error {
	boot, retainedRunning, err := prepareRetainedUpgradeVM(cmd, offered)
	if err != nil {
		return err
	}
	if reader, ok := cmd.Context().Value(retainedChatInventoryKey{}).(*retainedChatReader); ok && reader.reviewed == nil {
		ctx := cmd.Context()
		if retainedRunning && !selectedReady {
			ctx = context.WithValue(ctx, retainedInventoryKey{}, true)
		}
		snapshot, err := readRetainedChatInventory(ctx, reader, boot, false, chatDataUpgradePlan{}, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		if err := requireSettledRetainedChat(boot.Name, snapshot.Room); err != nil {
			return err
		}
		reader.reviewed, reader.room = boot, snapshot.Room
	}
	approved, err := prepareChatDataUpgradeOnVM(cmd, boot, retainedRunning && !selectedReady)
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	approval := context.WithValue(ctx, chatDataUpgradeApproval{}, *approved)
	cmd.SetContext(context.WithValue(approval, upgradeVMSelectionKey{}, boot))
	defer cmd.SetContext(ctx)
	return recreateCompatibleSpace(cmd, boot)
}

func verifyChatDataBeforeVMRemoval(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) error {
	approved, ok := ctx.Value(chatDataUpgradeApproval{}).(chatDataUpgradePlan)
	if !ok {
		return nil
	}
	reader, _ := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader)
	if reader != nil {
		if err := reader.recheckRoom(ctx, boot, notice); err != nil {
			return err
		}
	}
	if err := recheckChatDataUpgrade(ctx, boot, notice, approved, approved); err != nil {
		return err
	}
	if reader != nil {
		reader.closeOn(boot)
	}
	return nil
}

// An upgrade passes one inspector through the pre-update checks and VM
// rechecks. Other lifecycle callers use the selected controller's views.
func readChatDataUpgradePlan(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer, approved chatDataUpgradePlan) (chatDataUpgradePlan, error) {
	if reader, ok := ctx.Value(retainedChatInventoryKey{}).(*retainedChatReader); ok {
		snapshot, err := readRetainedChatInventory(ctx, reader, boot, true, approved, notice)
		if err != nil {
			return snapshot.Plan, err
		}
		snapshot.Plan.stopTargets = snapshot.StopTargets
		return snapshot.Plan, requireSettledRetainedChat(boot.Name, snapshot.Room)
	}
	plan := chatDataUpgradePlan{Disk: boot.DiskID}
	var status managedchat.Status
	if err := controllerJSON(ctx, boot, "chat.status", nil, nil, &status, notice); err != nil {
		if ctx.Err() == nil && controller.RefusedAsOlder(err) {
			return plan, olderChatUpgradeError(boot.Name, err)
		}
		return plan, fmt.Errorf("read chat data before upgrade: %w", err)
	}
	// The interrupted-start advice belongs only to the initial connection.
	if ctx.Value(retainedInventoryKey{}) != nil {
		ctx = context.WithValue(ctx, retainedInventoryKey{}, false)
	}
	room := status.Room
	if room == nil || !room.Prepared || !room.RuntimeEnabled {
		return plan, nil
	}
	if room.DiskID != boot.DiskID {
		return plan, errors.New("chat status belongs to a different data disk")
	}
	plan.Room, plan.Disk, plan.RoomGeneration = room.ID, room.DiskID, room.Generation
	if len(room.Members) == 0 {
		return plan, nil
	}
	var inventory []controllerBoxView
	if err := controllerJSON(ctx, boot, "box.inventory", nil, nil, &inventory, notice); err != nil {
		return plan, err
	}
	observed := make(map[string]managedchat.MemberStatus)
	for _, m := range status.Members {
		observed[m.ID] = m
	}
	boxes := make(map[string]controllerBoxView)
	for _, entry := range inventory {
		boxes[entry.State.Name] = entry
	}
	previous := map[string]chatDataUpgradeTarget{}
	if approved.matchesRoom(plan.Disk, plan.Room, plan.RoomGeneration) {
		for _, target := range approved.Targets {
			previous[target.Member] = target
		}
	}
	for _, m := range room.Members {
		if m.Revoked {
			continue
		}
		box := boxes[m.Name]
		prior := previous[m.ID]
		state := observed[m.ID]
		sameDeclaration := prior.Box == m.Name && prior.BoxID == m.BoxID
		resume := sameDeclaration && plan.verifiesRetirement(prior, state.UpgradeRetirement)
		approvedAbsent := sameDeclaration && prior.Run.ID == "" && box.State.Runtime == boxstate.RuntimeMissing
		// A moved projection with an exact retirement may still need the
		// approved replacement, even when it must remain stopped.
		if state.BoxDataProjection && ((!resume && !prior.Running && !approvedAbsent) || box.State.Runtime == boxstate.RuntimeRunning ||
			box.State.Runtime == boxstate.RuntimeStopped) {
			continue
		}
		if box.Config == nil || box.Config.ID != m.BoxID {
			return plan, upgradeMemberIdentityRepair(boot.Name, m.Name)
		}
		target := chatDataUpgradeTarget{Box: m.Name, BoxID: m.BoxID, Member: m.ID}
		readTarget := func() (*upgradeTarget, error) {
			views, err := readUpgradeDrift(ctx, func(ctx context.Context, names []string) ([]boxDriftView, error) {
				var view []boxDriftView
				err := controllerJSON(ctx, boot, boxDriftMethod, names, map[string][]string{upgradeDriftFlag: {"true"}}, &view, notice)
				return view, err
			}, []string{m.Name})
			if err != nil {
				return nil, err
			}
			view := views[0]
			if view.Error != "" {
				return nil, fmt.Errorf("box %s upgrade evidence unavailable: %s", m.Name, view.Error)
			}
			if view.Upgrade == nil {
				return nil, fmt.Errorf("box %s upgrade evidence unavailable", m.Name)
			}
			return view.Upgrade, nil
		}
		switch box.State.Runtime {
		case boxstate.RuntimeMissing:
			if box.Container != nil {
				return plan, fmt.Errorf("box %s has contradictory runtime inventory", m.Name)
			}
			if resume {
				target = prior
				target.Retired = true
			} else if approvedAbsent {
				target = prior
			} else {
				current, err := readTarget()
				if err != nil {
					return plan, err
				}
				target.ChatFolders = current.ChatFolders
			}
		case boxstate.RuntimeStopped, boxstate.RuntimeRunning:
			var inspect inspectReport
			if err := controllerJSON(ctx, boot, "box.inspect", []string{m.Name}, map[string][]string{"json": {"true"}}, &inspect, notice); err != nil {
				return plan, err
			}
			if box.Container == nil || box.Container.ID == "" || inspect.Runtime == nil || inspect.RuntimeError != "" ||
				inspect.Runtime.Labels[managedchat.RoomLabel] != room.ID || inspect.Runtime.Labels[managedchat.BoxLabel] != m.BoxID || inspect.Runtime.Labels[managedchat.MemberLabel] != m.ID {
				return plan, fmt.Errorf("box %s runtime could not be verified before chat migration", m.Name)
			}
			if inspect.Runtime.Running != (box.State.Runtime == boxstate.RuntimeRunning) {
				return plan, fmt.Errorf("box %s changed runtime state before chat migration; rerun space upgrade", m.Name)
			}
			legacy, err := layout.ChatMemberRelative(room.ID, m.ID)
			if err != nil {
				return plan, err
			}
			exact := 0
			for _, bind := range inspect.Runtime.Mounts {
				if bind.Destination != managedchat.IdentityMount {
					continue
				}
				if !bind.ReadOnly || filepath.Clean(bind.Source) != filepath.Join(layout.AccountDiskMount(room.DiskID), legacy) {
					return plan, fmt.Errorf("box %s has an unverified legacy chat bind", m.Name)
				}
				exact++
			}
			if exact != 1 {
				return plan, fmt.Errorf("box %s has unverified legacy chat binds; inspect it before upgrading", m.Name)
			}
			current, err := readTarget()
			if err != nil {
				return plan, err
			}
			if container.ValidateContainerID(current.Run.ID) != nil ||
				!strings.HasPrefix(current.Run.ID, box.Container.ID) || current.Running != inspect.Runtime.Running {
				return plan, fmt.Errorf("exact runtime of box %s could not be verified; inspect it and rerun yoloctl space upgrade %s", m.Name, boot.Name)
			}
			target.Run, target.Running, target.ChatFolders = current.Run, current.Running, current.ChatFolders
			target.Workload = target.Running && len(box.Config.SessionCommand) > 0 && box.State.Session.State == boxstate.SessionRunning
		default:
			return plan, fmt.Errorf("box %s runtime inventory is unavailable; rerun space upgrade after it can be inspected", m.Name)
		}
		if target.Running && blocksModelLaunch(box.Config, box.State.ModelNotice) {
			if plan.blockedModels == nil {
				plan.blockedModels = make(map[string]bool)
			}
			plan.blockedModels[m.Name] = true
		}
		plan.Targets = append(plan.Targets, target)
	}
	return plan, nil
}

func applySpaceChatDataUpgrade(cmd *cobra.Command, boot *spaceconfig.Bootstrap) (map[string]string, []chatAgentNotStarted, error) {
	plan, err := prepareChatDataUpgrade(cmd, boot)
	if err != nil || len(plan.Targets) == 0 {
		return nil, nil, err
	}
	// The chat service must be ready before replacing any retired
	// participant that was approved to run. Stopped participants stay stopped.
	if slices.ContainsFunc(plan.Targets, func(t chatDataUpgradeTarget) bool { return t.Retired && t.Running }) {
		if err := ensureChatDataUpgradeRoom(cmd.Context(), boot, cmd.ErrOrStderr(), plan.Room); err != nil {
			err = spaceUpgradeConnectionError(cmd.Context(), boot, err, false)
			if haltSpaceUpgrade(err) || cmd.Context().Err() != nil {
				return nil, nil, fmt.Errorf("start the chat service before restarting participants: %w", err)
			}
			return nil, nil, fmt.Errorf("start the chat service before restarting participants; resolve the error and rerun yoloctl space upgrade %s: %w", boot.Name, err)
		}
	}
	reply := boundedBuffer{Limit: managedchat.MaxDocument}
	if err := sendChatDataUpgrade(cmd.Context(), boot, chatDataUpgradeRequest{chatDataUpgradePlan: *plan}, &reply, cmd.ErrOrStderr()); err != nil {
		return nil, nil, spaceUpgradeConnectionError(cmd.Context(), boot, err, false)
	}
	var notStarted []chatAgentNotStarted
	if reply.Len() > 0 {
		if err := decodeBoundedJSON(&reply.Buffer, &notStarted, reply.Limit); err != nil {
			return nil, nil, fmt.Errorf("read the result of the chat data migration: %w", err)
		}
	}
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		return nil, nil, withAgentsNotStarted(err, notStarted)
	}
	if err := removeChatDataUpgradeCheckpoint(dir); err != nil {
		return nil, nil, withAgentsNotStarted(err, notStarted)
	}
	cliNotice(logging.Host, "Chat data is on the native disk. Active membership and room history were kept.")
	handled := make(map[string]string, len(plan.Targets))
	for _, target := range plan.Targets {
		handled[target.Box] = target.BoxID
	}
	if err := inviteUpgradedBoxes(cmd, boot, plan.Room); err != nil {
		return nil, nil, withAgentsNotStarted(err, notStarted)
	}
	return handled, notStarted, nil
}

// inviteUpgradedBoxes lets chat ensure invite the boxes whose chat data moved.
// Their move is done, so only a lost connection or Ctrl+C ends the upgrade here.
func inviteUpgradedBoxes(cmd *cobra.Command, boot *spaceconfig.Bootstrap, room string) error {
	err := ensureChatDataUpgradeRoom(cmd.Context(), boot, cmd.ErrOrStderr(), room)
	if err != nil && !haltSpaceUpgrade(err) && cmd.Context().Err() == nil {
		cliWarn(logging.Host, "The boxes are not invited back to their channels yet: %v. Run yoloctl chat ensure --space %s.", err, boot.Name)
		return nil
	}
	return err
}

// This continuation runs under the host lifecycle lock, only after the
// approved old VM was removed and the replacement controller is selected.
func recordChatDataVMRetirement(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) error {
	if err := bindUpgradeSelection(ctx, boot); err != nil {
		return err
	}
	approved, ok := ctx.Value(chatDataUpgradeApproval{}).(chatDataUpgradePlan)
	if !ok {
		return nil
	}
	approved.Targets = slices.DeleteFunc(slices.Clone(approved.Targets), func(t chatDataUpgradeTarget) bool { return t.Run.ID == "" })
	if len(approved.Targets) == 0 {
		return nil
	}
	request := chatDataUpgradeRequest{chatDataUpgradePlan: approved, RecordVMRetirement: true}
	if err := sendChatDataUpgrade(ctx, boot, request, io.Discard, notice); err != nil {
		err = spaceUpgradeConnectionError(ctx, boot, err, false)
		if haltSpaceUpgrade(err) || ctx.Err() != nil {
			return fmt.Errorf("VM replaced, but chat retirement could not be recorded: %w", err)
		}
		return fmt.Errorf("VM replaced, but chat retirement could not be recorded; run yoloctl space upgrade %s again: %w", boot.Name, err)
	}
	return nil
}

var ensureChatDataUpgradeRoom = ensureControllerChat

var sendChatDataUpgrade = func(ctx context.Context, boot *spaceconfig.Bootstrap, request chatDataUpgradeRequest, out, notice io.Writer) error {
	raw, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req := controller.Request{ID: rand.Text(), Method: chatDataUpgradeMethod, Space: boot.Name, Dash: -1, Payload: raw}
	return callHostController(ctx, boot, req, controller.ClientIO{Out: out, Err: notice})
}

func removeChatDataUpgradeCheckpoint(dir string) error {
	err := os.Remove(filepath.Join(dir, chatDataUpgradeCheckpoint))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
