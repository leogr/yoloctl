package agentsession

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

const (
	openRoot   = "ses_0123456789abAbCdEfGhIjKlMn"
	openOther  = "ses_0123456789acAbCdEfGhIjKlMn"
	openPrompt = "msg_0123456789abAbCdEfGhIjKlMn"
)

// openCodeRun is one tracked box whose record goes through its file after
// every report.
type openCodeRun struct {
	t      *testing.T
	r      *Record
	lock   *BoxLock
	at     time.Time
	offset int64
	sample uint64
}

func newOpenCodeRun(t *testing.T) *openCodeRun {
	t.Helper()
	useConfig(t)
	c := &openCodeRun{t: t, lock: lockFor(t, "open"), at: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
		r: NewRecord(Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode})}
	return c
}

func (c *openCodeRun) launch(kind string, request modelcatalog.Resolution) {
	c.t.Helper()
	if l := c.r.Launch; l != nil {
		l.State = StateClosed
	}
	if err := c.r.Allocate(kind, c.at); err != nil {
		c.t.Fatal(err)
	}
	c.r.Launch.State = StateDispatching
	c.r.FreezeRequest(request)
	c.offset, c.sample = 0, 0
}

func (c *openCodeRun) report(o observe.Observation) {
	c.t.Helper()
	c.offset++
	c.at = c.at.Add(time.Second)
	gen := c.r.Launch.Generation
	o.PID, o.Generation, o.Offset, o.AgentTS, o.ReadAt = int(100+gen), gen, c.offset, c.at, c.at
	if o.Event == "" {
		c.sample++
		o.Event, o.OpenCodeSample, o.OpenCodeRouteVerified = observe.OpenCodeRuntime, c.sample, true
	}
	c.r.Apply(observe.Result{Cursor: observe.Cursor{Generation: gen, Offset: c.offset}, Observations: []observe.Observation{o}}, Fold{})
	if err := Save(c.lock, c.r); err != nil {
		c.t.Fatal(err)
	}
	r, ok, err := Load("work", "open")
	if err != nil || !ok {
		c.t.Fatalf("reload: %t, %v", ok, err)
	}
	c.r = r
}

func (c *openCodeRun) prompt(session string) { c.t.Helper(); c.admit(session, 0, false) }

func (c *openCodeRun) admit(session string, created uint64, fresh bool) {
	c.t.Helper()
	at := c.at
	for _, event := range []string{observe.OpenCodeCandidate, observe.OpenCodeForeground} {
		c.at = at // one message, one native time
		c.report(observe.Observation{Event: event, SessionID: session, PromptID: openPrompt, OpenCodeCreated: created, OpenCodeFresh: fresh})
	}
}

func picked(session, model, effort, kind string) observe.Observation {
	return observe.Observation{SessionID: session, SelectionRead: true, ModelProvider: "p", Model: model, Effort: effort, EffortKind: kind}
}

func TestOpenCodePickerIsOnePair(t *testing.T) {
	c := newOpenCodeRun(t)
	c.launch(KindLearn, modelcatalog.Resolution{})
	show := func(want string) {
		t.Helper()
		v := observedView(c.r.Observed)
		got := ""
		if v.Model != nil && v.Effort != nil {
			got = v.Model.ModelText() + " " + v.Effort.Value
		} else if v.Model != nil || v.Effort != nil {
			got = "half a pair"
		}
		if got != want {
			t.Fatalf("shown %q, want %q", got, want)
		}
	}
	// The tab in front counts, before any message and on Home.
	home := picked("", "team/m", "", observe.EffortDefault)
	home.OpenCodeRouteHome, home.Version = true, "2.6.6"
	home.OpenCodeDirectory = "/work"
	c.report(home)
	show("p/team/m default")
	if v := observedView(c.r.Observed); !v.OpenCodeHome || v.OpenCodeDirectory != "/work" || !v.OpenCodeRouteAt.Equal(c.at) {
		t.Fatalf("Home: %+v", v)
	}
	if c.r.Target() != "" {
		t.Fatal("a tab selected a conversation to resume")
	}
	c.report(picked(openRoot, "team/m", "low", ""))
	show("p/team/m low")
	c.report(observe.Observation{SessionID: openRoot, State: observe.StateWorking})
	show("p/team/m low")
	// A subagent's page leaves the conversation's last report alone.
	c.report(observe.Observation{})
	show("p/team/m low")
	if s := c.r.Observed.State; s == nil || s.Kind != observe.StateWorking {
		t.Fatalf("a subagent's page changed the state: %+v", s)
	}
	c.report(picked(openRoot, "team/m", "", observe.EffortDefault))
	show("p/team/m default")
	c.report(picked(openRoot, "team/m", "high", observe.EffortPickerDefault))
	show("p/team/m high")
	c.report(picked(openRoot, "team/m", "thinking", observe.EffortVariant))
	show("p/team/m thinking")
	turn := observe.Observation{SessionID: openRoot, TurnProvider: "q", TurnModel: "fallback"}
	c.report(turn)
	show("p/team/m thinking")
	if v := observedView(c.r.Observed).LastTurn; v == nil || v.ModelText() != "q/fallback" {
		t.Fatalf("executed step: %+v", v)
	}
	// Another tab brings its own reading, or none. Nothing is borrowed.
	c.report(observe.Observation{SessionID: openOther})
	show("")
	if observedView(c.r.Observed).LastTurn != nil {
		t.Fatal("another tab kept the first one's step")
	}
	c.report(picked(openOther, "team/m", "low", ""))
	show("p/team/m low")
	c.report(observe.Observation{SessionID: openOther, SelectionRead: true})
	show("")
	// A page that could not be confirmed ends the pair of the tab before it.
	c.report(picked(openOther, "team/m", "high", ""))
	show("p/team/m high")
	c.report(observe.Observation{SelectionRead: true})
	show("")
	if c.r.Observed.CompleteSelection() {
		t.Fatal("the withdrawn pair can still be compared")
	}
}

// An imported ID that OpenCode cannot resume keeps its note and its target.
// The tabs opened after it still show their own model.
func TestOpenCodeUnsupportedIDHidesNoOtherTab(t *testing.T) {
	c := newOpenCodeRun(t)
	c.launch(KindLearn, modelcatalog.Resolution{})
	c.report(picked(openRoot, "m", "low", ""))
	c.prompt("")
	if v := observedView(c.r.Observed); !c.r.OpenCodeUnsupported || v.Model != nil {
		t.Fatalf("after the unsupported message: %t, %+v", c.r.OpenCodeUnsupported, v.Model)
	}
	c.report(picked(openOther, "m", "high", ""))
	if v := observedView(c.r.Observed); v.Model == nil || v.Effort.Value != "high" || !c.r.OpenCodeUnsupported || c.r.Target() != "" {
		t.Fatalf("another tab: %+v, unsupported %t, target %q", v.Model, c.r.OpenCodeUnsupported, c.r.Target())
	}
}

// The request belongs to a conversation only with proof that this launch
// created it, and later only while the server names the same creation time.
func TestOpenCodeRequestStaysWithItsConversation(t *testing.T) {
	request := modelcatalog.Resolution{Model: "p/m", Key: "p/m", Effort: "low", Level: "low"}
	at := func(session string, created uint64) observe.Observation {
		return observe.Observation{SessionID: session, OpenCodeCreated: created}
	}
	begin := func(t *testing.T, created uint64, fresh, promptFirst bool) *openCodeRun {
		c := newOpenCodeRun(t)
		c.launch(KindLearn, request)
		if !promptFirst {
			c.report(at(openRoot, created))
		}
		c.admit(openRoot, created, fresh)
		if promptFirst {
			c.report(at(openRoot, created))
		}
		return c
	}
	for _, promptFirst := range []bool{true, false} {
		if o := begin(t, 1000, true, promptFirst).r.confirmedOrigin(); o == nil || o.ID != openRoot || o.Created != 1000 || o.Request != request {
			t.Fatalf("prompt first=%t: origin %+v", promptFirst, o)
		}
	}
	if o := begin(t, 1000, false, true).r.Origin; o != nil {
		t.Errorf("history opened by a personal option: origin %+v", o)
	}
	if o := begin(t, 0, false, true).r.Origin; o != nil {
		t.Errorf("no creation time: origin %+v", o)
	}
	// The first message went to an imported ID that cannot be saved. The next
	// conversation is not the one the launch's request began.
	late := newOpenCodeRun(t)
	late.launch(KindLearn, request)
	late.prompt("")
	late.admit(openRoot, 1000, true)
	late.report(at(openRoot, 1000))
	if late.r.Target() != openRoot || late.r.Origin != nil {
		t.Errorf("after an unsupported ID: target %q, origin %+v", late.r.Target(), late.r.Origin)
	}
	// Neither a replacement nor a deletion in the same launch gives the
	// request back, whatever late reports follow.
	for _, end := range []observe.Observation{at(openRoot, 2000), {Event: observe.OpenCodeDeleted, SessionID: openRoot}} {
		c := begin(t, 1000, true, true)
		c.report(end)
		for _, created := range []uint64{2000, 1000} {
			c.admit(openRoot, created, true)
			c.report(at(openRoot, created))
			if c.r.Origin != nil {
				t.Errorf("after %q, creation %d got the request: %+v", end.Event, created, c.r.Origin)
			}
		}
	}
	for _, tc := range []struct {
		name            string
		back            observe.Observation
		confirmed, kept bool
	}{
		{"genuine return", at(openRoot, 1000), true, true},
		{"time missing", observe.Observation{SessionID: openRoot}, false, true},
		{"same ID, created later", at(openRoot, 2000), false, false},
		{"another conversation in front", at(openOther, 1000), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := begin(t, 1000, true, true)
			c.launch(KindResume, modelcatalog.Resolution{})
			if c.r.confirmedOrigin() != nil {
				t.Fatal("the request was used before any report of this launch")
			}
			c.report(tc.back)
			if got := c.r.confirmedOrigin() != nil; got != tc.confirmed || (c.r.Origin != nil) != tc.kept {
				t.Fatalf("confirmed %t, origin %+v", got, c.r.Origin)
			}
		})
	}
	for _, id := range []string{openOther, openRoot} {
		c := begin(t, 1000, true, true)
		c.report(at(openOther, 3000))
		c.report(observe.Observation{Event: observe.OpenCodeDeleted, SessionID: id})
		c.report(at(openRoot, 1000))
		if got := c.r.confirmedOrigin() != nil; got != (id != openRoot) {
			t.Errorf("deleting %s: request kept = %t", id, got)
		}
	}
	c := begin(t, 1000, true, true)
	c.r.retire(WhyNewSession, c.at)
	if c.r.Origin != nil {
		t.Fatal("retirement kept the request")
	}
}

func TestOpenCodeCompactionKeepsItsStart(t *testing.T) {
	c := newOpenCodeRun(t)
	c.launch(KindLearn, modelcatalog.Resolution{})
	c.report(observe.Observation{SessionID: openRoot})
	started := c.at.Add(500 * time.Millisecond)
	c.report(observe.Observation{Event: observe.OpenCodeCompacted, SessionID: openRoot,
		OpenCodeCompactionManual: true, OpenCodeCompactionStarted: uint64(started.UnixMilli())})
	if v := observedView(c.r.Observed).Compaction; v == nil || !v.Manual || !v.StartedAt.Equal(started) || !v.At.After(started) {
		t.Fatalf("manual compaction: %+v", v)
	}
	c.report(observe.Observation{Event: observe.OpenCodeCompacted, SessionID: openRoot})
	if v := observedView(c.r.Observed).Compaction; v == nil || v.Manual || !v.StartedAt.IsZero() {
		t.Fatalf("the next one kept the earlier start: %+v", v)
	}
}

func TestOpenCodeComparesOnlyWhatIsKnown(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	table := &modelcatalog.Catalog{Version: "2.6.6", Models: map[string]modelcatalog.Model{
		"p/team/m": {ID: "p/team/m", Efforts: []string{"low", "high"}},
		"q/team/m": {ID: "q/team/m", Efforts: []string{"low", "high"}},
	}}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	var installed *modelcatalog.Catalog
	ReadSelectionCatalog = func(_ context.Context, cfg *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Table: installed, Saved: installed.Resolve("OpenCode", cfg.Model, cfg.Effort)}
	}
	cfg := &agentbox.Config{Agent: "opencode", Model: "p/team/m", Effort: "low"}
	for _, tc := range []struct {
		name, provider, model, effort, kind string
		table                               *modelcatalog.Catalog
		want                                []string
		label                               string
	}{
		{"same", "p", "team/m", "low", "", table, nil, "p/team/m"},
		{"same name at another provider", "q", "team/m", "low", "", table, []string{ReasonModelDiffers, ReasonModelDrift}, "q/team/m"},
		{"level chosen in the picker", "p", "team/m", "high", "", table, []string{ReasonModelDiffers, ReasonModelDrift}, "p/team/m"},
		{"level named by the list alone", "p", "team/m", "high", observe.EffortPickerDefault, table, nil, "p/team/m"},
		{"default", "p", "team/m", "default", observe.EffortDefault, table, nil, "p/team/m"},
		{"unrelated variant", "p", "team/m", "thinking", observe.EffortVariant, table, nil, "p/team/m"},
		{"model missing from the list", "github-copilot", "sol", "low", "", table, []string{ReasonModelDiffers, ReasonModelDrift}, "github-copilot/sol (not mapped)"},
		{"no list, only the level is known", "q", "other", "high", "", nil, []string{ReasonModelDiffers}, "q/other"},
	} {
		for _, live := range []bool{true, false} {
			installed = tc.table
			origin := table.Resolve("OpenCode", "p/team/m", "low")
			at := time.Now()
			st := &Status{Observed: &ObservedView{Health: string(observe.HealthOK), Live: "current",
				Model:  &ObservedValueView{Value: tc.model, Provider: tc.provider, At: at},
				Effort: &ObservedValueView{Value: tc.effort, Kind: tc.kind, At: at}}}
			st.finishComparison(t.Context(), cfg, profile, &origin, live)
			var codes []string
			for _, r := range st.Comparisons() {
				codes = append(codes, r.Code)
			}
			if !slices.Equal(codes, tc.want) || st.Observed.Model.ModelText() != tc.label || st.Observed.Effort.Value != tc.effort {
				t.Errorf("%s, live=%t: %v, shown %q %q", tc.name, live, codes, st.Observed.Model.ModelText(), st.Observed.Effort.Value)
			}
		}
	}
}

// The list is read signed out, so it lacks the models of a signed-in provider.
// yoloctl passes such a name unchanged and OpenCode reports the same form, so
// the two names compare without the list.
func TestOpenCodeComparesNamesTheListLacks(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	table := &modelcatalog.Catalog{Version: "2.6.6",
		Models:   map[string]modelcatalog.Model{"opencode/gpt-6.2-sol": {ID: "opencode/gpt-6.2-sol"}},
		Families: map[string]modelcatalog.Model{"opencode/sol": {ID: "opencode/gpt-6.2-sol"}},
	}
	both := []string{ReasonModelDiffers, ReasonModelDrift}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	for _, tc := range []struct {
		name, saved, provider, model string
		table                        *modelcatalog.Catalog // the view's; the launch had the list
		want                         []string
	}{
		{"the saved model", "github-copilot/gpt-5.6-luna", "github-copilot", "gpt-5.6-luna", table, nil},
		{"another model of the provider", "github-copilot/gpt-5.6-luna", "github-copilot", "gpt-5-mini", table, both},
		{"a listed model instead", "github-copilot/gpt-5.6-luna", "opencode", "gpt-6.2-sol", table, both},
		{"the same model at another provider", "github-copilot/gpt-5.6-luna", "openai", "gpt-5.6-luna", table, both},
		{"a model name with a slash", "openrouter/z-ai/glm-5", "openrouter", "z-ai/glm-5", table, nil},
		{"a listed family", "opencode/sol", "opencode", "gpt-6.2-sol", table, nil},
		// Without a list the saved name may be a family, so only the
		// submitted name is compared.
		{"a family, the list is gone", "opencode/sol", "opencode", "gpt-6.2-sol", nil, nil},
		{"another model, the list is gone", "github-copilot/gpt-5.6-luna", "github-copilot", "gpt-5-mini", nil, []string{ReasonModelDiffers}},
	} {
		cfg := &agentbox.Config{Agent: "opencode", Model: tc.saved}
		ReadSelectionCatalog = func(context.Context, *agentbox.Config, *agentprofile.Profile) SelectionCatalog {
			return SelectionCatalog{Table: tc.table, Saved: tc.table.Resolve("OpenCode", cfg.Model, "")}
		}
		for _, live := range []bool{true, false} {
			origin, at := table.Resolve("OpenCode", tc.saved, ""), time.Now()
			st := &Status{Observed: &ObservedView{Health: string(observe.HealthOK), Live: "current",
				Model:  &ObservedValueView{Value: tc.model, Provider: tc.provider, At: at},
				Effort: &ObservedValueView{Value: "default", Kind: observe.EffortDefault, At: at}}}
			st.finishComparison(t.Context(), cfg, profile, &origin, live)
			var codes []string
			for _, r := range st.Comparisons() {
				codes = append(codes, r.Code)
			}
			if !slices.Equal(codes, tc.want) {
				t.Errorf("%s, live=%t: %v, want %v", tc.name, live, codes, tc.want)
			}
		}
	}
}

// The view uses the list's name for a model, and the exact key when two
// models share it. Provider and ID stay as reported.
func TestOpenCodeShowsTheListsName(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	sol := func(id, number string) modelcatalog.Model {
		return modelcatalog.Model{ID: id, Family: "sol", Number: number}
	}
	table := &modelcatalog.Catalog{Version: "2.6.6", Models: map[string]modelcatalog.Model{
		"team/gpt-6.10-sol": sol("team/gpt-6.10-sol", "6.10"), "other/gpt-6.10-sol": sol("other/gpt-6.10-sol", "6.10"),
		"team/gpt-6.2-sol": sol("team/gpt-6.2-sol", "6.2"), "team/org/nested:0": {ID: "team/org/nested:0"},
	}}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	ReadSelectionCatalog = func(context.Context, *agentbox.Config, *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Table: table}
	}
	for model, want := range map[string]string{
		"gpt-6.10-sol": "Sol 6.10 (team/gpt-6.10-sol)", "gpt-6.2-sol": "Sol 6.2", "org/nested:0": "team/org/nested:0",
	} {
		for _, live := range []bool{true, false} {
			at := time.Now()
			st := &Status{Observed: &ObservedView{Health: string(observe.HealthOK), Live: "current",
				Model:  &ObservedValueView{Value: model, Provider: "team", At: at},
				Effort: &ObservedValueView{Value: "high", At: at}}}
			st.finishComparison(t.Context(), &agentbox.Config{Agent: "opencode"}, profile, nil, live)
			if lines := strings.Join(st.Observed.ReportLines(live), "\n"); !strings.Contains(lines, "Model: "+want+" · Effort: high") ||
				st.Observed.Model.Value != model || st.Observed.Model.Provider != "team" {
				t.Errorf("%s, live=%t: %+v in\n%s", model, live, st.Observed.Model, lines)
			}
		}
	}
}

// The report stays readable after the box stopped: tracked, and without any
// identity when the launch was unmanaged. OpenCode counts above 100 percent.
func TestOpenCodeStoppedReportIsSaved(t *testing.T) {
	c := newOpenCodeRun(t)
	c.launch(KindLearn, modelcatalog.Resolution{})
	c.prompt(openRoot)
	full := picked(openRoot, "team/m", "high", observe.EffortPickerDefault)
	full.State, full.ErrorCode, full.Version = observe.StateFailed, "provider.auth", "2.6.6"
	full.TurnProvider, full.TurnModel = "p", "ran"
	full.Context = &observe.Context{Size: 1000, Used: 1050, Percent: 105}
	c.report(full)

	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	full.Event, full.SessionID, full.AgentTS, full.ReadAt = observe.OpenCodeRuntime, "", c.at, c.at
	unmanaged := sampleLaunch(observe.LaunchSnapshot{Selection: &full, Version: &full, Context: &full, State: &full, Turn: &full}, FoldFor(profile))
	if unmanaged.State.Category != "authentication" {
		t.Errorf("unmanaged failure: %+v", unmanaged.State)
	}
	for name, sample := range map[string]*Observed{"tracked": retainedReport(c.r.Observed), "unmanaged": unmanaged} {
		last := &LastLaunch{BoxID: "box", Account: "shared", Provider: "opencode", Policy: string(PolicyUnmanaged),
			Selector: observe.LaunchSelector(strings.Repeat("a", 32)), At: c.at, Frozen: true, Sample: sample}
		if sample.Generation != 0 {
			last.Policy, last.Generation = string(PolicyKeep), sample.Generation
		}
		if err := saveLastLaunch(c.lock, last); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		last, err := LoadLastLaunch("work", "open")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		lines := strings.Join(observedView(last.Sample).ReportLines(false), "\n")
		for _, want := range []string{"Model: p/team/m · Effort: high", "turn p/ran", "105%", "version 2.6.6"} {
			if !strings.Contains(lines, want) {
				t.Errorf("%s: %q is missing in\n%s", name, want, lines)
			}
		}
	}
}

// A box that ran OpenCode 1 must still open after the upgrade.
func TestOpenCodeOneRecordStillLoads(t *testing.T) {
	var s openCodeRuntime
	if err := strictyaml.Decode([]byte("session: "+openRoot+"\npid: 7\nsample: 3\nroute_verified: true\nat: 2026-12-02T00:00:00Z\nread_at: 2026-12-02T00:00:00Z\n"+
		"model: test/old\nmodel_source: execution\neffort: high\nversion: 1.19.6\nstate: failed\nerror_code: http429\n"), &s); err != nil || !s.valid() {
		t.Fatalf("old runtime evidence: %v, %+v", err, s)
	}
	old := &ObservedValue{Value: "test/old", Source: "opencode_execution", At: s.At, ReadAt: s.ReadAt, Session: openRoot}
	r := NewRecord(Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode})
	r.Observed = &Observed{Model: old, OpenCodeRuntime: &s}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if v := observedView(r.Observed); v.Model != nil || v.Effort != nil {
		t.Fatalf("half a pair is shown: %+v", v)
	}
}

// The first-prompt note belongs to the running launch, not to the box's saved
// default. A holder started unmanaged gets neither the note nor a launch entry.
func TestOpenCodeFirstPromptNoteFollowsTheRunningLaunch(t *testing.T) {
	c := newOpenCodeRun(t)
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	c.launch(KindLearn, modelcatalog.Resolution{})
	token := strings.Repeat("a", 32)
	c.r.Launch.Token, c.r.Launch.State, c.r.Launch.Holder = token, StateLaunched, "4242@2026-12-22T09:00:00.000000000Z"
	if err := Save(c.lock, c.r); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []string{agentbox.AgentSessionKeep, agentbox.AgentSessionUnmanaged} {
		cfg := &agentbox.Config{Space: "work", Name: "open", Account: "shared", Agent: "opencode", AgentSession: &agentbox.AgentSession{Default: saved}}
		st := DescribeLaunchContext(t.Context(), cfg, profile, true, token, "new", true)
		if !st.AwaitingOpenCodePrompt() || st.Launch == nil {
			t.Errorf("saved %s, launched tracked: note %q, launch %+v", saved, st.Note, st.Launch)
		}
		st = DescribeLaunchContext(t.Context(), cfg, profile, true, strings.Repeat("b", 32), "unmanaged", false)
		if st.AwaitingOpenCodePrompt() || st.Launch != nil {
			t.Errorf("saved %s, launched unmanaged: note %q, launch %+v", saved, st.Note, st.Launch)
		}
	}
}
