package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// teamMembershipPlan is an observation under the native space guard. It
// describes only membership effects of a newly created box or a mode switch.
type teamMembershipPlan struct {
	Room        *managedchat.Room
	Enroll      bool
	Revoke      string
	RevokedOnly bool
	NeedsRoom   bool
	FolderMoves managedchat.ParticipantFolderMoves
}

func planTeamMembership(ctx context.Context, previous, next *agentbox.Config) (teamMembershipPlan, error) {
	var plan teamMembershipPlan
	if !spaceenv.Native() {
		return plan, nil
	}
	change := agentbox.TeamModeChange(previous, next)
	if change == agentbox.ModeUnchanged {
		return plan, nil
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return plan, err
	}
	room, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return plan, err
	}
	return teamMembershipFor(ctx, room, next, change == agentbox.ModeEnterTeam)
}

func (plan teamMembershipPlan) validateRoom(ctx context.Context, next *agentbox.Config, preview bool) error {
	if plan.NeedsRoom {
		if preview {
			return nil
		}
		if next.Name == managedchat.DefaultBox {
			return fmt.Errorf("the first chat room reserves this box name; run yoloctl chat ensure --box NAME --space %s with a different server name", next.Space)
		}
		return teamRoomRequired(ctx, next.Space)
	}
	room := plan.Room
	if room == nil || !plan.membershipChanged() {
		return nil
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	if err := requireServiceChatRoom(next.Space, store, room); err != nil {
		return err
	}
	if !room.Prepared || !room.RuntimeEnabled {
		return fmt.Errorf("run yoloctl chat ensure --space %s before changing applied membership", next.Space)
	}
	// Verify the live applied generation and default channel before the box
	// declaration or its old container can be touched.
	if room.Schema != managedchat.LiveAccessRoomSchema {
		return fmt.Errorf("managed chat needs an upgrade; run yoloctl space upgrade %s on the host", next.Space)
	}
	control, err := openChannelAccessControlFn(ctx, next.Space, room, nil)
	if err != nil {
		return err
	}
	applied, err := verifiedChannelAccess(ctx, store, room, control)
	if err != nil {
		return err
	}
	if plan.Enroll {
		channel, err := room.ActiveChannel(room.ChannelCatalog()[0].ID)
		if err != nil {
			return err
		}
		if _, err := observeChannelAccess(ctx, control, applied, channel); err != nil {
			return err
		}
	}
	return nil
}

func teamMembershipFor(ctx context.Context, room *managedchat.Room, next *agentbox.Config, entering bool) (teamMembershipPlan, error) {
	plan := teamMembershipPlan{Room: room}
	if room == nil {
		plan.NeedsRoom = entering
	} else {
		member, active := activeChatMember(room, next.Name)
		if active && member.BoxID != next.ID {
			return plan, previousEnrollmentRemedy(next.Space, next.Name, member.ID)
		}
		if entering {
			if next.Name == room.Server.Name || next.Name == room.Human.Name {
				return plan, errors.New("chat enrollment identity is reserved by the room")
			}
			plan.RevokedOnly = room.RevokedOnly(next.ID)
			plan.Enroll = !active && !plan.RevokedOnly
		} else if active {
			plan.Revoke = member.ID
		}
	}
	if (plan.Enroll || plan.NeedsRoom) && controller.TriggerProofFrom(ctx) != nil {
		return plan, errors.New("a saved trigger cannot enroll a box in the chat; run this command yourself")
	}
	return plan, nil
}

func teamRoomRequired(ctx context.Context, space string) error {
	if !currentControllerPrincipal(ctx).Admin() {
		return fmt.Errorf("run yoloctl chat ensure --space %s on the host, or yoloctl chat ensure --human NAME", space)
	}
	return fmt.Errorf("run yoloctl chat ensure --space %s", space)
}

func (p teamMembershipPlan) membershipChanged() bool { return p.Enroll || p.Revoke != "" }

func (p teamMembershipPlan) checkedRoom(store managedchat.Store) (*managedchat.Room, error) {
	room, err := store.Load()
	if err != nil {
		return nil, err
	}
	if p.Room == nil || room.ID != p.Room.ID || room.DiskID != p.Room.DiskID || room.Generation != p.Room.Generation {
		return nil, errors.New("chat room changed before box membership could be changed; check chat status and review the command again")
	}
	return room, nil
}

func (p teamMembershipPlan) enrollSaved(ctx context.Context, cfg *agentbox.Config, notice io.Writer) (enrollOutcome, error) {
	var outcome enrollOutcome
	if p.RevokedOnly {
		cliNotice(logging.Chat, "box %s stays unenrolled; run yoloctl chat enroll %s --space %s to restore its access", cfg.Name, cfg.Name, cfg.Space)
		return outcome, nil
	}
	if !p.Enroll {
		return outcome, nil
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return outcome, &controller.EffectsUncertain{Cause: err}
	}
	room, err := p.checkedRoom(store)
	if err != nil {
		return outcome, &controller.EffectsUncertain{Cause: err}
	}
	saved, err := agentbox.Load(cfg.Space, cfg.Name)
	if err != nil || saved.ID != cfg.ID || agentbox.Mode(saved) != agentbox.ModeTeam || saved.ID == "" {
		return outcome, &controller.EffectsUncertain{Cause: errors.Join(err, errors.New("saved team box identity could not be verified"))}
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, cfg.Space, boxstate.RuntimeInventory)
	if err != nil {
		return outcome, err
	}
	inventory, err := chatInventory(boxes)
	if err != nil {
		return outcome, err
	}
	request := chatEnrollmentRequest{chatRuntimeRequest: chatRuntimeRequest{Box: saved.Name, Generation: room.Generation}, Review: &chatEnrollmentReview{DiskID: store.DiskID, RoomID: room.ID, BoxID: saved.ID}}
	outcome, err = enrollBox(ctx, store, room, room.Generation, request, inventory, boxes, notice)
	if err != nil && outcome.Target.MemberID == "" {
		// A storage error can occur after publication. Read the ledger once
		// under the same guard before giving a retry remedy.
		observed, readErr := store.Load()
		if readErr != nil || observed == nil || observed.ID != room.ID || observed.DiskID != room.DiskID {
			return outcome, &controller.EffectsUncertain{Cause: errors.Join(err, readErr)}
		}
		member, active := activeChatMember(observed, cfg.Name)
		if active {
			if member.BoxID != cfg.ID {
				return outcome, &controller.EffectsUncertain{Cause: err}
			}
			outcome.Room = observed
			outcome.Target.MemberID = member.ID
			outcome.PublicationFailed = true
		} else if observed.Generation != room.Generation {
			return outcome, &controller.EffectsUncertain{Cause: err}
		}
	}
	return outcome, err
}

func (p teamMembershipPlan) revokeBeforeSave(ctx context.Context, cfg *agentbox.Config) error {
	if p.Revoke == "" {
		return nil
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	room, err := p.checkedRoom(store)
	if err != nil {
		return err
	}
	member, active := activeChatMember(room, cfg.Name)
	if !active || member.ID != p.Revoke || member.BoxID != cfg.ID {
		return errors.New("chat membership changed before revocation")
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, cfg.Space, boxstate.RuntimeInventory)
	if err != nil {
		return err
	}
	inventory, err := chatInventory(boxes)
	if err != nil {
		return err
	}
	previous := room
	room, err = store.RevokeByID(member.ID, room.Generation, inventory)
	effects := teamOutcome(ctx)
	if err != nil {
		observed, readErr := store.Load()
		if readErr != nil || observed == nil || observed.ID != previous.ID || observed.DiskID != previous.DiskID {
			if effects != nil {
				effects.MembershipSaved = teamUnknown
			}
			return &controller.EffectsUncertain{Cause: errors.Join(err, readErr)}
		}
		kept, inspectErr := observed.RevokeTarget(member.ID)
		if inspectErr != nil || kept.BoxID != member.BoxID {
			if effects != nil {
				effects.MembershipSaved = teamUnknown
			}
			return &controller.EffectsUncertain{Cause: errors.Join(err, inspectErr)}
		}
		if kept.Revoked {
			if effects != nil {
				effects.MembershipSaved = teamDone
				effects.MembershipApplied = teamUnknown
			}
			return &controller.EffectsUncertain{Cause: chatPublicationPending(cfg.Space, err)}
		}
		if effects != nil {
			effects.MembershipSaved = teamEffectStatus(err)
		}
		return err
	}
	if effects != nil {
		effects.MembershipSaved = teamDone
	}
	err = publishChatMembership(ctx, store, room, boxes)
	if effects != nil {
		if err == nil {
			effects.MembershipApplied = teamDone
		} else {
			effects.MembershipApplied = teamUnknown
		}
	}
	if err != nil {
		return &controller.EffectsUncertain{Cause: err}
	}
	return nil
}

// teamEnrollmentFailure chooses a recovery from the durable member and the
// recorded invitation outcome. A lost reply never authorizes another write.
func teamEnrollmentFailure(cfg *agentbox.Config, outcome enrollOutcome, cause error, start bool) error {
	suffix := ""
	if start {
		suffix = fmt.Sprintf(", then yoloctl box start %s --space %s", cfg.Name, cfg.Space)
	}
	uncertain := teamEffectStatus(cause) == teamUnknown
	var pending *chatPublicationError
	if errors.As(cause, &pending) {
		// The room error's ensure-only remedy is incomplete for a first enrollment.
		cause = pending.cause
	}
	group := outcome.Invitations
	unresolved := group != nil && group.Failed != nil && group.Failed.State != "refused"
	completed := group != nil && len(group.Completed) > 0 && group.Failed == nil && len(group.Unattempted) == 0
	unknown := uncertain || unresolved || completed
	add := fmt.Sprintf("run yoloctl chat channel add %s '#space' --space %s", cfg.Name, cfg.Space)
	var action string
	switch {
	case unknown:
		action = teamInspection(cfg)
	case outcome.Target.MemberID == "":
		action = fmt.Sprintf("run yoloctl chat enroll %s --space %s%s", cfg.Name, cfg.Space, suffix)
	case outcome.PublicationFailed:
		action = fmt.Sprintf("run yoloctl chat ensure --space %s, then %s after publication succeeds%s", cfg.Space, add, suffix)
	default:
		action = add + suffix
	}
	stage := "enrollment did not finish"
	switch {
	case completed:
		stage = "member and invitation confirmed, but reading final chat status failed"
	case unresolved:
		stage = "default invitation outcome is unknown"
	case group != nil && group.Failed != nil:
		stage = "default invitation was refused"
	case outcome.Target.MemberID != "" && group != nil && len(group.Unattempted) != 0:
		stage = "member saved, default invitation was not attempted"
	}
	result := fmt.Errorf("team declaration saved for %s; %s: %w; %s", cfg.Name, stage, cause, action)
	if unknown || outcome.PublicationFailed {
		return &controller.EffectsUncertain{Cause: result}
	}
	return result
}

// The image preparation worker has the resolved destination before its
// first-effect gate, including profiles and template settings. Its footprint
// includes the room if that request crosses the team membership boundary.
func addTeamMembershipFootprint(ctx context.Context, space, name string, f *footprint) {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil || state.desired == nil {
		return
	}
	previous, err := agentbox.Load(space, name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.global = true
		return
	}
	if agentbox.TeamModeChange(previous, state.desired) != agentbox.ModeUnchanged {
		f.write(chatDomain)
	}
}

type teamRevocationPreviewKey struct{}
type teamPreviewSavedWorkdirKey struct{}

func prepareTeamBoxChange(ctx context.Context, previous, cfg *agentbox.Config, roleRequested bool) (boxChangePlan, error) {
	if previous != nil && previous.ID != "" {
		if cfg.ID == "" {
			cfg.ID = previous.ID
		}
		if cfg.ID != previous.ID {
			return boxChangePlan{}, errors.New("box declaration identity cannot be changed")
		}
	}
	p, err := prepareBoxChange(ctx, previous, cfg, roleRequested)
	if err != nil {
		return p, err
	}
	if p.requested.Mode == agentbox.ModeUnchanged {
		return p, checkTeamBoxBinding(ctx, cfg, teamMembershipPlan{})
	}
	membership, err := planTeamMembership(ctx, previous, cfg)
	if err != nil {
		return p, err
	}
	if p.blocked != nil && (membership.membershipChanged() || membership.NeedsRoom) {
		var drift *agentbox.RequestedRecreateRequired
		if errors.As(p.blocked, &drift) {
			return p, asUserError(fmt.Errorf("box %s needs recreation first (%s): yoloctl box recreate %s --space %s; then repeat this command", cfg.Name, drift.Reason, cfg.Name, cfg.Space))
		}
		return p, p.blocked
	}
	if err := membership.validateRoom(ctx, cfg, teamBoxPreview(ctx)); err != nil {
		return p, err
	}
	p.membership = membership
	if p.membership.membershipChanged() || p.membership.NeedsRoom {
		if p.membership.Revoke != "" {
			if err := agentbox.ValidatePlannedChatRevocation(cfg, p.membership.Revoke); err != nil {
				return p, err
			}
		}
		if teamBoxPreview(ctx) {
			ctx = context.WithValue(ctx, teamPreviewSavedWorkdirKey{}, previous.Workdir.MountSource())
		}
		if _, err := validateAgentboxRuntime(ctx, container.New(cfg.Space), cfg, true); err != nil {
			return p, err
		}
		if p.membership.Enroll || p.membership.NeedsRoom {
			moves, err := agentbox.PreviewChatFolderPreservation(cfg)
			if err != nil {
				return p, err
			}
			p.membership.FolderMoves = moves
			if moves != (managedchat.ParticipantFolderMoves{}) {
				ctx = agentbox.WithChatFolderPreservation(ctx, spaceenv.Current().DiskID, cfg.Name, moves)
			}
			if err := agentbox.ValidateChatAllocation(ctx, cfg); err != nil {
				return p, err
			}
		}
	}
	if err := checkTeamBoxBinding(ctx, cfg, membership); err != nil {
		return p, err
	}
	if err := checkTeamChangeBinding(ctx, previous, cfg, p); err != nil {
		return p, err
	}
	return p, nil
}

func checkMembershipChangeRun(ctx context.Context, client *container.Client, cfg *agentbox.Config, p boxChangePlan) error {
	if p.runtime == boxstate.RuntimeRunning {
		_, err := client.CheckExpectedRun(ctx, cfg.Name, "changing chat membership")
		return err
	}
	return ctx.Err()
}

// A saved team declaration's diff can show the membership prerequisite without
// changing it. Reconcile itself does not enroll or restore a revoked member.
func printTeamChatDiff(out io.Writer, cfg *agentbox.Config) error {
	if !spaceenv.Native() || agentbox.Mode(cfg) != agentbox.ModeTeam {
		return nil
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	room, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		_, err = fmt.Fprintf(out, "Chat: run yoloctl chat ensure --space %s before enrollment\n", cfg.Space)
		return err
	}
	if err != nil {
		return err
	}
	member, active := activeChatMember(room, cfg.Name)
	if active {
		if member.BoxID != cfg.ID {
			_, err = fmt.Fprintf(out, "Chat: %v\n", previousEnrollmentRemedy(cfg.Space, cfg.Name, member.ID))
			return err
		}
		_, err = fmt.Fprintf(out, "Chat: member %s in room %s\n", member.ID, room.ID)
		return err
	}
	_, err = fmt.Fprintf(out, "Chat: enroll in room %s, invite to #space with yoloctl chat enroll %s --space %s\n", room.ID, cfg.Name, cfg.Space)
	return err
}

func teamInspection(cfg *agentbox.Config) string {
	return fmt.Sprintf("inspect yoloctl box show %s --space %s and yoloctl chat status --space %s --json", cfg.Name, cfg.Space, cfg.Space)
}

// Unlike the generic saved-declaration remedy, this warning names no new
// mutation. The team recovery must still come from the reached effects.
func warnRetainedTeamPermissions(ctx context.Context, cfg *agentbox.Config, cause error, previousMayRun bool) error {
	if previousMayRun && removedDeclarationPermissions(ctx, cfg) {
		return fmt.Errorf("%w; the previous container may still run with the removed permission(s)", cause)
	}
	return cause
}

// A known failure after the declaration changed keeps its exact saved identity.
// A missing run can be started once enrollment is complete; an incompatible
// survivor needs its usual recreation remedy. Unknown state is only observed.
func teamAllocationFailure(ctx context.Context, cfg *agentbox.Config, cause error, enrollmentPending, previousMayRun bool) error {
	observe := teamInspection(cfg)
	if teamEffectStatus(cause) == teamUnknown || ctx.Err() != nil {
		cause = warnRetainedTeamPermissions(ctx, cfg, cause, previousMayRun)
		return &controller.EffectsUncertain{Cause: fmt.Errorf("%w; %s", cause, observe)}
	}
	box, err := newBoxStateResolver().ResolveOne(ctx, cfg.Space, cfg.Name, boxstate.FullDiff)
	if err != nil || box.Config == nil || box.Config.ID != cfg.ID {
		cause = warnRetainedTeamPermissions(ctx, cfg, cause, previousMayRun)
		return &controller.EffectsUncertain{Cause: fmt.Errorf("%w; %s", cause, observe)}
	}
	cause = warnRetainedTeamPermissions(ctx, cfg, cause, previousMayRun && box.Runtime != boxstate.RuntimeMissing && box.Runtime != boxstate.RuntimeStopped)
	if damage := boxstate.ProgramSetDamageMessage(box.Reasons); damage != "" {
		return fmt.Errorf("%w. %s", cause, damage)
	}
	if box.Runtime == boxstate.RuntimeUnknown || box.Runtime == boxstate.RuntimeUnavailable ||
		(box.Runtime != boxstate.RuntimeMissing && (box.Drift == boxstate.DriftUnknown || box.Drift == boxstate.DriftError)) {
		return &controller.EffectsUncertain{Cause: fmt.Errorf("%w; %s", cause, observe)}
	}
	switch {
	case enrollmentPending && (box.Runtime == boxstate.RuntimeMissing || box.Drift == boxstate.DriftInSync):
		return fmt.Errorf("team declaration saved for %s: %w; run yoloctl chat enroll %s --space %s, then yoloctl box start %s --space %s", cfg.Name, cause, cfg.Name, cfg.Space, cfg.Name, cfg.Space)
	case enrollmentPending && box.Drift == boxstate.DriftNeedsRecreate:
		return fmt.Errorf("team declaration saved for %s: %w; run yoloctl box recreate %s --space %s, then yoloctl chat enroll %s --space %s", cfg.Name, cause, cfg.Name, cfg.Space, cfg.Name, cfg.Space)
	case box.Runtime == boxstate.RuntimeMissing || box.Drift == boxstate.DriftInSync:
		return fmt.Errorf("%w; run yoloctl box start %s --space %s", cause, cfg.Name, cfg.Space)
	case box.Drift == boxstate.DriftNeedsRecreate:
		return fmt.Errorf("%w; run yoloctl box recreate %s --space %s", cause, cfg.Name, cfg.Space)
	default:
		return fmt.Errorf("%w; %s", cause, observe)
	}
}
