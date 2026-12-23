package agentsession

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const (
	convA = "0f8fad5b-d9cb-469f-a165-70867728950e"
	convB = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
)

// resuming is a record whose generation-3 launch requested convA.
func resuming() *Record {
	at := time.Unix(1000, 0).UTC()
	token, err := NewToken()
	if err != nil {
		panic(err)
	}
	return &Record{
		SchemaVersion: SchemaVersion, Account: "default", Provider: "claude", LastGeneration: 3,
		Assigned: &Assigned{ID: convA, At: at},
		Launch:   &Launch{Generation: 3, Kind: KindResume, State: StateLaunched, Token: token, At: at},
		Resume:   &Resume{Requested: convA, Generation: 3, At: at, Outcome: OutcomeUnverified},
	}
}

// line is one report of generation gen ending at offset off of file 0.
func line(gen uint64, off int64, event string, edit func(*observe.Observation)) observe.Observation {
	o := observe.Observation{Generation: gen, Offset: off, Event: event, AgentTS: time.Unix(2000+off, 0).UTC(), ReadAt: time.Unix(3000, 0).UTC()}
	if edit != nil {
		edit(&o)
	}
	return o
}

func result(gen uint64, health observe.Health, obs ...observe.Observation) observe.Result {
	end := int64(0)
	if len(obs) > 0 {
		end = obs[len(obs)-1].Offset
	}
	return observe.Result{Observations: obs, Cursor: observe.Cursor{Generation: gen, Offset: end}, Health: health}
}

func start(id, source string) func(*observe.Observation) {
	return func(o *observe.Observation) { o.SessionID, o.Source = id, source }
}

func TestApplyResumedOnlyFromTheRequestedMainSessionStart(t *testing.T) {
	r := resuming()
	sub := line(3, 10, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Subagent = convA, "resume", true })
	if !r.applyDefault(result(3, observe.HealthOK, sub)) || r.Resume.Outcome != OutcomeUnverified || r.Observed.ID != "" {
		t.Fatalf("a subagent report decides nothing: %+v %+v", r.Resume, r.Observed)
	}
	if !r.applyDefault(result(3, observe.HealthOK, line(3, 20, "SessionStart", start(convA, "resume")))) || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("the requested resume is reported: %+v", r.Resume)
	}
	// A later /clear names another conversation: the outcome stays, the
	// observed id follows the agent.
	r.applyDefault(result(3, observe.HealthOK, line(3, 30, "SessionStart", start(convB, "clear"))))
	if r.Resume.Outcome != OutcomeResumed || r.Observed.ID != convB || r.Observed.Source != "clear" {
		t.Fatalf("a valid outcome is never changed by a later report: %+v %+v", r.Resume, r.Observed)
	}
}

func TestApplyMismatchKeepsBothIDs(t *testing.T) {
	for _, source := range []string{"startup", "resume", "fork", "clear"} {
		r := resuming()
		r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convB, source))))
		if r.Resume.Outcome != OutcomeMismatch || r.Resume.Requested != convA || r.Observed.ID != convB {
			t.Errorf("%s: %+v %+v", source, r.Resume, r.Observed)
		}
		r.applyDefault(result(3, observe.HealthOK, line(3, 20, "SessionStart", start(convA, "resume"))))
		if r.Resume.Outcome != OutcomeMismatch {
			t.Errorf("%s: a mismatch is never downgraded or upgraded later: %+v", source, r.Resume)
		}
	}
}

func TestStartupSelectionRequiresACompleteReportForThisLaunch(t *testing.T) {
	r := resuming()
	r.BeginObservation(3, observe.HealthNoReport, "")
	for _, tc := range []struct {
		gen    uint64
		effort string
		want   bool
	}{{2, "low", false}, {3, "", false}, {3, "low", true}} {
		current := line(tc.gen, 10, observe.StatusLine, func(o *observe.Observation) {
			o.SessionID, o.Model, o.Effort = convA, "claude-sonnet-5-5", tc.effort
		})
		report := r.StartupObservation(result(3, observe.HealthOK, current), Fold{StatusLineIdentity: true})
		if report.SelectionReported != tc.want || r.Observed.CompleteSelection() {
			t.Fatalf("startup snapshot %+v: %+v", tc, report)
		}
	}
}

func TestStartupObservationKeepsDecidingReportOnPrivateCopy(t *testing.T) {
	for _, tt := range []struct {
		name, event, source, firstID, outcome string
	}{
		{"resume then switch", "SessionStart", "resume", convA, OutcomeResumed},
		{"different conversation", "SessionStart", "startup", convB, OutcomeMismatch},
		{"same ID different source", "SessionStart", "startup", convA, OutcomeMismatch},
		{"status line alone", observe.StatusLine, "", convA, OutcomeUnverified},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := resuming()
			r.Current = &Current{ID: convA, Generation: 2}
			r.BeginObservation(3, observe.HealthNoReport, "")
			lines := []observe.Observation{
				line(2, 1, "SessionStart", start(convA, "resume")),
				line(3, 10, tt.event, start(tt.firstID, tt.source)),
			}
			if tt.event == "SessionStart" {
				lines = append(lines, line(3, 20, "SessionStart", start(convB, "clear")))
			}
			report := r.StartupObservation(result(3, observe.HealthOK, lines...), Fold{StatusLineIdentity: true})
			if report.Resume == nil || report.Resume.Outcome != tt.outcome {
				t.Fatalf("resume: %+v", report.Resume)
			}
			if tt.outcome == OutcomeUnverified {
				if report.Deciding.ID != "" {
					t.Fatalf("status line proved a resume: %+v", report.Deciding)
				}
			} else if report.Deciding.ID != tt.firstID || report.Deciding.Source != tt.source || report.Current == nil || report.Current.ID != convB {
				t.Fatalf("deciding report or final switch was lost: %+v, %+v", report.Deciding, report.Current)
			}
			if r.Resume.Outcome != OutcomeUnverified || r.Current.Generation != 2 || r.Observed.ID != "" {
				t.Fatalf("startup report changed the persisted record: %+v", r)
			}
		})
	}

	r := resuming()
	r.Current = &Current{ID: convA, Generation: 2}
	r.Launch.State, r.Launch.ExitCode, r.Launch.Detail = StateClosed, new(7), "agent exited"
	report := r.StartupObservation(result(3, observe.HealthNoReport), Fold{})
	if report.Current != nil || report.Resume == nil || report.Resume.Outcome != OutcomeFailed || r.Resume.Outcome != OutcomeUnverified {
		t.Fatalf("exit or earlier current counted as a startup report: %+v", report)
	}
}

func TestPiResumeUsesTheInitialSavedSession(t *testing.T) {
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(profile)
	for _, tt := range []struct {
		name    string
		reports []observe.Observation
		exit    *int
		outcome string
		target  string
	}{
		{name: "exact open then switch",
			reports: []observe.Observation{
				line(3, 10, "SessionStart", start(convA, "startup")),
				line(3, 20, "SessionStart", start(convB, "resume")),
			}, outcome: OutcomeResumed, target: convB},
		{name: "accepted cross-project fork",
			reports: []observe.Observation{line(3, 10, "SessionStart", start(convB, "startup"))},
			outcome: OutcomeMismatch, target: convB},
		{name: "declined cross-project fork", exit: new(int), outcome: OutcomeUnverified, target: convA},
		{name: "later resume without initial proof",
			reports: []observe.Observation{line(3, 10, "SessionStart", start(convB, "resume"))},
			outcome: OutcomeUnverified, target: convB},
		{name: "prior generation cannot settle",
			reports: []observe.Observation{line(2, 10, "SessionStart", start(convA, "startup"))},
			outcome: OutcomeUnverified, target: convA},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := resuming()
			r.Provider = "pi"
			if tt.exit != nil {
				at := time.Unix(1500, 0).UTC()
				if err := r.CloseExit(r.Launch.Token, *tt.exit, at, at); err != nil {
					t.Fatal(err)
				}
			}
			r.Apply(result(3, observe.HealthOK, tt.reports...), rule)
			r.SettleResume()
			if r.Resume.Outcome != tt.outcome || r.Resume.Requested != convA || r.Target() != tt.target {
				t.Fatalf("resume %+v, target %q", r.Resume, r.Target())
			}
		})
	}
}

func TestApplyIgnoresOtherGenerationsAndStartsNewOnesEmpty(t *testing.T) {
	r := resuming()
	if r.applyDefault(result(2, observe.HealthOK, line(2, 10, "SessionStart", start(convA, "resume")))) || r.Observed != nil || r.Resume.Outcome != OutcomeUnverified {
		t.Fatalf("an earlier generation never promotes this launch: %+v", r)
	}
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Model = convA, "resume", "" }),
		line(3, 20, "Stop", func(o *observe.Observation) { o.Effort = "high" })))
	if r.Observed.Model != nil || r.Observed.Effort != nil {
		t.Fatalf("a missing model stays unknown: %+v", r.Observed)
	}
	// The next launch (generation 4) begins without generation 3's values.
	r.Launch = &Launch{Generation: 4, Kind: KindResume, State: StateLaunched, Token: "u", At: r.Launch.At}
	r.Resume = &Resume{Requested: convA, Generation: 4, At: r.Launch.At, Outcome: OutcomeUnverified}
	r.applyDefault(result(4, observe.HealthNoReport))
	if r.Observed.Generation != 4 || r.Observed.Effort != nil || r.Observed.ID != "" {
		t.Fatalf("prior-generation values are never carried as newly observed: %+v", r.Observed)
	}
}

func TestApplyRereadsAndReemissionChangeNothing(t *testing.T) {
	r := resuming()
	first := result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 20, observe.StatusLine, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "claude-sonnet-5-5", "low" }))
	r.applyDefault(first)
	stamped := *r.Observed.Effort
	if r.applyDefault(first) {
		t.Fatal("the same read applied again changes the record")
	}
	// A rewritten file is reread from its start: earlier positions with other
	// content never re-stamp or replace applied values.
	rewritten := result(3, observe.HealthGap,
		line(3, 10, "SessionStart", start(convB, "startup")),
		line(3, 20, "Stop", func(o *observe.Observation) { o.Effort, o.AgentTS = "max", time.Unix(9999, 0) }),
		line(3, 30, observe.StatusLine, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "claude-opus-5-5", "low" }))
	r.applyDefault(rewritten)
	if r.Observed.Effort.Value != stamped.Value || r.Observed.Effort.At.Equal(time.Unix(9999, 0)) || r.Observed.ID != convA || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("re-emitted lines were applied again: %+v %+v", r.Observed, r.Resume)
	}
	if r.Observed.Model.Value != "claude-opus-5-5" || r.Observed.Health != string(observe.HealthGap) {
		t.Fatalf("only the new line applies, and the gap is kept: %+v", r.Observed)
	}
	r.applyDefault(result(3, observe.HealthOK))
	if r.Observed.Health != string(observe.HealthGap) {
		t.Fatal("a later clean read never erases the generation's gap")
	}
}

// A status line that doesn't name the foreground conversation proves nothing
// about it: after a gap the pair of another one stays refused.
func TestApplyMarksNoPairOfAnotherConversationAfterAGap(t *testing.T) {
	pair := func(id string) func(*observe.Observation) {
		return func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = id, "model", "high" }
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "resume")), line(3, 20, observe.StatusLine, pair(convA))))
	for _, c := range []struct {
		id   string
		want bool
	}{{convB, false}, {convA, true}} {
		read := result(3, observe.HealthGap, line(3, 30, observe.StatusLine, pair(c.id)))
		read.Whole = true
		view := *r.Observed
		after := *r
		after.Observed = &view
		after.applyDefault(read)
		if after.Observed.brought.selection != c.want || after.Observed.CompleteSelection() != c.want {
			t.Errorf("conversation %s: %+v", c.id, after.Observed)
		}
	}
}

// Context and session totals belong to the foreground conversation: a switch
// drops them, and a late report of the old one doesn't bring them back.
func TestApplyKeepsFiguresWithTheirConversation(t *testing.T) {
	figures := func(id string, percent int) func(*observe.Observation) {
		return func(o *observe.Observation) {
			usd := float64(percent)
			o.SessionID, o.Context, o.Session = id, &observe.Context{Size: 1000, Percent: percent, Used: -1}, &observe.Session{CostUSD: &usd}
		}
	}
	shows := func(t *testing.T, r *Record, want int) {
		t.Helper()
		c, s := r.Observed.Context, r.Observed.Session
		if want == 0 && (c != nil || s != nil) || want > 0 && (c == nil || s == nil || *c.Percent != want || *s.CostUSD != float64(want)) {
			t.Fatalf("context %+v, session %+v, want %d", c, s, want)
		}
	}
	r := resuming()
	apply := func(ob observe.Observation) { r.applyDefault(result(3, observe.HealthOK, ob)) }
	apply(line(3, 10, "SessionStart", start(convA, "resume")))
	apply(line(3, 20, observe.StatusLine, figures(convA, 90)))
	shows(t, r, 90)
	apply(line(3, 30, "SessionStart", start(convB, "clear")))
	shows(t, r, 0)
	apply(line(3, 40, observe.StatusLine, figures(convA, 91)))
	shows(t, r, 0)
	apply(line(3, 50, observe.StatusLine, figures(convB, 5)))
	shows(t, r, 5)
	apply(line(3, 60, observe.StatusLine, figures(convA, 92)))
	shows(t, r, 5)
	// A report that names no conversation counts as the foreground's.
	apply(line(3, 70, observe.StatusLine, figures("", 6)))
	shows(t, r, 6)
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestApplyKeepsSubagentReportsOutOfBoxValues(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 10, observe.StatusLine, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "model", "medium" }),
		line(3, 20, "SubagentStop", func(o *observe.Observation) { o.Effort, o.SessionID, o.Subagent = "max", convB, true }),
		line(3, 30, "Stop", func(o *observe.Observation) { o.Effort, o.Subagent = "low", true })))
	if r.Observed.Effort.Value != "medium" || r.Observed.ID != "" || r.Resume.Outcome != OutcomeUnverified {
		t.Fatalf("subagent evidence changed main values: %+v %+v", r.Observed, r.Resume)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("an applied record stays valid: %v", err)
	}
}

func TestObservationPreparationStates(t *testing.T) {
	r := resuming()
	if !r.Observable(3) || r.ObservationCursor(3) != (observe.Cursor{Generation: 3}) {
		t.Fatal("a fresh launch is observable from the start")
	}
	r.BeginObservation(3, observe.HealthUnsupported, "no bind")
	if r.Observable(3) || !r.Observable(4) {
		t.Fatal("an unsupported launch has nothing to read")
	}
	r.BeginObservation(3, observe.HealthNoReport, "")
	r.applyDefault(result(3, observe.HealthOK, line(3, 42, "Stop", func(o *observe.Observation) { o.Effort = "low" })))
	if c := r.ObservationCursor(3); c.Offset != 42 || r.ObservationCursor(4) != (observe.Cursor{Generation: 4}) {
		t.Fatalf("the stored cursor serves only its generation: %+v", c)
	}
	bad := *r
	bad.Observed = &Observed{Generation: 3, Health: "fine"}
	if bad.Validate() == nil {
		t.Fatal("an unknown health is invalid")
	}
	bad.Observed = &Observed{Generation: 3, Effort: &ObservedValue{Value: "turbo"}}
	if bad.Validate() == nil {
		t.Fatal("an unknown effort is invalid")
	}
}

func TestStatusLineLabelsObservationOfTheCurrentLaunch(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Model = convA, "resume", "claude-opus-5-5" }),
		line(3, 20, "Stop", func(o *observe.Observation) { o.Effort = "high" })))
	st := &Status{Provider: "claude", Policy: "keep (default)", Launch: launchView(r.Launch), Resume: resumeView(r.Resume), Observed: observedView(r.Observed)}
	if got := st.Line(); !strings.Contains(got, "resume resumed · observation ok") {
		t.Fatalf("line = %q", got)
	}
	r.BeginObservation(3, observe.HealthUnsupported, "add yolo.agent.observe")
	st.Observed, st.Note = observedView(r.Observed), "n"
	if got := st.Line(); !strings.Contains(got, "observation unsupported") || !strings.HasSuffix(got, " — n; add yolo.agent.observe") {
		t.Fatalf("unsupported guidance: %q", got)
	}
	st.Observed.Generation = 2
	if strings.Contains(st.Line(), "observation") {
		t.Fatal("another generation's observation is never shown as the current launch's")
	}
}

func TestApplyKeepsTheFirstDivergenceForTheLaunch(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 20, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Subagent = convB, "startup", true })))
	if r.Divergence() != nil || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("a subagent report never diverges: %+v", r.Observed)
	}
	// A→B→A: the return to A never clears the recorded divergence, and the
	// launch verdict stays separate from it.
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 30, "SessionStart", start(convB, "clear")),
		line(3, 40, "SessionStart", start(convA, "resume"))))
	d := r.Divergence()
	if d == nil || d.ID != convB || d.Source != "clear" || r.Observed.ID != convA || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("divergence must persist for the generation: %+v %+v", d, r.Resume)
	}
	// An assigned launch diverges the same way, without any resume request.
	a := resuming()
	a.Launch.Kind, a.Resume = KindAssign, nil
	a.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "startup")), line(3, 20, "SessionStart", start(convB, "clear"))))
	if a.Divergence() == nil || a.Divergence().ID != convB {
		t.Fatalf("an assigned conversation's /clear diverges: %+v", a.Observed)
	}
	// It belongs to its launch only.
	a.Launch = &Launch{Generation: 4, Kind: KindResume, State: StateLaunched, Token: a.Launch.Token, At: a.Launch.At}
	a.LastGeneration = 4
	if a.Divergence() != nil {
		t.Fatal("another launch's divergence is not this launch's")
	}
}

// statusLine is a status line report as the S0 capture of Claude 2.1.311
// shaped it: model, effort, version and context, no identity decision.
func statusLine(model, effort string, ctx *observe.Context) func(*observe.Observation) {
	return func(o *observe.Observation) {
		o.SessionID, o.Model, o.Effort, o.Version, o.Context = convA, model, effort, "2.1.311", ctx
	}
}

func TestApplyTakesValuesFromTheStatusLine(t *testing.T) {
	r := resuming()
	// A resumed start carries no model: hooks alone leave the box empty.
	r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "resume"))))
	if r.Observed.Model != nil || r.Observed.Effort != nil || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("resume: %+v %+v", r.Observed, r.Resume)
	}
	ctx := &observe.Context{Size: 200000, Used: 84000, Percent: 42}
	r.applyDefault(result(3, observe.HealthOK, line(3, 20, observe.StatusLine, statusLine("claude-opus-5-5", "high", ctx))))
	o := r.Observed
	if o.Model.Value != "claude-opus-5-5" || o.Model.Source != SourceStatusLine || o.Effort.Value != "high" ||
		o.Effort.Source != SourceStatusLine || o.Version.Value != "2.1.311" || o.Context == nil ||
		o.Context.Size != 200000 || o.Context.Used == nil || *o.Context.Used != 84000 || o.Context.Percent == nil || *o.Context.Percent != 42 ||
		o.Context.Source != SourceStatusLine || !o.Context.At.Equal(time.Unix(2020, 0)) {
		t.Fatalf("status line values: %+v %+v", o, o.Context)
	}
	if o.ID != convA || o.Diverged != nil || r.Resume.Outcome != OutcomeResumed {
		t.Fatalf("a status line never changes identity, divergence or outcome: %+v %+v", o, r.Resume)
	}
	// A later partial hook cannot update the pair. A complete status line
	// without context or version keeps those groups.
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 30, "Stop", func(o *observe.Observation) { o.Effort = "max" }),
		line(3, 40, observe.StatusLine, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "claude-fable-5-1", "max" })))
	if o.Effort.Value != "max" || o.Effort.Source != SourceStatusLine || o.Model.Value != "claude-fable-5-1" ||
		o.Version.Value != "2.1.311" || *o.Context.Percent != 42 {
		t.Fatalf("partial reports: %+v", o)
	}
	r.applyDefault(result(3, observe.HealthOK, line(3, 50, observe.StatusLine, statusLine("", "", &observe.Context{Size: 1000000, Used: -1, Percent: 0}))))
	if o.Context.Used != nil || o.Context.Size != 1000000 || o.Context.Percent == nil || *o.Context.Percent != 0 {
		t.Fatalf("a new context replaces the old one whole: %+v", o.Context)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	st := &Status{Provider: "claude", Policy: "keep (default)", Launch: launchView(r.Launch), Resume: resumeView(r.Resume), Observed: observedView(r.Observed)}
	if got := st.Line(); !strings.Contains(got, "observation ok") {
		t.Fatalf("line = %q", got)
	}
	lines := strings.Join(st.Observed.Lines(), "\n")
	for _, want := range []string{
		"model claude-fable-5-1 (agent-reported by statusline at 1970-01-01T00:34:00Z",
		"effort max (agent-reported by statusline at",
		"version 2.1.311 (agent-reported by statusline at",
		"context 0% of 1000000 tokens (agent-reported by statusline at",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("lines lack %q:\n%s", want, lines)
		}
	}
}

func TestValidateBoundsObservedValues(t *testing.T) {
	used, pct1, pct101 := int64(-2), 1, 101
	for name, edit := range map[string]func(*Observed){
		"source":              func(o *Observed) { o.Model = &ObservedValue{Value: "m", Source: "configured"} },
		"version":             func(o *Observed) { o.Version = &ObservedValue{Value: strings.Repeat("9", 33)} },
		"context size":        func(o *Observed) { o.Context = &ObservedContext{Size: 0, Percent: &pct1} },
		"percent":             func(o *Observed) { o.Context = &ObservedContext{Size: 10, Percent: &pct101} },
		"used":                func(o *Observed) { o.Context = &ObservedContext{Size: 10, Percent: &pct1, Used: &used} },
		"used only, none":     func(o *Observed) { o.Context = &ObservedContext{} },
		"used only, negative": func(o *Observed) { o.Context = &ObservedContext{Used: &used} },
		"state kind":          func(o *Observed) { o.State = &ObservedState{Kind: "busy", Source: SourceHook} },
		"state source":        func(o *Observed) { o.State = &ObservedState{Kind: observe.StateIdle} },
		"ctx source":          func(o *Observed) { o.Context = &ObservedContext{Size: 10, Percent: &pct1, Source: "configured"} },
	} {
		r := resuming()
		r.BeginObservation(3, observe.HealthOK, "")
		edit(r.Observed)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	r := resuming()
	r.BeginObservation(3, observe.HealthOK, "")
	r.Observed.Model = &ObservedValue{Value: "m"}
	if err := r.Validate(); err != nil {
		t.Fatal("a value stored before sources existed stays valid:", err)
	}
}

// Each report group is replaced whole, only by a report that carries it: a
// later report without plan fields keeps the plan and the time a box
// observed it (DESIGN-r3.1 section 3).
func TestApplyKeepsEachGroupUntilAReportCarriesIt(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "resume"))))
	cost, lines, warm, est := 0.52, int64(120), true, true
	reset := time.Unix(1793136000, 0).UTC()
	r.applyDefault(result(3, observe.HealthOK, line(3, 20, observe.StatusLine, func(o *observe.Observation) {
		o.SessionID = convA
		o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 29, ResetsAt: reset}, {Name: "week", Used: 16}}}
		o.Session = &observe.Session{CostUSD: &cost, CostEstimate: &est, LinesAdded: &lines, CacheWarm: &warm}
	})))
	o := r.Observed
	if o.Plan == nil || len(o.Plan.Windows) != 2 || o.Plan.Windows[0] != (ObservedWindow{Name: "5h", Used: 29, ResetsAt: reset}) ||
		o.Plan.Source != SourceStatusLine || o.Plan.Session != convA || !o.Plan.At.Equal(time.Unix(2020, 0)) {
		t.Fatalf("plan: %+v", o.Plan)
	}
	if o.Session == nil || *o.Session.CostUSD != 0.52 || !*o.Session.CostEstimate || *o.Session.LinesAdded != 120 || !*o.Session.CacheWarm {
		t.Fatalf("session: %+v", o.Session)
	}
	// A cost-only status line replaces the session group whole and keeps the
	// plan with its earlier time; a hook without either changes neither.
	later := 0.61
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 30, observe.StatusLine, func(o *observe.Observation) {
			o.SessionID = convA
			o.Session = &observe.Session{CostUSD: &later}
		}),
		line(3, 40, "Stop", func(o *observe.Observation) { o.SessionID, o.Effort = convA, "high" })))
	if !o.Plan.At.Equal(time.Unix(2020, 0)) || len(o.Plan.Windows) != 2 {
		t.Fatalf("a report without plan fields keeps the plan and its time: %+v", o.Plan)
	}
	if *o.Session.CostUSD != 0.61 || o.Session.CostEstimate != nil || o.Session.LinesAdded != nil || !o.Session.At.Equal(time.Unix(2030, 0)) {
		t.Fatalf("the session group is replaced whole: %+v", o.Session)
	}
	// A query of the box's own thread (Codex) sets the plan, labelled query.
	r.applyDefault(result(3, observe.HealthOK, line(3, 50, observe.Query, func(o *observe.Observation) {
		o.SessionID, o.Model, o.Effort = convA, "gpt-5.6-luna", "high"
		unlimited := true
		o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 105}}, Name: "pro",
			Credits: &observe.Credits{Unlimited: &unlimited}}
	})))
	if o.Plan.Source != SourceQuery || o.Plan.Name != "pro" || o.Plan.Windows[0].Used != 105 ||
		o.Plan.Credits == nil || !*o.Plan.Credits.Unlimited {
		t.Fatalf("query plan: %+v", o.Plan)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := strictyaml.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Record
	if err := strictyaml.Decode(raw, &back); err != nil || back.Validate() != nil ||
		back.Observed.Plan.Windows[0].Used != 105 || *back.Observed.Session.CostUSD != 0.61 {
		t.Fatalf("round trip: %v %+v", err, back.Observed)
	}
}

// A late Codex plan line changes only the plan, with its own time: never a
// newer model, effort or waiting state, nor another thread's box.
func TestApplyAPlanLineChangesOnlyThePlan(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "resume"))))
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 20, observe.Query, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "gpt-new", "xhigh" }),
		line(3, 30, "PermissionRequest", func(o *observe.Observation) { o.SessionID, o.State = convA, observe.StateWaitingPermission }),
		line(3, 40, observe.PlanLine, func(o *observe.Observation) {
			o.SessionID = convA
			o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 41}}}
		}),
		line(3, 50, observe.PlanLine, func(o *observe.Observation) {
			o.SessionID = convB
			o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 99}}}
		})))
	o := r.Observed
	if o.Model.Value != "gpt-new" || o.Effort.Value != "xhigh" || o.State.Kind != observe.StateWaitingPermission {
		t.Fatalf("model, effort and the wait stay: %+v %+v %+v", o.Model, o.Effort, o.State)
	}
	if o.Plan == nil || o.Plan.Windows[0].Used != 41 || o.Plan.Source != SourceQuery || !o.Plan.At.Equal(time.Unix(2040, 0)) {
		t.Fatalf("the plan line sets the plan with its own time, another thread's never: %+v", o.Plan)
	}
}

// A box's own plan and session reach its view with their times and source,
// without the conversation they were reported for, and as copies.
func TestObservedViewCarriesPlanAndSession(t *testing.T) {
	at, unlimited, cost, estimate, lines := time.Unix(2000, 0).UTC(), true, 0.52, true, int64(7)
	o := &Observed{
		Plan: &ObservedPlan{Windows: []ObservedWindow{{Name: "5h", Used: 105, ResetsAt: at.Add(time.Hour)}}, Name: "pro",
			Credits: &ObservedCredits{Unlimited: &unlimited, Balance: "12.5"}, Source: SourceQuery, Session: convA, At: at, ReadAt: at.Add(time.Second)},
		Session: &ObservedSession{CostUSD: &cost, CostEstimate: &estimate, LinesAdded: &lines, Source: SourceStatusLine, Session: convA, At: at, ReadAt: at},
	}
	v := observedView(o)
	p, ss := v.Plan, v.Session
	if p == nil || len(p.Windows) != 1 || p.Windows[0].Used != 105 || !p.Windows[0].ResetsAt.Equal(at.Add(time.Hour)) || p.Name != "pro" ||
		p.Credits == nil || !*p.Credits.Unlimited || p.Credits.Balance != "12.5" || p.Source != SourceQuery || !p.At.Equal(at) || !p.ReadAt.Equal(at.Add(time.Second)) {
		t.Fatalf("plan view: %+v", p)
	}
	if ss == nil || *ss.CostUSD != 0.52 || !*ss.CostEstimate || *ss.LinesAdded != 7 || ss.LinesRemoved != nil || ss.Source != SourceStatusLine || !ss.At.Equal(at) {
		t.Fatalf("session view: %+v", ss)
	}
	*o.Session.CostUSD, *o.Plan.Credits.Unlimited, o.Plan.Windows[0].Used = 9, false, 1
	if *ss.CostUSD != 0.52 || !*p.Credits.Unlimited || p.Windows[0].Used != 105 {
		t.Fatal("the view shares the record's values")
	}
	if raw, err := json.Marshal(v); err != nil || strings.Contains(string(raw), convA) {
		t.Fatalf("the view leaks the reported conversation: %s %v", raw, err)
	}
}

// Codex's reset credits and ordinary included usage not allowed are folded
// into the plan with its windows, reach the view as copies and are saved
// only when they say something, so a record whose plans never carried them
// keeps the format an older controller loads. A later plan without them
// replaces the group whole and clears them.
func TestApplyCarriesResetCreditsAndUsageBlockedOnlyWhenPresent(t *testing.T) {
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 40, observe.PlanLine, func(o *observe.Observation) {
			o.SessionID = convA
			o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 100}}, Name: "plus", ResetCredits: 2, UsageBlocked: true}
		})))
	p := r.Observed.Plan
	if p == nil || p.ResetCredits != 2 || p.UsageAllowed == nil || *p.UsageAllowed {
		t.Fatalf("folded with the windows: %+v", p)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := strictyaml.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "reset_credits: 2") || !strings.Contains(string(raw), "usage_allowed: false") {
		t.Fatalf("saved:\n%s", raw)
	}
	var back Record
	if err := strictyaml.Decode(raw, &back); err != nil || back.Validate() != nil ||
		back.Observed.Plan.ResetCredits != 2 || *back.Observed.Plan.UsageAllowed {
		t.Fatalf("the record saves and loads: %v %+v", err, back.Observed)
	}
	v := observedView(r.Observed)
	if v.Plan == nil || v.Plan.ResetCredits != 2 || !v.Plan.UsageBlocked() {
		t.Fatalf("view: %+v", v.Plan)
	}
	*r.Observed.Plan.UsageAllowed = true
	if !v.Plan.UsageBlocked() {
		t.Fatal("the view shares the record's value")
	}
	*r.Observed.Plan.UsageAllowed = false

	r.applyDefault(result(3, observe.HealthOK, line(3, 50, observe.PlanLine, func(o *observe.Observation) {
		o.SessionID = convA
		o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 3}}, Name: "plus"}
	})))
	if p := r.Observed.Plan; p.ResetCredits != 0 || p.UsageAllowed != nil || p.Windows[0].Used != 3 {
		t.Fatalf("replaced whole: %+v", p)
	}
	raw, err = strictyaml.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "reset_credits") || strings.Contains(string(raw), "usage_allowed") {
		t.Fatalf("nothing saved without a value:\n%s", raw)
	}
}

// A delayed older report never replaces a newer reading; the cursor still
// advances past it.
func TestApplyKeepsTheNewestPlanByObservedTime(t *testing.T) {
	r := resuming()
	plan := func(used int, at int64) observe.Observation {
		o := line(3, at, observe.StatusLine, func(o *observe.Observation) {
			o.SessionID = convA
			o.Plan = &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: used}}}
		})
		return o
	}
	late := plan(29, 59)
	late.Offset = 70 // appended after the newer one, observed before it
	r.applyDefault(result(3, observe.HealthOK, plan(41, 60), late))
	if got := r.Observed.Plan; got.Windows[0].Used != 41 || !got.At.Equal(time.Unix(2060, 0)) {
		t.Fatalf("the 14:00 reading stays: %+v", got)
	}
	r.applyDefault(result(3, observe.HealthOK, func() observe.Observation { o := plan(50, 60); o.Offset = 80; return o }()))
	if r.Observed.Plan.Windows[0].Used != 50 {
		t.Fatalf("an equal time follows the file order: %+v", r.Observed.Plan)
	}
}

// A report whose session group was dropped (only an unstorable time) still
// saves its model and cursor; the previous cost keeps its original time.
func TestApplySavesAReportWithoutASessionGroup(t *testing.T) {
	r := resuming()
	cost := 0.52
	r.applyDefault(result(3, observe.HealthOK, line(3, 20, observe.StatusLine, func(o *observe.Observation) {
		o.SessionID, o.Model, o.Effort = convA, "m1", "low"
		o.Session = &observe.Session{CostUSD: &cost}
	})))
	r.applyDefault(result(3, observe.HealthOK, line(3, 30, observe.StatusLine, func(o *observe.Observation) {
		o.SessionID, o.Model, o.Effort = convA, "m2", "high"
	})))
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if o := r.Observed; o.Model.Value != "m2" || *o.Session.CostUSD != 0.52 || !o.Session.At.Equal(time.Unix(2020, 0)) {
		t.Fatalf("model updated, cost kept at its time: %+v %+v", o.Model, o.Session)
	}
	var cur observe.Cursor
	if err := cur.UnmarshalText(r.Observed.Cursor); err != nil || cur.Offset != 30 {
		t.Fatalf("cursor advanced: %+v %v", cur, err)
	}
	raw, err := strictyaml.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Record
	if err := strictyaml.Decode(raw, &back); err != nil || back.Validate() != nil || back.Observed.Model.Value != "m2" {
		t.Fatalf("the record saves and loads: %v", err)
	}
}

// The last time a box record can store survives a save and load; the next
// second is refused by the record checks.
func TestObservedTimesSurviveASaveAndLoad(t *testing.T) {
	last, next := time.Unix(observe.EpochLimit-1, 0).UTC(), time.Unix(observe.EpochLimit, 0).UTC()
	cost := 0.5
	for _, tc := range []struct {
		at   time.Time
		want bool
	}{{last, true}, {next, false}} {
		r := resuming()
		r.BeginObservation(3, observe.HealthOK, "")
		r.Observed.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "5h", Used: 1, ResetsAt: tc.at}}, Source: SourceStatusLine}
		r.Observed.Session = &ObservedSession{CostUSD: &cost, CacheExpires: tc.at, Source: SourceStatusLine}
		if err := r.Validate(); (err == nil) != tc.want {
			t.Fatalf("%v: validate %v", tc.at, err)
		}
		if !tc.want {
			continue
		}
		raw, err := strictyaml.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var back Record
		if err := strictyaml.Decode(raw, &back); err != nil || back.Validate() != nil ||
			!back.Observed.Plan.Windows[0].ResetsAt.Equal(last) || !back.Observed.Session.CacheExpires.Equal(last) {
			t.Fatalf("round trip of %v: %v", tc.at, err)
		}
	}
}

func TestValidateBoundsObservedPlanAndSession(t *testing.T) {
	neg, cost, yes := int64(-1), 0.5, true
	for name, edit := range map[string]func(*Observed){
		"empty plan":       func(o *Observed) { o.Plan = &ObservedPlan{} },
		"window name":      func(o *Observed) { o.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "Five Hours", Used: 1}}} },
		"duplicate window": func(o *Observed) { o.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "5h"}, {Name: "5h"}}} },
		"used over limit": func(o *Observed) {
			o.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "5h", Used: observe.PercentLimit + 1}}}
		},
		"plan name":      func(o *Observed) { o.Plan = &ObservedPlan{Name: "P\x07ro"} },
		"plan source":    func(o *Observed) { o.Plan = &ObservedPlan{Name: "Pro", Source: "configured"} },
		"empty credits":  func(o *Observed) { o.Plan = &ObservedPlan{Credits: &ObservedCredits{}} },
		"credit balance": func(o *Observed) { o.Plan = &ObservedPlan{Credits: &ObservedCredits{Balance: "lots"}} },
		"negative reset credits": func(o *Observed) {
			o.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "5h", Used: 1}}, ResetCredits: -1}
		},
		"usage allowed saved": func(o *Observed) {
			o.Plan = &ObservedPlan{Windows: []ObservedWindow{{Name: "5h", Used: 1}}, UsageAllowed: &yes}
		},
		"empty session":        func(o *Observed) { o.Session = &ObservedSession{} },
		"estimate, no cost":    func(o *Observed) { o.Session = &ObservedSession{CostEstimate: &yes} },
		"negative lines":       func(o *Observed) { o.Session = &ObservedSession{LinesAdded: &neg} },
		"session conversation": func(o *Observed) { o.Session = &ObservedSession{CostUSD: &cost, Session: "not-a-uuid"} },
	} {
		r := resuming()
		r.BeginObservation(3, observe.HealthOK, "")
		edit(r.Observed)
		if r.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

// Current is the last observed conversation: every main start but a compact
// sets it, the same ID only refreshes its times and generation, and subagent
// or other-generation lines never touch it.
func TestApplyCurrentFollowsTheLastMainStart(t *testing.T) {
	for _, source := range []string{"startup", "resume", "clear", "fork", ""} {
		r := resuming()
		r.applyDefault(result(3, observe.HealthOK, line(3, 10, "SessionStart", start(convB, source))))
		if c := r.Current; c == nil || c.ID != convB || c.Source != source || c.Generation != 3 || !c.At.Equal(time.Unix(2010, 0)) {
			t.Errorf("%q: %+v", source, r.Current)
		}
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 20, "SessionStart", start(convB, "compact")),
		line(3, 30, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Subagent = convB, "startup", true }),
	))
	if c := r.Current; c == nil || c.ID != convA || c.Source != "resume" || !c.At.Equal(time.Unix(2010, 0)) {
		t.Fatalf("compact and subagent lines keep the current conversation: %+v", r.Current)
	}
	r.applyDefault(result(4, observe.HealthOK, line(4, 40, "SessionStart", start(convB, "clear"))))
	if r.Current.ID != convA {
		t.Fatalf("another generation's report set the current conversation: %+v", r.Current)
	}
	r.applyDefault(result(3, observe.HealthOK, line(3, 50, "SessionStart", start(convA, "clear"))))
	if c := r.Current; c.ID != convA || c.Source != "resume" || !c.At.Equal(time.Unix(2050, 0)) || c.Generation != 3 {
		t.Fatalf("the same conversation only refreshes its times: %+v", c)
	}
	r.applyDefault(result(3, observe.HealthOK, line(3, 60, "SessionStart", start(convB, "clear"))))
	if r.Current.ID != convB || r.Current.Source != "clear" || r.Assigned.ID != convA {
		t.Fatalf("a switch sets current and leaves the assignment: %+v %+v", r.Current, r.Assigned)
	}
}

// A learn launch's first main report names the conversation; without one the
// record stays without an assignment.
func TestApplyLearnsTheFirstReportedConversation(t *testing.T) {
	learning := func() *Record {
		r := NewRecord(scope)
		if err := r.Allocate(KindLearn, t0); err != nil {
			t.Fatal(err)
		}
		r.Launch.State = StateLaunched
		return r
	}
	r := learning()
	r.applyDefault(result(1, observe.HealthNoReport))
	if r.Assigned != nil || r.Current != nil || r.Validate() != nil {
		t.Fatalf("no report learns nothing: %+v %v", r.Assigned, r.Validate())
	}
	r.applyDefault(result(1, observe.HealthOK,
		line(1, 10, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Subagent = convB, "startup", true }),
		line(1, 20, "SessionStart", start(convA, "startup")),
		line(1, 30, "SessionStart", start(convB, "clear")),
	))
	if a := r.Assigned; a == nil || a.ID != convA || a.Source != AssignedLearned || !a.At.Equal(time.Unix(2020, 0)) {
		t.Fatalf("the first main report is learned: %+v", r.Assigned)
	}
	if r.Current.ID != convB || r.Divergence() == nil || r.Divergence().ID != convB || r.Validate() != nil {
		t.Fatalf("a later switch is current and a divergence: %+v %+v", r.Current, r.Divergence())
	}
	if err := r.Allocate(KindLearn, t0); err == nil {
		t.Fatal("a learn launch replaced a learned conversation")
	}
}

// A Codex launch: hooks report identity and model (also on Stop), the
// SubagentStart of a child thread is kept out of box values, a compaction
// keeps the current conversation, and a query line sets model and effort.
func TestApplyFoldsCodexReports(t *testing.T) {
	r := NewRecord(scope)
	r.Provider = "codex"
	if err := r.Allocate(KindLearn, t0); err != nil {
		t.Fatal(err)
	}
	r.Launch.State = StateLaunched
	model := func(m string, edit func(*observe.Observation)) func(*observe.Observation) {
		return func(o *observe.Observation) {
			if edit != nil {
				edit(o)
			}
			o.Model = m
		}
	}
	r.applyDefault(result(1, observe.HealthOK,
		line(1, 10, "SessionStart", model("gpt-5.6-luna", start(convA, "startup"))),
		line(1, 20, observe.Query, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "gpt-5.6-luna", "high" }),
		line(1, 30, "SubagentStart", func(o *observe.Observation) { o.SessionID, o.Model, o.Subagent = convB, "gpt-5.6-mini", true }),
		line(1, 40, "SessionStart", start(convA, "compact")),
		line(1, 50, "Stop", model("gpt-5.6-sol", func(o *observe.Observation) { o.SessionID = convA })),
	))
	if a := r.Assigned; a == nil || a.ID != convA || a.Source != AssignedLearned {
		t.Fatalf("the first main start is learned: %+v", r.Assigned)
	}
	if r.Current == nil || r.Current.ID != convA || r.Current.Source != "startup" || r.Divergence() != nil {
		t.Fatalf("a compaction keeps the conversation: %+v %+v", r.Current, r.Divergence())
	}
	o := r.Observed
	if o.Model == nil || o.Model.Value != "gpt-5.6-luna" || o.Model.Source != SourceQuery {
		t.Fatalf("the complete query remains the selection: %+v", o.Model)
	}
	if o.Effort == nil || o.Effort.Value != "high" || o.Effort.Source != SourceQuery {
		t.Fatalf("the daemon read's effort: %+v", o.Effort)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	st := &Status{Provider: "codex", Observed: observedView(r.Observed)}
	if lines := strings.Join(st.Observed.Lines(), "\n"); !strings.Contains(lines, "effort high (agent-reported by query at") {
		t.Fatalf("box session names the query source:\n%s", lines)
	}
}

// A query line is the daemon's read of the thread it names: it applies only
// while that thread is the conversation folded so far (current, else
// assigned), and never sets one. archyAstra's repro: a read of A, a switch to
// B, then A's result arrives and is dropped; an unlabelled line from an older
// writer is dropped too.
func TestApplyAppliesAQueryOnlyToItsThread(t *testing.T) {
	query := func(off int64, id, model, state string) observe.Observation {
		return line(3, off, observe.Query, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort, o.State = id, model, "high", state })
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK,
		query(1, convA, "model-a", observe.StateWorking),
		line(3, 2, "SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Model = convB, "resume", "model-b" }),
		query(3, convA, "stale-a", observe.StateIdle),
		query(4, "", "unlabelled", observe.StateIdle)))
	o := r.Observed
	if r.Current == nil || r.Current.ID != convB {
		t.Fatalf("the switch is folded: %+v", r.Current)
	}
	if o.Model != nil || o.Effort != nil {
		t.Fatalf("a stale or unlabelled read overwrote the new thread's values: %+v %+v", o.Model, o.Effort)
	}
	if o.State == nil || o.State.Kind != observe.StateWorking || o.State.Source != SourceQuery {
		t.Fatalf("only the matching read's state stands: %+v", o.State)
	}
	// Before any start report, the assigned conversation is the one read.
	r = resuming()
	r.applyDefault(result(3, observe.HealthOK, query(1, convB, "other", ""), query(2, convA, "assigned", "")))
	if r.Observed.Model == nil || r.Observed.Model.Value != "assigned" || r.Current != nil || r.Observed.ID != "" {
		t.Fatalf("a query applied to the wrong thread or set identity: %+v %+v", r.Observed, r.Current)
	}
}

// A query's version is folded with its model and effort, only for its own
// thread: a read of another conversation sets nothing, and a query without a
// version keeps the one already known.
func TestApplyFoldsAQueryVersionOnlyForItsThread(t *testing.T) {
	query := func(off int64, id, version string) observe.Observation {
		return line(3, off, observe.Query, func(o *observe.Observation) {
			o.SessionID, o.Model, o.Effort, o.Version = id, "gpt-6-astra", "high", version
		})
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, query(1, convA, "0.166.0"), query(2, convB, "9.9.9"), query(3, convA, "")))
	v := r.Observed.Version
	if v == nil || v.Value != "0.166.0" || v.Source != SourceQuery {
		t.Fatalf("the matching read's version, from the query: %+v", v)
	}
}

// The latest state report wins, in line order; a status line or query line
// without a state resolves a waiting state to working, and nothing else
// changes a state without reporting one. Subagent lines never touch it.
func TestApplyFoldsTheAgentState(t *testing.T) {
	state := func(s string) func(*observe.Observation) { return func(o *observe.Observation) { o.State = s } }
	for _, tc := range []struct {
		name  string
		lines []observe.Observation
		want  string
		src   string
	}{
		{"prompt then status line resolves", []observe.Observation{
			line(3, 1, "Notification", state(observe.StateWaitingPermission)),
			line(3, 2, observe.StatusLine, nil)}, observe.StateWorking, SourceStatusLine},
		{"prompt then Stop", []observe.Observation{
			line(3, 1, "Notification", state(observe.StateWaitingInput)),
			line(3, 2, "Stop", state(observe.StateIdle))}, observe.StateIdle, SourceHook},
		{"failed then prompt", []observe.Observation{
			line(3, 1, "StopFailure", state(observe.StateFailed)),
			line(3, 2, "UserPromptSubmit", state(observe.StateWorking))}, observe.StateWorking, SourceHook},
		{"idle prompt", []observe.Observation{
			line(3, 1, "UserPromptSubmit", state(observe.StateWorking)),
			line(3, 2, "Notification", state(observe.StateIdle))}, observe.StateIdle, SourceHook},
		{"a query without state leaves working", []observe.Observation{
			line(3, 1, "UserPromptSubmit", state(observe.StateWorking)),
			line(3, 2, observe.Query, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "m", "high" })}, observe.StateWorking, SourceHook},
		{"a query resolves a wait", []observe.Observation{
			line(3, 1, "PermissionRequest", state(observe.StateWaitingPermission)),
			line(3, 2, observe.Query, func(o *observe.Observation) { o.SessionID, o.Model, o.Effort = convA, "m", "high" })}, observe.StateWorking, SourceQuery},
		{"a query of another thread keeps a wait", []observe.Observation{
			line(3, 1, "PermissionRequest", state(observe.StateWaitingPermission)),
			line(3, 2, observe.Query, func(o *observe.Observation) {
				o.SessionID, o.Model, o.Effort, o.State = convB, "m", "high", observe.StateIdle
			})}, observe.StateWaitingPermission, SourceHook},
		{"a hook without state keeps a wait", []observe.Observation{
			line(3, 1, "Notification", state(observe.StateWaitingDialog)),
			line(3, 2, "Stop", func(o *observe.Observation) { o.Effort = "max" })}, observe.StateWaitingDialog, SourceHook},
		{"subagent lines never touch it", []observe.Observation{
			line(3, 1, "Stop", state(observe.StateIdle)),
			line(3, 2, "SubagentStop", func(o *observe.Observation) { o.Subagent = true; o.State = observe.StateWorking })}, observe.StateIdle, SourceHook},
	} {
		r := resuming()
		r.applyDefault(result(3, observe.HealthOK, tc.lines...))
		s := r.Observed.State
		if s == nil || s.Kind != tc.want || s.Source != tc.src {
			t.Errorf("%s: %+v, want %s from %s", tc.name, s, tc.want, tc.src)
		}
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 1, observe.StatusLine, nil)))
	if r.Observed.State != nil {
		t.Fatalf("no state report leaves the state unknown: %+v", r.Observed.State)
	}
	// Used tokens alone are a context of unknown size, from any context line.
	r.applyDefault(result(3, observe.HealthOK, line(3, 2, "PostModelRequest", func(o *observe.Observation) {
		o.Context = &observe.Context{Used: 172000, Percent: -1}
	})))
	c := r.Observed.Context
	if c == nil || c.Size != 0 || c.Percent != nil || c.Used == nil || *c.Used != 172000 || c.Source != SourceHook || r.Validate() != nil {
		t.Fatalf("used-only context: %+v %v", c, r.Validate())
	}
	st := &Status{Provider: "codex", Policy: "keep (default)", Launch: launchView(r.Launch), Resume: resumeView(r.Resume), Observed: observedView(r.Observed)}
	if got := strings.Join(st.ReportLines(true), "\n"); !strings.Contains(got, "context 172000 tokens used") {
		t.Fatalf("line = %q", got)
	}
	// Text views name a wait for people, on the line and in the details.
	r.applyDefault(result(3, observe.HealthOK, line(3, 3, "PermissionRequest", func(o *observe.Observation) { o.State = observe.StateWaitingPermission })))
	st.Observed = observedView(r.Observed)
	if got := strings.Join(st.ReportLines(true), "\n"); !strings.Contains(got, "state waiting for permission") {
		t.Fatalf("line = %q", got)
	}
	if got := strings.Join(st.Observed.Lines(), "\n"); !strings.Contains(got, "state waiting for permission (agent-reported by") {
		t.Fatalf("lines:\n%s", got)
	}
}

// A Codex turn through its hooks: a prompt submit is working, a model
// request gives the tokens used only, a permission request waits, and the
// Stop is idle.
func TestApplyFoldsCodexStateAndUsedContext(t *testing.T) {
	r := NewRecord(scope)
	r.Provider = "codex"
	if err := r.Allocate(KindLearn, t0); err != nil {
		t.Fatal(err)
	}
	r.Launch.State = StateLaunched
	state := func(s string) func(*observe.Observation) { return func(o *observe.Observation) { o.State = s } }
	steps := []struct {
		ob   observe.Observation
		want string
	}{
		{line(1, 10, "SessionStart", start(convA, "startup")), ""},
		{line(1, 20, "UserPromptSubmit", state(observe.StateWorking)), observe.StateWorking},
		{line(1, 30, "PostModelRequest", func(o *observe.Observation) { o.Context = &observe.Context{Used: 172000, Percent: -1} }), observe.StateWorking},
		{line(1, 40, "PermissionRequest", state(observe.StateWaitingPermission)), observe.StateWaitingPermission},
		{line(1, 50, "Stop", state(observe.StateIdle)), observe.StateIdle},
	}
	var obs []observe.Observation
	for _, step := range steps {
		obs = append(obs, step.ob)
		r.applyDefault(result(1, observe.HealthOK, obs...))
		got := ""
		if s := r.Observed.State; s != nil {
			got = s.Kind
		}
		if got != step.want {
			t.Fatalf("after %s: state %q, want %q", step.ob.Event, got, step.want)
		}
	}
	c := r.Observed.Context
	if c == nil || c.Used == nil || *c.Used != 172000 || c.Size != 0 || c.Percent != nil {
		t.Fatalf("the tokens used, with no window or percentage: %+v", c)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// A completed model request clears only a failed request of the same
// conversation (Codex, their only writer, retries a failed request itself);
// it never turns idle, a wait or an unknown state into working, and no other
// report recovers a failure. Claude's StopFailure keeps its meaning.
func TestApplyClearsACodexFailureOnlyOnACompletedRequest(t *testing.T) {
	codex := func(t *testing.T) *Record {
		t.Helper()
		r := NewRecord(scope)
		r.Provider = "codex"
		if err := r.Allocate(KindLearn, t0); err != nil {
			t.Fatal(err)
		}
		r.Launch.State = StateLaunched
		return r
	}
	request := func(off int64, session, state string) observe.Observation {
		return line(1, off, "PostModelRequest", func(o *observe.Observation) {
			o.SessionID, o.State, o.Context = session, state, &observe.Context{Used: off, Percent: -1}
		})
	}
	kind := func(r *Record) string {
		if s := r.Observed.State; s != nil {
			return s.Kind
		}
		return ""
	}
	started := line(1, 10, "SessionStart", start(convA, "startup"))
	failed := request(20, convA, observe.StateFailed)

	// Recovery, failure again, recovery: in one batch and in separate reads.
	seq := []observe.Observation{started, failed, request(30, convA, observe.StateWorking), request(40, convA, observe.StateFailed), request(50, convA, observe.StateWorking)}
	want := []string{"", observe.StateFailed, observe.StateWorking, observe.StateFailed, observe.StateWorking}
	r := codex(t)
	for i := range seq {
		r.applyDefault(result(1, observe.HealthOK, seq[:i+1]...))
		if got := kind(r); got != want[i] {
			t.Fatalf("after report %d: %q, want %q", i, got, want[i])
		}
	}
	if s := r.Observed.State; s.At != seq[4].AgentTS || s.ReadAt != seq[4].ReadAt || s.Source != SourceHook {
		t.Fatalf("the recovery is stamped by the completed request: %+v", s)
	}
	if r.applyDefault(result(1, observe.HealthOK, seq...)) {
		t.Fatal("the same read applied again changes the record")
	}
	batch := codex(t)
	batch.applyDefault(result(1, observe.HealthOK, seq...))
	if kind(batch) != observe.StateWorking || *batch.Observed.Context.Used != 50 {
		t.Fatalf("one batch: %+v", batch.Observed)
	}

	// Nothing else recovers a failure. A skipped recovery still takes the
	// tokens used, unless they are another conversation's.
	for name, ob := range map[string]observe.Observation{
		"stateless request": request(30, convA, ""),
		"query":             line(1, 30, observe.Query, start(convA, "")),
		"status line":       line(1, 30, observe.StatusLine, nil),
		"other session":     request(30, convB, observe.StateWorking),
		"no session":        request(30, "", observe.StateWorking),
		"subagent":          line(1, 30, "PostModelRequest", func(o *observe.Observation) { o.SessionID, o.State, o.Subagent = convA, observe.StateWorking, true }),
	} {
		r := codex(t)
		r.applyDefault(result(1, observe.HealthOK, started, failed, ob))
		if kind(r) != observe.StateFailed {
			t.Fatalf("%s recovered the failure: %+v", name, r.Observed.State)
		}
		if want := map[string]int64{"no session": 30, "other session": 20}[name]; want > 0 && (r.Observed.Context == nil || *r.Observed.Context.Used != want) {
			t.Fatalf("%s: want %d tokens used: %+v", name, want, r.Observed.Context)
		}
	}
	old := codex(t)
	old.applyDefault(result(1, observe.HealthOK, started, failed, line(0, 30, "PostModelRequest", func(o *observe.Observation) { o.SessionID, o.State = convA, observe.StateWorking })))
	if kind(old) != observe.StateFailed {
		t.Fatal("a completed request of another generation recovered the failure")
	}

	// A completed request never turns another state into working.
	for name, before := range map[string][]observe.Observation{
		"idle":    {started, line(1, 20, "Stop", func(o *observe.Observation) { o.State = observe.StateIdle })},
		"waiting": {started, line(1, 20, "PermissionRequest", func(o *observe.Observation) { o.State = observe.StateWaitingPermission })},
		"unknown": {started},
	} {
		r := codex(t)
		r.applyDefault(result(1, observe.HealthOK, append(before, request(30, convA, observe.StateWorking))...))
		wantKind := map[string]string{"idle": observe.StateIdle, "waiting": observe.StateWaitingPermission, "unknown": ""}[name]
		if kind(r) != wantKind {
			t.Fatalf("a completed request changed %s into %q", name, kind(r))
		}
	}

	// After a switch to B, a completed request of A cannot recover B.
	switched := codex(t)
	switched.applyDefault(result(1, observe.HealthOK, started, line(1, 15, "SessionStart", start(convB, "startup")), request(20, convB, observe.StateFailed), request(30, convA, observe.StateWorking)))
	if kind(switched) != observe.StateFailed {
		t.Fatal("a completed request of the previous conversation recovered the current one")
	}

	// With no conversation known at all, nothing recovers and nothing is
	// learned; an assigned conversation alone is enough.
	unknown := codex(t)
	unknown.applyDefault(result(1, observe.HealthOK, request(20, "", observe.StateFailed), request(30, convA, observe.StateWorking)))
	if kind(unknown) != observe.StateFailed || unknown.Current != nil || unknown.Assigned != nil {
		t.Fatalf("an unknown conversation recovered or was learned: %+v %+v %+v", unknown.Observed.State, unknown.Current, unknown.Assigned)
	}
	assigned := resuming()
	assigned.Provider = "codex"
	assigned.applyDefault(result(3, observe.HealthOK,
		line(3, 20, "PostModelRequest", func(o *observe.Observation) { o.SessionID, o.State = convA, observe.StateFailed }),
		line(3, 30, "PostModelRequest", func(o *observe.Observation) { o.SessionID, o.State = convA, observe.StateWorking })))
	if kind(assigned) != observe.StateWorking || assigned.Current != nil {
		t.Fatalf("the assigned conversation's completed request: %+v", assigned.Observed.State)
	}

	// B's limit: a Codex Stop still reports idle over an unrecovered failure.
	stopped := codex(t)
	stopped.applyDefault(result(1, observe.HealthOK, started, failed, line(1, 30, "Stop", func(o *observe.Observation) { o.State = observe.StateIdle })))
	if kind(stopped) != observe.StateIdle {
		t.Fatalf("Codex failed then Stop: %q", kind(stopped))
	}

	// Claude's StopFailure ends a turn: stateless and context-only reports
	// keep it. (Its writer never records a model request; see
	// helpers/agent-observe/src/claude.rs.)
	claude := resuming()
	claude.applyDefault(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 20, "StopFailure", func(o *observe.Observation) { o.State = observe.StateFailed }),
		line(3, 30, observe.StatusLine, func(o *observe.Observation) { o.Context = &observe.Context{Size: 200000, Used: 1, Percent: 1} }),
		line(3, 40, observe.Query, start(convA, ""))))
	if kind(claude) != observe.StateFailed {
		t.Fatalf("Claude StopFailure was recovered: %q", kind(claude))
	}
}

func TestClassifiedStopFailureFollowsCurrentPrompt(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	rule := FoldFor(profile)
	r := resuming()
	const promptA = "ea17b26b-0777-4318-9c22-0fd629cfac00"
	const promptB = "ea17b26b-0777-4318-9c22-0fd629cfac01"
	state := func(prompt, kind, code string) func(*observe.Observation) {
		return func(o *observe.Observation) {
			o.SessionID, o.PromptID, o.State, o.ErrorCode = convA, prompt, kind, code
		}
	}
	r.Apply(result(3, observe.HealthOK,
		line(3, 10, "SessionStart", start(convA, "resume")),
		line(3, 20, "UserPromptSubmit", state(promptA, observe.StateWorking, "")),
		line(3, 30, "UserPromptSubmit", state(promptB, observe.StateWorking, "")),
		line(3, 40, "StopFailure", state(promptB, observe.StateFailed, "rate_limit")),
	), rule)
	current := r.Observed.State
	if current == nil || current.Category != "rate_limit" {
		t.Fatalf("current failure = %+v", current)
	}
	otherTurn := line(3, 50, "StopFailure", state(promptA, observe.StateFailed, "authentication_failed"))
	otherSession := line(3, 60, "StopFailure", state(promptB, observe.StateFailed, "authentication_failed"))
	otherSession.SessionID = convB
	subagent := line(3, 70, "StopFailure", state(promptB, observe.StateFailed, "authentication_failed"))
	subagent.Subagent = true
	unidentified := line(3, 80, "StopFailure", state("", observe.StateFailed, ""))
	oldGeneration := line(2, 90, "StopFailure", state(promptB, observe.StateFailed, "authentication_failed"))
	delayed := line(3, 100, "StopFailure", state(promptB, observe.StateFailed, "authentication_failed"))
	delayed.AgentTS = current.At.Add(-time.Second)
	otherSuccess := line(3, 110, "Stop", state(promptA, observe.StateIdle, ""))
	for _, ob := range []observe.Observation{otherTurn, otherSession, subagent, unidentified, oldGeneration, delayed, otherSuccess} {
		r.Apply(result(3, observe.HealthOK, ob), rule)
		if got := r.Observed.State; got != current {
			t.Fatalf("%s/%s at %d replaced the current failure: %+v", ob.Event, ob.PromptID, ob.Offset, got)
		}
	}

	r.Apply(result(3, observe.HealthOK, line(3, 120, "StopFailure", state(promptB, observe.StateFailed, "unknown"))), rule)
	if got := r.Observed.State; got.Kind != observe.StateFailed || got.Category != "" || got.At.Equal(current.At) {
		t.Fatalf("current final unknown left the prior category: %+v", got)
	}
	r.Apply(result(3, observe.HealthOK, line(3, 130, "Stop", state(promptB, observe.StateIdle, ""))), rule)
	if got := r.Observed.State; got.Kind != observe.StateIdle || got.Category != "" {
		t.Fatalf("current success did not clear failure: %+v", got)
	}
}

func TestClaudeFailureMappingUsesReportedVersion(t *testing.T) {
	p, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	mapping := FoldFor(p).Errors
	for _, c := range []struct {
		code, version string
		want          agentfailure.Category
	}{
		{"rate_limit", "", "rate_limit"},
		{"authentication_failed", "", "authentication"},
		{"oauth_org_not_allowed", "", "access"},
		{"cloud_credential_error", "", "cloud_credentials"},
		{"server_error", "", ""},
		{"server_error", "2.1.266", ""},
		{"server_error", "2.1.267-beta.1", ""},
		{"server_error", "2.1.267", "server_error"},
		{"server_error", "2.1.311", "server_error"},
		{"server_error", "unreadable", ""},
		{"unknown", "2.1.311", ""},
	} {
		if got := mapping.Category(agentprofile.StopFailureSource, c.code, c.version); got != c.want {
			t.Errorf("%s on %q = %q, want %q", c.code, c.version, got, c.want)
		}
	}
	if got := mapping.Category("other", "rate_limit", "2.1.311"); got != "" {
		t.Fatalf("wrong source classified as %q", got)
	}
}

func TestCodexFinalOnlyLabelsCurrentMainTurn(t *testing.T) {
	profile, err := agentprofile.Lookup("codex")
	if err != nil {
		t.Fatal(err)
	}
	r := resuming()
	rule := FoldFor(profile)
	const a = "b22f54e5-9a7e-41a6-a961-82beae0c4000"
	const b = "b22f54e5-9a7e-41a6-a961-82beae0c4001"
	report := func(at int64, event, thread, turn, kind, code string) observe.Observation {
		return line(3, at, event, func(o *observe.Observation) {
			o.SessionID, o.PromptID, o.State, o.ErrorCode = thread, turn, kind, code
		})
	}
	apply := func(lines ...observe.Observation) {
		r.Apply(result(3, observe.HealthOK, lines...), rule)
	}
	apply(line(3, 10, "SessionStart", start(convA, "resume")),
		report(15, "Stop", convA, a, observe.StateIdle, ""))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateIdle || r.Observed.PromptID != "" {
		t.Fatalf("Stop without a tracked submit did not preserve legacy state: %+v", s)
	}
	apply(report(20, "UserPromptSubmit", convA, a, observe.StateWorking, ""),
		report(30, "PostModelRequest", convA, "", observe.StateFailed, ""))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateWorking || s.Category != "" {
		t.Fatalf("a model attempt supplied a final failure: %+v", s)
	}
	apply(report(40, "codex_turn_final", convA, a, observe.StateFailed, "cyberPolicy"))
	if s := r.Observed.State; s == nil || s.Category != "policy_refusal" {
		t.Fatalf("the exact final did not classify: %+v", s)
	}
	child := report(90, "codex_turn_final", convA, a, observe.StateFailed, "usageLimitExceeded")
	child.Subagent = true
	apply(report(50, "Stop", convA, a, observe.StateIdle, ""),
		report(60, observe.Query, convA, "", observe.StateIdle, ""),
		report(70, "codex_turn_final", convA, b, observe.StateFailed, "usageLimitExceeded"),
		report(80, "codex_turn_final", convB, a, observe.StateFailed, "usageLimitExceeded"),
		child)
	if s := r.Observed.State; s == nil || s.Category != "policy_refusal" {
		t.Fatalf("a different report replaced the final label: %+v", s)
	}
	apply(report(100, "codex_turn_final", convA, a, observe.StateFailed, "unknown"))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateFailed || s.Category != "" {
		t.Fatalf("an unknown current final retained a category: %+v", s)
	}
	apply(report(110, "UserPromptSubmit", convA, b, observe.StateWorking, ""),
		report(120, observe.Query, convA, a, observe.StateIdle, ""),
		report(130, observe.Query, convA, "", observe.StateIdle, ""))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateWorking || s.Category != "" {
		t.Fatalf("an older or unscoped query changed the new turn: %+v", s)
	}
	apply(report(140, observe.Query, convA, b, observe.StateWaitingPermission, ""))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateWaitingPermission {
		t.Fatalf("a query for the current turn did not update its state: %+v", s)
	}
	apply(report(150, "codex_turn_final", convA, b, observe.StateIdle, ""))
	if s := r.Observed.State; s == nil || s.Kind != observe.StateIdle || s.Category != "" {
		t.Fatalf("a completed or interrupted turn left a label: %+v", s)
	}
}

func TestApplyKeepsNewerMetadataWhenOlderQueryAppendsLast(t *testing.T) {
	r := resuming()
	query := func(offset int64, model, effort, version string) observe.Observation {
		return line(3, offset, observe.Query, func(o *observe.Observation) {
			o.SessionID, o.Model, o.Effort, o.Version = convA, model, effort, version
		})
	}
	latest := query(2, "model-b", "high", "0.172.1")
	older := query(3, "model-a", "low", "0.172.0")
	older.AgentTS = latest.AgentTS.Add(-time.Second)
	older.ReadAt = latest.ReadAt.Add(time.Second)
	r.applyDefault(result(3, observe.HealthOK, latest))
	r.applyDefault(result(3, observe.HealthOK, older))
	assertMetadata := func(want observe.Observation) {
		t.Helper()
		for _, field := range []struct {
			name string
			got  *ObservedValue
			want string
		}{
			{"model", r.Observed.Model, want.Model},
			{"effort", r.Observed.Effort, want.Effort},
			{"version", r.Observed.Version, want.Version},
		} {
			if field.got == nil || field.got.Value != field.want ||
				!field.got.At.Equal(want.AgentTS) || !field.got.ReadAt.Equal(want.ReadAt) {
				t.Errorf("%s = %+v, want %s observed at %s and read at %s", field.name, field.got, field.want, want.AgentTS, want.ReadAt)
			}
		}
	}
	assertMetadata(latest)

	fresh := query(4, "model-c", "medium", "0.172.2")
	r.applyDefault(result(3, observe.HealthOK, fresh))
	assertMetadata(fresh)
}

// The name an agent reports beside its model's ID is what a person reads. The
// ID stays the value, and without a name it is shown itself.
func TestReportedModelNameIsShownAndTheIDIsKept(t *testing.T) {
	named := func(name string) func(*observe.Observation) {
		return func(o *observe.Observation) {
			statusLine("claude-opus-5-6", "high", nil)(o)
			o.ModelName = name
		}
	}
	r := resuming()
	r.applyDefault(result(3, observe.HealthOK, line(3, 20, observe.StatusLine, named("Opus 5.6"))))
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, o := range []*Observed{r.Observed, retainedReport(r.Observed)} {
		v := observedView(o)
		if v.Model.Value != "claude-opus-5-6" || v.Model.ModelText() != "Opus 5.6" {
			t.Fatalf("named model: %+v", v.Model)
		}
		if got := strings.Join(v.ReportLines(true), "\n"); !strings.Contains(got, "Model: Opus 5.6 · Effort: high") {
			t.Fatalf("report lines:\n%s", got)
		}
	}
	if got := r.Observed.Model.Value; got != "claude-opus-5-6" {
		t.Fatalf("a resume carries %q", got)
	}
	r.applyDefault(result(3, observe.HealthOK, line(3, 30, observe.StatusLine, named(""))))
	if v := observedView(r.Observed); v.Model.ModelText() != "claude-opus-5-6" {
		t.Fatalf("model without a name: %+v", v.Model)
	}
	r.Observed.Model.Name = "Opus\n5.6"
	if r.Validate() == nil {
		t.Fatal("a name of two lines was valid")
	}
	r.Observed.Model.Name, r.Observed.Effort.Name = "", "High"
	if r.Validate() == nil {
		t.Fatal("a named effort was valid")
	}
}
