package main

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

func TestBughuntLC3SetCapabilityEndsTheAgentWithoutAWord(t *testing.T) {
	f := newReplacementFixture(t)
	if _, err := f.launchOnce(f.cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.inSync()
	if !f.unit["coder"] {
		t.Fatal("fixture: no live agent session before the change")
	}
	starts := f.sessions
	var out strings.Builder
	t.Cleanup(bindCLITestLogger(t, &out))
	ctx := container.WithExpectedRuns(held(t.Context()))
	if err := runSet(ctx, &out, "work", "coder", setOptions{Capabilities: []string{"network.go-modules"}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.inner.calls, []string{"restart"}) || f.unit["coder"] {
		t.Fatalf("fixture: the policy restart did not end the session: calls=%v live=%v", f.inner.calls, f.unit["coder"])
	}
	if f.sessions != starts {
		t.Fatalf("policy restart requested a new session: before=%d after=%d", starts, f.sessions)
	}
	said := strings.ToLower(out.String())
	if !strings.Contains(said, "interrupted any running agent session") || !strings.Contains(said, "yoloctl box attach coder --space work") {
		t.Fatalf("the running agent ended, no session was requested (%d) and the command succeeded saying only:\n%s", f.sessions, out.String())
	}
}

func TestBughuntLC3PolicyNoticeScope(t *testing.T) {
	for _, tc := range []struct {
		name, agent       string
		restarted, notice bool
	}{
		{"idle-agent-policy-restart", "codex", true, true},
		{"agentless-policy-restart", "none", true, false},
		{"agent-no-container-change", "codex", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			t.Cleanup(bindCLITestLogger(t, &out))
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: tc.agent}
			allocation := newAgentAllocation(t.Context(), cfg)
			if err := allocation.finish(nil, agentbox.ReconcileResult{ContainerRestarted: tc.restarted}, io.Discard); err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(out.String(), "interrupted any running agent session"); got != tc.notice {
				t.Fatalf("notice=%v want %v: %q", got, tc.notice, out.String())
			}
		})
	}
}
