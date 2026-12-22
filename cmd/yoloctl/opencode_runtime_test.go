package main

import (
	"bytes"
	"context"
	"encoding/json"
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
				Model: "test/executed", Source: "execution", Effort: "low", Version: "1.19.6", State: observe.StateWaitingPermission,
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
		if o == nil || o.Model == nil || o.Model.Value != "test/executed" || o.Model.Source != "opencode_execution" ||
			o.Effort == nil || o.Effort.Value != "low" || o.Version == nil || o.Version.Value != "1.19.6" ||
			o.State == nil || o.State.Kind != observe.StateWaitingPermission || o.Context == nil || o.Context.Percent == nil || *o.Context.Percent != 105 {
			t.Fatalf("%s: missing observations in %s", name, payload)
		}
	}
	var inspect bytes.Buffer
	if err := writeInspectHuman(&inspect, inspectReport{ModelResolution: buildInspectModelResolution(state)}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`Saved: model test/requested, effort high`, `Passed at launch: model test/requested, effort high, source opencode argv and agent.build config`, `Model: test/executed · Effort: low`} {
		if !strings.Contains(inspect.String(), line) {
			t.Fatalf("inspect missing %q: %s", line, &inspect)
		}
	}
	runtime := participantRuntime(controllerBoxView{Config: cfg, State: state, Report: boxReportedValues(state.Conversation)})
	if runtime.Model.Value != "test/executed" || runtime.Model.Source != "opencode_execution" || runtime.Model.At.IsZero() ||
		runtime.Effort.Value != "low" || runtime.Version.Value != "1.19.6" || runtime.State.Kind != chatui.StateWaitingPermission ||
		runtime.Context == nil || runtime.Context.Size != 1000 || runtime.Context.Used != 1050 || runtime.Context.Percent != 105 {
		t.Fatalf("participants: %+v", runtime)
	}
}
