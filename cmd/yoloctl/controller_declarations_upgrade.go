package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const upgradeDeclarationsMethod = "box.declarations.upgrade"
const addTeamUpgradeFlag = "add-team"

type upgradedDeclaration struct {
	Name, ID        string
	AddedTeam       bool
	DroppedFeatures []string
	UnknownSettings bool
	ModelNotice     string
	IgnoredWorkdir  string // the other folder a rewritten ephemeral box named
	Kept            string
}

type declarationUpgradeResult struct {
	Boxes []upgradedDeclaration
}

var acquireUpgradeSpace = spacelock.Acquire
var verifyUpgradeDeclarationStorage = controller.VerifyRuntimeStorage
var writeUpgradedDeclaration = manifestio.Write

// The host-only worker changes declarations; it never prepares a container,
// enrolls a member or refreshes an installed prompt.
func runControllerDeclarationUpgrade(ctx context.Context, req controller.Request, out, notice io.Writer) (result error) {
	values := req.Flags[addTeamUpgradeFlag]
	if !currentControllerPrincipal(ctx).Admin() || len(req.Args) != 0 || len(req.Flags) != 1 || len(values) != 1 || (values[0] != "true" && values[0] != "false") || len(req.Payload) != 0 || req.View || req.Terminal || req.Session != nil {
		return errors.New("declaration upgrade requires the host space upgrade")
	}
	unlock, err := acquireUpgradeSpace(ctx, req.Space, true)
	if err != nil {
		return err
	}
	defer unlock()
	defer completeBeforeUnlock(ctx, &result, nil)
	if err := verifyUpgradeDeclarationStorage(ctx); err != nil {
		return err
	}
	userFeatures, err := loadUpgradeFeatures(req.Space)
	if err != nil {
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
	var server managedchat.Box
	if room != nil {
		move, err := readChatMigration(store, room)
		if err != nil {
			return err
		}
		if room.Backend == "" || move != nil {
			server = room.Server
		}
	}
	names, err := agentbox.ListNames(req.Space)
	if err != nil {
		return err
	}
	var scope footprint
	for _, name := range names {
		scope.write(boxResource(name))
	}
	admit := func() error { return controller.BeginScopedEffects(ctx, scope.intent("")) }
	var reply declarationUpgradeResult
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		lock, err := lockSessionBoxFn(req.Space, name)
		if err != nil {
			return err
		}
		row, err := upgradeOneDeclaration(ctx, req.Space, name, server, userFeatures, values[0] == "true", admit)
		lock.Release()
		if err != nil {
			return err
		}
		if row.ModelNotice != "" || row.IgnoredWorkdir != "" || row.Kept != "" || row.AddedTeam || len(row.DroppedFeatures) > 0 || row.UnknownSettings {
			reply.Boxes = append(reply.Boxes, row)
			if err := reportDeclarationUpgrade(notice, row); err != nil {
				return &controller.EffectsUncertain{Cause: fmt.Errorf("report declaration upgrade: %w", err)}
			}
		}
	}
	return json.NewEncoder(out).Encode(reply)
}

func upgradeOneDeclaration(ctx context.Context, space, name string, server managedchat.Box, userFeatures map[string]features.Feature, addTeam bool, admit func() error) (upgradedDeclaration, error) {
	row := upgradedDeclaration{Name: name}
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return row, err
	}
	raw, err := manifestio.Read(path)
	if err != nil {
		row.Kept = fmt.Sprintf("Box %s has an unreadable declaration in %s (%v). Restore its original declaration and matching data from a known-good backup of this space before running yoloctl space upgrade %s.", name, path, err, space)
		return row, nil
	}
	identity, err := agentbox.UpgradeManifestIdentity(raw, space, name)
	if err != nil {
		row.Kept = agentbox.UpgradeIdentityRepair(space, name, path, err).Error()
		return row, nil
	}
	row.ID = identity.ID
	if server.Name == name && server.ID == identity.ID {
		return row, nil
	}
	repair := func(cfg *agentbox.Config, cause error, team bool) string {
		remedy := upgradeDeclarationRepair(space, name, cfg, cause, team)
		if !agentbox.IsSchemaOne(raw) {
			return remedy
		}
		if team || agentbox.UpgradeCodexMaskingTarget(cfg, cause) != "" {
			return remedy + " " + agentbox.ErrSchemaOne.Error()
		}
		return fmt.Sprintf("Kept the declaration for box %s (%v). Run yoloctl box edit %s --space %s on the host. Set schema_version to 2, replace agent_session.resume with agent_session.default if present, map last to keep, never to new and manual to unmanaged, and correct the reported settings. Then run yoloctl space upgrade %s again.", name, cause, name, space, space)
	}
	projection, err := agentbox.ProjectUpgradeManifest(raw, userFeatures, addTeam)
	if err != nil {
		row.Kept = repair(nil, err, addTeam && agentbox.DeclaredTeamUpgradeDue(raw))
		return row, nil
	}
	cfg := projection.Config
	if err := validateAgentSessionPolicy(cfg); err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	row.ModelNotice = storedModelNotice(cfg)
	if !projection.Changed {
		return row, nil
	}
	if err := cfg.Validate(); err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	if err := validateTriggerActions(cfg, triggerRecipeCatalog, nil); err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	data, err := strictyaml.Marshal(cfg)
	if err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	strict, err := agentbox.ParseManifest(data)
	if err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	if err := checkUpgradeReplacementIdentity(identity, strict); err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	// Hold the referenced account through validation and publication, as an
	// ordinary manifest save does.
	if strict.HasRealAccount() {
		release, err := lockBoxAccount(space, strict.Account)
		if err != nil {
			return row, err
		}
		defer release()
		if err := ensureAccountSelectableLocked(space, strict.Account); err != nil {
			row.Kept = repair(cfg, err, projection.AddedTeam)
			return row, nil
		}
	}
	if err := validateUpgradeDeclaration(ctx, strict); err != nil {
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	if err := admit(); err != nil {
		return row, err
	}
	if err := publishUpgradedDeclaration(path, raw, data); err != nil {
		if workerEffectsUncertain(err) {
			return row, err
		}
		row.Kept = repair(cfg, err, projection.AddedTeam)
		return row, nil
	}
	row.AddedTeam = projection.AddedTeam
	row.DroppedFeatures = projection.DroppedFeatures
	row.UnknownSettings = projection.UnknownSettings && !row.AddedTeam && len(row.DroppedFeatures) == 0
	row.IgnoredWorkdir = cfg.IgnoredWorkdirSource()
	return row, nil
}

// checkUpgradeReplacementIdentity lets no agent change except the removed Gemini.
func checkUpgradeReplacementIdentity(identity agentbox.UpgradeIdentity, cfg *agentbox.Config) error {
	if identity.Name != cfg.Name || identity.Space != cfg.Space || identity.ID != cfg.ID || identity.Agent != cfg.Agent && !usesRemovedGemini(identity.Agent) {
		return errors.New("corrective edit cannot change the box identity or agent")
	}
	return nil
}

func publishUpgradedDeclaration(path string, original, data []byte) error {
	current, err := manifestio.Read(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(current, original) {
		return errors.New("box declaration changed before publication")
	}
	err = writeUpgradedDeclaration(path, data, 0644)
	var committed *atomicfile.CommitError
	if errors.As(err, &committed) {
		return &controller.EffectsUncertain{Cause: err}
	}
	if err != nil {
		return err
	}
	// The candidate was strictly decoded before publication. Verify those
	// same bytes under the lock before reporting the replacement.
	saved, err := manifestio.Read(path)
	if err != nil {
		return &controller.EffectsUncertain{Cause: err}
	}
	if !bytes.Equal(saved, data) {
		return &controller.EffectsUncertain{Cause: errors.New("box declaration changed after publication")}
	}
	return nil
}

// Validation is the existing offline policy and image path, with the saved
// OCI locks and declaration-level chat checks. Allocation is a separate
// explicitly approved action later in upgrade.
func validateUpgradeDeclarationSettings(ctx context.Context, cfg *agentbox.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := cfg.ValidateSecretInjection(); err != nil {
		return err
	}
	if err := validateTriggerActions(cfg, triggerRecipeCatalog, nil); err != nil {
		return err
	}
	if err := agentbox.ValidateMounts(cfg); err != nil {
		return err
	}
	if err := agentbox.ValidateTmpfsTarget(cfg, managedStateDest(cfg)); err != nil {
		return err
	}
	if err := agentbox.ValidateDataMountDeclaration(cfg); err != nil {
		return err
	}
	if err := validateUpgradeMembershipIdentity(cfg); err != nil {
		return err
	}
	if err := agentbox.ValidateChatDeclaration(cfg); err != nil {
		return err
	}
	if _, err := cfg.FeaturePlan(); err != nil {
		return err
	}
	if _, err := agentbox.ComposePolicy(cfg); err != nil {
		return err
	}
	if _, _, err := agentbox.ResolvedImage(cfg); err != nil {
		return err
	}
	if err := validateAgentSessionPolicy(cfg); err != nil {
		return err
	}
	return nil
}

func validateUpgradeMembershipIdentity(cfg *agentbox.Config) error {
	if !spaceenv.Native() {
		return nil
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	room, err := store.ReadManifestSnapshot()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, member := range room.Members {
		if !member.Revoked && member.Name == cfg.Name && member.BoxID != cfg.ID {
			return upgradeMemberIdentityRepair(cfg.Space, cfg.Name)
		}
	}
	return nil
}

func validateUpgradeDeclaration(ctx context.Context, cfg *agentbox.Config) error {
	if err := validateUpgradeDeclarationSettings(ctx, cfg); err != nil {
		return err
	}
	// Do not change the stored mounts when checking the currently granted paths.
	check := *cfg
	check.Mounts = slices.Clone(cfg.Mounts)
	if _, err := canonicalizeUserMountSources(&check); err != nil {
		return err
	}
	if err := rejectAccountRootBinds(&check); err != nil {
		return err
	}
	if mounts := agentboxHostMounts(&check); len(mounts) > 0 {
		grants, err := effectiveSpaceConfig(cfg.Space)
		if err != nil {
			return err
		}
		for _, mount := range mounts {
			if err := ensureBindGranted(ctx, cfg.Space, grants, mount.Path, mount.Writable, bindLabel(cfg, mount.Path)); err != nil {
				return err
			}
		}
	}
	return nil
}

func upgradeDeclarationRepair(space, name string, cfg *agentbox.Config, cause error, addTeam bool) string {
	var identity *agentbox.UpgradeIdentityFailure
	if errors.As(cause, &identity) {
		return cause.Error()
	}
	addition := ""
	if addTeam {
		addition = ", add yolo.team to features"
	}
	if target := agentbox.UpgradeCodexMaskingTarget(cfg, cause); target != "" {
		return fmt.Sprintf("Box %s declaration kept (%v). Run yoloctl box edit %s --space %s to remove the mount at %s and the unknown settings%s, then run yoloctl space upgrade %s again.", name, cause, name, space, target, addition, space)
	}
	return fmt.Sprintf("Box %s declaration kept (%v). Run yoloctl box edit %s --space %s to correct the retained settings%s, then run yoloctl space upgrade %s again.", name, cause, name, space, addition, space)
}

func reportDeclarationUpgrade(out io.Writer, row upgradedDeclaration) error {
	if row.Kept != "" {
		_, err := fmt.Fprintln(out, row.Kept)
		return err
	}
	if row.ModelNotice != "" {
		if _, err := fmt.Fprintln(out, row.ModelNotice); err != nil {
			return err
		}
	}
	if row.IgnoredWorkdir != "" {
		if _, err := fmt.Fprintln(out, ignoredWorkdirSourceText(row.Name, row.IgnoredWorkdir)); err != nil {
			return err
		}
	}
	if row.AddedTeam {
		if _, err := fmt.Fprintf(out, "Box %s now declares yolo.team.\n", row.Name); err != nil {
			return err
		}
	}
	for _, name := range row.DroppedFeatures {
		if _, err := fmt.Fprintf(out, "Removed unknown feature %s from box %s.\n", name, row.Name); err != nil {
			return err
		}
	}
	if row.UnknownSettings {
		_, err := fmt.Fprintf(out, "Removed unknown settings from box %s.\n", row.Name)
		return err
	}
	return nil
}

func (r declarationUpgradeResult) kept() map[string]upgradedDeclaration {
	kept := map[string]upgradedDeclaration{}
	for _, row := range r.Boxes {
		if row.Kept != "" {
			kept[row.Name] = row
		}
	}
	return kept
}

func (r declarationUpgradeResult) failure() error {
	var names []string
	for _, row := range r.Boxes {
		if row.Kept != "" {
			names = append(names, row.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("declarations kept for %s; correct the reported settings and repeat upgrade", strings.Join(names, ", "))
}
