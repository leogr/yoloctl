package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// The approved words of chat ensure --restart (leogr, 2026-12-15). Tests pin
// each one byte for byte; SPACE, %s and the fact are the only variables.
const (
	chatRestartFlagHelp     = "Restart the managed chat service and disconnect all clients, even if it is responding (host only)"
	chatRestartHostRemedy   = "Ask the person on the host to run yoloctl chat ensure --restart --space SPACE for the affected space."
	chatRestartOptions      = "Use --restart without --box, --human or --file-limit."
	chatRestartSetupFirst   = "Run yoloctl chat ensure --space %s to set up chat first."
	chatRestartUnverified   = "Could not verify %s for chat in %s. No stop was requested. Run yoloctl chat ensure --restart --space %s again to target the current service."
	chatRestartStoppedOnly  = "The chat service stopped but did not start. Run yoloctl chat ensure --space %s to start it."
	chatRestartSkillSummary = "Only the host can restart a managed chat service with yoloctl chat ensure --restart --space SPACE. This disconnects everyone and keeps the room’s history, memberships and credentials."
)

// chatRestartMessage is one of the approved sentences, kept as written.
type chatRestartMessage string

func (m chatRestartMessage) Error() string { return string(m) }

func chatRestartf(format string, args ...any) error {
	return chatRestartMessage(fmt.Sprintf(format, args...))
}

// chatRestartHostError names the affected space when it is known.
func chatRestartHostError(space string) error {
	if layout.ValidateExistingSpaceName(space) != nil {
		space = "SPACE"
	}
	return chatRestartMessage(strings.Replace(chatRestartHostRemedy, "SPACE", space, 1))
}

// chatRestartService is the guest side of a restart, replaced in tests.
type chatRestartService struct {
	observe  func(context.Context, string, *managedchat.Room) (vmwire.UnitProcess, error)
	support  func(context.Context, string, managedchat.Store, *managedchat.Room) (managedchat.ServerBackend, error)
	reader8  func(context.Context, string) error
	retire   func(context.Context, string, *managedchat.Room, bool) error
	start    func(context.Context, string, managedchat.Store, *managedchat.Room) (bool, error)
	verify   func(context.Context, string, managedchat.Store, *managedchat.Room, io.Writer) error
	resolve  func(context.Context, string) ([]boxstate.Box, error)
	roles    func(context.Context, string, *managedchat.Room, []boxstate.Box) (map[string]bool, error)
	status   func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error)
	settleIn time.Duration
}

var chatRestartFn = chatRestartService{
	observe: func(ctx context.Context, space string, r *managedchat.Room) (vmwire.UnitProcess, error) {
		return observeChatServiceUnit(ctx, container.New(space), r)
	},
	support: func(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room) (managedchat.ServerBackend, error) {
		if native := spaceenv.Current(); native == nil || native.Space != space || native.DiskID != r.DiskID {
			return "", errors.New("chat service requires the selected native controller")
		}
		return selectChatRoomBackend(ctx, space, store)
	},
	reader8: func(ctx context.Context, space string) error {
		return requireChatServiceArtifact8(ctx, container.New(space))
	},
	retire: func(ctx context.Context, space string, r *managedchat.Room, stop bool) error {
		return vmservice.QuiesceChatForArchive(ctx, container.New(space), r.DiskID, r.ID, stop)
	},
	start: func(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room) (bool, error) {
		return startManagedChatService(ctx, container.New(space), space, store, r)
	},
	verify: verifyMigratedChat,
	resolve: func(ctx context.Context, space string) ([]boxstate.Box, error) {
		return newBoxStateResolver().ResolveSpace(ctx, space, boxstate.RuntimeInventory)
	},
	roles: func(ctx context.Context, space string, r *managedchat.Room, boxes []boxstate.Box) (map[string]bool, error) {
		client := container.New(space)
		return desiredChatOperators(ctx, r, boxes, func(ctx context.Context, box string) (*container.Details, error) {
			return client.Inspect(ctx, box)
		})
	},
	status:   observeManagedChat,
	settleIn: 100 * time.Millisecond,
}

// restartManagedChatService is the explicit chat ensure --restart, under the
// native space lock and the migration fence. It never takes stop authority
// from silence: the person's request is the authority, and it retires only
// the exact unit it observed twice. Nothing is started after an uncertain
// stop, and nothing is replayed after an interruption.
func restartManagedChatService(ctx context.Context, space string, store managedchat.Store, out, notice io.Writer, publishRoles func([]boxstate.Box, io.Writer) error) error {
	ops := chatRestartFn
	unverified := func(fact string, cause error) error {
		return errors.Join(chatRestartf(chatRestartUnverified, fact, space, space), cause)
	}

	// Bind: the existing prepared service room and everything its start reads.
	r, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return chatRestartf(chatRestartSetupFirst, space)
	}
	if err != nil {
		return err
	}
	if !r.Prepared || !r.RuntimeEnabled {
		return chatRestartf(chatRestartSetupFirst, space)
	}
	if err := store.Verify(r); err != nil {
		return err
	}
	boxes, err := ops.resolve(ctx, space)
	if err != nil {
		return err
	}
	if err := requireServiceChatRoom(space, store, r); err != nil {
		return err
	}
	if err := requireChatBackupBeforeStart(ctx, space, r); err != nil {
		return err
	}
	inventory, err := chatInventory(boxes)
	if err != nil {
		return err
	}
	if err := inventory.Validate(); err != nil {
		return err
	}
	for _, box := range boxes {
		if box.Name == r.Server.Name {
			return errors.New("managed chat service reservation conflicts with a box; inspect the native declarations")
		}
	}
	backend, err := ops.support(ctx, space, store, r)
	if err != nil {
		return err
	}
	if backend != r.Backend {
		return unverified("the room's service backend", nil)
	}
	if r.ArtifactMaxBytes != 0 {
		if err := ops.reader8(ctx, space); err != nil {
			return err
		}
	}
	if _, err := ops.roles(ctx, space, r, boxes); err != nil {
		return err
	}
	if _, err := store.Expected(r); err != nil {
		return err
	}
	observed, err := settledChatService(ctx, ops, space, r)
	if err != nil {
		return unverified("the service state", err)
	}
	switch observed.State {
	case "active":
		if observed.PID <= 1 || layout.ValidateIdentity(observed.LaunchID) != nil {
			return unverified("the running service", errors.New("the guest supervisor did not identify the running chat service"))
		}
	case "inactive", "failed":
	default:
		return unverified("the service state", fmt.Errorf("managed chat service state is %s", observed.State))
	}

	intent, err := chatRuntimeIntent("chat.ensure", chatRuntimeRequest{backend: r.Backend}, store)
	if err != nil {
		return err
	}
	if err := controller.BeginScopedEffects(ctx, intent); err != nil {
		return err
	}

	// Retire: the same room and the same unit, observed again after admission.
	latest, err := store.Load()
	if err != nil {
		return unverified("the room", err)
	}
	if !reflect.DeepEqual(r, latest) {
		return unverified("the room", errors.New("managed chat changed before the restart"))
	}
	again, err := ops.observe(ctx, space, r)
	if err != nil {
		return unverified("the running service", err)
	}
	if again != observed {
		return unverified("the running service", errors.New("managed chat service changed before the restart"))
	}
	if observed.State == "active" {
		if err := ops.retire(ctx, space, r, true); err != nil {
			return withoutExportAdvice(err)
		}
	} else if err := ops.retire(ctx, space, r, false); err != nil {
		return unverified("that no chat writer is running", withoutExportAdvice(err))
	}

	// Start: confirmed retirement, unchanged room, a stopped unit. Roles are
	// saved now, so no reload ever targets the retired writer.
	stopped := func(cause error) error {
		return errors.Join(chatRestartf(chatRestartStoppedOnly, space), cause)
	}
	if err := ctx.Err(); err != nil {
		return stopped(err)
	}
	retired, err := ops.observe(ctx, space, r)
	if err != nil {
		return stopped(err)
	}
	if retired.State != "inactive" && retired.State != "failed" {
		return fmt.Errorf("managed chat service is %s after its retirement", retired.State)
	}
	if latest, err = store.Load(); err != nil {
		return stopped(err)
	}
	if !reflect.DeepEqual(r, latest) {
		return stopped(errors.New("managed chat changed during the restart"))
	}
	if boxes, err = ops.resolve(ctx, space); err != nil {
		return stopped(err)
	}
	if inventory, err = chatInventory(boxes); err != nil {
		return stopped(err)
	}
	want, err := ops.roles(ctx, space, r, boxes)
	if err != nil {
		return stopped(err)
	}
	next, err := store.SetOperators(want, r.Generation, inventory)
	if err != nil {
		return stopped(err)
	}
	requested, err := ops.start(ctx, space, store, next)
	if err != nil {
		if !requested {
			return stopped(err)
		}
		return err
	}
	if err := store.ClearRevokedProjections(next); err != nil {
		return fmt.Errorf("chat applied; revoked projection cleanup pending: %w", err)
	}
	if boxes, err = ops.resolve(ctx, space); err != nil {
		return err
	}
	if err := publishRoles(boxes, notice); err != nil {
		return err
	}

	// Finish: a new launch that serves the settled room and the retained
	// human, and is still the one running after the final observation.
	settled, err := store.Load()
	if err != nil {
		return err
	}
	launch, err := ops.observe(ctx, space, settled)
	if err != nil {
		return err
	}
	if launch.State != "active" || layout.ValidateIdentity(launch.LaunchID) != nil ||
		(observed.State == "active" && launch.LaunchID == observed.LaunchID) {
		return fmt.Errorf("the restarted chat service did not report a new launch (state %s, launch %q)", launch.State, launch.LaunchID)
	}
	if err := ops.verify(ctx, space, store, settled, notice); err != nil {
		return fmt.Errorf("verify authenticated chat readiness: %w", err)
	}
	status, err := ops.status(ctx, store, boxes)
	if err != nil {
		return err
	}
	if !status.ServerReady {
		return fmt.Errorf("the restarted chat service is not ready: %s", strings.Join(status.Pending, "; "))
	}
	final, err := ops.observe(ctx, space, settled)
	if err != nil {
		return err
	}
	if final != launch {
		return fmt.Errorf("managed chat service changed during verification: launch %q became %s %q", launch.LaunchID, final.State, final.LaunchID)
	}
	return json.NewEncoder(out).Encode(status)
}

// settledChatService waits out a start or stop already in progress. The
// wait follows the caller; the one fail-safe covers a controller-side wait
// that nothing else would end.
func settledChatService(ctx context.Context, ops chatRestartService, space string, r *managedchat.Room) (vmwire.UnitProcess, error) {
	ctx, cancel := context.WithTimeout(ctx, managedServerReadyTimeout)
	defer cancel()
	for {
		observed, err := ops.observe(ctx, space, r)
		if err != nil || (observed.State != "activating" && observed.State != "deactivating") {
			return observed, err
		}
		select {
		case <-ctx.Done():
			return observed, ctx.Err()
		case <-time.After(ops.settleIn):
		}
	}
}

// withoutExportAdvice keeps the cause of a shared stop check without the
// space export advice it gives its other caller.
func withoutExportAdvice(err error) error {
	const advice = "; use space export --stop"
	if err == nil || !strings.Contains(err.Error(), advice) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), advice, ""))
}

const (
	chatSilentFact       = "The chat service in %s did not answer within two minutes. "
	chatSilentHostRemedy = "To restart it, run yoloctl chat ensure --restart --space %s. This disconnects everyone and keeps the room's history, memberships and credentials."
)

// chatEnsureSilentRemedy names the restart when the service did not answer an
// explicit chat ensure. It may have exited meanwhile, so the text does not say
// that it runs. Only the host can restart it. Every other result is kept.
func chatEnsureSilentRemedy(ctx context.Context, space string, err error) error {
	if silent := (chatServiceSilent{}); !errors.As(err, &silent) {
		return err
	}
	if currentControllerPrincipal(ctx).Admin() {
		return chatRestartf(chatSilentFact+chatSilentHostRemedy, space, space)
	}
	return chatRestartf(chatSilentFact+"%s", space, chatRestartHostError(space))
}
