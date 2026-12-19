package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/spf13/cobra"
)

// Both port commands reconcile the box. When that creates or replaces an
// agent container they print the reconcile summary, request the session once
// and never claim a no-op; a port change on an in-sync box starts nothing.
func TestPortCommandsRequestTheSessionOnAllocation(t *testing.T) {
	for _, tc := range []struct {
		name, command, mapping string
		missing                bool
		sessions               int
		want, absent           string
	}{
		{name: "unforward absent mapping, missing container", command: "unforward", mapping: "3000:3000", missing: true, sessions: 1,
			want: "box coder: container created", absent: "nothing to do"},
		{name: "unforward absent mapping, in sync", command: "unforward", mapping: "3000:3000",
			want: "no forward 3000:3000 on coder; nothing to do"},
		{name: "forward, missing container", command: "forward", mapping: "3000:3000", missing: true, sessions: 1,
			want: "forwarded published:3000 -> coder:3000", absent: "already forwarded"},
		{name: "forward, in sync", command: "forward", mapping: "3000:3000",
			want: "forwarded published:3000 -> coder:3000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			if tc.missing {
				f.actual = agentbox.ActualState{}
			} else {
				f.inSync()
			}
			var cmd *cobra.Command
			if tc.command == "forward" {
				cmd = newPortForwardCmd()
			} else {
				cmd = newPortUnforwardCmd()
			}
			cmd.SetArgs([]string{"coder", tc.mapping, "--space", "work"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.ExecuteContext(held(t.Context()))
			notices := f.notices.String()
			if err != nil || f.sessions != tc.sessions || !strings.Contains(notices, tc.want) || tc.absent != "" && strings.Contains(notices, tc.absent) {
				t.Fatalf("sessions=%d calls=%v: %v\n%s", f.sessions, f.inner.calls, err, notices)
			}
		})
	}
}

type codexPortAllocation struct {
	*fakeManagedInner
	notice io.Writer
	models *modelcatalog.PreparedModels
	image  string
	after  error
}

func (a codexPortAllocation) Create(_ context.Context, c *agentbox.Config, _ []byte) error {
	if err := (agentbox.LiveApplier{Notice: a.notice}).PrepareCodexAllocation(c, &container.RunOptions{Image: a.image}, a.models); err != nil {
		return err
	}
	return a.after
}

func TestCodexPortAllocationReportsOverwriteOnStderr(t *testing.T) {
	const marker = "YOLOCTL_TEST_CODEX_PORT"
	if os.Getenv(marker) == "" {
		for _, name := range []string{"forward", "unforward", "late failure", "verified", "in sync"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexPortAllocationReportsOverwriteOnStderr$")
				cmd.Env = append(os.Environ(), marker+"="+name)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			})
		}
		return
	}
	kind := os.Getenv(marker)
	store, _ := nativeTeamAdmissionFixture(t)
	cfg := &agentbox.Config{Name: "coder", Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("coder"), Model: "sol", AgentSession: &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	image := "sha256:" + strings.Repeat("a", 64)
	paths, models := nativeCodexFiles(t, cfg, image)
	const notice = "yoloctl overwrote the unverified Codex file model-resolution/requirements.toml for box coder.\n"
	unverified := kind != "verified"
	if unverified {
		if err := os.Chmod(paths[0], 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths[0], []byte("foreign"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	actual := agentbox.ActualState{}
	if kind == "in sync" {
		var err error
		actual, err = agentbox.ExpectedActual(cfg)
		if err != nil {
			t.Fatal(err)
		}
	}
	inner := &fakeManagedInner{}
	var errw, out, summary bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &summary))
	lateErr := errors.New("fixture failure after allocation overwrite")
	managedReconcileRuntime = func(_ *container.Client, w io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		applier := codexPortAllocation{fakeManagedInner: inner, notice: w, models: models, image: image}
		if kind == "late failure" {
			applier.after = lateErr
		}
		return fixedInspector{state: &actual}, applier
	}
	preflightManagedReconcile = func(context.Context, *container.Client, *agentbox.Config) (func(bool) error, error) { return nil, nil }
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {}
	sessions := 0
	startSessionWithoutAttachFn = func(_ context.Context, _ *container.Client, _, _ string, w io.Writer, _, _ bool) error {
		sessions++
		if w != &errw || (unverified && strings.Count(errw.String(), notice) != 1) {
			t.Fatalf("before launch stderr %q", errw.String())
		}
		// The allocation's newly owned bytes are already verified.
		state, err := agentbox.ReadMatchingCodexProjection(cfg, image, "")
		if err != nil || state == nil {
			t.Fatalf("allocation proof: %+v %v", state, err)
		}
		return nil
	}
	cmd := newPortForwardCmd()
	if kind == "unforward" || kind == "in sync" {
		cmd = newPortUnforwardCmd()
	}
	cmd.SetArgs([]string{"coder", "3000:3000", "--space", "work"})
	cmd.SetOut(&out)
	cmd.SetErr(&errw)
	ctx := controller.WithEffectGate(held(t.Context()), func(context.Context, controller.EffectIntent) error { return nil })
	err := cmd.ExecuteContext(ctx)
	wantNotice, wantSessions := 1, 1
	if kind == "verified" || kind == "in sync" {
		wantNotice = 0
	}
	if kind == "late failure" || kind == "in sync" {
		wantSessions = 0
	}
	if (kind == "late failure" && !errors.Is(err, lateErr)) || (kind != "late failure" && err != nil) || sessions != wantSessions || strings.Count(errw.String(), notice) != wantNotice || strings.Contains(out.String(), notice) || strings.Contains(summary.String(), notice) {
		t.Fatalf("err %v sessions %d stderr %q summary %q", err, sessions, errw.String(), summary.String())
	}
	if kind == "forward" && !strings.Contains(summary.String(), "forwarded published:3000 -> coder:3000") || kind == "unforward" && !strings.Contains(summary.String(), "box coder: container created") || kind == "in sync" && !strings.Contains(summary.String(), "no forward 3000:3000 on coder; nothing to do") {
		t.Fatal(summary.String())
	}
}
