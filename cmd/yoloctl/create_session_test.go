package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/spf13/cobra"
)

// Create and copy start a new agent box's session even without a terminal:
// the binary is prepared before creation, the detached start follows it, and
// an attach at a terminal stays the one start. Manifest-only creation and an
// agentless box (whose --no-attach still returns early) start nothing.
func TestCreateAndCopyStartTheAgentSession(t *testing.T) {
	for _, command := range []string{"create", "copy"} {
		for _, tc := range []struct {
			name                  string
			args                  []string
			tty                   bool
			attaches, detached    int
			preparations, creates int
		}{
			{name: "no-attach", args: []string{"--no-attach"}, detached: 1, preparations: 1, creates: 1},
			{name: "nonterminal", detached: 1, preparations: 1, creates: 1},
			{name: "terminal attach", tty: true, attaches: 1, preparations: 1, creates: 1},
			{name: "manifest-only", args: []string{"--no-attach", "--manifest-only"}, creates: 1},
			{name: "agentless no-attach", args: []string{"--no-attach", "--agent", "none", "--account", "none"}, creates: 1},
		} {
			t.Run(command+"/"+tc.name, func(t *testing.T) {
				setupAgentStartFixture(t)
				target := "fresh"
				preparations := 0
				swapBinarySeams(t, tc.tty, false, func(context.Context, *container.Client) error {
					preparations++
					return nil
				})
				attaches := 0
				swapAttachSeams(t, tc.tty, func(_ context.Context, _ *container.Client, _, name string, _ io.Writer, _, _ bool) error {
					if name != target {
						t.Fatalf("attached to %s", name)
					}
					attaches++
					return nil
				})
				creates, detached := 0, 0
				oldRunning, oldCreate, oldTail := createSpaceRunningFn, createAgentboxFn, startSessionWithoutAttachFn
				t.Cleanup(func() {
					createSpaceRunningFn, createAgentboxFn, startSessionWithoutAttachFn = oldRunning, oldCreate, oldTail
				})
				createSpaceRunningFn = func(context.Context, string) error { return nil }
				createAgentboxFn = func(_ context.Context, opts agentboxCreateOptions, _ io.Writer, _ *bool) error {
					if preparations != min(tc.preparations, 1) {
						t.Fatalf("creation before session preparation: %d", preparations)
					}
					creates++
					cfg := &agentbox.Config{Name: opts.Name, Space: opts.Space, Agent: opts.Agent, Account: opts.Account, Image: "img:desired",
						Workdir: agentbox.NewEphemeralWorkdir()}
					return cfg.Save()
				}
				startSessionWithoutAttachFn = func(ctx context.Context, _ *container.Client, space, name string, _ io.Writer, noAutoupdate, _ bool, _ sessionStartOptions) error {
					if name != target || ctx.Value(preparedSessionBinaryKey{}) != space || !noAutoupdate {
						t.Fatalf("detached start for %s lost its preparation or update choice", name)
					}
					detached++
					return nil
				}
				var cmd *cobra.Command
				args := []string{"--space", "default", "--no-autoupdate"}
				if command == "create" {
					cmd = newAgentboxCreateCmd()
					args = append([]string{target, "--agent", "codex", "--account", "work"}, args...)
				} else {
					cmd = newAgentboxCopyCmd()
					args = append([]string{"coder", target}, args...)
				}
				args = append(args, tc.args...)
				// A later --agent/--account wins, as on the command line.
				out := runStartCommand(t, cmd, args)
				if out.err != nil || creates != tc.creates || preparations != tc.preparations || detached != tc.detached || attaches != tc.attaches {
					t.Fatalf("creates=%d preparations=%d detached=%d attaches=%d: %v\n%s", creates, preparations, detached, attaches, out.err, out.output)
				}
				if tc.detached == 1 && !strings.Contains(out.output, "attach with: yoloctl box attach "+target) {
					t.Fatalf("detached start did not name the attach command:\n%s", out.output)
				}
			})
		}
	}
}

// The help of every command that now starts the agent after an allocation
// carries the proposed words.
func TestAllocationSessionHelp(t *testing.T) {
	const reconciling = "When this command creates or replaces an agent container, it also requests the agent session without attaching. The agent can use the account, consume quota and run session triggers."
	const creating = "When this command creates an agent container, it tries to start the agent session even without a terminal. The agent can use the account, consume quota and run session triggers."
	const noAttach = "Skip attaching to the box. Still try to start its agent session if needed."
	for _, c := range []*cobra.Command{newAgentboxSetCmd(), newAgentboxEditCmd(), newPortForwardCmd(), newPortUnforwardCmd()} {
		if !strings.Contains(c.Long, reconciling) {
			t.Errorf("%s help does not describe the session request", c.Name())
		}
	}
	unforward := newPortUnforwardCmd()
	if strings.Contains(unforward.Long, "no-op") || !strings.Contains(unforward.Long, "This command applies the box settings even if the forward is already absent.") {
		t.Error("port unforward help still claims a no-op")
	}
	for _, c := range []*cobra.Command{newAgentboxCreateCmd(), newAgentboxCopyCmd()} {
		if !strings.Contains(c.Long, creating) || c.Flag("no-attach").Usage != noAttach {
			t.Errorf("%s help does not describe the detached session", c.Name())
		}
	}
	var revoke *cobra.Command
	for _, c := range newChatCmd().Commands() {
		if c.Name() == "revoke" {
			revoke = c
		}
	}
	if revoke == nil || revoke.Flags().Lookup("recreate") != nil ||
		!strings.Contains(revoke.Long, "After the server revokes access, yoloctl removes that membership’s private chat files without replacing the container.") {
		t.Error("chat revoke help does not describe in-place withdrawal")
	}
}
