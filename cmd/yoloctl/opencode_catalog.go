package main

import (
	"context"
	"io"
	"os"

	"github.com/containerd/platforms"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/sshtransport"
	"golang.org/x/crypto/ssh"
)

// Launch and display share the same local-only installation lookup.
func installedOpenCodeModels(details *container.Details) (*modelcatalog.Catalog, error) {
	if !spaceenv.Native() || details == nil {
		return nil, nil
	}
	registry, err := agentbox.CodexImageRegistry()
	if err != nil {
		return nil, err
	}
	return registry.OpenCode(details.ImageID, details.ID, platforms.Format(platforms.Normalize(platforms.DefaultSpec())))
}

func installOpenCodeWithCatalog(ctx context.Context, c *container.Client, target, name string) error {
	// A v1 container can have the same agent label. Do not install a
	// new package into it, even for an explicit forced update.
	if err := guardFreshSessionImage(ctx, c.Env(), name); err != nil {
		return err
	}
	if !spaceenv.Native() {
		return npmInstallGlobalAtLatest(ctx, c, target, name, modelcatalog.OpenCodePackage)
	}
	registry, err := agentbox.CodexImageRegistry()
	if err != nil {
		return err
	}
	platform := platforms.Format(platforms.Normalize(platforms.DefaultSpec()))
	details, err := c.Inspect(ctx, name)
	if err != nil {
		return err
	}
	run := container.RunOf(details)
	check := func(d *container.Details) error {
		const next = "the agent install"
		if !d.Running || run.ID != target || run.StartedAt == "" || !container.SameRun(run, container.RunOf(d)) {
			return &container.StoppedDuringOperation{Box: name, Next: next}
		}
		return container.ExpectedRunsFrom(ctx).Check(name, d, next)
	}
	if err := check(details); err != nil {
		return err
	}
	verify := func() error {
		d, err := c.Inspect(ctx, name)
		if err != nil {
			return err
		}
		return check(d)
	}
	previous, err := registry.OpenCodeCapture(details.ImageID, target, platform)
	if err != nil {
		return err
	}
	if previous != nil {
		if installed, err := fetchInstalledNpmVersion(ctx, c, target, modelcatalog.OpenCodePackage); err != nil || installed != previous.Version {
			previous = nil
		}
	}
	update := openCodeUpdateSteps{
		verify: verify,
		fingerprint: func() (string, error) {
			manifest := agentnpm.PackageJSON(modelcatalog.OpenCodePackage)
			return c.ShellOutputQuiet(ctx, agentMaintenanceExecArgs(target, "sha256sum", "--",
				manifest, agentnpm.Bin+"/opencode", agentnpm.Prefix+"/lib/node_modules/@opencode/cli/bin/opencode.exe")...)
		},
		install: func() error { return npmInstallGlobalAtLatest(ctx, c, target, name, modelcatalog.OpenCodePackage) },
		capture: func() *modelcatalog.OpenCodeCatalog {
			version, err := fetchInstalledNpmVersion(ctx, c, target, modelcatalog.OpenCodePackage)
			if err != nil {
				return nil
			}
			return captureInstalledOpenCodeCatalog(ctx, name, version, platform, verify)
		},
		publish: func(table *modelcatalog.OpenCodeCatalog) error {
			return registry.SaveOpenCodeUpdate(target, platform, table)
		},
	}
	return update.run(ctx, previous)
}

type openCodeUpdateSteps struct {
	verify      func() error
	fingerprint func() (string, error)
	install     func() error
	capture     func() *modelcatalog.OpenCodeCatalog
	publish     func(*modelcatalog.OpenCodeCatalog) error
}

func (u openCodeUpdateSteps) run(ctx context.Context, previous *modelcatalog.OpenCodeCatalog) error {
	var before string
	if previous != nil {
		if digest, err := u.fingerprint(); err == nil {
			before = digest
		}
	}
	if err := u.verify(); err != nil {
		return err
	}
	// A cancellation, crash or partial installation must never expose the
	// original image's list as the new executable's list.
	if err := u.publish(nil); err != nil {
		return err
	}
	installErr := u.install()
	if err := ctx.Err(); err != nil {
		return err
	}
	var next *modelcatalog.OpenCodeCatalog
	if installErr == nil {
		next = u.capture()
	}
	if next == nil && before != "" && ctx.Err() == nil {
		if after, err := u.fingerprint(); err == nil && before == after {
			next = previous
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := u.verify(); err != nil {
		return err
	}
	if next != nil {
		if err := u.publish(next); err != nil {
			return err
		}
	}
	return installErr
}

// The driver executes inside OpenShell as sandbox. Maintenance reads
// package metadata but never starts an agent outside confinement.
func captureInstalledOpenCodeCatalog(ctx context.Context, name, version, platform string, verify func() error) *modelcatalog.OpenCodeCatalog {
	conn, err := dialOperatorSSH(ctx, name)
	if err != nil {
		return nil
	}
	client, err := sshtransport.ConnectWithContextDeadline(ctx, conn, &ssh.ClientConfig{
		User: "sandbox", HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		return nil
	}
	defer func() { _ = client.Close() }()
	eof, err := os.Open(os.DevNull)
	if err != nil {
		return nil
	}
	defer func() { _ = eof.Close() }()
	command := remoteCommandString([]string{"env", "-i", "PATH=" + container.SystemExecPath,
		"/bin/bash", "-c", features.OpenCodeCatalogScript, "yoloctl-opencode-models",
		agentnpm.Bin + "/opencode", agentnpm.PackageJSON(modelcatalog.OpenCodePackage)})
	var output codexCatalogOutput
	if err := sshtransport.RunClientWithStartGate(ctx, client, command, false, eof, &output, io.Discard, verify); err != nil || output.overflow {
		return nil
	}
	table, _ := modelcatalog.DecodeOpenCodeCapture(output.buffer.Bytes(), version, platform)
	return table
}
