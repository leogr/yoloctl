package chatui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/agentplan"
)

// The card's Plan row is the shared reading with the box that observed it
// and when; Session is the box's own totals, an estimated cost labelled as
// API prices.
func TestPlanAndSessionRows(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 12, 3, 22, 30, 0, 0, time.UTC)
	m := versionModel(now)
	cost, estimate, exact, added, removed, warm := 0.52, true, false, int64(120), int64(8), true
	rt := m.runtime["mastra"]
	rt.Plan = &agentplan.Shared{Agent: "codex", ObservedBy: "sol", Reading: agentplan.Reading{
		Windows: []agentplan.Window{{Name: "5h", Used: 41, ResetsAt: now.Add(3 * time.Hour)}}, At: now.Add(-2 * time.Minute)}}
	rt.Session = &RuntimeSession{CostUSD: &cost, CostEstimate: &estimate, LinesAdded: &added, LinesRemoved: &removed,
		CacheWarm: &warm, CacheExpires: now.Add(47*time.Minute - time.Second)}
	m.runtime["mastra"] = rt
	rows := rowsOf(m, "mastra", now)
	wantPlan := "5h 41% (resets 2026-12-04 01:30) · observed 22:28 by sol"
	if rows["Plan"] != wantPlan {
		t.Errorf("Plan = %q, want %q", rows["Plan"], wantPlan)
	}
	if want := "≈ $0.52 at API prices · +120/−8 lines · cache warm 47 min"; rows["Session"] != want {
		t.Errorf("Session = %q, want %q", rows["Session"], want)
	}
	rt.Session = &RuntimeSession{CostUSD: &cost, CostEstimate: &exact, CacheWarm: &warm, CacheExpires: now.Add(-time.Minute)}
	m.runtime["mastra"] = rt
	if got, want := rowsOf(m, "mastra", now)["Session"], "$0.52 · cache expired "+now.Add(-time.Minute).Format("15:04"); got != want {
		t.Errorf("Session on an API key = %q, want %q", got, want)
	}

	// No reading yet: said only for an agent that reports one, beside its
	// other values; a box with nothing observed keeps its plain note.
	rt.Plan, rt.Session = nil, nil
	m.runtime["mastra"] = rt
	if got := rowsOf(m, "mastra", now)["Plan"]; got != "no plan report yet" {
		t.Errorf("no reading: %q", got)
	}
	if rows := m.runtimeRows(m.identify("", "mqa"), now); rows != nil {
		t.Errorf("a box with nothing observed: %v", rows)
	}
	// A reading shows also for a box whose own values are not current.
	qa := m.runtime["mqa"]
	qa.Plan = &agentplan.Shared{Agent: "codex", ObservedBy: "sol", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "week", Used: 22}}, At: now}}
	m.runtime["mqa"] = qa
	if got := rowsOf(m, "mqa", now)["Plan"]; got != "week 22% · observed "+now.Format("15:04")+" by sol" {
		t.Errorf("a stopped box's plan: %q", got)
	}
}

// A refresh that missed the box's own reports keeps its launch values and
// their read time, and still takes the new shared reading.
func TestUnreadRefreshTakesTheNewPlan(t *testing.T) {
	at := time.Now()
	m := versionModel(at)
	old := &agentplan.Shared{Agent: "codex", Account: "work", ObservedBy: "astra", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 29}}, At: at.Add(-time.Hour)}}
	fresh := &agentplan.Shared{Agent: "codex", Account: "work", ObservedBy: "peer", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 41}}, At: at}}
	launch := LaunchIdentity{BoxID: "box-astra", Generation: 3, Holder: "h"}
	m.Update(AgentsMsg{At: at, Agents: map[string]string{"mastra": "codex"}, Runtime: map[string]AgentRuntime{
		"mastra": {Model: RuntimeValue{Value: "gpt-6-astra", Source: SourceQuery}, Effort: RuntimeValue{Value: "high", Source: SourceQuery}, Launch: launch, ReportIdentity: reportIdentityFixture(launch), Plan: old}}})
	m.Update(AgentsMsg{At: at.Add(10 * time.Second), Agents: map[string]string{"mastra": "codex"}, Runtime: map[string]AgentRuntime{
		"mastra": {Unread: true, Note: "the current reports could not be read", Launch: launch, ReportIdentity: reportIdentityFixture(launch), Plan: fresh}}})
	rt := m.runtime["mastra"]
	if rt.Model.Value != "gpt-6-astra" || !rt.at.Equal(at) || rt.Plan != fresh {
		t.Fatalf("kept %q read at %v, plan %+v", rt.Model.Value, rt.at, rt.Plan)
	}
	if got := rowsOf(m, "mastra", at.Add(10*time.Second))["Plan"]; !strings.HasPrefix(got, "5h 41% · observed ") || !strings.HasSuffix(got, " by peer") {
		t.Fatalf("drawn plan: %q", got)
	}
}

// A declaration edited before a recreate: the Plan row names the running
// container's agent and account, also when the declaration has no agent.
func TestPlanRowNamesTheContainersIdentity(t *testing.T) {
	now := time.Now()
	m := versionModel(now)
	rt := m.runtime["mastra"]
	rt.Plan = &agentplan.Shared{Agent: "claude", Account: "first", ObservedBy: "astra", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 35}}, At: now}}
	rt.PlanOwner = "claude @first"
	m.runtime["mastra"] = rt
	want := "claude @first: 5h 35% · observed " + now.Format("15:04") + " by astra"
	if got := rowsOf(m, "mastra", now)["Plan"]; got != want {
		t.Errorf("edited agent: %q, want %q", got, want)
	}
	m.Update(AgentsMsg{At: now, Agents: map[string]string{"mastra": "none"}, Runtime: map[string]AgentRuntime{"mastra": {Plan: rt.Plan, PlanOwner: "claude @first"}}})
	if rows := m.runtimeRows(m.identify("", "mastra"), now); len(rows) != 1 || rows[0] != [2]string{"Plan", want} {
		t.Errorf("edited to no agent: %v", rows)
	}
	// A reading with nothing to print shows only when and by whom.
	empty := &agentplan.Shared{Agent: "codex", Account: "work", ObservedBy: "astra", Reading: agentplan.Reading{Credits: &agentplan.Credits{}, At: now}}
	m.Update(AgentsMsg{At: now, Agents: map[string]string{"mastra": "codex"}, Runtime: map[string]AgentRuntime{"mastra": {Model: RuntimeValue{Value: "gpt-6", Source: SourceQuery}, Plan: empty}}})
	if got := rowsOf(m, "mastra", now)["Plan"]; got != "observed "+now.Format("15:04")+" by astra" {
		t.Errorf("nothing to print: %q", got)
	}
}

// Codex's reset credits and ordinary included usage not allowed reach the
// participant card's Plan row through the shared renderer, also when the
// card is narrow and the row wraps.
func TestPlanRowShowsResetCreditsAndUsageBlocked(t *testing.T) {
	now := time.Now()
	m := versionModel(now)
	rt := m.runtime["mastra"]
	rt.Plan = &agentplan.Shared{Agent: "codex", Account: "work", ObservedBy: "astra", Reading: agentplan.Reading{
		Name: "plus", Windows: []agentplan.Window{{Name: "5h", Used: 100}}, ResetCredits: 2, UsageAllowed: new(bool), At: now}}
	m.runtime["mastra"] = rt
	want := "included usage blocked · plus · 5h 100% · 2 reset credits · observed " + now.Format("15:04") + " by astra"
	if got := rowsOf(m, "mastra", now)["Plan"]; got != want {
		t.Fatalf("plan row: %q, want %q", got, want)
	}
	m.openCard("astra", "mastra")
	for _, width := range []int{40, 100} {
		card := strings.Join(strings.Fields(ansi.Strip(strings.Join(m.cardRows(width, nil), " "))), " ")
		for _, part := range []string{"included usage blocked", "2 reset credits"} {
			if !strings.Contains(card, part) {
				t.Errorf("%d columns: the card lacks %q:\n%s", width, part, strings.Join(m.cardRows(width, nil), "\n"))
			}
		}
	}
}

// Session shows each reported count, a zero too, and a far cache expiry
// as its date.
func TestSessionTextShowsOnlyReportedValues(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 11, 28, 14, 0, 0, 0, time.UTC)
	twelve, zero, warm := int64(12), int64(0), true
	for _, tc := range []struct {
		s    RuntimeSession
		want string
	}{
		{RuntimeSession{LinesAdded: &twelve}, "+12 lines"},
		{RuntimeSession{LinesRemoved: &twelve}, "−12 lines"},
		{RuntimeSession{LinesAdded: &zero, LinesRemoved: &twelve}, "+0/−12 lines"},
		{RuntimeSession{CacheWarm: &warm, CacheExpires: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)}, "cache warm until 9999-12-31 23:59"},
		{RuntimeSession{CacheWarm: &warm, CacheExpires: now.Add(90 * time.Second)}, "cache warm 2 min"},
		{RuntimeSession{CacheWarm: &warm, CacheExpires: now.Add(-time.Hour)}, "cache expired 13:00"},
		{RuntimeSession{CacheWarm: &warm, CacheExpires: now.Add(-71 * time.Hour)}, "cache expired 2026-11-25 15:00"},
	} {
		if got := tc.s.text(now); got != tc.want {
			t.Errorf("text = %q, want %q", got, tc.want)
		}
	}
}

// An open card follows the declaration: restored from Pi to Claude, the
// next read names Claude, and the Claude plan needs no owner label.
func TestOpenCardFollowsTheDeclaration(t *testing.T) {
	now := time.Now()
	m := versionModel(now)
	plan := &agentplan.Shared{Agent: "claude", Account: "first", ObservedBy: "astra", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 41}}, At: now}}
	m.Update(AgentsMsg{At: now, Agents: map[string]string{"mastra": "pi"}, Runtime: map[string]AgentRuntime{
		"mastra": {Model: RuntimeValue{Value: "pi-model", Source: SourceStatusLine}, Plan: plan, PlanOwner: "claude @first"}}})
	m.openCard("astra", "mastra")
	card := strings.Join(m.cardRows(100, nil), "\n")
	if !strings.Contains(card, "pi") || !strings.Contains(card, "claude @first: 5h 41%") {
		t.Fatalf("edited card:\n%s", card)
	}
	m.Update(AgentsMsg{At: now.Add(10 * time.Second), Agents: map[string]string{"mastra": "claude"}, Runtime: map[string]AgentRuntime{
		"mastra": {Model: RuntimeValue{Value: "claude-opus-5-5", Source: SourceStatusLine}, Plan: plan}}})
	if m.overlay == nil || m.overlay.kind != overlayCard {
		t.Fatal("the card closed")
	}
	card = ansi.Strip(strings.Join(m.cardRows(100, nil), "\n"))
	if !strings.Contains(card, "Agent         claude") || strings.Contains(card, "pi") || !strings.Contains(card, "Plan          5h 41%") {
		t.Fatalf("restored card:\n%s", card)
	}
}
