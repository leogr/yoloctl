package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// restartWorkerState is the image state a box.restart worker starts with.
func restartWorkerState(f *nativeWorkerImageFixture) {
	f.state.enabled, f.state.imagesEnabled = true, false
	f.state.call = func(ctx context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
		if r.Action == "check-desired" {
			return controller.ImageReply{}, nil
		}
		return f.call(ctx, r)
	}
}

// A restart creates a box that has no container. Its image is prepared by the
// controller before apply begins, on a base bound to its digest, as box start
// does. The controller's replies here are made up; no registry is asked.
func TestRestartWithoutAContainerPreparesItsImage(t *testing.T) {
	const child = "YOLOCTL_TEST_RESTART_IMAGE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRestartWithoutAContainerPreparesItsImage$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	disk, work := t.TempDir(), t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: work, Writable: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := (&spaceconfig.Config{Name: "work", DefaultAccount: "personal", AccountDiskID: strings.Repeat("a", 32), AccountDiskUUID: "fixture", DefaultWorkdir: work, Mounts: []spaceconfig.Mount{{Source: work, Writable: true}}}).Save(); err != nil {
		t.Fatal(err)
	}
	// The VM has the base image, but neither the container nor the box's image.
	// Every program the command calls is this script; PATH holds nothing else.
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := `#!/bin/sh
name=${0##*/}
printf '%s %s\n' "$name" "$*" >> "$RESTART_IMAGE_CALLS"
case "$name $*" in
  'nerdctl ps '*) ;;
  'nerdctl image inspect '*' yoloctl/agentbox:ubuntu-24.04') ;;
  'nerdctl image inspect '*) echo 'no such image' >&2; exit 1 ;;
  'nerdctl inspect '*|'nerdctl container inspect '*) echo '1 errors: [no such object coder]' >&2; exit 1 ;;
  'nerdctl '*) exit 97 ;;
esac
`
	for _, name := range []string{"nerdctl", "mkdir", "tee", "rm", "test", "chown", "chmod", "systemctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("RESTART_IMAGE_CALLS", calls)
	t.Setenv("PATH", bin)
	oldResolver, oldBase, oldLock, oldEndpoint := newBoxStateResolver, preparedBasePresent, lockSessionBoxFn, agentbox.InspectEndpointBinaryFn
	t.Cleanup(func() {
		newBoxStateResolver, preparedBasePresent, lockSessionBoxFn, agentbox.InspectEndpointBinaryFn = oldResolver, oldBase, oldLock, oldEndpoint
	})
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	preparedBasePresent = func(context.Context, string) (bool, error) { return true, nil }
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	agentbox.InspectEndpointBinaryFn = func(context.Context, *container.Client) (agentbox.EndpointBinary, error) {
		return agentbox.EndpointBinary{SHA256: strings.Repeat("a", 64)}, nil
	}
	for _, tc := range []struct {
		name                string
		privileged, present bool
		// Validations of the prepared image, the last of them by the start.
		// Preparing an image that is present makes one more.
		validations int
	}{{"ordinary", false, false, 2}, {"ordinary, image present", false, true, 3}, {"privileged", true, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(calls, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "coder", Space: "work", Agent: "none", Account: "none", Image: agentboximage.RefAgentbox, Features: []string{"go"}, Privileged: tc.privileged, Workdir: agentbox.NewEphemeralWorkdir()}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			f := newNativeWorkerImageFixture(t)
			f.missing, f.allowBuild = !tc.present, !tc.present
			restartWorkerState(f)
			// A privileged creation publishes the prepared image when it takes
			// it. The test ends there, before any policy or program is written.
			var published []string
			taken := errors.New("creation took the prepared image")
			reply := f.state.call
			f.state.call = func(ctx context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
				if r.Action == "publish" {
					published = append(published, r.Reference)
					return controller.ImageReply{}, taken
				}
				return reply(ctx, r)
			}
			candidates, err := agentbox.RuntimeFeatures(cfg)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := cfg.FeaturePlan()
			if err != nil {
				t.Fatal(err)
			}
			composed, _, _, err := agentboximage.ComposedImageRef(cfg.Image, candidates, plan)
			if err != nil {
				t.Fatal(err)
			}
			// Records and refuses a direct build before it starts anything.
			var builds [][]string
			ctx := container.WithBuildGuard(t.Context(), func(_ context.Context, refs []string) error {
				builds = append(builds, refs)
				return errors.New("direct image build refused")
			})
			passes := 0
			var out bytes.Buffer
			err = runPreparedControllerWorker(ctx, controller.WorkerInput{Request: controller.Request{Method: "box.restart"}}, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
				passes++
				f.executing = true
				defer func() { f.executing = false }()
				cmd := newAgentboxRestartCmd()
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetArgs([]string{"coder", "--space", "work", "--no-attach", "--no-autoupdate"})
				return cmd.ExecuteContext(ctx)
			})
			raw, readErr := os.ReadFile(calls)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(builds) != 0 {
				t.Fatalf("the restart built an image itself: %q, composed image %s: %v\n%s\n%s", builds, composed, err, raw, &out)
			}
			if err == nil || strings.Contains(err.Error(), "after apply began") {
				t.Fatalf("the restart ended before its creation: %v\n%s\n%s", err, raw, &out)
			}
			if passes != 2 || len(f.recipes) != 1 || f.recipes[0].BaseDigest != f.target.Digest {
				t.Fatalf("image preparation: passes=%d recipes=%d actions=%v: %v", passes, len(f.recipes), f.actions, err)
			}
			if f.state.imagesEnabled {
				t.Fatal("the image check stayed on after the restart's first check")
			}
			validated := 0
			for _, action := range f.actions {
				if action == "validate" {
					validated++
				}
			}
			if validated != tc.validations {
				t.Fatalf("validations of the prepared image: %d, want %d: actions=%v: %v", validated, tc.validations, f.actions, err)
			}
			if tc.privileged {
				if !errors.Is(err, taken) || !slices.Equal(published, []string{composed}) {
					t.Fatalf("the creation did not take the prepared image %s: published %q: %v\n%s", composed, published, err, raw)
				}
				return
			}
			// The made-up VM ends the start before any creation.
			if len(published) != 0 {
				t.Fatalf("the start published %q before its creation: %v\n%s", published, err, raw)
			}
		})
	}
}

// A restart that keeps its container does no image work.
func TestRestartOfAnExistingContainerDoesNoImageWork(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(map[bool]string{true: "running", false: "stopped"}[running], func(t *testing.T) {
			ctx, _, started := restartBesideAStop(t)
			stopped := !running
			dir := filepath.Dir(started)
			copyFixture(t, filepath.Join(dir, "same.json"), filepath.Join(dir, "stopped.json"))
			if running {
				copyFixture(t, filepath.Join(dir, "same-running.json"), filepath.Join(dir, "same.json"))
			} else if err := os.WriteFile(filepath.Join(dir, "seen-first"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			oldStop := lifecycleTryNativeStop
			t.Cleanup(func() { lifecycleTryNativeStop = oldStop })
			lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
				copyFixture(t, filepath.Join(dir, "stopped.json"), filepath.Join(dir, "same.json"))
				stopped = true
				return true, nil, nil
			}
			// The list agrees with the inspection: up until the stop, and again
			// after the start.
			fixtureResolver := newBoxStateResolver
			t.Cleanup(func() { newBoxStateResolver = fixtureResolver })
			newBoxStateResolver = func() boxstate.Resolver {
				r := fixtureResolver()
				list := r.ListContainers
				r.ListContainers = func(ctx context.Context, space string) ([]container.Container, error) {
					found, err := list(ctx, space)
					_, startErr := os.Stat(started)
					if !stopped || startErr == nil {
						found = slices.Clone(found)
						for i := range found {
							found[i].Status = "Up"
						}
					}
					return found, err
				}
				return r
			}
			f := newNativeWorkerImageFixture(t)
			restartWorkerState(f)
			passes := 0
			var out bytes.Buffer
			err := runPreparedControllerWorker(ctx, controller.WorkerInput{Request: controller.Request{Method: "box.restart"}}, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
				passes++
				cmd := newAgentboxRestartCmd()
				cmd.SetOut(&out)
				cmd.SetErr(&out)
				cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
				return cmd.ExecuteContext(ctx)
			})
			if _, startErr := os.Stat(started); err != nil || startErr != nil {
				t.Fatalf("restart: %v, started: %v\n%s", err, startErr, &out)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			image := slices.ContainsFunc(strings.Split(string(raw), "\n"), func(line string) bool {
				return strings.Contains(line, "nerdctl image") || strings.Contains(line, "nerdctl build") || strings.Contains(line, "nerdctl pull")
			})
			if passes != 1 || len(f.actions) != 0 || image {
				t.Fatalf("a kept container caused image work: passes=%d actions=%v\n%s", passes, f.actions, raw)
			}
		})
	}
}
