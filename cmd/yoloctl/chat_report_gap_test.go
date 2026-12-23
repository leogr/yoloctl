package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

// gapBox is one tracked, running box whose reports the test supplies.
type gapBox struct {
	t       *testing.T
	cfg     *agentbox.Config
	profile *agentprofile.Profile
	at      time.Time
	next    observe.Result
}

// newGapBox launches a box and folds what its agent reported before the gap.
func newGapBox(t *testing.T, agent, kind string, before ...observe.Observation) *gapBox {
	t.Helper()
	newIdentityFixture(t)
	profile, err := agentprofile.Lookup(agent)
	if err != nil {
		t.Fatal(err)
	}
	g := &gapBox{t: t, profile: profile, at: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		cfg: &agentbox.Config{Space: "work", Name: "coder", ID: "box-id", Agent: agent, Account: "shared", Model: "saved", Effort: "high"}}
	previousRead, previousCatalog := agentsession.ReadCurrentReports, agentsession.ReadSelectionCatalog
	t.Cleanup(func() {
		agentsession.ReadCurrentReports, agentsession.ReadSelectionCatalog = previousRead, previousCatalog
	})
	agentsession.ReadCurrentReports = func(context.Context, string, uint64, observe.Cursor) (observe.Result, error) { return g.next, nil }
	agentsession.ReadSelectionCatalog = func(context.Context, *agentbox.Config, *agentprofile.Profile) agentsession.SelectionCatalog {
		return agentsession.SelectionCatalog{Saved: modelcatalog.Resolution{Model: "saved", Key: "saved", Effort: "high", Level: "high"}}
	}
	rec := agentsession.NewRecord(agentsession.Scope{BoxID: g.cfg.ID, Account: g.cfg.Account, Provider: agent, IDFormat: profile.Session.RecordIDFormat()})
	if err := rec.Allocate(kind, g.at); err != nil {
		t.Fatal(err)
	}
	if err := rec.Dispatch(rec.Launch.Generation, rec.Launch.Token, "req", "inc", g.at); err != nil {
		t.Fatal(err)
	}
	rec.FreezeRequest(modelcatalog.Resolution{Model: "asked", Key: "asked", Effort: "high", Level: "high"})
	if err := rec.Bind(rec.Launch.Token, "7@x", g.at); err != nil {
		t.Fatal(err)
	}
	g.save(rec)
	g.read(observe.HealthOK, before...)
	g.fold()
	return g
}

func (g *gapBox) load() *agentsession.Record {
	g.t.Helper()
	rec, ok, err := agentsession.Load(g.cfg.Space, g.cfg.Name)
	if err != nil || !ok {
		g.t.Fatalf("record: %v %v", ok, err)
	}
	return rec
}

func (g *gapBox) save(rec *agentsession.Record) {
	g.t.Helper()
	lock, err := agentsession.LockBox(g.cfg.Space, g.cfg.Name)
	if err != nil {
		g.t.Fatal(err)
	}
	defer lock.Release()
	if err := agentsession.Save(lock, rec); err != nil {
		g.t.Fatal(err)
	}
}

// read sets what the next read returns. Every report is a second younger than
// the one before it and carries its place in the file as its offset.
func (g *gapBox) read(health observe.Health, obs ...observe.Observation) {
	rec := g.load()
	cursor := rec.ObservationCursor(rec.Launch.Generation)
	for i := range obs {
		cursor.Offset++
		g.at = g.at.Add(time.Second)
		obs[i].Generation, obs[i].K, obs[i].Offset, obs[i].AgentTS, obs[i].ReadAt = cursor.Generation, cursor.K, cursor.Offset, g.at, g.at
	}
	g.next = observe.Result{Health: health, Whole: true, Cursor: cursor, Observations: obs}
}

// gap reads the rest after the file of the saved position was removed.
func (g *gapBox) gap(obs ...observe.Observation) {
	rec := g.load()
	cursor := rec.ObservationCursor(rec.Launch.Generation)
	cursor.K, cursor.Offset = cursor.K+1, 0
	g.read(observe.HealthGap, obs...)
	for i := range g.next.Observations {
		g.next.Observations[i].K, g.next.Observations[i].Offset = cursor.K, int64(i+1)
	}
	cursor.Offset = int64(len(obs))
	g.next.Cursor = cursor
}

// fold saves the read, as a join of the running session does.
func (g *gapBox) fold() {
	g.t.Helper()
	rec := g.load()
	rec.Apply(g.next, agentsession.FoldFor(g.profile))
	g.save(rec)
	g.read(observe.HealthOK)
}

func (g *gapBox) view(live bool) controllerBoxView {
	st := agentsession.Describe(g.cfg, g.profile, live, g.load().Launch.Token)
	b := boxstate.Box{Config: g.cfg, Space: g.cfg.Space, Name: g.cfg.Name, Conversation: st, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "7@x"}}
	if !live {
		b.Runtime, b.Session.State = boxstate.RuntimeStopped, boxstate.SessionExited
	}
	return controllerBoxView{Config: g.cfg, State: b, Report: boxReportedValues(st)}
}

// shows checks the member list: the pair, the state and the comparison.
func (g *gapBox) shows(when, model, effort, state string, reasons ...string) {
	g.t.Helper()
	b := g.view(true)
	rt := participantRuntime(b)
	if rt.Model.Value != model || rt.Effort.Value != effort || rt.State.Kind != state {
		g.t.Errorf("%s: shows %q %q, state %q; want %q %q, state %q (note %q)", when, rt.Model.Value, rt.Effort.Value, rt.State.Kind, model, effort, state, rt.Note)
	}
	if model == "" && (rt.Context != nil || rt.Session != nil || rt.LastTurn.Value != "" || rt.Version.Value != "") {
		g.t.Errorf("%s: shows figures from before the gap: %+v", when, rt)
	}
	if b.State.Conversation.Observed.Health != "ok" && rt.WaitState.Kind != "" {
		g.t.Errorf("%s: an action may rely on the state %q", when, rt.WaitState.Kind)
	}
	var codes []string
	for _, r := range b.State.Conversation.Comparisons() {
		codes = append(codes, r.Code)
	}
	if !slices.Equal(codes, reasons) {
		g.t.Errorf("%s: comparison %v, want %v", when, codes, reasons)
	}
}

func statusOf(id, model, effort string) observe.Observation {
	return observe.Observation{Event: observe.StatusLine, SessionID: id, Model: model, Effort: effort, Version: "2.1.0"}
}

func withFigures(ob observe.Observation, percent int, usd float64) observe.Observation {
	ob.Context = &observe.Context{Size: 200000, Percent: percent, Used: -1}
	ob.Session = &observe.Session{CostUSD: &usd}
	return ob
}

// A box that works for hours loses the oldest file of its reports. What a
// report read after that brings is shown. What was known before is not, and
// neither is the state, which can follow from an older one.
func TestReportsAfterAGapAreShown(t *testing.T) {
	const other = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	both := []string{agentsession.ReasonModelDiffers, agentsession.ReasonModelDrift}
	launch := func(t *testing.T) (*gapBox, string) {
		g := newGapBox(t, "claude", agentsession.KindAssign)
		id := g.load().Assigned.ID
		g.read(observe.HealthOK, observe.Observation{Event: "SessionStart", SessionID: id, Source: "startup"}, withFigures(statusOf(id, "old", "low"), 10, 1),
			observe.Observation{Event: "Notification", SessionID: id, State: observe.StateWaitingInput})
		g.fold()
		g.shows("before the gap", "old", "low", observe.StateWaitingInput, both...)
		return g, id
	}
	figures := func(g *gapBox, percent int, usd float64) {
		t.Helper()
		rt := participantRuntime(g.view(true))
		if rt.Context == nil || rt.Context.Percent != percent || rt.Session == nil || *rt.Session.CostUSD != usd {
			t.Errorf("context %+v, session %+v; want %d%% and $%v", rt.Context, rt.Session, percent, usd)
		}
	}

	t.Run("a new report", func(t *testing.T) {
		g, id := launch(t)
		g.gap(observe.Observation{Event: "UserPromptSubmit", SessionID: id, State: observe.StateWorking}, withFigures(statusOf(id, "new", "max"), 30, 3))
		g.shows("the read with the gap", "new", "max", "", both...)
		g.shows("the same read again", "new", "max", "", both...)
		figures(g, 30, 3)
		if b := g.view(false); b.Report.Model.Value != "new" || b.State.Conversation.Comparisons() != nil {
			t.Errorf("a stopped box compares no report after a gap: %+v %v", b.Report.Model, b.State.Conversation.Comparisons())
		}
		g.fold()
		g.shows("once saved, without a newer report", "", "", "")
		g.read(observe.HealthOK, withFigures(statusOf(id, "newer", "max"), 40, 4))
		g.shows("the next report", "newer", "max", "", both...)
		figures(g, 40, 4)
	})
	t.Run("the reported model is the saved one", func(t *testing.T) {
		g, id := launch(t)
		g.gap(statusOf(id, "saved", "high"))
		g.shows("the read with the gap", "saved", "high", "", agentsession.ReasonModelDiffers)
		if rt := participantRuntime(g.view(true)); rt.Context != nil || rt.Session != nil {
			t.Errorf("figures from before the gap: %+v %+v", rt.Context, rt.Session)
		}
	})
	t.Run("nothing new", func(t *testing.T) {
		g, id := launch(t)
		want := g.load().Carried(id)
		g.gap()
		g.shows("the read with the gap", "", "", "")
		g.fold()
		g.shows("once saved", "", "", "")
		if got := g.load().Carried(id); got != want || got.Model != "old" {
			t.Errorf("a resume would carry %+v, before the gap %+v", got, want)
		}
		if rt := participantRuntime(g.view(false)); rt.Model.Value != "old" || rt.Effort.Value != "low" || rt.Context == nil || rt.Session == nil || !rt.Historical {
			t.Errorf("the stopped box lost its dated report: %+v", rt)
		}
	})
	// A file is missing behind a report, or was cut: a later report may be lost.
	t.Run("a report before a hole", func(t *testing.T) {
		g, id := launch(t)
		g.gap(withFigures(statusOf(id, "new", "max"), 30, 3))
		g.next.Whole = false
		g.shows("the read with the gap", "", "", "")
		g.fold()
		g.shows("once saved", "", "", "")
	})
	t.Run("a gap that an older build saved", func(t *testing.T) {
		g, id := launch(t)
		rec := g.load()
		rec.Observed.Health = string(observe.HealthGap)
		g.save(rec)
		g.read(observe.HealthOK)
		g.shows("a clean read without a report", "", "", "")
		g.read(observe.HealthOK, statusOf(id, "new", "max"))
		g.shows("a clean read with a report", "new", "max", "", both...)
		g.shows("the look after it", "new", "max", "", both...)
	})
	// Claude's status line names its conversation, so the switch is seen, and
	// the request that started the first one no longer counts.
	t.Run("a switch in the lost part", func(t *testing.T) {
		g, _ := launch(t)
		g.gap(statusOf(other, "new", "max"))
		g.shows("the read with the gap", "new", "max", "", agentsession.ReasonModelDrift)
	})
	t.Run("a switch behind the gap", func(t *testing.T) {
		g, id := launch(t)
		g.gap(withFigures(statusOf(id, "first", "max"), 90, 12), statusOf(other, "second", "max"))
		g.shows("the read with the gap", "second", "max", "", agentsession.ReasonModelDrift)
		if rt := participantRuntime(g.view(true)); rt.Context != nil || rt.Session != nil {
			t.Errorf("figures of the first conversation: %+v %+v", rt.Context, rt.Session)
		}
	})
}

// OpenCode's snapshots leave out what didn't change, and the fold fills it in
// from the one before. After a gap that can be an old value.
func TestOpenCodeShowsNoCarriedPairAfterAGap(t *testing.T) {
	const root = "ses_0123456789abAbCdEfGhIjKlMn"
	snapshot := func(sample uint64) observe.Observation {
		return observe.Observation{Event: observe.OpenCodeRuntime, SessionID: root, PID: 123, OpenCodeSample: sample, OpenCodeRouteVerified: true, OpenCodeCreated: 1, State: observe.StateWorking}
	}
	first := snapshot(1)
	first.SelectionRead, first.ModelProvider, first.Model, first.Effort = true, "p", "old", "low"
	first.TurnProvider, first.TurnModel = "p", "old"
	g := newGapBox(t, "opencode", agentsession.KindLearn, first)
	g.shows("before the gap", "old", "low", observe.StateWorking, agentsession.ReasonModelDrift)
	g.gap(snapshot(2))
	g.shows("the read with the gap", "", "", "")
	g.fold()
	g.shows("once saved", "", "", "")
	// The box's clock may stand still or go back: the time proves nothing.
	g.at = g.at.Add(-time.Hour)
	g.read(observe.HealthOK, snapshot(3))
	g.shows("an earlier clock time", "", "", "")
}

// Codex is asked about the conversation known from before the gap. Its answer
// is fresh, but another one can be in front since.
func TestCodexShowsNoAnswerAboutTheOldConversationAfterAGap(t *testing.T) {
	const id = "0190f8a2-5b1c-7d3e-8f4a-1234567890ab"
	query := func(model, effort string) observe.Observation {
		return observe.Observation{Event: observe.Query, SessionID: id, SelectionRead: true, Model: model, Effort: effort}
	}
	used := observe.Observation{Event: "PostModelRequest", SessionID: id, Context: &observe.Context{Used: 172000, Percent: -1}}
	g := newGapBox(t, "codex", agentsession.KindLearn, observe.Observation{Event: "SessionStart", SessionID: id, Source: "startup"}, query("old", "low"))
	both := []string{agentsession.ReasonModelDiffers, agentsession.ReasonModelDrift}
	g.shows("before the gap", "old", "low", "", both...)
	g.gap(used, query("new", "max"))
	g.shows("the read with the gap", "", "", "")
	g.fold()
	g.read(observe.HealthOK, used, query("newer", "max"))
	g.shows("a later answer", "", "", "")
}

// Context and cost belong to one conversation. After a switch the member list
// shows the new one's own, or none.
func TestASwitchDropsTheContextAndCostOfTheOldConversation(t *testing.T) {
	const next = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	g := newGapBox(t, "claude", agentsession.KindAssign)
	id := g.load().Assigned.ID
	g.read(observe.HealthOK, observe.Observation{Event: "SessionStart", SessionID: id, Source: "startup"}, withFigures(statusOf(id, "first", "max"), 90, 12))
	g.fold()
	check := func(when, model string, percent int, usd float64) {
		t.Helper()
		for _, live := range []bool{true, false} {
			rt := participantRuntime(g.view(live))
			if rt.Model.Value != model || (rt.Context != nil) != (percent > 0) || (rt.Session != nil) != (percent > 0) {
				t.Errorf("%s, live %v: model %q, context %+v, session %+v", when, live, rt.Model.Value, rt.Context, rt.Session)
			} else if percent > 0 && (rt.Context.Percent != percent || *rt.Session.CostUSD != usd) {
				t.Errorf("%s, live %v: %d%% and $%v, want %d%% and $%v", when, live, rt.Context.Percent, *rt.Session.CostUSD, percent, usd)
			}
		}
	}
	check("before the switch", "first", 90, 12)
	g.read(observe.HealthOK, statusOf(next, "second", "max"))
	check("a switch without figures", "second", 0, 0)
	g.read(observe.HealthOK, withFigures(statusOf(next, "second", "max"), 5, 0.5))
	check("a switch with its own figures", "second", 5, 0.5)
}
