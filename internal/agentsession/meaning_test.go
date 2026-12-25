package agentsession

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

const (
	sonnetID = "claude-sonnet-5-6"
	haikuID  = "claude-haiku-5-5"
	opusID   = "claude-opus-5-6"
)

// claudeRun is a tracked Claude box whose reports are folded, saved and read
// back one at a time, as between two looks at a working box.
type claudeRun struct {
	t       *testing.T
	lock    *BoxLock
	profile *agentprofile.Profile
	r       *Record
	at      int64
}

func startClaude(t *testing.T, model string) *claudeRun {
	t.Helper()
	useConfig(t)
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	c := &claudeRun{t: t, lock: lockFor(t, "coder"), profile: profile,
		r: &Record{SchemaVersion: SchemaVersion, Account: "main", Provider: "claude"}}
	c.launch(KindAssign, model)
	return c
}

func (c *claudeRun) launch(kind, model string) {
	c.t.Helper()
	if l := c.r.Launch; l != nil {
		if err := c.r.CloseExit(l.Token, 0, t0, t0); err != nil {
			c.t.Fatal(err)
		}
	}
	if err := c.r.Allocate(kind, t0); err != nil {
		c.t.Fatal(err)
	}
	gen := c.r.Launch.Generation
	if err := c.r.Dispatch(gen, c.r.Launch.Token, "", "", t0); err != nil {
		c.t.Fatal(err)
	}
	c.r.FreezeRequest(modelcatalog.Resolution{Model: model, Effort: "high", Level: "high"})
	c.r.BeginObservation(gen, observe.HealthNoReport, "")
	if err := c.r.Bind(c.r.Launch.Token, "holder", t0); err != nil {
		c.t.Fatal(err)
	}
	c.save()
}

func (c *claudeRun) save() {
	c.t.Helper()
	if err := Save(c.lock, c.r); err != nil {
		c.t.Fatal(err)
	}
	back, ok, err := Load("work", "coder")
	if err != nil || !ok {
		c.t.Fatalf("reload: %v, %v", ok, err)
	}
	c.r = back
}

func (c *claudeRun) report(event string, edit func(*observe.Observation)) {
	c.t.Helper()
	c.at += 10
	ob := line(c.r.Launch.Generation, c.at, event, func(o *observe.Observation) {
		o.SessionID = c.r.Target()
		edit(o)
	})
	c.r.Apply(result(ob.Generation, observe.HealthOK, ob), FoldFor(c.profile))
	c.save()
}

func (c *claudeRun) start(source, model string) {
	c.t.Helper()
	c.report("SessionStart", func(o *observe.Observation) { o.Source, o.Model = source, model })
}

func (c *claudeRun) change(source, requested, to string) {
	c.t.Helper()
	c.report("PostModelSwitch", func(o *observe.Observation) { o.Source, o.RequestedModel, o.Model = source, requested, to })
}

// runs is a status line's report of the running model.
func (c *claudeRun) runs(model string) {
	c.t.Helper()
	c.report(observe.StatusLine, func(o *observe.Observation) { o.Model, o.Effort, o.SelectionRead = model, "high", true })
}

func (c *claudeRun) want(meaning, target string) {
	c.t.Helper()
	if o := c.r.Observed; o.RequestMeaning != meaning || o.SwitchedTo != target {
		c.t.Fatalf("meaning %q, target %q, want %q, %q", o.RequestMeaning, o.SwitchedTo, meaning, target)
	}
}

// marks compares what the box's view compares while the box runs or, without
// live, after it stopped.
func (c *claudeRun) marks(saved string, live bool, want ...string) {
	c.t.Helper()
	catalog, reports := ReadSelectionCatalog, ReadCurrentReports
	defer func() { ReadSelectionCatalog, ReadCurrentReports = catalog, reports }()
	cfg := &agentbox.Config{Name: "coder", Space: "work", Account: "main", Agent: "claude", Model: saved, Effort: "high"}
	ReadSelectionCatalog = func(context.Context, *agentbox.Config, *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Saved: modelcatalog.Resolution{Model: saved, Effort: "high", Level: "high"}}
	}
	ReadCurrentReports = func(_ context.Context, _ string, gen uint64, cur observe.Cursor) (observe.Result, error) {
		return observe.Result{Cursor: cur, Health: observe.HealthOK, Whole: true}, nil
	}
	token := ""
	if live {
		token = c.r.Launch.Token
	}
	st := Describe(cfg, c.profile, live, token)
	if st.Observed == nil || st.Observed.Model == nil {
		c.t.Fatalf("no reported model: %+v", st)
	}
	var codes []string
	for _, r := range st.Comparisons() {
		codes = append(codes, r.Code)
	}
	if !slices.Equal(codes, want) {
		c.t.Fatalf("reported %s, saved %q, live %t: %v, want %v", st.Observed.Model.Value, saved, live, codes, want)
	}
}

var bothMarks = []string{ReasonModelDiffers, ReasonModelDrift}

func TestClaudeStartNamesWhatTheRequestMeans(t *testing.T) {
	for _, tc := range []struct{ request, source, model, want string }{
		{"sonnet", "startup", sonnetID, sonnetID},
		{"haiku", "startup", haikuID, haikuID},
		{"opus", "startup", opusID, opusID},
		{sonnetID, "startup", sonnetID, sonnetID},
		{"sonnet[1m]", "startup", sonnetID, sonnetID},
		{sonnetID + "[1m]", "startup", sonnetID, sonnetID},
		{"haiku[1m]", "startup", sonnetID, ""},
		{"opusplan", "startup", sonnetID, ""},
		{"opus", "startup", sonnetID, ""}, // started on another model
		{"", "startup", opusID, ""},
		{"sonnet", "startup", "", ""},
		{"sonnet", "resume", sonnetID, ""},
		{"sonnet", "clear", sonnetID, ""},
		{"sonnet", "compact", sonnetID, ""}, // the model of that moment
	} {
		t.Run(tc.request+" "+tc.source+" "+tc.model, func(t *testing.T) {
			c := startClaude(t, tc.request)
			c.start(tc.source, tc.model)
			c.want(tc.want, "")
		})
	}
	c := startClaude(t, "sonnet")
	c.report("SessionStart", func(o *observe.Observation) { o.SessionID, o.Source, o.Model = convB, "startup", sonnetID })
	c.want("", "")
}

func TestClaudeSwitchIsMarkedUntilTheRequestIsAskedAgain(t *testing.T) {
	c := startClaude(t, "sonnet")
	c.start("startup", sonnetID)
	c.runs(sonnetID)
	c.marks("sonnet", true)
	c.change("command", "haiku", haikuID)
	c.runs(haikuID)
	c.want(sonnetID, haikuID)
	c.marks("sonnet", true, bothMarks...)
	c.marks("sonnet", false) // no dated model mark
	// The meaning belongs to the request's name, not to another saved one.
	c.marks("haiku", true, ReasonModelDiffers)
	c.marks("", true, ReasonModelDiffers)

	// A resume names no model; both values continue.
	c.launch(KindResume, "")
	c.want(sonnetID, haikuID)
	c.start("resume", "")
	c.runs(haikuID)
	c.marks("sonnet", true, bothMarks...)
	c.marks("haiku", true, ReasonModelDiffers)
	c.change("picker", "sonnet", sonnetID)
	c.runs(sonnetID)
	c.marks("sonnet", true)
	if got := c.r.Origin.Request; got.Model != "sonnet" || got.Key != "" {
		t.Fatalf("the stored request changed: %+v", got)
	}

	// A new conversation starts without either.
	c.change("command", "haiku", haikuID)
	c.launch(KindAssign, "opus")
	c.want("", "")
}

func TestClaudeClearKeepsTheSavedMark(t *testing.T) {
	c := startClaude(t, "sonnet")
	c.start("startup", sonnetID)
	c.change("command", "haiku", haikuID)
	c.runs(haikuID)
	c.report("SessionStart", func(o *observe.Observation) { o.SessionID, o.Source = convB, "clear" })
	c.runs(haikuID)
	c.marks("sonnet", true, ReasonModelDrift)
}

func TestClaudeReportMustBeTheSwitchsTarget(t *testing.T) {
	c := startClaude(t, "sonnet")
	c.start("startup", sonnetID)
	c.runs(haikuID) // changed without a word
	c.marks("sonnet", true)
	c.change("command", "opusplan", sonnetID)
	c.runs(opusID) // plan mode
	c.marks("sonnet", true)
	c.change("auto", "", haikuID) // Claude's own change is one, too
	c.runs(haikuID)
	c.marks("sonnet", true, bothMarks...)
}

func TestClaudeSwitchesThatCount(t *testing.T) {
	c := startClaude(t, "opusplan") // Opus in plan mode, else Sonnet
	c.start("startup", sonnetID)
	c.change("command", "opusplan", sonnetID)
	c.want("", sonnetID)

	const older = "claude-sonnet-4-6"
	c = startClaude(t, "sonnet[1m]")
	c.start("startup", "")
	c.runs(sonnetID)
	c.change("auto", "sonnet[1m]", older) // a fallback repeats the name
	c.want("", older)
	c.change("command", "sonnet", older) // not the name yoloctl asked for
	c.want("", older)
	c.change("command", "sonnet[1m]", sonnetID)
	c.want(sonnetID, sonnetID)
	c.runs(sonnetID)
	for name, edit := range map[string]func(*observe.Observation){
		"another source":       func(o *observe.Observation) { o.Source, o.RequestedModel, o.Model = "resume", "sonnet[1m]", older },
		"no source":            func(o *observe.Observation) { o.RequestedModel, o.Model = "sonnet[1m]", older },
		"no target":            func(o *observe.Observation) { o.Source, o.RequestedModel = "command", "sonnet[1m]" },
		"another conversation": func(o *observe.Observation) { o.SessionID, o.Source, o.Model = convB, "command", haikuID },
		"no conversation":      func(o *observe.Observation) { o.SessionID, o.Source, o.Model = "", "command", haikuID },
		"a subagent":           func(o *observe.Observation) { o.Subagent, o.Source, o.Model = true, "command", haikuID },
		"an older line": func(o *observe.Observation) {
			o.AgentTS, o.Source, o.Model = o.AgentTS.Add(-time.Hour), "command", haikuID
		},
	} {
		t.Run(name, func(t *testing.T) {
			c.report("PostModelSwitch", edit)
			c.want(sonnetID, sonnetID)
		})
	}
}

func TestOnlyClaudesRecordKeepsAModelsMeaning(t *testing.T) {
	c := startClaude(t, "sonnet")
	c.start("startup", "")
	c.runs(sonnetID)
	path, err := layout.BoxSessionPath("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(saved); strings.Contains(s, "request_meaning") || strings.Contains(s, "switched_to") {
		t.Fatalf("a run without a named model or a switch saved a field:\n%s", s)
	}
	codex, err := agentprofile.Lookup("codex")
	if err != nil {
		t.Fatal(err)
	}
	c.profile = codex
	c.start("startup", sonnetID)
	c.change("command", "sonnet", sonnetID)
	c.want("", "")
}
