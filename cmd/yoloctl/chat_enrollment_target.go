package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
)

type chatEnrollmentReply struct {
	Status       managedchat.Status         `json:"status"`
	Target       chatConnectTarget          `json:"target"`
	StateChanged bool                       `json:"state_changed,omitempty"`
	Invitations  *chatEnrollmentInvitations `json:"invitations,omitempty"`
}

// chatConnectTarget only restricts an otherwise authorized named-client
// action. Its original runtime observation survives stopped runs and absence.
type chatConnectTarget struct {
	Space    string                `json:"space"`
	DiskID   string                `json:"disk_id"`
	RoomID   string                `json:"room_id"`
	MemberID string                `json:"member_id"`
	BoxID    string                `json:"box_id"`
	Box      string                `json:"box"`
	State    boxstate.RuntimeState `json:"state"`
	Run      container.Run         `json:"run"`
}

func validChatConnectRun(run container.Run) bool {
	return container.ValidateContainerID(run.ID) == nil && run.StartedAt != "" && run.PID > 0
}

func (t chatConnectTarget) matchesMembership(room *managedchat.Room, box string) bool {
	if room == nil || !room.Prepared || !room.RuntimeEnabled || t.Box != box || room.DiskID != t.DiskID ||
		room.ID != t.RoomID || room.Server.Name == box || layout.ValidateIdentity(t.BoxID) != nil ||
		layout.ValidateIdentity(t.MemberID) != nil {
		return false
	}
	member, ok := activeChatMember(room, box)
	if !ok || member.ID != t.MemberID || member.BoxID != t.BoxID {
		return false
	}
	switch t.State {
	case boxstate.RuntimeRunning:
		return validChatConnectRun(t.Run)
	case boxstate.RuntimeStopped:
		return container.ValidateContainerID(t.Run.ID) == nil && t.Run.StartedAt == "" && t.Run.PID == 0
	case boxstate.RuntimeMissing:
		return t.Run == (container.Run{})
	}
	return false
}

type chatEnrollmentTargetChanged struct{ box string }

func (e chatEnrollmentTargetChanged) Error() string {
	return fmt.Sprintf("Box %s or its chat membership changed after enrollment. No further action was taken on that box.", e.box)
}

func enrollmentTargetChanged(box string) error {
	return asUserError(chatEnrollmentTargetChanged{box})
}

func checkEnrolledConnectRun(target chatConnectTarget, details *container.Details, inspectErr error) error {
	if inspectErr != nil && isContainerGone(inspectErr) || inspectErr == nil && details != nil && !details.Running {
		return enrollmentTargetChanged(target.Box)
	}
	if inspectErr != nil {
		return inspectErr
	}
	run := container.RunOf(details)
	if !validChatConnectRun(run) {
		return &container.RunUnknown{Box: target.Box, Next: "connecting the enrolled client"}
	}
	if run != target.Run {
		return enrollmentTargetChanged(target.Box)
	}
	return nil
}

func chatEnrollmentStateMatches(target chatConnectTarget, boxes []boxstate.Box) bool {
	for _, box := range boxes {
		if box.Name != target.Box {
			continue
		}
		if box.Config == nil || box.Config.ID != target.BoxID || box.Runtime != target.State {
			return false
		}
		if target.State == boxstate.RuntimeMissing {
			return box.Container == nil
		}
		return box.Container != nil && (box.Container.ID == target.Run.ID || box.Container.ID == shortID(target.Run.ID))
	}
	return false
}

// admitChatEnrollment is shared by the public and desired-only paths. The
// caller holds the space and declaration locks through membership publication.
func admitChatEnrollment(ctx context.Context, store managedchat.Store, room *managedchat.Room, generation uint64, name string,
	boxes []boxstate.Box, inventory managedchat.Inventory, notice io.Writer) (chatConnectTarget, error) {
	var target chatConnectTarget
	if generation != room.Generation || !room.Prepared || name == room.Server.Name || name == room.Human.Name {
		return target, errors.New("chat enrollment generation or identity precondition changed")
	}
	id, ok := inventory.Declarations[name]
	if !ok {
		return target, errors.New("chat enrollment needs an existing declaration")
	}
	if err := unreadableBox(boxes, name); err != nil {
		return target, err
	}
	active, enrolled := activeChatMember(room, name)
	if enrolled && active.BoxID != id {
		return target, previousEnrollmentRemedy(store.Space, name, active.ID)
	}
	cfg, err := agentbox.Load(store.Space, name)
	if err != nil {
		return target, err
	}
	if cfg.ID != id {
		return target, errors.New("enrollment declaration changed after inventory")
	}
	enabled, err := agentbox.DeclaresChat(cfg)
	if err != nil {
		return target, err
	}
	if !enabled {
		return target, missingChatFeature(cfg.Space, cfg.Name)
	}
	target = chatConnectTarget{Space: cfg.Space, DiskID: store.DiskID, RoomID: room.ID, Box: name, BoxID: id}
	i := slices.IndexFunc(boxes, func(box boxstate.Box) bool { return box.Name == name })
	if i < 0 {
		return target, errors.New("enrollment inventory is missing the declared box")
	}
	box := boxes[i]
	target.State = box.Runtime
	switch box.Runtime {
	case boxstate.RuntimeRunning, boxstate.RuntimeStopped:
		client := newChatRuntimeClient(cfg.Space, notice)
		details, err := client.Inspect(ctx, name)
		if err != nil {
			return target, err
		}
		if details == nil || details.Name != name || details.Labels[agentbox.LabelSpace] != cfg.Space ||
			details.Labels[agentbox.LabelAgentbox] != name || box.Container == nil || container.ValidateContainerID(details.ID) != nil ||
			(box.Container.ID != details.ID && box.Container.ID != shortID(details.ID)) || details.Running != (box.Runtime == boxstate.RuntimeRunning) {
			return target, errors.New("box runtime changed before chat enrollment; check box status before retrying")
		}
		target.Run = container.Run{ID: details.ID}
		if details.Running {
			target.Run = container.RunOf(details)
			if !validChatConnectRun(target.Run) {
				return target, &container.RunUnknown{Box: name, Next: "enrolling the box in chat"}
			}
		}
		if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
			return target, err
		}
		if details.Running {
			fresh, err := client.Inspect(ctx, name)
			if err != nil {
				return target, err
			}
			if fresh == nil || !fresh.Running || container.RunOf(fresh) != target.Run {
				return target, errors.New("box runtime changed before chat enrollment; check box status before retrying")
			}
		}
	case boxstate.RuntimeMissing:
		if box.Container != nil {
			return target, errors.New("enrollment inventory has contradictory runtime evidence")
		}
		if err := agentbox.ValidateDataMountDeclaration(cfg); err != nil {
			return target, err
		}
		if !enrolled {
			moves, approved, err := agentbox.ApprovedChatFolderMoves(ctx, store.DiskID, name)
			if err != nil {
				return target, err
			}
			if !approved {
				moves, err = store.PreviewParticipantFolderMoves(managedchat.Box{Name: name, ID: id}, false, false)
				if err != nil {
					return target, err
				}
			}
			if moves != (managedchat.ParticipantFolderMoves{}) {
				applier := agentbox.LiveApplier{Client: newChatRuntimeClient(cfg.Space, notice), VerifyStorage: controller.VerifyRuntimeStorage}
				preserve := agentbox.WithChatFolderPreservation(ctx, store.DiskID, name, moves)
				if err := applier.PreserveApprovedChatFolders(preserve, cfg); err != nil {
					return target, err
				}
				for _, move := range moves {
					if move.Inode != 0 {
						cliNotice(logging.Box, "Kept the existing contents of %s in %s.", move.Folder, move.Saved)
					}
				}
			}
		}
		if cfg.ID == "" {
			noticeIgnoredWorkdirSource(ctx, cfg)
			cfg.ID = agentbox.NewIdentity()
			if err := cfg.Save(); err != nil {
				return target, err
			}
		}
		target.BoxID = cfg.ID
	default:
		return target, errors.New("enrollment requires an authoritative box runtime")
	}
	inventory.Declarations[name] = cfg.ID
	return target, nil
}

//nolint:staticcheck // ST1005: the approved remedy is a complete sentence.
func missingChatFeature(space, box string) error {
	return fmt.Errorf("Box %s needs yolo.chat.skill for chat. On the host, run yoloctl box edit %s --space %s and add yolo.chat.skill to features. Saving creates or replaces the container and can start the agent. Replacement removes files stored only in the container.", box, box, space)
}

func chatEnrolledStartAdvice(space, box string) string {
	return fmt.Sprintf("Box %s is enrolled. On the host, run yoloctl box start %s --space %s --no-attach to start the box and connect its space client.", box, box, space)
}

type chatPublicationError struct {
	space string
	cause error
}

func (e *chatPublicationError) Error() string {
	return fmt.Sprintf("Chat changes are saved but still need to be applied (%v). Run yoloctl chat ensure --space %s.", e.cause, e.space)
}

func (e *chatPublicationError) Unwrap() error { return e.cause }

func chatPublicationPending(space string, cause error) error {
	return &chatPublicationError{space: space, cause: cause}
}

func previousEnrollmentRemedy(space, box, member string) error {
	return fmt.Errorf("box %s's previous membership (member %s) is still active; if it is stale, run yoloctl chat revoke %s --space %s, then enroll again", box, member, member, space)
}
