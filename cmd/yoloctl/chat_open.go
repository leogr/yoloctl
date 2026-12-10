package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/spf13/cobra"
)

var errChatRestoreNotReady = errors.New("chat is not ready; choose Reopen chat to connect")

// inspectOrEnsureChat preserves explicit first setup while opening a healthy
// server without repeating a mutation. Pending participant binds are independent.
func inspectOrEnsureChat(ctx context.Context, input chatRuntimeRequest, passive bool, call func(context.Context, string, chatRuntimeRequest) (managedchat.Status, error)) (chatstream.Header, error) {
	if err := ctx.Err(); err != nil {
		return chatstream.Header{}, err
	}
	status, err := call(ctx, "chat.status", chatRuntimeRequest{})
	if err != nil {
		return chatstream.Header{}, err
	}
	if err := ctx.Err(); err != nil {
		return chatstream.Header{}, err
	}
	if status.Room != nil {
		if (input.ServerBox != "" && input.ServerBox != status.Room.Server.Name) ||
			(input.Human != "" && input.Human != status.Room.Human.Name) {
			return chatstream.Header{}, errors.New("managed chat already has a different room owner configuration")
		}
	}
	if !status.ServerReady {
		if status.VMImageRequired {
			if status.VMImageRemedy != "" {
				return chatstream.Header{}, chatUnsupportedStatus{message: status.VMImageRemedy}
			}
			return chatstream.Header{}, vmservice.ErrChatServiceUnsupported
		}
		if passive {
			return chatstream.Header{}, errChatRestoreNotReady
		}
		if status.Room != nil && status.Room.Prepared && status.Room.RuntimeEnabled && !status.SetupRequired {
			return chatstream.Header{}, errors.New("managed chat readiness is unconfirmed; inspect chat status before explicit ensure")
		}
		status, err = call(ctx, "chat.ensure", input)
		if err != nil {
			return chatstream.Header{}, err
		}
	} else if status.HumanBootstrapPending {
		if passive {
			return chatstream.Header{}, errors.New("managed human chat must be republished; run yoloctl chat ensure for this space")
		}
		status, err = call(ctx, "chat.ensure", input)
		if err != nil {
			return chatstream.Header{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return chatstream.Header{}, err
	}
	if status.Room == nil || !status.ServerReady || status.HumanBootstrapPending {
		return chatstream.Header{}, errors.New("managed chat server is not ready; inspect chat status")
	}
	return chatstream.RoomHeader(status.Room)
}

func openChatHeader(ctx context.Context, cmd *cobra.Command, viewTarget *controllerTarget, passive bool) (chatstream.Header, error) {
	var last managedchat.Status
	input := chatEnsureInput(cmd)
	return inspectOrEnsureChat(ctx, input, passive, func(ctx context.Context, method string, input chatRuntimeRequest) (managedchat.Status, error) {
		if err := ctx.Err(); err != nil {
			return managedchat.Status{}, err
		}
		if method == "chat.ensure" {
			var err error
			if viewTarget == nil {
				err = offerChatServerRecreate(cmd, last, input)
			} else if chatServerRecreateOffered(cmd, last, input) {
				err = offerRecreateWithin(ctx, cmd, *viewTarget, last.Room.Server.Name, offerChatServer, nil, chatViewRequestTimeout)
			}
			if err != nil {
				return managedchat.Status{}, err
			}
		}
		var status managedchat.Status
		var err error
		var payload any = input
		if method == "chat.ensure" && newChatServiceRoomsEnabled {
			payload = chatEnsurePayload{chatRuntimeRequest: input, ExplicitOpen: true}
		}
		if viewTarget == nil {
			err = callChatViewControllerInto(ctx, cmd, method, payload, &status)
		} else if method == "chat.status" {
			wait, stop := context.WithTimeout(ctx, chatViewRequestTimeout)
			defer stop()
			if err := wait.Err(); err != nil {
				return status, err
			}
			err = callChatViewTargetInto(wait, *viewTarget, method, input, &status)
			if err == nil {
				err = wait.Err()
			}
		} else if err = ctx.Err(); err == nil {
			err = callChatViewTargetInto(ctx, *viewTarget, method, payload, &status)
		}
		if method == "chat.status" {
			last = status
		}
		return status, err
	})
}

// offerChatServerRecreate offers to recreate the room's selected server box
// (never an assumed name) before an interactive chat ensure. A request naming
// another server or human gets no offer: ensure refuses that owner conflict
// before any effect, and an accepted recreation must not precede it.
func offerChatServerRecreate(cmd *cobra.Command, status managedchat.Status, input chatRuntimeRequest) error {
	if !chatServerRecreateOffered(cmd, status, input) {
		return nil
	}
	target, err := chatOfferTargetFn(cmd.Context(), cmd)
	if err != nil {
		return err
	}
	return offerRecreate(cmd, target, status.Room.Server.Name, offerChatServer, nil)
}

func chatServerRecreateOffered(cmd *cobra.Command, status managedchat.Status, input chatRuntimeRequest) bool {
	r := status.Room
	return r != nil && r.Backend == "" && r.Server.Name != "" && recreateOfferInteractive(cmd) &&
		(input.ServerBox == "" || input.ServerBox == r.Server.Name) &&
		(input.Human == "" || input.Human == r.Human.Name)
}

// chatOfferTargetFn is selectControllerTarget, a seam for the chat offer tests.
var chatOfferTargetFn = func(ctx context.Context, cmd *cobra.Command) (controllerTarget, error) {
	return selectControllerTarget(ctx, cmd)
}

// Carry the guest's backend-specific remedy across the status response.
type chatUnsupportedStatus struct{ message string }

func (e chatUnsupportedStatus) Error() string { return e.message }
func (chatUnsupportedStatus) Unwrap() error   { return vmservice.ErrChatServiceUnsupported }
