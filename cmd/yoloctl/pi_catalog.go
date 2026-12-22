package main

import (
	"context"
	"errors"

	"github.com/containerd/platforms"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func installedPiModels(details *container.Details) (*modelcatalog.Catalog, error) {
	if !spaceenv.Native() || details == nil {
		return nil, nil
	}
	registry, err := agentbox.CodexImageRegistry()
	if err != nil {
		return nil, err
	}
	table, err := registry.Pi(details.ImageID, details.ID, platforms.Format(platforms.Normalize(platforms.DefaultSpec())))
	if err != nil || table == nil {
		return nil, err
	}
	return &table.Catalog, nil
}

var piUpdateRegistry = agentbox.CodexImageRegistry

func installPiWithCatalog(ctx context.Context, c *container.Client, target, name, profile string) error {
	if !spaceenv.Native() {
		return npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.PiPackage)
	}
	registry, err := piUpdateRegistry()
	if err != nil {
		return err
	}
	platform := platforms.Format(platforms.Normalize(platforms.DefaultSpec()))
	details, err := c.Inspect(ctx, name)
	if err != nil {
		return err
	}
	run := container.RunOf(details)
	verify := func(details *container.Details) error {
		if !details.Running || run.ID != target || run.StartedAt == "" || !container.SameRun(run, container.RunOf(details)) {
			return &container.StoppedDuringOperation{Box: name, Next: "updating Pi and its model catalog"}
		}
		return container.ExpectedRunsFrom(ctx).Check(name, details, "updating Pi and its model catalog")
	}
	if err := verify(details); err != nil {
		return err
	}
	// Supersede the old installation before npm can replace any file.
	if err := registry.SavePiUpdate(target, platform, nil); err != nil {
		return err
	}
	installErr := npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.PiPackage)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The other install is still replacing the files. A list read now would
	// stay beside the version it leaves.
	if errors.Is(installErr, errNpmInstallRunning) {
		return installErr
	}
	table, captureErr := modelcatalog.CapturePi(platform, func(paths ...string) ([]byte, error) {
		details, err := c.Inspect(ctx, name)
		if err != nil {
			return nil, err
		}
		if err := verify(details); err != nil {
			return nil, err
		}
		data, err := c.ShellOutputQuiet(ctx, agentMaintenanceExecArgs(target, append([]string{"cat", "--"}, paths...)...)...)
		return []byte(data), err
	})
	if installErr != nil && captureErr != nil {
		return installErr
	}
	details, err = c.Inspect(ctx, name)
	if err != nil {
		return err
	}
	if err = verify(details); err != nil {
		return err
	}
	if captureErr != nil {
		cliNotice(logging.Box, "Pi updated in %s without a model catalog. Run yoloctl agent update %s --agentbox %s --space %s to retry capture.", name, profile, name, c.Env())
	} else if err = registry.SavePiUpdate(target, platform, table); err != nil {
		return err
	}
	return installErr
}
