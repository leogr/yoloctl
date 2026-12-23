package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

// An operator may restart a running privileged box, and nothing else may start
// one for it. These run the whole command with the worker's image check, which
// asks the launch guard again after the restart's own stop.
func TestOperatorRestartsARunningPrivilegedBox(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command func() *cobra.Command
		running bool
		allowed bool
	}{
		{"restart of a running box", newAgentboxRestartCmd, true, true},
		{"restart of a stopped box", newAgentboxRestartCmd, false, false},
		{"start of a stopped box", newAgentboxStartCmd, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _, started := restartBesideAStop(t)
			dir := filepath.Dir(started)
			// The fixture's second read already sees the box stopped. Here only
			// the restart's own stop, or nothing, ends the run.
			copyFixture(t, filepath.Join(dir, "same.json"), filepath.Join(dir, "stopped.json"))
			if tc.running {
				copyFixture(t, filepath.Join(dir, "same-running.json"), filepath.Join(dir, "same.json"))
			} else if err := os.WriteFile(filepath.Join(dir, "seen-first"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			stopped := false
			oldStop := lifecycleTryNativeStop
			t.Cleanup(func() { lifecycleTryNativeStop = oldStop })
			lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
				stopped = true
				copyFixture(t, filepath.Join(dir, "stopped.json"), filepath.Join(dir, "same.json"))
				return true, nil, nil
			}
			ctx = withControllerPrincipal(ctx, testOperator)
			ctx = context.WithValue(ctx, warmKey{}, &imageWarmState{enabled: true, call: func(context.Context, controller.ImageRequest) (controller.ImageReply, error) {
				return controller.ImageReply{}, nil
			}})
			cmd := tc.command()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
			err := cmd.ExecuteContext(ctx)
			_, startErr := os.Stat(started)
			if tc.allowed {
				if err != nil || !stopped || startErr != nil {
					t.Fatalf("stopped %t, started %t: %v\n%s", stopped, startErr == nil, err, &out)
				}
				return
			}
			if !errors.As(err, new(*privilegedLaunchError)) || stopped || startErr == nil {
				t.Fatalf("stopped %t, started %t: %v\n%s", stopped, startErr == nil, err, &out)
			}
		})
	}
}
