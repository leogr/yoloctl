package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// desiredChatOperators derives IRC channel roles from current native and live
// identity, never from a nick, account sharing, or a persisted role alone. A
// failed inventory/inspection cannot silently authorize a grant or claim that
// revocation has reached AIRC. Callers hold the native space mutation lock.
func desiredChatOperators(ctx context.Context, r *managedchat.Room, boxes []boxstate.Box, inspect func(context.Context, string) (*container.Details, error)) (map[string]bool, error) {
	if _, err := chatInventory(boxes); err != nil {
		return nil, err
	}
	byName := make(map[string]boxstate.Box, len(boxes))
	for _, box := range boxes {
		byName[box.Name] = box
	}
	want := map[string]bool{}
	for _, m := range r.Members {
		box, ok := byName[m.Name]
		if m.Revoked || !ok || box.Config == nil || box.Config.ID != m.BoxID || box.Container == nil || box.Runtime != boxstate.RuntimeRunning {
			continue
		}
		enabled, err := agentbox.OperatorEnabled(box.Config)
		if err != nil {
			return nil, fmt.Errorf("resolve channel operator grant for %s: %w", m.Name, err)
		}
		if !enabled {
			continue
		}
		details, err := inspect(ctx, m.Name)
		if err != nil {
			return nil, fmt.Errorf("inspect channel operator %s: %w", m.Name, err)
		}
		if !verifiedChatOperator(box.Config, details) {
			continue
		}
		account, err := agentbox.ChatParticipantAccount(box.Config)
		expected, _ := managedchat.AuthAccount(m.ID)
		if err != nil || account != expected {
			continue
		}
		want[m.ID] = true
	}
	return want, nil
}

func verifiedChatOperator(cfg *agentbox.Config, details *container.Details) bool {
	if details == nil {
		return false
	}
	endpoint := operator.Endpoint{Box: cfg.Name, Incarnation: details.Labels[operator.IncarnationLabel]}
	if endpoint.Validate() != nil || validateOperatorRuntime(cfg.Space, controller.Principal{Box: cfg.Name, Incarnation: endpoint.Incarnation}, details) != nil {
		return false
	}
	return agentbox.VerifyChatRuntime(cfg, details) == nil
}

const ownedChatRoleWaitTimeout = 2 * time.Minute

func chatRoleWaitContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Value(controllerOwnedSetupKey{}) == true {
		return context.WithTimeout(ctx, ownedChatRoleWaitTimeout)
	}
	return ctx, func() {}
}

// Each control exchange gets a fresh allowance when authorized attach setup
// can outlive its viewer. No caller retries a reload on an uncertain result.
func callChatRoleControl(ctx context.Context, control managedchat.Control, op string) (managedchat.Applied, error) {
	wait, stop := chatRoleWaitContext(ctx)
	defer stop()
	return control.Call(wait, op)
}

// synchronizeChatRoles persists first, publishes exact private files, then
// applies once to the verified server. Missing, stopped or failed servers keep
// the new configuration for their next explicit start; none is started here.
// An uncertain reload is returned, never retried by an autonomous loop.
// synchronizeChatRolesFn is a test seam for the chat runtime dispatcher.
var synchronizeChatRolesFn = synchronizeChatRoles

func synchronizeChatRoles(ctx context.Context, space string, store managedchat.Store, boxes []boxstate.Box, notice io.Writer) error {
	r, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// An old room is left alone: only its move to the service applies roles.
	if !r.RuntimeEnabled || !r.Prepared || legacychat.Is(r) {
		return nil
	}
	i, err := chatInventory(boxes)
	if err != nil {
		return err
	}
	client := container.New(space)
	want, err := desiredChatOperators(ctx, r, boxes, func(ctx context.Context, box string) (*container.Details, error) {
		wait, stop := chatRoleWaitContext(ctx)
		defer stop()
		return client.Inspect(wait, box)
	})
	if err != nil {
		return err
	}
	outcome, _ := ctx.Value(chatRoleOutcomeKey{}).(*chatRoleOutcome)
	if outcome == nil {
		outcome = &chatRoleOutcome{}
	}
	next, err := store.SetOperators(want, r.Generation, i)
	if err != nil {
		if errors.As(err, new(*atomicfile.CommitError)) {
			outcome.failed = err // the roles are saved: the next synchronization finds no change
		}
		return err
	}
	// Do not replay a previously interrupted reload when roles did not change.
	// Explicit chat ensure owns recovery of pending generations.
	if next.Generation == r.Generation {
		return outcome.failed
	}
	outcome.failed = publishChatRoles(ctx, space, store, next)
	return outcome.failed
}

// chatRoleOutcome is how the last role change of one operation ended. A start
// publishes an operator box's role before the end of its operation. If that
// saves the role and then fails, the synchronization at the end finds nothing
// to change: it returns this failure, so the operation does not succeed.
type chatRoleOutcome struct{ failed error }

type chatRoleOutcomeKey struct{}

func (o *chatRoleOutcome) in(ctx context.Context) context.Context {
	return context.WithValue(ctx, chatRoleOutcomeKey{}, o)
}

// publishChatRoles applies saved roles to the room once.
func publishChatRoles(ctx context.Context, space string, store managedchat.Store, next *managedchat.Room) error {
	proof, err := store.Render(next)
	if err != nil {
		return fmt.Errorf("channel roles saved; publication pending: %w", err)
	}
	err = reloadChatService(ctx, space, store, next, proof)
	if errors.Is(err, errChatServiceStopped) {
		cliInfo(logging.Chat, "Channel roles saved and published; managed chat service is stopped. Run chat ensure to apply the pending generation.")
		return nil
	}
	// Explicit ensure starts a failed service after this publication.
	if errors.Is(err, errChatServiceFailed) {
		cliInfo(logging.Chat, "Channel roles saved and published; managed chat service has failed. Run chat ensure to apply the pending generation.")
		return nil
	}
	if err != nil {
		return fmt.Errorf("channel roles saved; runtime application pending (inspect chat status, then explicitly chat ensure): %w", err)
	}
	return nil
}

// syncNativeChatRoles runs inside the existing mutation guard, before the
// native space lock/admission is released: once after entity locks are
// released, and for a started operator box before its chat client connects,
// while its start still holds the box lock. It takes no entity lock itself.
var syncNativeChatRolesFn = syncNativeChatRoles

func syncNativeChatRoles(ctx context.Context, space string) error {
	if !spaceenv.Native() {
		return nil
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	r, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !r.RuntimeEnabled || !r.Prepared {
		return err
	}
	// Incidental synchronization skips a room that still has to move.
	if err := requireServiceChatRoom(space, store, r); errors.Is(err, legacychat.ErrRoom) {
		return nil
	} else if err != nil {
		return err
	}
	wait, stop := chatRoleWaitContext(ctx)
	boxes, err := newBoxStateResolver().ResolveSpace(wait, space, boxstate.RuntimeInventory)
	stop()
	if err != nil {
		return fmt.Errorf("chat role synchronization pending: %w", err)
	}
	// Role publication changes the shared room: the operation's durable
	// footprint includes it before the first role write.
	if err := controller.ExpandEffects(ctx, chatDomain); err != nil {
		return fmt.Errorf("chat role synchronization pending: %w", err)
	}
	return synchronizeChatRoles(ctx, space, store, boxes, os.Stderr)
}

// warnChatRolesNotUpdated reports a failed role synchronization after a stop
// that succeeded. It names what to do about the roles, never another stop.
func warnChatRolesNotUpdated(space string, err error) {
	var inventory *chatInventoryError
	switch {
	case errors.As(err, &inventory) && inventory.schemaOne:
		cliWarn(logging.Chat, "Chat roles were not updated. One or more boxes use schema_version 1. Run yoloctl space upgrade %s on the host before starting or restarting boxes.", space)
	case inventory != nil && inventory.box.Declaration == boxstate.DeclarationInvalid:
		if repair := unprovenIdentity(space, inventory.box.Name); repair != nil {
			cliWarn(logging.Chat, "Chat roles were not updated. %v", repair)
			return
		}
		cliWarn(logging.Chat, "Chat roles were not updated because box %s has an invalid declaration: %s. Run yoloctl box edit %s --space %s on the host to correct it.", inventory.box.Name, inventory.box.ConfigError, inventory.box.Name, space)
	default:
		cliWarn(logging.Chat, "Chat roles were not updated: %v. Run yoloctl chat ensure --space %s to update them.", err, space)
	}
}

// unprovenIdentity returns the remedy for a stored declaration whose identity
// box edit cannot establish, so that nobody is sent to an edit that refuses.
func unprovenIdentity(space, name string) error {
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return nil
	}
	raw, err := manifestio.Read(path)
	if err != nil {
		return nil
	}
	if _, err := agentbox.ReadUpgradeIdentity(raw, space, name); err != nil {
		return agentbox.UpgradeIdentityRepair(space, name, path, err)
	}
	return nil
}
