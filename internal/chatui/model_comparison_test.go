package chatui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestRosterComparisonMarksKeepWaitAndAway(t *testing.T) {
	m := presenceModel(t)
	at := m.now()
	const account = "mfable"
	mem := Member{Nick: "fable-with-a-long-name", Account: account, Listener: "on", Away: true, AwayReason: "reviewing"}
	rt := AgentRuntime{State: RuntimeState{Kind: StateWaitingPermission, Source: SourceHook, At: at}, Reasons: []agentsession.ComparisonReason{{Code: agentsession.ReasonModelDiffers, Message: "warning"}, {Code: agentsession.ReasonModelDrift, Message: "drift"}}}
	read := func(rt AgentRuntime) { m.Update(AgentsMsg{At: at, Runtime: map[string]AgentRuntime{account: rt}}) }
	read(rt)
	for _, width := range []int{22, 28} {
		name, second, _ := m.memberCardContent(mem, width, spaceview.Color(0))
		var text strings.Builder
		for _, r := range name {
			text.WriteString(r.Text)
		}
		for _, mark := range []string{"⏳", "!", "≠", "away"} {
			if !strings.Contains(text.String(), mark) {
				t.Errorf("width %d lacks %q: %q", width, mark, text.String())
			}
		}
		if runsWidth(m.widthMethod, name) > width || second != "needs permission" {
			t.Fatalf("width %d: %q / %q", width, text.String(), second)
		}
	}
	m.Update(AgentsMsg{Err: errors.New("inventory failed")})
	if got := m.comparisonReasons(m.identify(mem.Nick, account), at); len(got) != 0 {
		t.Fatalf("failed read kept marks %+v", got)
	}
	rt.Historical = true
	rt.ReportAt = at.Add(-time.Hour)
	read(rt)
	if _, ok := m.stateOf(m.identify(mem.Nick, account), at); ok {
		t.Fatal("historical wait acted as live")
	}
	if got := m.runtimeSummary(m.identify(mem.Nick, account), at); !strings.Contains(got, "Last reported at") {
		t.Fatalf("historical label %q", got)
	}
}

func TestRosterStoppedSelectionUsesItsOwnDate(t *testing.T) {
	m := presenceModel(t)
	now := time.Date(2026, 12, 22, 14, 30, 0, 0, time.Local)
	m.opts.Now = func() time.Time { return now }
	at := now.Add(-time.Hour)
	const account = "mfable"
	mem := Member{Nick: "fable", Account: account, Listener: "on"}
	rt := AgentRuntime{
		Historical: true, ReportAt: now,
		Model:  RuntimeValue{Value: "model-x", At: at},
		Effort: RuntimeValue{Value: "high", At: at},
	}
	m.Update(AgentsMsg{At: now, Runtime: map[string]AgentRuntime{account: rt}})
	_, wide, _ := m.memberCardContent(mem, 120, spaceview.Color(0))
	if !strings.Contains(wide, "Last reported model-x (high) at "+at.Local().Format("15:04")) {
		t.Fatalf("stopped selection: %q", wide)
	}
	_, tight, _ := m.memberCardContent(mem, 22, spaceview.Color(0))
	if tight != "Last reported at "+now.Local().Format("15:04") {
		t.Fatalf("time of latest report: %q", tight)
	}
}
