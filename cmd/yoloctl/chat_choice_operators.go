package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// recordAppliedChoiceOperators runs after the exact applied-proof check and
// any lifecycle settlement, inside the existing native mutation lock.
func recordAppliedChoiceOperators(ctx context.Context, control managedchat.Control, store managedchat.Store, r *managedchat.Room, proof managedchat.Rendered, applyErr error) error {
	if applyErr != nil {
		return applyErr
	}
	var err error
	if r.Schema == managedchat.LiveAccessRoomSchema {
		var applied managedchat.Applied
		r, applied, err = proveLiveChannelPublication(ctx, store, r, control)
		if err != nil {
			return err
		}
		err = recordLiveChoiceOperators(ctx, store, r, control, applied)
	} else {
		err = recordChoiceOperators(store, r.ID, proof)
	}
	if err != nil {
		cliInfo(logging.Chat, "Managed chat applied; choice operator history could not be saved: %v. Run chat ensure to retry recording it.", err)
	}
	return nil
}

// A fresh ordinary start can apply an operator's first grant before any
// explicit ensure. Keep the proof inside the setup guard and leave startup's
// result intact if evidence cannot be read.
func recordStartedChatChoiceOperators(ctx context.Context, cfg *agentbox.Config) {
	if !spaceOperationHeld(ctx) || !slices.Equal(cfg.SessionCommand, managedServerArgv()) {
		return
	}
	if err := proveStartedChatChoiceOperators(ctx, cfg); err != nil {
		cliInfo(logging.Chat, "Managed chat started; choice operator history is unverified: %v. Run chat ensure to check the applied roles.", err)
	}
}

func proveStartedChatChoiceOperators(ctx context.Context, cfg *agentbox.Config) error {
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	r, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !r.RuntimeEnabled || !r.Prepared || r.Backend.IsService() || r.Server.ID != cfg.ID ||
		r.Server.Name != cfg.Name || !slices.ContainsFunc(r.Members, func(m managedchat.Member) bool { return !m.Revoked && m.ChannelOperator }) {
		return nil
	}
	if r.ChannelLifecyclePending {
		return errors.New("channel lifecycle settlement is pending")
	}
	proof, err := store.Expected(r)
	if err != nil {
		return err
	}
	wait, stop := chatRoleWaitContext(ctx)
	control, _, err := chatRoleServerControl(wait, r, cfg)
	stop()
	if err != nil {
		return err
	}
	status, err := waitManagedServer(ctx, control)
	if err != nil {
		return err
	}
	return recordAppliedChoiceOperators(ctx, control, store, r, proof, status.Matches(proof))
}

func runControllerChoiceOperators(ctx context.Context, req controller.Request, out io.Writer) error {
	if !currentControllerPrincipal(ctx).Admin() {
		return errors.New("choice operator history requires the human host endpoint")
	}
	if len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil ||
		req.Cwd != "" || req.Term != "" || req.Rows != 0 || req.Cols != 0 {
		return errors.New("choice operator history accepts only typed metadata")
	}
	var scope choiceOperatorScope
	if err := decodeBoundedJSON(bytes.NewReader(req.Payload), &scope, managedchat.MaxDocument); err != nil {
		return err
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return err
	}
	snapshot, err := readChoiceOperators(store, scope)
	if err != nil {
		return err
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil {
		return err
	}
	if room.ID != snapshot.RoomID || room.DiskID != snapshot.DiskID {
		return errors.New("managed chat scope changed before observing live choice operators")
	}
	if room.Schema == managedchat.LiveAccessRoomSchema && hasChoiceOperators(room) {
		boxes, err := newBoxStateResolver().ResolveSpace(ctx, req.Space, boxstate.RuntimeInventory)
		if err != nil {
			return err
		}
		control, err := openChannelAccessControl(ctx, req.Space, room, boxes)
		if err != nil {
			return err
		}
		applied, err := verifiedChannelAccess(ctx, store, room, control)
		if err != nil {
			return err
		}
		for _, id := range scope.ChannelIDs {
			channel, err := room.ActiveChannel(id)
			if err != nil {
				return err
			}
			access, err := observeChannelAccess(ctx, control, applied, channel)
			if err != nil {
				return err
			}
			for account := range readableChoiceOperators(room, access) {
				if !slices.Contains(snapshot.Accounts[id], account) {
					snapshot.Accounts[id] = append(snapshot.Accounts[id], account)
				}
			}
			slices.Sort(snapshot.Accounts[id])
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(snapshot)
}

// Capture the link at admission. A new connection cancels the optional read,
// and the model discards a result superseded by a later accepted catalog.
func (s *chatSession) loadChoiceOperators(req chatui.ChoiceOperatorsRequest) tea.Cmd {
	link := s.current()
	return func() tea.Msg {
		msg := chatui.ChoiceOperatorsMsg{Read: req.Read}
		if link == nil || link.id != req.Read.Link {
			msg.Err = errors.New("chat connection changed before reading choice operators")
			return msg
		}
		wait, stop := context.WithTimeout(link.ctx, chatOptionalObservationTimeout)
		defer stop()
		var result choiceOperatorSnapshot
		scope := choiceOperatorScope{DiskID: req.DiskID, RoomID: req.RoomID, ChannelIDs: req.ChannelIDs}
		tail := &stderrTail{}
		err := callChatTargetInto(wait, s.target, "chat.choice-operators", scope, &result, tail)
		msg.Err = tail.finishSpace(s.target.Space, "choice operator history", err)
		if msg.Err == nil {
			msg.Err = wait.Err()
		}
		msg.DiskID, msg.RoomID, msg.Accounts = result.DiskID, result.RoomID, result.Accounts
		return msg
	}
}
