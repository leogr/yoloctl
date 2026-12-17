package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/legacychat"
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
	// A room on its old server box: before passive restore, bootstrap,
	// ensure or reconnect, only the one remedy.
	if err := legacychat.FromStatus(status); err != nil {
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
	input := chatEnsureInput(cmd)
	return inspectOrEnsureChat(ctx, input, passive, func(ctx context.Context, method string, input chatRuntimeRequest) (managedchat.Status, error) {
		if err := ctx.Err(); err != nil {
			return managedchat.Status{}, err
		}
		var status managedchat.Status
		var err error
		var payload any = input
		if method == "chat.ensure" {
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
		return status, err
	})
}

// Carry the guest's backend-specific remedy across the status response.
type chatUnsupportedStatus struct{ message string }

func (e chatUnsupportedStatus) Error() string { return e.message }
func (chatUnsupportedStatus) Unwrap() error   { return vmservice.ErrChatServiceUnsupported }
