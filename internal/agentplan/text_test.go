package agentplan

import (
	"testing"
	"time"
)

func TestLineAndObserved(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC) // a Saturday
	yes, no := true, false
	r := Reading{Windows: []Window{
		{Name: "5h", Used: 29, ResetsAt: time.Date(2026, 11, 28, 18, 0, 0, 0, time.UTC)},
		{Name: "week", Used: 105, ResetsAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
	}}
	for _, tc := range []struct {
		r     Reading
		reset bool
		want  string
	}{
		{r, true, "5h 29% (resets 18:00) · week 105% (2026-12-01 09:00)"},
		{r, false, "5h 29% · week 105%"},
		{Reading{Name: "pro", Windows: r.Windows[:1], Credits: &Credits{Unlimited: &yes}}, true, "pro · 5h 29% (resets 18:00) · credits unlimited"},
		{Reading{Windows: r.Windows[:1], Credits: &Credits{Unlimited: &no, Balance: "12.5"}}, false, "5h 29% · credits 12.5"},
		{Reading{Windows: []Window{{Name: "5h", Used: 90, ResetsAt: time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)}}}, true, "5h 90% (reset 10:00 passed)"},
		{Reading{Windows: []Window{{Name: "week", Used: 3, ResetsAt: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}}}, true, "week 3% (resets 2026-12-12 09:00)"},
		{Reading{Windows: []Window{{Name: "1.5h", Used: 7}}}, true, "1.5h 7%"},
		{Reading{Name: "plus", Windows: r.Windows, Credits: &Credits{Unlimited: &no, Balance: "12.5"}, ResetCredits: 2}, true,
			"plus · 5h 29% (resets 18:00) · week 105% (2026-12-01 09:00) · credits 12.5 · 2 reset credits"},
		{Reading{Name: "plus", Windows: r.Windows[:1], ResetCredits: 1, UsageAllowed: &no}, false, "included usage blocked · plus · 5h 29% · 1 reset credit"},
		{Reading{Windows: r.Windows[:1], UsageAllowed: &yes}, false, "5h 29%"},
		{Reading{Windows: r.Windows[:1], ResetCredits: 0}, false, "5h 29%"},
	} {
		if got := tc.r.Line(now, tc.reset); got != tc.want {
			t.Errorf("Line = %q, want %q", got, tc.want)
		}
	}
	for at, want := range map[time.Time]string{
		time.Date(2026, 11, 28, 14, 2, 0, 0, time.UTC): "observed 14:02 by archy",
		time.Date(2026, 11, 27, 23, 0, 0, 0, time.UTC): "observed 15 h ago by archy",
		time.Date(2026, 11, 28, 0, 5, 0, 0, time.UTC):  "observed 00:05 by archy",
		time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC):  "observed 8 days ago by archy",
	} {
		if got := (Shared{Reading: Reading{At: at}, ObservedBy: "archy"}).Observed(now); got != want {
			t.Errorf("Observed(%v) = %q, want %q", at, got, want)
		}
	}
}

func TestAgentLines(t *testing.T) {
	now := time.Date(2026, 11, 28, 14, 30, 0, 0, time.UTC)
	plans := []Shared{
		{Agent: "codex", ObservedBy: "sol", Reading: Reading{Windows: []Window{{Name: "5h", Used: 41}}, At: time.Date(2026, 11, 28, 13, 0, 0, 0, time.UTC)}},
		{Agent: "claude", ObservedBy: "archy", Reading: Reading{Windows: []Window{{Name: "5h", Used: 35}}, At: time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)}},
	}
	got := AgentLines([]string{"gemini", "claude", "agy"}, plans, now)
	want := [][2]string{
		{"agy", "no plan report yet"},
		{"claude", "5h 35% · observed 14:00 by archy"},
		{"codex", "5h 41% · observed 13:00 by sol"},
		{"gemini", "not reported by this agent"},
	}
	if len(got) != len(want) {
		t.Fatalf("AgentLines = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %v, want %v", i, got[i], want[i])
		}
	}
	if got := AgentLines(nil, nil, now); got != nil {
		t.Errorf("no agents: %v", got)
	}
}

// A reading seen just after midnight, and one with nothing to print.
func TestObservedEdges(t *testing.T) {
	now := time.Date(2026, 11, 28, 0, 0, 10, 0, time.UTC)
	if got := (Shared{Reading: Reading{At: now.Add(-30 * time.Second)}, ObservedBy: "sol"}).Observed(now); got != "observed just now by sol" {
		t.Errorf("past midnight: %q", got)
	}
	empty := Shared{Agent: "codex", Reading: Reading{Credits: &Credits{}, At: now}, ObservedBy: "sol"}
	if got := AgentLines(nil, []Shared{empty}, now); len(got) != 1 || got[0][1] != "observed 00:00 by sol" {
		t.Errorf("nothing to print: %v", got)
	}
}
