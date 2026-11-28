package chatui

import (
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentplan"
)

// The card's Plan row is the shared reading with the box that observed it
// and when; Session is the box's own totals, an estimated cost labelled as
// API prices.
func TestPlanAndSessionRows(t *testing.T) {
	now := time.Now()
	m := versionModel(now)
	cost, estimate, exact, added, removed, warm := 0.52, true, false, int64(120), int64(8), true
	rt := m.runtime["mastra"]
	rt.Plan = &agentplan.Shared{Agent: "codex", ObservedBy: "sol", Reading: agentplan.Reading{
		Windows: []agentplan.Window{{Name: "5h", Used: 41, ResetsAt: now.Add(3 * time.Hour)}}, At: now.Add(-2 * time.Minute)}}
	rt.Session = &RuntimeSession{CostUSD: &cost, CostEstimate: &estimate, LinesAdded: &added, LinesRemoved: &removed,
		CacheWarm: &warm, CacheExpires: now.Add(47*time.Minute - time.Second)}
	m.runtime["mastra"] = rt
	rows := rowsOf(m, "mastra", now)
	reset := now.Add(3 * time.Hour)
	wantPlan := "5h 41% (resets " + reset.Format("15:04") + ") · observed " + now.Add(-2*time.Minute).Format("15:04") + " by sol"
	if reset.Day() != now.Day() {
		wantPlan = "5h 41% (resets " + reset.Format("Mon 15:04") + ") · observed " + now.Add(-2*time.Minute).Format("15:04") + " by sol"
	}
	if now.Add(-2*time.Minute).Day() != now.Day() {
		t.Skip("the fixture's two minutes cross midnight")
	}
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
