package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"

	"github.com/containerd/platforms"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/sshtransport"
	"golang.org/x/crypto/ssh"
)

const codexCaptureScript = `
set -eu
state="$(mktemp -d /tmp/yoloctl-codex-models.XXXXXX)"
trap 'rm -r -- "$state"' EXIT
cd "$state"
cat -- "$1"
printf '\n'
env -i HOME="$state" CODEX_HOME="$state" PATH="$3" "$2" debug models --bundled </dev/null
`

func installCodexWithCatalog(ctx context.Context, c *container.Client, target, name string) error {
	if !spaceenv.Native() {
		return npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.CodexPackage)
	}
	cfg, err := agentbox.Load(c.Env(), name)
	if errors.Is(err, fs.ErrNotExist) {
		return npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.CodexPackage)
	}
	if err != nil {
		return err
	}
	details, err := c.Inspect(ctx, name)
	if err != nil {
		return err
	}
	run := container.RunOf(details)
	if !details.Running || run.ID != target || run.StartedAt == "" {
		return &container.StoppedDuringOperation{Box: name, Next: "updating Codex and its model catalog"}
	}
	if err := container.ExpectedRunsFrom(ctx).Check(name, details, "updating Codex and its model catalog"); err != nil {
		return err
	}
	if !slices.Contains(details.Env, agentnpm.CodexRequirementsEnv+"=1") {
		return npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.CodexPackage)
	}
	state, err := codexProjectionForUpdate(cfg, details)
	if err != nil {
		return err
	}
	update := codexUpdateSteps{
		fingerprint: func() (string, error) { return codexInstallFingerprint(ctx, c, target) },
		verify:      func() error { return verifyCodexCatalogRun(ctx, c, name, run) },
		install:     func() error { return npmInstallGlobalAtLatest(ctx, c, target, name, agentnpm.CodexPackage) },
		capture:     func() (*modelcatalog.Catalog, error) { return captureInstalledCodexCatalog(ctx, c, name, run) },
		publish:     func(table *modelcatalog.Catalog) error { return cfg.PublishCodexUpdate(*state, target, table) },
		restore: func() {
			if err := cfg.RepublishCodexProjection(*state); err != nil {
				cliWarn(logging.Box, "Could not restore the Codex requirements for %s: %v", name, err)
			}
		},
	}
	unavailable, err := update.run(ctx)
	if unavailable {
		cliNotice(logging.Box, "Codex updated in %s without a model catalog. Run yoloctl agent update codex --agentbox %s --space %s to retry capture.", name, name, c.Env())
	}
	return err
}

var errCodexProjectionUnavailable = errors.New("could not verify Codex defaults for this container")

// Keep autoupdate's refusal classification while reporting the specific
// remedy unchanged in an explicit update or inspect.
type codexProjectionUnavailableError struct{ error }

func (e codexProjectionUnavailableError) Is(target error) bool {
	return target == errCodexProjectionUnavailable
}

func (e codexProjectionUnavailableError) Unwrap() error { return e.error }

const codexProjectionMountRemedy = "the box's mount settings prevent a Codex requirements projection; change the overlapping mount or use native model arguments"

func codexProjectionRebuild(name, space string) string {
	return fmt.Sprintf("run yoloctl box reconcile %s --space %s --rebuild to rebuild the composed image and recreate the box", name, space)
}

func codexProjectionForUpdate(cfg *agentbox.Config, details *container.Details) (*agentbox.CodexProjection, error) {
	if details.Labels[agentbox.LabelTeamText] == "" {
		return verifiedCodexProjection(cfg, details.ImageID, details.ID)
	}
	state, err := agentbox.ReadCodexTeamProjection(cfg, details)
	if err != nil {
		return nil, codexProjectionUnavailableError{err}
	}
	if state == nil {
		return nil, codexProjectionUnavailableError{cfg.CodexRequirementsVerificationError()}
	}
	return state, nil
}

func verifiedCodexProjection(cfg *agentbox.Config, image, id string) (*agentbox.CodexProjection, error) {
	selected, err := agentbox.CodexProjectionMountSelected(cfg)
	if err != nil {
		return nil, codexProjectionUnavailableError{cfg.CodexRequirementsVerificationError()}
	}
	if !selected {
		return nil, codexProjectionUnavailableError{cfg.CodexRequirementsMountsError()}
	}
	state, err := agentbox.ReadMatchingCodexProjection(cfg, image, id)
	if errors.Is(err, agentbox.ErrCodexRequirementsOccupied) {
		return nil, codexProjectionUnavailableError{cfg.CodexRequirementsOccupiedError()}
	}
	if err != nil || state == nil {
		return nil, codexProjectionUnavailableError{cfg.CodexRequirementsVerificationError()}
	}
	return state, nil
}

type codexUpdateSteps struct {
	fingerprint func() (string, error)
	verify      func() error
	install     func() error
	capture     func() (*modelcatalog.Catalog, error)
	publish     func(*modelcatalog.Catalog) error
	restore     func()
}

func (u codexUpdateSteps) run(ctx context.Context) (catalogUnavailable bool, err error) {
	before, beforeErr := u.fingerprint()
	if err := u.verify(); err != nil {
		return false, err
	}
	if err := u.publish(nil); err != nil {
		return false, err
	}
	if installErr := u.install(); installErr != nil {
		after, err := u.fingerprint()
		if beforeErr == nil && err == nil && before != "" && before == after && u.verify() == nil {
			u.restore()
		}
		return false, installErr
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	table, err := u.capture()
	if cause := ctx.Err(); cause != nil {
		return false, cause
	}
	if runErr := u.verify(); runErr != nil {
		return false, runErr
	}
	if err != nil {
		return true, nil
	}
	return false, u.publish(table)
}

// Verify the npm launcher, package metadata and the native executable that
// the managed npm distribution selects. Unfamiliar layouts cannot prove
// that a failed install preserved the old executable.
const codexFingerprintScript = `
set -eu
launcher="$(readlink -f -- "$2")"
printf '%s\n' "$launcher"
native="$(dirname -- "$1")/node_modules/$3"
if [ ! -f "$native/package.json" ]; then
    native="$4/$3"
fi
binary="$native/vendor/$5/bin/codex"
test -f "$launcher" && test -x "$launcher" || exit 1
test -f "$binary" && test -x "$binary" || exit 1
sha256sum -- "$1" "$launcher" "$native/package.json" "$binary"
`

func codexInstallFingerprint(ctx context.Context, c *container.Client, target string) (string, error) {
	var pkg, triple string
	switch runtime.GOARCH {
	case "amd64":
		pkg, triple = "@openai/codex-linux-x64", "x86_64-unknown-linux-musl"
	case "arm64":
		pkg, triple = "@openai/codex-linux-arm64", "aarch64-unknown-linux-musl"
	default:
		return "", errors.New("unknown Codex npm package layout")
	}
	return c.ShellOutputQuiet(ctx, agentMaintenanceExecArgs(target, "/bin/sh", "-c", codexFingerprintScript, "yoloctl-codex-fingerprint",
		agentnpm.PackageJSON(agentnpm.CodexPackage), agentnpm.Bin+"/codex", pkg, agentnpm.Prefix+"/lib/node_modules", triple)...)
}

func captureInstalledCodexCatalog(ctx context.Context, c *container.Client, name string, run container.Run) (*modelcatalog.Catalog, error) {
	conn, err := dialOperatorSSH(ctx, name)
	if err != nil {
		return nil, err
	}
	client, err := sshtransport.ConnectWithContextDeadline(ctx, conn, &ssh.ClientConfig{
		User: "sandbox", HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		return nil, err
	}
	defer func() { _ = client.Close() }()

	eof, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer func() { _ = eof.Close() }()
	command := remoteCommandString([]string{"/bin/sh", "-c", codexCaptureScript, "yoloctl-codex-models",
		agentnpm.PackageJSON(agentnpm.CodexPackage), agentnpm.Bin + "/codex", container.SystemExecPath})
	var output codexCatalogOutput
	if err := sshtransport.RunClientWithStartGate(ctx, client, command, false, eof, &output, io.Discard, func() error {
		return verifyCodexCatalogRun(ctx, c, name, run)
	}); err != nil {
		return nil, err
	}
	if output.overflow {
		return nil, errors.New("installed Codex catalog exceeded the image metadata limit")
	}
	platform := platforms.Format(platforms.Normalize(platforms.DefaultSpec()))
	return decodeInstalledCodexCatalog(output.buffer.Bytes(), platform)
}

func verifyCodexCatalogRun(ctx context.Context, c *container.Client, name string, run container.Run) error {
	details, err := c.Inspect(ctx, name)
	if err != nil {
		return err
	}
	if !details.Running || !container.SameRun(run, container.RunOf(details)) {
		return &container.StoppedDuringOperation{Box: name, Next: "capturing its Codex catalog"}
	}
	return nil
}

func decodeInstalledCodexCatalog(data []byte, platform string) (*modelcatalog.Catalog, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var manifest, models json.RawMessage
	if err := decoder.Decode(&manifest); err != nil {
		return nil, fmt.Errorf("read installed Codex package metadata: %w", err)
	}
	version, err := modelcatalog.InstalledVersion(manifest)
	if err != nil {
		return nil, err
	}
	if err := decoder.Decode(&models); err != nil {
		return nil, fmt.Errorf("read the installed Codex catalog: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return nil, errors.New("installed Codex capture returned unexpected trailing output")
	}
	return modelcatalog.NormalizeCodex(models, version, platform)
}

// Keep draining the confined command's reply if it exceeds the catalog
// limit. Leaving the SSH stream unread could stall its exit.
type codexCatalogOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (o *codexCatalogOutput) Write(p []byte) (int, error) {
	keep := min(len(p), modelcatalog.ImageMetadataLimit-o.buffer.Len())
	_, _ = o.buffer.Write(p[:keep])
	o.overflow = o.overflow || len(p) > keep
	return len(p), nil
}
