package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// correctiveBoxEdit is scoped to the locked raw host editor. It accepts a
// strictly decoded replacement for an invalid original without applying its
// runtime effects or changing its declaration identity.
func correctiveBoxEdit(ctx context.Context, space, name string, original []byte, previous, cfg *agentbox.Config, parseErr error) (bool, error) {
	if !currentControllerPrincipal(ctx).Admin() {
		return false, nil
	}
	collision, err := upgradeCollidingFeature()
	if err != nil {
		return false, err
	}
	if collision == "" && parseErr == nil && validateUpgradeDeclarationSettings(ctx, previous) == nil {
		return false, nil
	}
	if teamBoxPreview(ctx) {
		return true, writeTeamBoxPreview(ctx, cfg, false)
	}
	identity, err := agentbox.ReadUpgradeIdentity(original, space, name)
	if err != nil {
		path, _ := layout.BoxPath(space, name)
		return true, agentbox.UpgradeIdentityRepair(space, name, path, err)
	}
	if err := checkUpgradeReplacementIdentity(identity, cfg); err != nil {
		return true, err
	}
	if collision != "" {
		declared, err := agentbox.ReadCorrectiveFeatures(original)
		if err != nil || !slices.Contains(declared, "yolo.team") {
			return true, upgradeFeatureRepair(space, &features.UserFileError{Path: collision, BuiltIn: boxskills.TeamFeature})
		}
		if slices.Contains(cfg.Features, "yolo.team") {
			return true, upgradeFeatureRepair(space, &features.UserFileError{Path: collision, BuiltIn: boxskills.TeamFeature})
		}
		// Only the worker's private catalog snapshot is changed. The revision
		// checked by the dispatcher included the original colliding catalog.
		native := spaceenv.Current()
		if native == nil || spaceenv.CatalogDirectory() == native.CatalogDir {
			return true, errors.New("corrective edit requires a private catalog snapshot")
		}
		if err := os.Remove(collision); err != nil {
			return true, err
		}
		names, err := agentbox.EffectiveFeaturesStrict(cfg)
		if err != nil {
			return true, err
		}
		if slices.Contains(names, "yolo.team") {
			return true, errors.New("corrective edit must remove the custom yolo.team reference from the box and its profile")
		}
	}

	if cfg.HasRealAccount() {
		release, err := lockBoxAccount(space, cfg.Account)
		if err != nil {
			return true, err
		}
		defer release()
		if err := ensureAccountSelectableLocked(space, cfg.Account); err != nil {
			return true, err
		}
	}
	if previous == nil {
		// Preserve readable current role data even when a different setting
		// made the original declaration incompatible. A new selection ignores
		// supplied role_text and reads the box's actual role source.
		previous, _ = agentbox.ReadCorrectiveRole(original)
	}
	if err := agentbox.SelectEditedRole(previous, cfg); err != nil {
		return true, asUserError(err)
	}
	if err := validateUpgradeDeclaration(ctx, cfg); err != nil {
		return true, err
	}
	data, err := strictyaml.Marshal(cfg)
	if err != nil {
		return true, err
	}
	strict, err := agentbox.ParseManifest(data)
	if err != nil {
		return true, err
	}
	if err := checkUpgradeReplacementIdentity(identity, strict); err != nil {
		return true, err
	}
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return true, err
	}
	var scope footprint
	scope.write(boxResource(name))
	scope.readAccount(cfg.Account)
	if err := controller.BeginScopedEffects(ctx, scope.intent("")); err != nil {
		return true, err
	}
	if old, err := agentbox.ReadCorrectiveWorkdir(original); err == nil {
		noticeIgnoredWorkdirSource(ctx, old)
	}
	if err := publishUpgradedDeclaration(path, original, data); err != nil {
		return true, err
	}
	return true, nil
}

func upgradeCollidingFeature() (string, error) {
	dir, err := layout.FeaturesDir()
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() && entry.Name() == "yolo.team.yaml" {
			return filepath.Join(dir, entry.Name()), nil
		}
	}
	return "", nil
}
