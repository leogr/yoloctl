package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/spf13/cobra"
)

// An unconfirmed `box recreate` (no answer, as without a terminal, or a
// declined prompt) changes nothing and fails as a user error, like the other
// confirmed commands. A confirmed one, by prompt or --force, goes on to the
// recreate work; here an unknown capability stops it at the policy step,
// before any VM work, which proves it passed the confirmation.
func TestBoxRecreateFailsUnlessConfirmed(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := seedSetBox(t, "no.such.capability")
	before := readManifest(t, path)
	run := func(input string, force bool) (string, error) {
		t.Helper()
		var errw bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		cmd.SetIn(strings.NewReader(input))
		cmd.SetErr(&errw)
		err := recreateAgentbox(cmd, "default", "coder", force, true, true, nil)
		return errw.String(), err
	}
	for _, tc := range []struct {
		name, input string
	}{
		{"no answer", ""},
		{"declined", "n\n"},
		{"anything but yes", "maybe\n"},
	} {
		out, err := run(tc.input, false)
		if err == nil || !IsUserError(err) || !strings.Contains(err.Error(), "recreate not confirmed") || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("%s: err %v, want a user error naming --force", tc.name, err)
		}
		if !strings.Contains(out, "continue? [y/N]") {
			t.Fatalf("%s: no prompt: %q", tc.name, out)
		}
		if readManifest(t, path) != before {
			t.Fatalf("%s: the manifest changed", tc.name)
		}
	}
	for _, tc := range []struct {
		name, input string
		force       bool
	}{
		{"accepted", "y\n", false},
		{"accepted in full", "YES\n", false},
		{"forced", "", true},
	} {
		out, err := run(tc.input, tc.force)
		if err == nil || strings.Contains(err.Error(), "not confirmed") || !strings.Contains(err.Error(), "compose policy") {
			t.Fatalf("%s: err %v, want it past the confirmation", tc.name, err)
		}
		if tc.force == strings.Contains(out, "continue? [y/N]") {
			t.Fatalf("%s: prompt shown %v with force %v", tc.name, !tc.force, tc.force)
		}
	}
	if _, err := agentbox.Load("default", "coder"); err != nil {
		t.Fatal(err)
	}
}

// The question of a typed recreate names a privileged launch, unless it
// continues a running one on the current endpoint. A box operator, who may only
// continue one, gets the launch's refusal in place of that question.
func TestBoxRecreateQuestionNamesAPrivilegedLaunch(t *testing.T) {
	const launch = "Starts a privileged box: it runs with access to root in the space VM, which only you can launch.\n"
	for _, tc := range []struct {
		name                          string
		declared, privileged, running bool // the declaration, then the container
		named                         bool
	}{
		{"confined to privileged", true, false, true, true},
		{"stopped privileged launch", true, true, false, true},
		{"running privileged launch", true, true, true, false},
		{"stays confined", false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupExistingStartFixtureFor(t, "same", "none", "none")
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			cfg.Privileged = tc.declared
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			args, labels := sandbox.EntrypointArgs("/workdir", false, "sleep", "infinity"), map[string]string{}
			if tc.privileged {
				args = sandbox.PrivilegedEntrypointArgs("/workdir")
				labels = map[string]string{agentbox.LabelRuntimeMode: "privileged", agentbox.LabelLauncher: boxendpoint.Launcher}
			}
			state := map[string]any{"Status": "exited", "Running": false}
			if tc.running {
				state = map[string]any{"Status": "running", "Running": true, "Pid": 42, "StartedAt": "2026-12-10T00:00:00Z"}
			}
			raw, err := json.Marshal([]any{map[string]any{
				"Id": strings.Repeat("f", 64), "Name": "coder", "Path": args[0], "Args": args[1:], "State": state,
				"Config": map[string]any{"Labels": labels}, "HostConfig": map[string]any{"Privileged": tc.privileged},
				"Mounts": []map[string]any{{"Type": "bind", "Source": boxendpoint.BinaryDir, "Destination": boxendpoint.BinaryDir, "RW": false}},
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(os.Getenv("START_TEST_FIXTURE"), "same.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			var errw bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetIn(strings.NewReader("n\n"))
			cmd.SetErr(&errw)
			if err := recreateAgentbox(cmd, "default", "coder", false, true, true, nil); err == nil || !strings.Contains(err.Error(), "not confirmed") {
				t.Fatal("a declined recreate:", err)
			}
			want := "outside bind mounts is lost.\n"
			if tc.named {
				want += launch
			}
			if !strings.Contains(errw.String(), want+"continue? [y/N]") {
				t.Fatalf("the question:\n%s", errw.String())
			}

			errw.Reset()
			cmd.SetContext(withControllerPrincipal(t.Context(), testOperator))
			cmd.SetIn(strings.NewReader("n\n"))
			err = recreateAgentbox(cmd, "default", "coder", false, true, true, nil)
			var refused *privilegedLaunchError
			if errors.As(err, &refused) != tc.named || err == nil || strings.Contains(errw.String(), "[y/N]") == tc.named || strings.Contains(errw.String(), launch) {
				t.Fatalf("a box operator: %v\n%s", err, errw.String())
			}
		})
	}
}
