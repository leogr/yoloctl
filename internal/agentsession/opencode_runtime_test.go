package agentsession

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

func TestOpenCodeRuntimeWaitsForPairAndSurvivesReload(t *testing.T) {
	const sessionA = "ses_0123456789abAbCdEfGhIjKlMn"
	const sessionB = "ses_0123456789acAbCdEfGhIjKlMn"
	const promptA = "msg_0123456789abAbCdEfGhIjKlMn"
	const promptB = "msg_0123456789acAbCdEfGhIjKlMn"
	const box = "open"
	useConfig(t)
	l := lockFor(t, box)
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	r := NewRecord(Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode})
	if err := r.Allocate(KindLearn, start); err != nil {
		t.Fatal(err)
	}
	gen := r.Launch.Generation
	var offset int64
	read := func(o observe.Observation) {
		t.Helper()
		offset++
		o.Offset = offset
		if o.Generation == 0 {
			o.Generation = gen
		}
		o.PID = 345
		o.ReadAt = start.Add(time.Minute)
		r.Apply(observe.Result{
			Cursor: observe.Cursor{Generation: gen, Offset: offset}, Observations: []observe.Observation{o},
		}, Fold{})
		if err := Save(l, r); err != nil {
			t.Fatal(err)
		}
		var ok bool
		var err error
		r, ok, err = Load("work", box)
		if err != nil || !ok {
			t.Fatalf("reload: %v, %v", ok, err)
		}
	}
	pair := func(session, prompt string, at time.Time) {
		read(observe.Observation{Event: observe.OpenCodeCandidate, SessionID: session, PromptID: prompt, AgentTS: at})
		read(observe.Observation{Event: observe.OpenCodeForeground, SessionID: session, PromptID: prompt, AgentTS: at})
	}

	snapshot := observe.Observation{
		Event: observe.OpenCodeRuntime, SessionID: sessionA, OpenCodeSample: 3, AgentTS: start.Add(time.Second),
		State: observe.StateWorking, SelectionRead: true, ModelProvider: "test", Model: "team/picked", Effort: "high", TurnProvider: "test", TurnModel: "executed", Version: "2.6.6",
		Context: &observe.Context{Size: 1000, Used: 1050, Percent: 105},
	}
	read(snapshot)
	if r.Target() != "" || r.Current != nil || r.Observed.Model != nil {
		t.Fatalf("runtime selected an unpaired conversation: %+v", r.Observed)
	}
	pair(sessionA, promptA, start)
	if r.Target() != sessionA || r.Current == nil || r.Current.ID != sessionA {
		t.Fatalf("prompt pair did not select its conversation: %+v", r.Current)
	}
	v := observedView(r.Observed)
	if v.Model == nil || v.Model.Source != "opencode" || v.Model.ModelText() != "test/team/picked" || v.LastTurn == nil || v.LastTurn.ModelText() != "test/executed" ||
		v.Effort == nil || v.Effort.Value != "high" || v.Version == nil || v.Version.Value != "2.6.6" ||
		v.State == nil || v.State.Kind != observe.StateWorking || v.Context == nil || v.Context.Percent == nil || *v.Context.Percent != 105 {
		t.Fatalf("published view: %+v", v)
	}
	if !slices.ContainsFunc(v.Lines(), func(line string) bool { return strings.Contains(line, "1050 of 1000 tokens, 105%") }) {
		t.Fatalf("rendered view: %v", v.Lines())
	}

	stale := snapshot
	stale.OpenCodeSample--
	stale.State = observe.StateIdle
	read(stale)
	stale.OpenCodeSample += 5
	stale.Generation = gen + 1
	read(stale)
	if r.Observed.State.Kind != observe.StateWorking {
		t.Fatalf("a stale sample changed the state: %+v", r.Observed.State)
	}

	borderline := snapshot
	borderline.OpenCodeSample = 4
	borderline.Context = &observe.Context{Size: 200000, Used: 29000, Percent: 14}
	read(borderline)
	if c := r.Observed.Context; c == nil || c.Percent == nil || *c.Percent != 14 {
		t.Fatalf("the sidebar percentage did not survive reload: %+v", c)
	}

	snapshot.SessionID, snapshot.OpenCodeSample = sessionB, 5
	snapshot.Model, snapshot.Effort, snapshot.EffortKind, snapshot.TurnModel = "next", "", observe.EffortDefault, ""
	snapshot.Context, snapshot.State = &observe.Context{Used: 200, Percent: -1}, ""
	read(snapshot)
	if r.Current.ID != sessionA || r.Observed.Model.Value != "team/picked" {
		t.Fatalf("a pending snapshot replaced the published root: %+v", r.Observed)
	}
	pair(sessionB, promptB, start.Add(time.Second))
	v = observedView(r.Observed)
	if r.Current.ID != sessionB || v.Model == nil || v.Model.Value != "next" || v.Effort == nil || v.Effort.Value != "default" || v.LastTurn != nil || v.State != nil ||
		v.Context == nil || v.Context.Percent != nil || v.Context.Used == nil || *v.Context.Used != 200 {
		t.Fatalf("second conversation's partial snapshot: %+v", v)
	}
}
