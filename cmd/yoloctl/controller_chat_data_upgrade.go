package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
)

var verifyChatDataUpgradeStorage = controller.VerifyRuntimeStorage
var retireChatDataUpgradeRun = retireChatDataRuntime
var preflightChatDataReplacement = func(ctx context.Context, client *container.Client, next *agentbox.Config, policy []byte) error {
	base := agentbox.LiveApplier{Client: client, VerifyStorage: controller.VerifyRuntimeStorage}
	allocation, err := base.ForNativeCreation(next)
	if err != nil {
		return err
	}
	return allocation.PreflightRecreate(defaultCreationContext(ctx, next), next, policy)
}

func runControllerChatDataUpgrade(ctx context.Context, req controller.Request, out, notice io.Writer) (result error) {
	if !currentControllerPrincipal(ctx).Admin() || len(req.Args) != 0 || len(req.Flags) != 0 || req.View || req.Terminal || req.Session != nil {
		return errors.New("chat data migration requires the host space upgrade")
	}
	var request chatDataUpgradeRequest
	if err := decodeBoundedJSON(bytes.NewReader(req.Payload), &request, managedchat.MaxDocument); err != nil {
		return err
	}
	unlock, err := spacelock.Acquire(ctx, req.Space, true)
	if err != nil {
		return err
	}
	held := true
	defer func() {
		held = false
		unlock()
	}()
	ctx = context.WithValue(ctx, spaceHeldKey{}, func() bool { return held })
	defer completeBeforeUnlock(ctx, &result, nil)
	if err := verifyChatDataUpgradeStorage(ctx); err != nil {
		return err
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	notStarted, err := runChatDataUpgradeLocked(ctx, req.Space, request, store, managedchat.UpgradeRetirements{Dir: spaceenv.RunRoot}, notice)
	if err != nil || len(notStarted) == 0 {
		return err
	}
	if err := json.NewEncoder(out).Encode(notStarted); err != nil {
		return &controller.EffectsUncertain{Cause: fmt.Errorf("report agents that did not start: %w", err)}
	}
	return nil
}

// runChatDataUpgradeLocked returns the migrated boxes whose agent did not
// start, or whose shared folder is missing. Their chat data has moved, so the
// other boxes are migrated too.
func runChatDataUpgradeLocked(ctx context.Context, space string, request chatDataUpgradeRequest, store managedchat.Store, retirements managedchat.UpgradeRetirements, notice io.Writer) ([]chatAgentNotStarted, error) {
	var notStarted []chatAgentNotStarted
	err := migrateChatData(ctx, space, request, store, retirements, notice, &notStarted)
	if err != nil {
		for _, box := range notStarted {
			_, _ = fmt.Fprintln(notice, box.Reason)
		}
		return nil, err
	}
	return notStarted, nil
}

func migrateChatData(ctx context.Context, space string, request chatDataUpgradeRequest, store managedchat.Store, retirements managedchat.UpgradeRetirements, notice io.Writer, notStarted *[]chatAgentNotStarted) error {
	plan := request.chatDataUpgradePlan
	room, err := store.Load()
	if err != nil {
		return err
	}
	if !plan.matchesRoom(store.DiskID, room.ID, room.Generation) || !room.Prepared || !room.RuntimeEnabled {
		return errors.New("chat room or disk changed since migration consent")
	}
	if err := store.Verify(room); err != nil {
		return err
	}
	boxes, err := readUpgradeInventory(ctx, space)
	if err != nil {
		return err
	}
	inventory, err := chatUpgradeInventoryFromBoxes(space, boxes, room)
	if err != nil {
		return err
	}
	byName := map[string]*agentbox.Config{}
	for _, box := range boxes {
		byName[box.Name] = box.Config
	}
	client := newChatRuntimeClient(space, notice)
	actual := make(map[string]*container.Details, len(plan.Targets))
	members := make(map[string]managedchat.Member, len(plan.Targets))
	cfgs := make(map[string]*agentbox.Config, len(plan.Targets))
	var scope footprint
	scope.write(chatDomain, boxResource(room.Server.Name))
	for _, target := range plan.Targets {
		if _, ok := members[target.Box]; ok || validateAgentboxName(target.Box) != nil ||
			layout.ValidateIdentity(target.Member) != nil || inventory.Declarations[target.Box] != target.BoxID {
			return errors.New("chat data upgrade targets differ from the current box declarations")
		}
		if target.Run.ID == "" && (target.Running || target.Retired) ||
			target.Run.ID != "" && container.ValidateContainerID(target.Run.ID) != nil {
			return errors.New("chat data upgrade target has no valid approved runtime")
		}
		member, err := room.RevokeTarget(target.Member)
		if err != nil || member.Revoked || member.Name != target.Box || member.BoxID != target.BoxID {
			return fmt.Errorf("chat membership changed since migration consent; run yoloctl space upgrade %s again to review the current targets", space)
		}
		cfg := byName[target.Box]
		if !request.RecordVMRetirement {
			cfg, err = agentbox.Load(space, target.Box)
			if err != nil {
				return err
			}
		}
		if cfg == nil {
			return errors.New("chat data upgrade declaration unavailable")
		}
		if cfg.ID != target.BoxID {
			return errors.New("chat data upgrade found a replaced box declaration")
		}
		if err := requireUpgradeMemberFeature(cfg, member.ID); err != nil {
			return err
		}
		if err := store.VerifyLegacyFolderMoves(room, member, target.ChatFolders); err != nil {
			return err
		}
		cfgs[target.Box], members[target.Box] = cfg, member
		present := inventory.Runtime[target.Box]
		switch {
		case request.RecordVMRetirement:
			if present || target.Run.ID == "" {
				return fmt.Errorf("box %s did not retain the approved retirement after VM replacement; run yoloctl space upgrade %s again", target.Box, space)
			}
		case !present:
			if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err != nil {
				return fmt.Errorf("%w; run yoloctl space upgrade %s again to review the current targets", err, space)
			}
		default:
			details, err := client.Inspect(ctx, target.Box)
			if err != nil {
				return fmt.Errorf("inspect box %s before migration: %w", target.Box, err)
			}
			if details == nil {
				return fmt.Errorf("box %s runtime inspection returned no evidence before migration", target.Box)
			}
			if err := agentbox.VerifyChatDataUpgradeRuntime(cfg, details); err != nil {
				return err
			}
			if !cfg.FixedChatInstalled() {
				if err := checkChatDataUpgradeRuntime(target, details); err != nil {
					return fmt.Errorf("%w; run yoloctl space upgrade %s again to review the current targets", err, space)
				}
				actual[target.Box] = details
			}
		}
		boxLifecycleFootprint(ctx, space, target.Box, boxRequest{}, &scope)
	}
	var replacements []*agentbox.Config
	if !request.RecordVMRetirement {
		for _, target := range plan.Targets {
			if target.Run.ID != "" && (actual[target.Box] != nil || !inventory.Runtime[target.Box]) {
				replacements = append(replacements, cfgs[target.Box])
			}
		}
	}
	preview := func(cfg *agentbox.Config) error {
		next, err := agentbox.ChatDataUpgradeConfig(cfg)
		if err != nil {
			return err
		}
		policy, err := agentbox.ComposeChatDataUpgradePolicy(next)
		if err != nil {
			return err
		}
		return preflightChatDataReplacement(ctx, client, next, policy)
	}
	return applyChatDataUpgrade(ctx, client, replacements, scope.intent(""), preview, func() error {
		for _, target := range plan.Targets {
			if request.RecordVMRetirement {
				if err := retirements.Record(plan.retirement(target)); err != nil {
					return fmt.Errorf("record VM retirement for box %s: %w", target.Box, err)
				}
				continue
			}
			details, cfg := actual[target.Box], cfgs[target.Box]
			if details == nil && inventory.Runtime[target.Box] {
				continue // already replaced and verified
			}
			if err := migrateOneChatDataBox(ctx, client, store, room, members[target.Box], plan, target, cfg, details, retirements, notice); err != nil {
				var start *agentSessionStartError
				var folder *container.FolderError
				if errors.As(err, &start) || errors.As(err, &folder) {
					reason := err.Error()
					if folder != nil {
						reason += fmt.Sprintf("\n  Then run: yoloctl box start %s --space %s", target.Box, space)
					}
					*notStarted = append(*notStarted, chatAgentNotStarted{Box: target.Box, Reason: reason, Folder: folder != nil})
					continue
				}
				return fmt.Errorf("migrate chat data for box %s: %w", target.Box, err)
			}
		}
		return nil
	})
}

func applyChatDataUpgrade(ctx context.Context, client *container.Client, replacements []*agentbox.Config, intent controller.EffectIntent, preview func(*agentbox.Config) error, migrate func() error) error {
	if state, _ := ctx.Value(warmKey{}).(*imageWarmState); state != nil && state.enabled {
		for _, cfg := range replacements {
			if err := state.checkBoxBeforeEffects(defaultCreationContext(ctx, cfg), client, cfg, true, agentbox.RuntimeFeatures); err != nil && !errors.As(err, new(*container.FolderError)) {
				return fmt.Errorf("prepare replacement for %s: %w", cfg.Name, err)
			}
		}
	}
	if err := controller.BeginScopedEffects(ctx, intent); err != nil {
		return err
	}
	if preview != nil {
		for _, cfg := range replacements {
			if err := preview(cfg); err != nil {
				return fmt.Errorf("qualify replacement for %s: %w", cfg.Name, err)
			}
		}
	}
	return migrate()
}

func checkChatDataUpgradeRuntime(target chatDataUpgradeTarget, details *container.Details) error {
	if details == nil || target.Retired || details.Running != target.Running || container.RunOf(details) != target.Run ||
		!details.Running && !agentbox.NativeTaskInactive(details) {
		return fmt.Errorf("box %s runtime changed since migration consent", target.Box)
	}
	return nil
}

func checkMissingChatDataUpgradeRuntime(plan chatDataUpgradePlan, target chatDataUpgradeTarget, retirements managedchat.UpgradeRetirements) error {
	if target.Run.ID != "" && (!target.Retired || !plan.verifiesRetirement(target, retirements.Read(target.BoxID))) {
		return fmt.Errorf("box %s disappeared without verified retirement by the chat data upgrade", target.Box)
	}
	return nil
}

func migrateOneChatDataBox(ctx context.Context, client *container.Client, store managedchat.Store, room *managedchat.Room, member managedchat.Member, plan chatDataUpgradePlan, target chatDataUpgradeTarget, cfg *agentbox.Config, old *container.Details, retirements managedchat.UpgradeRetirements, notice io.Writer) error {
	lock, err := lockSessionBoxFn(cfg.Space, cfg.Name)
	if err != nil {
		return err
	}
	defer lock.Release()
	sessionCtx := ctx
	blocked := blocksModelLaunch(cfg, storedModelNotice(cfg))
	startAgent := target.Running && cfg.HasAgent() && !blocked
	startWorkload := target.Workload && len(cfg.SessionCommand) > 0
	if startAgent || startWorkload {
		// Reconcile records its new run here. The session start must use
		// the same record so it cannot start the replacement again after a stop.
		sessionCtx, err = prepareSessionLaunch(container.WithExpectedRuns(ctx), cfg.Space, cfg.Name, true)
		if err != nil {
			return err
		}
	}
	if target.Run.ID != "" {
		noticeIgnoredWorkdirSource(ctx, cfg)
		if err := agentbox.EnsureRoleSelected(cfg); err != nil {
			return err
		}
	}
	if old != nil {
		current, err := client.Inspect(ctx, cfg.Name)
		if err != nil {
			return err
		}
		if err := checkChatDataUpgradeRuntime(target, current); err != nil {
			return fmt.Errorf("%w; run yoloctl space upgrade %s again to review the current targets", err, cfg.Space)
		}
		// A retry reads the saved consent, which would start an ended command
		// again. Refuse while the old container can still be reviewed.
		if startWorkload && !holderUnitActiveFn(ctx, client, cfg.Name) {
			return fmt.Errorf("box %s runtime changed since migration consent; run yoloctl space upgrade %s again to review the current targets", cfg.Name, cfg.Space)
		}
		if err := retireChatDataUpgradeRun(ctx, client, cfg, current, notice); err != nil {
			return err
		}
	}
	// The initial complete inventory proved absence or the exact old
	// container has just been removed. Recheck before exposing new files.
	if observed, err := client.Inspect(ctx, cfg.Name); !isContainerGone(err) || observed != nil {
		if err != nil {
			return fmt.Errorf("verify retirement before moving the legacy projection: %w", err)
		}
		return errors.New("a container still occupies the migrating box name")
	}
	if err := verifyChatDataUpgradeStorage(ctx); err != nil {
		return err
	}
	if old != nil {
		if err := retirements.Record(plan.retirement(target)); err != nil {
			return err
		}
	}
	if err := store.VerifyLegacyFolderMoves(room, member, target.ChatFolders); err != nil {
		return err
	}
	ctx = agentbox.WithChatFolderPreservation(ctx, plan.Disk, cfg.Name, target.ChatFolders)
	applier := agentbox.LiveApplier{Client: client, VerifyStorage: verifyChatDataUpgradeStorage}
	if err := applier.PreserveApprovedChatFolders(ctx, cfg); err != nil {
		return err
	}
	if err := noteMovedInvite(store, member.ID); err != nil {
		return err
	}
	if err := store.MoveLegacyProjection(room, member); err != nil {
		return err
	}
	if target.Run.ID == "" {
		return retirements.Forget(target.BoxID)
	}
	if !target.Running || blocked {
		sessionCtx = agentbox.WithStoppedCreation(sessionCtx)
	}
	result, err := reconcileManaged(sessionCtx, lock, client, cfg, notice)
	if err != nil || !startAgent && !startWorkload || (!result.ContainerCreated && !result.ContainerRecreated) {
		return err
	}
	lock.Release()
	if startWorkload {
		return startRestartedWorkload(sessionCtx, client, cfg.Space, cfg.Name, notice)
	}
	return startDetachedAgent(sessionCtx, cfg, notice, true, false, true, sessionStartOptions{})
}

func retireChatDataRuntime(ctx context.Context, client *container.Client, cfg *agentbox.Config, old *container.Details, notice io.Writer) error {
	ctx = container.WithExpectedRuns(ctx)
	if old.Running {
		container.ExpectedRunsFrom(ctx).ExpectIfUnset(cfg.Name, container.RunOf(old))
	}
	applier := agentbox.LiveApplier{Client: client, VerifyStorage: controller.VerifyRuntimeStorage}
	removal, native, err := applier.PrepareNativeContainerRemoval(ctx, cfg.Name, false)
	if err != nil {
		return agentbox.DescribeBoxRemovalAdmission(err)
	}
	if native {
		if removal == nil {
			return errors.New("native migration lacks prepared container removal")
		}
		if removal.ContainerID() != old.ID {
			return errors.Join(errors.New("legacy runtime changed before migration retirement"), removal.Close())
		}
		prefix := func(ctx context.Context) error {
			m := managedApplier{client: client}
			if err := m.endNativeReplacementSession(ctx, cfg); err != nil {
				return err
			}
			return agentbox.WithdrawNativeForwards(ctx, client, cfg.Name)
		}
		return completeNativeReplacement(ctx, removal, prefix, func(context.Context) error { return nil })
	}
	if err := stopAgentboxRuntime(ctx, client, cfg.Space, cfg.Name, notice); err != nil {
		return err
	}
	current, err := client.Inspect(ctx, cfg.Name)
	if err != nil {
		return err
	}
	if current == nil || current.ID != old.ID || current.Running {
		return errors.New("legacy runtime changed before migration retirement")
	}
	return client.RemoveContainerID(ctx, old.ID)
}
