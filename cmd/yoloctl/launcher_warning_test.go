package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/spf13/cobra"
)

// Directive 56: each one-box command prints the warning once, whatever its
// result; recreate and destroy print none; an unreadable box prints nothing.
func TestStartModeWarningOncePerOneBoxCommand(t *testing.T) {
	previousActive, previousFor := startModeWarningsActive, startModeWarningForFn
	t.Cleanup(func() { startModeWarningsActive, startModeWarningForFn = previousActive, previousFor })
	startModeWarningsActive = func() bool { return true }
	message := "box coder was created before this version; recreate it (yoloctl box recreate coder --space work): data stored only inside the container is lost"
	readable := true
	startModeWarningForFn = func(*cobra.Command, string) string {
		if !readable {
			return ""
		}
		return message
	}
	failure := errors.New("start failed: something")
	build := func(sub string, run func(*cobra.Command) error) *cobra.Command {
		root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
		box := &cobra.Command{Use: "box"}
		cmd := &cobra.Command{Use: sub, RunE: func(cmd *cobra.Command, _ []string) error { return run(cmd) }}
		cmd.Flags().String("space", "work", "")
		box.AddCommand(cmd)
		root.AddCommand(box)
		registerStartModeWarnings(root)
		return root
	}
	for _, tc := range []struct {
		sub      string
		run      func(*cobra.Command) error
		readable bool
		want     int
		err      error
	}{
		{"start", func(*cobra.Command) error { return nil }, true, 1, nil},
		{"stop", func(*cobra.Command) error { return failure }, true, 1, failure},
		// The session start already warned through the same marker.
		{"attach", func(cmd *cobra.Command) error { warnStartModeOnce(cmd.Context(), message); return nil }, true, 1, nil},
		{"recreate", func(*cobra.Command) error { return nil }, true, 0, nil},
		{"destroy", func(*cobra.Command) error { return nil }, true, 0, nil},
		{"exec", func(*cobra.Command) error { return nil }, false, 0, nil},
	} {
		var out strings.Builder
		restore := bindCLITestLogger(t, &out)
		readable = tc.readable
		root := build(tc.sub, tc.run)
		root.SetArgs([]string{"box", tc.sub, "coder", "--space", "work"})
		err := root.ExecuteContext(t.Context())
		restore()
		if !errors.Is(err, tc.err) || strings.Count(out.String(), "created before this version") != tc.want {
			t.Fatalf("%s: err %v, output:\n%s", tc.sub, err, out.String())
		}
	}
}

// A pass that only asks for a preparation gives no advice: the next pass may
// replace the container. The last pass, or a preparation that fails for good,
// prints the warning once.
func TestStartModeWarningWaitsForTheLastPass(t *testing.T) {
	active, warning, probe := startModeWarningsActive, startModeWarningForFn, probeNpmLatest
	t.Cleanup(func() { startModeWarningsActive, startModeWarningForFn, probeNpmLatest = active, warning, probe })
	startModeWarningsActive = func() bool { return true }
	probeNpmLatest = func(context.Context, string) (*agentLatestInfo, error) { return &agentLatestInfo{}, nil }
	image := &imageWarmNeeded{prepared: agentboximage.PreparedContext{
		DesiredRef: "local/fixture:one", BaseRef: "ubuntu:24.04",
		Recipe: imagejob.Recipe{Builder: "fixture/1", Dockerfile: []byte("FROM ubuntu:24.04\n")},
	}}
	npm := &npmProbeNeeded{key: "fixture", profile: agentprofile.Profile{NpmPackage: "fixture"}}
	refused := errors.New("image build failed")
	for _, tc := range []struct {
		name     string
		passes   []error
		replaced bool  // the last pass replaces the container
		prepare  error // the image preparation fails for good
		want     int
	}{
		{"replaced after an image", []error{image, nil}, true, nil, 0},
		{"replaced after both preparations", []error{npm, image, nil}, true, nil, 0},
		{"kept after an image", []error{image, nil}, false, nil, 1},
		{"kept after an npm version", []error{npm, nil}, false, nil, 1},
		{"last pass fails", []error{image, errors.New("start failed")}, false, nil, 1},
		{"preparation fails", []error{image}, false, refused, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			t.Cleanup(bindCLITestLogger(t, &out))
			old, pass := true, 0
			startModeWarningForFn = func(*cobra.Command, string) string {
				if !old {
					return ""
				}
				return agentbox.RecreateWarning("work", "coder")
			}
			state := &imageWarmState{enabled: true, entries: map[string]warmImage{}, call: func(_ context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
				switch r.Action {
				case "resolve":
					return controller.ImageReply{Digest: "sha256:" + strings.Repeat("b", 64), Platform: "linux/amd64"}, nil
				case "acquire":
					return controller.ImageReply{Pin: controller.PinnedImage{JobID: "fixture", Digest: "sha256:" + strings.Repeat("c", 64)}}, tc.prepare
				}
				return controller.ImageReply{}, nil
			}}
			err := runPreparedControllerWorker(t.Context(), controller.WorkerInput{}, state, func(ctx context.Context, _ controller.WorkerInput) error {
				root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
				box := &cobra.Command{Use: "box"}
				box.AddCommand(&cobra.Command{Use: "reconcile", RunE: func(*cobra.Command, []string) error {
					result := tc.passes[pass]
					pass++
					if pass == len(tc.passes) && tc.replaced {
						old = false
					}
					return result
				}})
				root.AddCommand(box)
				registerStartModeWarnings(root)
				root.SetArgs([]string{"box", "reconcile", "coder"})
				return root.ExecuteContext(ctx)
			})
			want := tc.passes[len(tc.passes)-1]
			if tc.prepare != nil {
				want = tc.prepare
			}
			if pass != len(tc.passes) || !errors.Is(err, want) {
				t.Fatalf("%d passes, error %v, want %v", pass, err, want)
			}
			if got := strings.Count(out.String(), "created before this version"); got != tc.want {
				t.Fatalf("%d warnings, want %d:\n%s", got, tc.want, out.String())
			}
		})
	}
}
