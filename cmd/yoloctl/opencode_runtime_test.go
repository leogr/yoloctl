package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestOpenCodeRuntimeViewsShareTheFoldedObservation(t *testing.T) {
	newIdentityFixture(t)
	const box = "coder"
	const session = "ses_0123456789abAbCdEfGhIjKlMn"
	const prompt = "msg_0123456789abAbCdEfGhIjKlMn"
	cfg := &agentbox.Config{Space: "work", Name: box, ID: "box-id", Agent: "opencode", Account: "shared", Model: "test/requested", Effort: "high"}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	_, launch, _ := selectManagedModel(t.Context(), cfg, profile, agentsession.KindLearn, []string{"opencode"})
	lock, err := agentsession.LockBox(cfg.Space, box)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	rec := agentsession.NewRecord(agentsession.Scope{
		BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent, IDFormat: profile.Session.RecordIDFormat(),
	})
	at := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	if err := rec.Allocate(agentsession.KindLearn, at); err != nil {
		t.Fatal(err)
	}
	gen, token := rec.Launch.Generation, rec.Launch.Token
	const holder = "7@x"
	if err := rec.Dispatch(gen, token, "req", "inc", at); err != nil {
		t.Fatal(err)
	}
	if err := rec.Bind(token, holder, at); err != nil {
		t.Fatal(err)
	}
	rec.Apply(observe.Result{Health: observe.HealthOK, Cursor: observe.Cursor{Generation: gen, Offset: 3},
		Observations: []observe.Observation{
			{Generation: gen, Offset: 1, PID: 123, Event: observe.OpenCodeCandidate, SessionID: session, PromptID: prompt, AgentTS: at, ReadAt: at},
			{Generation: gen, Offset: 2, PID: 123, Event: observe.OpenCodeForeground, SessionID: session, PromptID: prompt, AgentTS: at, ReadAt: at},
			{Generation: gen, Offset: 3, PID: 123, Event: observe.OpenCodeRuntime, SessionID: session, OpenCodeSample: 1, AgentTS: at, ReadAt: at,
				SelectionRead: true, ModelProvider: "test", Model: "team/picked", Effort: "low", TurnProvider: "test", TurnModel: "executed", Version: "2.6.6", State: observe.StateWaitingPermission,
				Context: &observe.Context{Size: 1000, Used: 1050, Percent: 105}},
		}}, agentsession.FoldFor(profile))
	if err := agentsession.Save(lock, rec); err != nil {
		t.Fatal(err)
	}
	previousRead := agentsession.ReadCurrentReports
	t.Cleanup(func() { agentsession.ReadCurrentReports = previousRead })
	agentsession.ReadCurrentReports = func(_ context.Context, name string, generation uint64, cur observe.Cursor) (observe.Result, error) {
		if name != box || generation != gen || cur.Offset != 3 {
			t.Fatalf("read for box %s, generation %d, cursor %+v", name, generation, cur)
		}
		return observe.Result{Health: observe.HealthOK, Cursor: cur}, nil
	}
	st := agentsession.Describe(cfg, profile, true, token)
	state := boxstate.Box{Config: cfg, Space: cfg.Space, Name: box, Conversation: st, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: holder, ModelSelection: launch}}
	details := &container.Details{Name: box, Image: "img:1", Status: "Up", Running: true}
	var show bytes.Buffer
	if err := writeAgentboxShowJSON(&show, details, cfg.Space, landlockState{}, agentStateMount{},
		agentboxShowMetadata{AgentName: cfg.Agent}, sessionStatus{State: "running"}, &state); err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(boxStateJSONRow(state))
	if err != nil {
		t.Fatal(err)
	}
	for name, payload := range map[string][]byte{"box show": show.Bytes(), "box list": list} {
		var got struct {
			Conversation agentsession.Status `json:"conversation"`
		}
		if err := json.Unmarshal(payload, &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		o := got.Conversation.Observed
		if o == nil || o.Model == nil || o.Model.ModelText() != "test/team/picked" || o.Model.Source != "opencode" ||
			o.LastTurn == nil || o.LastTurn.ModelText() != "test/executed" || o.Effort == nil || o.Effort.Value != "low" || o.Version == nil || o.Version.Value != "2.6.6" ||
			o.State == nil || o.State.Kind != observe.StateWaitingPermission || o.Context == nil || o.Context.Percent == nil || *o.Context.Percent != 105 {
			t.Fatalf("%s: missing observations in %s", name, payload)
		}
	}
	var inspect bytes.Buffer
	if err := writeInspectHuman(&inspect, inspectReport{ModelResolution: buildInspectModelResolution(state)}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`Saved: model test/requested, effort high`, `Passed at launch: model test/requested, effort high, source opencode config`, `Model: test/team/picked · Effort: low`} {
		if !strings.Contains(inspect.String(), line) {
			t.Fatalf("inspect missing %q: %s", line, &inspect)
		}
	}
	runtime := participantRuntime(controllerBoxView{Config: cfg, State: state, Report: boxReportedValues(state.Conversation)})
	if runtime.Model.Value != "team/picked" || runtime.Model.Provider != "test" || runtime.LastTurn.Value != "executed" || runtime.Model.Source != "opencode" || runtime.Model.At.IsZero() ||
		runtime.Effort.Value != "low" || runtime.Version.Value != "2.6.6" || runtime.State.Kind != chatui.StateWaitingPermission ||
		runtime.Context == nil || runtime.Context.Size != 1000 || runtime.Context.Used != 1050 || runtime.Context.Percent != 105 {
		t.Fatalf("participants: %+v", runtime)
	}
}

// OpenCode lists a model's own variants, such as thinking, beside its effort
// levels. A saved variant is submitted and kept with the launch, but says
// nothing about a level the picker reports later.
func TestOpenCodeSavedVariantIsNoLevel(t *testing.T) {
	table := &modelcatalog.Catalog{Version: "2.6.7", Models: map[string]modelcatalog.Model{
		"p/m": {ID: "p/m", Efforts: []string{"high", "thinking"}}, "q/m": {ID: "q/m", Efforts: []string{"high", "thinking"}},
	}}
	previousCatalog, previousRead := agentsession.ReadSelectionCatalog, agentsession.ReadCurrentReports
	t.Cleanup(func() {
		agentsession.ReadSelectionCatalog, agentsession.ReadCurrentReports = previousCatalog, previousRead
	})
	agentsession.ReadSelectionCatalog = func(_ context.Context, cfg *agentbox.Config, _ *agentprofile.Profile) agentsession.SelectionCatalog {
		return agentsession.SelectionCatalog{Table: table, Saved: savedSelection(agentprofile.ModelOpenCode, table, "OpenCode", cfg, nil)}
	}
	agentsession.ReadCurrentReports = func(_ context.Context, _ string, _ uint64, cur observe.Cursor) (observe.Result, error) {
		return observe.Result{Health: observe.HealthOK, Cursor: cur}, nil
	}
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	both := []string{agentsession.ReasonModelDiffers, agentsession.ReasonModelDrift}
	for _, tt := range []struct {
		name, saved, provider, reported string
		want                            []string
	}{
		{"variant, then a level in the picker", "thinking", "p", "high", nil},
		{"variant, another provider", "thinking", "q", "high", both},
		{"level, the same level", "high", "p", "high", nil},
		{"level, another level", "high", "p", "low", both},
	} {
		t.Run(tt.name, func(t *testing.T) {
			newIdentityFixture(t)
			cfg := &agentbox.Config{Space: "work", Name: "coder", ID: "box-id", Agent: "opencode", Account: "shared", Model: "p/m", Effort: tt.saved}
			launch := resolveLaunchModel(t.Context(), cfg, profile, agentsession.KindLearn, []string{"opencode"}, table)
			if s := launch.selection; s.Model != "p/m" || s.Effort != tt.saved || s.Reason != "" ||
				!strings.Contains(launch.profile.RequiredEnv[openCodeConfigEnv], `"variant":"`+tt.saved+`"`) {
				t.Fatalf("submitted %+v in %s", s, launch.profile.RequiredEnv[openCodeConfigEnv])
			}
			lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Release()
			at := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
			rec := agentsession.NewRecord(agentsession.Scope{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent, IDFormat: profile.Session.RecordIDFormat()})
			if err := rec.Allocate(agentsession.KindLearn, at); err != nil {
				t.Fatal(err)
			}
			gen, token := rec.Launch.Generation, rec.Launch.Token
			if err := rec.Dispatch(gen, token, "req", "inc", at); err != nil {
				t.Fatal(err)
			}
			rec.FreezeRequest(launch.request)
			if err := rec.Bind(token, "7@x", at); err != nil {
				t.Fatal(err)
			}
			if err := agentsession.Save(lock, rec); err != nil {
				t.Fatal(err)
			}
			rec, ok, err := agentsession.Load(cfg.Space, cfg.Name)
			if err != nil || !ok || rec.Launch.Request == nil || rec.Launch.Request.Key != "p/m" || rec.Launch.Request.Effort != tt.saved {
				t.Fatalf("the saved launch lost its request: %+v %v", rec, err)
			}
			const root, prompt = "ses_0123456789abAbCdEfGhIjKlMn", "msg_0123456789abAbCdEfGhIjKlMn"
			report := observe.Observation{Generation: gen, PID: 123, SessionID: root, PromptID: prompt, AgentTS: at, ReadAt: at, OpenCodeCreated: 1, OpenCodeFresh: true}
			candidate, foreground, runtime := report, report, report
			candidate.Offset, candidate.Event = 1, observe.OpenCodeCandidate
			foreground.Offset, foreground.Event = 2, observe.OpenCodeForeground
			runtime.Offset, runtime.Event, runtime.PromptID, runtime.OpenCodeFresh = 3, observe.OpenCodeRuntime, "", false
			runtime.OpenCodeSample, runtime.OpenCodeRouteVerified = 1, true
			runtime.SelectionRead, runtime.ModelProvider, runtime.Model, runtime.Effort = true, tt.provider, "m", tt.reported
			rec.Apply(observe.Result{Health: observe.HealthOK, Cursor: observe.Cursor{Generation: gen, Offset: 3},
				Observations: []observe.Observation{candidate, foreground, runtime}}, agentsession.FoldFor(profile))
			if err := agentsession.Save(lock, rec); err != nil {
				t.Fatal(err)
			}
			st := agentsession.Describe(cfg, profile, true, token)
			var codes []string
			for _, r := range st.Comparisons() {
				codes = append(codes, r.Code)
			}
			if st.Observed == nil || st.Observed.Effort == nil || st.Observed.Effort.Value != tt.reported || st.OriginRequest == nil || !slices.Equal(codes, tt.want) {
				t.Fatalf("reasons %v, observed %+v, origin %+v", codes, st.Observed, st.OriginRequest)
			}
		})
	}
}
