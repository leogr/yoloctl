package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const upgradeStopMethod = "box.upgrade.stop"
const upgradeStopFlag = "target"

type upgradeParticipantStop struct {
	Room, Member string
	Generation   uint64
}

type upgradeFinalStopTarget struct {
	Name, ID    string
	Target      upgradeTarget
	Participant *upgradeParticipantStop
	Kept        bool
}

type upgradeFinalStopResult struct {
	Stopped   bool
	Leftovers []string
	Remedy    string
}

type upgradeStopRow struct {
	target upgradeFinalStopTarget
	remedy string
}

const upgradeStopWarning = "At the end of the upgrade, any box that needs recreation and was not recreated will stop. Its conversations stay. Its running sessions and port forwards stop, and its tmpfs contents are lost."

func participantStopTarget(space string, cfg *agentbox.Config, details *container.Details, room *managedchat.Room, member managedchat.Member) (upgradeFinalStopTarget, error) {
	if details.AmbiguousTaskStateObserved || details.PID < 2 || details.StartedAt == "" {
		return upgradeFinalStopTarget{}, errors.New("participant run cannot be verified for the final upgrade stop")
	}
	hash, err := upgradeRawManifestHash(space, cfg.Name)
	if err != nil {
		return upgradeFinalStopTarget{}, err
	}
	mode := agentbox.ClassifyRuntime(details)
	if mode.Mode == agentbox.RuntimeModeUnknown {
		return upgradeFinalStopTarget{}, errors.New("participant runtime mode unavailable")
	}
	return upgradeFinalStopTarget{Name: cfg.Name, ID: cfg.ID, Target: upgradeTarget{ManifestHash: hash, Run: container.RunOf(details), Running: details.Running, Mode: mode.Mode}, Participant: &upgradeParticipantStop{Room: room.ID, Generation: room.Generation, Member: member.ID}}, nil
}

func upgradeRawManifestHash(space, name string) (string, error) {
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return "", err
	}
	raw, err := manifestio.Read(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

func upgradeStopForHost(ctx context.Context, boot *spaceconfig.Bootstrap, target upgradeFinalStopTarget, notice io.Writer) (upgradeFinalStopResult, error) {
	raw, err := json.Marshal(target)
	if err != nil {
		return upgradeFinalStopResult{}, err
	}
	var result upgradeFinalStopResult
	err = controllerJSON(ctx, boot, upgradeStopMethod, nil, map[string][]string{upgradeStopFlag: {string(raw)}}, &result, notice)
	return result, err
}

var verifyUpgradeStopStorage = controller.VerifyRuntimeStorage
var readUpgradeStopLauncher = agentbox.BoxLauncher
var upgradeStopSteps = liveBoxStopSteps

// runControllerUpgradeStop rechecks the planned identity, run and reason
// under the same native guards as managed lifecycle. It cannot retarget a
// newer run or fire the explicit box.stop trigger.
func runControllerUpgradeStop(ctx context.Context, req controller.Request, out, notice io.Writer) (result error) {
	values := req.Flags[upgradeStopFlag]
	var target upgradeFinalStopTarget
	if !currentControllerPrincipal(ctx).Admin() || len(req.Args) != 0 || len(req.Flags) != 1 || len(values) != 1 || len(req.Payload) != 0 || req.View || req.Terminal || req.Session != nil ||
		decodeBoundedJSON(strings.NewReader(values[0]), &target, controller.MaxDocument) != nil || validateAgentboxName(target.Name) != nil || !target.Target.Running ||
		container.ValidateContainerID(target.Target.Run.ID) != nil || target.Target.Run.StartedAt == "" || target.Target.Run.PID < 2 || target.Target.ManifestHash == "" {
		return errors.New("invalid host upgrade stop target")
	}
	unlock, err := acquireUpgradeSpace(ctx, req.Space, true)
	if err != nil {
		return err
	}
	defer unlock()
	defer completeBeforeUnlock(ctx, &result, nil)
	lock, err := lockSessionBoxFn(req.Space, target.Name)
	if err != nil {
		return err
	}
	defer lock.Release()
	if err := verifyUpgradeStopStorage(ctx); err != nil {
		return err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	room, err := store.ReadManifestSnapshot()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if room != nil && room.Server.Name == target.Name && room.Server.ID == target.ID {
		return errors.New("the chat server is not an ordinary upgrade stop target")
	}
	client := container.New(req.Space)
	// The exact approved old container may already be gone after a concurrent
	// stop or an attempted replacement. This observation earns no stop report.
	details, err := client.Inspect(ctx, target.Target.Run.ID)
	if err != nil {
		if containerAbsenceProven(ctx, target.Target.Run.ID, err) {
			return json.NewEncoder(out).Encode(upgradeFinalStopResult{})
		}
		return err
	}
	if details == nil || details.ID != target.Target.Run.ID || details.Name != target.Name || details.Labels[agentbox.LabelAgentbox] != target.Name || details.Labels[agentbox.LabelSpace] != req.Space {
		return errors.New("upgrade stop container identity changed")
	}
	if details.Labels[managedchat.RoleLabel] == "server" {
		return errors.New("the chat server is not an ordinary upgrade stop target")
	}
	if !details.Running && agentbox.NativeTaskInactive(details) {
		return json.NewEncoder(out).Encode(upgradeFinalStopResult{})
	}
	if details.Running && details.StartedAt != target.Target.Run.StartedAt {
		return json.NewEncoder(out).Encode(upgradeFinalStopResult{})
	}
	if !details.Running || details.AmbiguousTaskStateObserved || container.RunOf(details) != target.Target.Run || agentbox.ClassifyRuntime(details).Mode != target.Target.Mode {
		return errors.New("upgrade stop run or mode changed")
	}
	remedy := ""
	switch {
	case target.Participant != nil:
		if err := validateParticipantUpgradeStop(ctx, req.Space, target, store, room, details); err != nil {
			return err
		}
	case target.Kept:
		path, err := layout.BoxPath(req.Space, target.Name)
		if err != nil {
			return err
		}
		raw, err := manifestio.Read(path)
		if err != nil {
			return err
		}
		identity, err := agentbox.UpgradeManifestIdentity(raw, req.Space, target.Name)
		if err != nil {
			return err
		}
		if identity.ID != target.ID || fmt.Sprintf("%x", sha256.Sum256(raw)) != target.Target.ManifestHash {
			return errors.New("kept declaration changed after upgrade review")
		}
		needed, err := runtimeRequiresIndependentRecreation(ctx, req.Space, target.Name, client, details)
		if err != nil {
			return err
		}
		if !needed {
			return json.NewEncoder(out).Encode(upgradeFinalStopResult{})
		}
	default:
		cfg, err := agentbox.Load(req.Space, target.Name)
		if err != nil {
			return err
		}
		hash, err := upgradeManifestHash(cfg)
		if err != nil {
			return err
		}
		if cfg.ID != target.ID || hash != target.Target.ManifestHash {
			return errors.New("box declaration changed after upgrade review")
		}
		views, err := resolveStaleSessionsFn(ctx, req.Space, []string{target.Name}, nil)
		if err != nil {
			return err
		}
		if len(views) != 1 || views[0].Name != target.Name {
			return errors.New("current recreation drift cannot be verified")
		}
		b := views[0]
		view := boxDriftView{Name: b.Name, Drift: b.Drift, Reasons: b.Reasons, DriftError: b.DriftError, LegacyRuntime: b.LegacyRuntime}
		if !upgradeTargetWanted(b) {
			return errors.New("current recreation drift cannot be verified")
		}
		current, helper, err := readUpgradeTargetFn(ctx, b)
		applyUpgradeTargetEvidence(&view, b, upgradeTargetRead{target: current, helperReason: helper, err: err})
		if view.Error != "" || !driftDetermined(view.Drift) || view.Drift == boxstate.DriftNeedsCreate || view.Upgrade == nil {
			return errors.New("current recreation drift cannot be verified")
		}
		if view.Upgrade.Run != target.Target.Run || view.Upgrade.ManifestHash != target.Target.ManifestHash || view.Upgrade.Mode != target.Target.Mode {
			return errors.New("box changed after upgrade review")
		}
		if !upgradeNeedsRecreation(view) {
			return json.NewEncoder(out).Encode(upgradeFinalStopResult{})
		}
		remedy = "needs recreation, run yoloctl box recreate " + target.Name + " --space " + req.Space
		if damage := boxstate.ProgramSetDamageMessage(view.Reasons); damage != "" {
			remedy = damage
		}
	}

	var scope footprint
	boxLifecycleFootprint(ctx, req.Space, target.Name, boxRequest{}, &scope)
	if err := controller.BeginScopedEffects(ctx, scope.intent("")); err != nil {
		return err
	}
	reply, err := boundUpgradeStop(ctx, target, upgradeStopSteps(client, req.Space, target.Name, notice))
	if err != nil {
		return err
	}
	reply.Remedy = remedy
	return json.NewEncoder(out).Encode(reply)
}

func validateParticipantUpgradeStop(ctx context.Context, space string, target upgradeFinalStopTarget, store managedchat.Store, room *managedchat.Room, details *container.Details) error {
	p := target.Participant
	if room == nil || room.ID != p.Room || room.Generation != p.Generation {
		return errors.New("chat room changed after upgrade review")
	}
	member, err := room.RevokeTarget(p.Member)
	if err != nil || member.Revoked || member.Name != target.Name || member.BoxID != target.ID {
		return errors.New("chat membership changed after upgrade review")
	}
	user, err := features.LoadUserFeatures()
	if err != nil {
		return err
	}
	cfg, err := agentbox.LoadUpgradeView(space, target.Name, user)
	if err != nil {
		return err
	}
	hash, err := upgradeRawManifestHash(space, target.Name)
	if err != nil {
		return err
	}
	if cfg.ID != target.ID || hash != target.Target.ManifestHash {
		return errors.New("chat participant declaration changed after upgrade review")
	}
	if err := requireUpgradeMemberFeature(cfg, member.ID); err != nil {
		return err
	}
	native, err := store.VerifyRetainedParticipant(room, member)
	if err != nil {
		return err
	}
	if native {
		return errors.New("chat participant no longer has the approved legacy projection")
	}
	if err := agentbox.VerifyChatDataUpgradeRuntime(cfg, details); err != nil {
		return err
	}
	if cfg.FixedChatInstalled() {
		return errors.New("chat participant no longer needs legacy replacement")
	}
	return ctx.Err()
}

func boundUpgradeStop(ctx context.Context, target upgradeFinalStopTarget, steps boxStopSteps) (upgradeFinalStopResult, error) {
	expected := target.Target.Run
	steps.expectedRun = &expected
	ctx = container.WithRequiredStopRun(ctx, target.Name, expected, "the final upgrade stop")
	result, err := stopAgentboxForResult(ctx, steps, false)
	if err != nil {
		return upgradeFinalStopResult{}, err
	}
	if result.Running {
		return upgradeFinalStopResult{}, fmt.Errorf("box %s still runs: %s", target.Name, strings.Join(result.Notes, ", "))
	}
	if !result.BoundResolved {
		return upgradeFinalStopResult{}, errors.New("final upgrade stop could not verify the old run is inactive")
	}
	// An inactive, retained container is the required final evidence. A
	// concurrent stop or absence alone is no proof of this worker's effect.
	return upgradeFinalStopResult{Stopped: result.SameContainerInactive && result.EndingRun == expected, Leftovers: result.Leftovers}, nil
}

func upgradeNeedsRecreation(d boxDriftView) bool {
	return d.Drift == boxstate.DriftNeedsRecreate || isUpgradeRecreationMigration(d)
}

func isUpgradeRecreationMigration(d boxDriftView) bool {
	return d.LegacyRuntime || slices.ContainsFunc(d.Reasons, func(reason boxstate.Reason) bool {
		switch reason.Code {
		case boxstate.ReasonLauncherRecreate, boxstate.ReasonHelperRecreate, boxstate.ReasonAllocationRecreate:
			return true
		default:
			return false
		}
	})
}

func ordinaryUpgradeStopRows(rows []spaceUpgradeRow) map[string]upgradeStopRow {
	pending := map[string]upgradeStopRow{}
	for _, row := range rows {
		if !row.finalStop || row.drift.Upgrade == nil || row.box.Config == nil {
			continue
		}
		remedy := "needs recreation, run yoloctl box recreate " + row.box.Name + " --space " + row.box.Config.Space
		if row.damage != "" {
			remedy = row.damage
		}
		pending[row.box.Name] = upgradeStopRow{target: upgradeFinalStopTarget{Name: row.box.Name, ID: row.box.Config.ID, Target: *row.drift.Upgrade}, remedy: remedy}
	}
	return pending
}

func finishUpgradeStops(ctx context.Context, ops spaceUpgradeOps, pending map[string]upgradeStopRow) (int, error) {
	if ops.stop == nil || len(pending) == 0 {
		return 0, nil
	}
	names := make([]string, 0, len(pending))
	for name := range pending {
		names = append(names, name)
	}
	slices.Sort(names)
	var errs error
	stopped := 0
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return stopped, errors.Join(errs, err)
		}
		row := pending[name]
		result, err := ops.stop(ctx, row.target)
		if err != nil {
			errs = errors.Join(errs, fmt.Errorf("box %s final upgrade stop: %w", name, err))
			if haltSpaceUpgrade(err) || ctx.Err() != nil {
				return stopped, errs
			}
			continue
		}
		if result.Stopped {
			if result.Remedy != "" {
				row.remedy = result.Remedy
			}
			cliNotice(logging.Host, "%s: stopped: %s", name, row.remedy)
			stopped++
		}
		for _, leftover := range result.Leftovers {
			cliWarn(logging.Host, "%s: %s", name, leftover)
		}
	}
	return stopped, errs
}

// A kept declaration's changed or invalid desired settings cannot establish
// recreation drift. Only a separate verified runtime migration can do so.
func runtimeRequiresIndependentRecreation(ctx context.Context, space, name string, client *container.Client, details *container.Details) (bool, error) {
	if agentbox.CreatedBeforeRuntimeRevision(details, space, name) {
		return true, nil
	}
	support, err := readUpgradeStopLauncher(ctx, client, name, details)
	if err != nil {
		return false, fmt.Errorf("read launcher: %w", err)
	}
	return support.NeedsRecreate || support.RuntimeNeedsRecreate || support.LegacyRuntime, nil
}

func keptIndependentStopTarget(ctx context.Context, b boxstate.Box) (*upgradeFinalStopTarget, error) {
	if b.Runtime == boxstate.RuntimeStopped || b.Runtime == boxstate.RuntimeMissing {
		return nil, nil
	}
	if b.Config == nil || b.Runtime != boxstate.RuntimeRunning || b.Container == nil {
		return nil, errors.New("cannot verify the kept declaration or running container")
	}
	client := container.New(b.Space)
	details, err := client.Inspect(ctx, b.Name)
	if err != nil {
		return nil, err
	}
	if err := retainedChatRunMatches(b.Space, b, details); err != nil {
		return nil, err
	}
	mode := agentbox.ClassifyRuntime(details)
	if mode.Mode == agentbox.RuntimeModeUnknown || details.PID < 2 || details.AmbiguousTaskStateObserved {
		return nil, errors.New("cannot verify the kept box's run or mode")
	}
	if needed, err := runtimeRequiresIndependentRecreation(ctx, b.Space, b.Name, client, details); err != nil || !needed {
		return nil, err
	}
	hash, err := upgradeRawManifestHash(b.Space, b.Name)
	if err != nil {
		return nil, err
	}
	return &upgradeFinalStopTarget{Name: b.Name, ID: b.Config.ID, Kept: true, Target: upgradeTarget{Run: container.RunOf(details), Running: true, Mode: mode.Mode, ManifestHash: hash}}, nil
}
