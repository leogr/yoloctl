package main

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
)

// The Start dialog says when a box is privileged. Its confirmation launches
// only that: a box made privileged after the dialog was drawn does not start.
func TestManageStartLaunchesOnlyWhatTheDialogShowed(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldRun, oldTargets, oldPresented := runManageStepFn, observeRunTargetsFn, presented
	t.Cleanup(func() { runManageStepFn, observeRunTargetsFn, presented = oldRun, oldTargets, oldPresented })
	for _, tc := range []struct {
		name       string
		shown, now bool // privileged in the dialog, and under the lock
		window     string
	}{
		{"ordinary", false, false, testDisk},
		{"privileged since", false, true, testDisk},
		{"privileged as shown", true, true, testDisk},
		{"no longer privileged", true, false, testDisk},
		{"chat of another space than the window's", false, false, strings.Repeat("f", 32)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) {
				return []runTarget{{Name: "pip", ID: testBoxID, Privileged: tc.now, Reason: runStopped}}, nil
			}
			target := controllerTarget{Space: "work", DiskID: testDisk}
			launched := false
			// The child of the dialog, from its claim to the check under the lock.
			runManageStepFn = func(ctx context.Context, argv, env []string) (string, error) {
				presented = nil
				var request *controller.Present
				for _, kv := range env {
					if value, ok := strings.CutPrefix(kv, presentEnv+"="); ok {
						claim, err := decodePresent(value)
						if err != nil {
							return "", err
						}
						presented = &claim
						request = &controller.Present{Class: claim.Class, DiskID: claim.DiskID, BoxID: claim.BoxID, Warning: claim.Warning}
					}
				}
				if err := checkPresentedCommand(newRootCmd(), argv); err != nil {
					return "", err
				}
				if err := presentRequest(&controller.Request{}, target); err != nil {
					return "", err
				}
				root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
				box := &cobra.Command{Use: "box"}
				start := &cobra.Command{Use: "start", RunE: func(*cobra.Command, []string) error { launched = true; return nil }}
				start.Flags().String("space", "", "")
				start.Flags().Bool("no-attach", false, "")
				box.AddCommand(start)
				root.AddCommand(box)
				registerSpaceOperations(root)
				root.SetArgs(argv)
				if err := root.ExecuteContext(withPresentedRequest(ctx, request)); err != nil {
					return err.Error(), exec.Command("sh", "-c", "exit 1").Run()
				}
				return "", nil
			}
			read := func(context.Context) (*chatui.ManageSnapshot, error) {
				return &chatui.ManageSnapshot{Room: "room-1"}, nil
			}
			step := chatui.ManageStep{Kind: chatui.ManageStart, Box: "pip", BoxID: testBoxID, Privileged: tc.shown}
			msg := manageRun(t.Context(), target, tc.window, read)(step)().(chatui.ManageResultMsg)
			if launched != (tc.shown == tc.now) {
				t.Fatalf("launched %v: %+v", launched, msg)
			}
			if !launched && (msg.State != chatui.ManageRefused || msg.Err == nil || !strings.Contains(msg.Err.Error(), "Nothing was run")) {
				t.Fatalf("the refusal: %+v", msg)
			}
		})
	}
}
