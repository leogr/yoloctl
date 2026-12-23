package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// currentObservation is a running box whose current launch reported values.
func currentObservation(cfg *agentbox.Config, model, effort string) controllerBoxView {
	value := func(v string) *agentsession.ObservedValueView {
		if v == "" {
			return nil
		}
		return &agentsession.ObservedValueView{Value: v, Source: agentsession.SourceStatusLine, At: time.Now().Add(-time.Hour), ReadAt: time.Now()}
	}
	used, percent := int64(84000), 42
	st := &agentsession.Status{Provider: cfg.Agent, Tracked: true,
		Launch: &agentsession.LaunchView{Generation: 3, Kind: "resume", State: agentsession.StateLaunched, Holder: "holder"},
		Observed: &agentsession.ObservedView{Generation: 3, Health: "ok", Live: "current", Model: value(model), Effort: value(effort),
			Context: &agentsession.ContextView{Size: 200000, Used: &used, Percent: &percent, Source: agentsession.SourceStatusLine}}}
	return controllerBoxView{Config: cfg, Report: boxReportedValues(st), State: boxstate.Box{Name: cfg.Name, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "holder"}, Conversation: st}}
}

// values is a box's displayed model, effort and note.
func fixtureParticipantRuntime(b controllerBoxView) chatui.AgentRuntime {
	b.Report = boxReportedValues(b.State.Conversation)
	return participantRuntime(b)
}

func values(b controllerBoxView) (model, effort, note string) {
	rt := fixtureParticipantRuntime(b)
	return rt.Model.Value, rt.Effort.Value, rt.Note
}

func TestChatPiFailureUsesCurrentHolder(t *testing.T) {
	cfg := &agentbox.Config{Name: "pi", ID: "box-pi", Agent: "pi"}
	box := boxstate.Box{
		Name: cfg.Name, Config: cfg, Runtime: boxstate.RuntimeRunning,
		Session:      boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "holder", LaunchToken: "report-owner"},
		Conversation: &agentsession.Status{Policy: "unmanaged"},
	}
	dir, err := layout.AgentObserveDir(box.Name)
	if err != nil {
		t.Fatal(err)
	}
	const uid, token = 1010, "report-owner"
	beforeOwner, beforeRead := observationOwnerFn, readPiRecipeFn
	t.Cleanup(func() { observationOwnerFn, readPiRecipeFn = beforeOwner, beforeRead })
	observationOwnerFn = func() (int, int, bool) { return uid, uid, true }
	report := observe.PiRecipeEvidence{Failure: &observe.PiFailureEvidence{Code: "anthropic_refusal", At: time.Now().UTC()}}
	reads := 0
	snapshotUnavailable := false
	readPiRecipeFn = func(path, launch string, owner int) (observe.PiRecipeEvidence, error) {
		reads++
		if path != dir || owner != uid {
			t.Fatalf("read path/owner %q/%d, want %q/%d", path, owner, dir, uid)
		}
		if launch != token || snapshotUnavailable {
			return observe.PiRecipeEvidence{}, observe.ErrUnavailable
		}
		return report, nil
	}
	header := chatstream.Header{Bootstrap: managedchat.Bootstrap{Identities: []managedchat.BootstrapIdentity{
		{Account: "mpi", BoxID: cfg.ID},
	}}}
	runtime := func(box boxstate.Box) chatui.AgentRuntime {
		view := boxInventoryView(t.Context(), []boxstate.Box{box})
		return chatParticipantRuntime(header, view)["mpi"]
	}
	if got := runtime(box); got.State.Kind != observe.StateFailed || got.State.Category != "policy_refusal" ||
		got.State.At != report.Failure.At || got.Launch.Holder != "" || got.Unread {
		t.Fatalf("current Pi refusal: %+v", got)
	}
	tracked := box
	tracked.Conversation = &agentsession.Status{Provider: "pi", Tracked: true,
		Launch:   &agentsession.LaunchView{Generation: 3, State: agentsession.StateLaunched, Holder: "holder"},
		Observed: &agentsession.ObservedView{Generation: 3, Health: "ok", Live: "current"}}
	if got := runtime(tracked); got.State.Category != "policy_refusal" || got.Launch.Generation != 3 {
		t.Fatalf("tracked identity obscured the Pi refusal: %+v", got)
	}
	tracked.Conversation.Observed.Live = "unavailable"
	if got := runtime(tracked); got.State.Category != "policy_refusal" || got.Unread {
		t.Fatalf("unavailable identity should leave the Pi snapshot current: %+v", got)
	}
	last := runtime(tracked)
	snapshotUnavailable = true
	if got := runtime(tracked); !got.Unread || got.Launch != last.Launch || got.State.Kind != "" {
		t.Fatalf("both reports unread for the same Pi holder: %+v", got)
	}
	newHolder := tracked
	newHolder.Session.Holder = "new-holder"
	newHolder.Session.LaunchToken = "new-token"
	newHolder.Conversation = &agentsession.Status{Provider: "pi", Tracked: true,
		Launch:   &agentsession.LaunchView{Generation: 4, State: agentsession.StateLaunched, Holder: "new-holder"},
		Observed: &agentsession.ObservedView{Generation: 4, Live: "unavailable"}}
	if got := runtime(newHolder); got.Launch.Generation != 4 || got.Launch == last.Launch || got.State.Kind != "" {
		t.Fatalf("unread new holder shared the old failure: %+v", got)
	}
	snapshotUnavailable = false
	unavailable := tracked
	unavailable.Conversation = &agentsession.Status{Provider: "pi", Tracked: true, Note: "record unavailable"}
	if got := runtime(unavailable); got.State.Kind != "" {
		t.Fatalf("an unverified tracked holder supplied a refusal: %+v", got)
	}
	for _, code := range []string{"", "unmapped_symbol"} {
		report.Failure.Code = code
		if got := runtime(box); got.State.Kind != observe.StateFailed || got.State.Category != "" {
			t.Fatalf("unclassified Pi failure %q: %+v", code, got)
		}
	}
	replacement := box
	replacement.Session.LaunchToken = "replacement"
	if got := runtime(replacement); got.State.Kind != "" || got.Unread {
		t.Fatalf("old holder's evidence must not survive the new holder: %+v", got)
	}
	stopped := box
	stopped.Runtime = boxstate.RuntimeStopped
	beforeStop := reads
	if got := runtime(stopped); got.State.Kind != "" || reads != beforeStop {
		t.Fatalf("stopped box has no current failure: %+v, reads=%d", got, reads)
	}
	report.Failure = nil
	if got := runtime(box); got.State.Kind != "" || got.Unread {
		t.Fatalf("cleared report must remove the prior label: %+v", got)
	}
	if got := runtime(tracked); got.State.Kind != "" || got.Unread {
		t.Fatalf("unavailable identity must not cache a cleared failure: %+v", got)
	}
}

// The member's values use report availability, health and a running box.
// Historical notes and record generations neither erase the report nor
// authorize a terminal action.
func TestObservedRuntimeUsesBoxReports(t *testing.T) {
	cfg := &agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}
	for _, name := range []string{"healthy", "historical note", "historical wait", "untracked holder", "earlier generation", "closed launch", "missing record"} {
		t.Run(name, func(t *testing.T) {
			b := currentObservation(cfg, "claude-opus-5-5", "max")
			wantState := observe.StateWaitingInput
			if name == "historical note" {
				wantState = observe.StateWorking
			}
			b.State.Conversation.Observed.State = &agentsession.StateView{Kind: wantState, Source: agentsession.SourceStatusLine, At: time.Now()}
			b.Report = boxReportedValues(b.State.Conversation)
			switch name {
			case "historical note", "historical wait":
				b.State.Conversation.Note = "no saved conversation found for 0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d; selected new conversation 7c9e6679-7425-40de-944b-e07fc1f90ae7"
			case "untracked holder":
				b.State.Conversation.Note = agentsession.Untracked
			case "earlier generation":
				b.State.Conversation.Observed.Generation--
			case "closed launch":
				b.State.Conversation.Launch.State = "closed"
			case "missing record":
				b.State.Conversation = nil
			}
			if name == "historical note" {
				// Exercise the actual controller inventory projection and
				// its wire representation for the sufficient incident cause.
				b.State.Config = cfg
				inventory := boxInventoryView(t.Context(), []boxstate.Box{b.State})
				raw, err := json.Marshal(inventory)
				if err != nil {
					t.Fatal(err)
				}
				var decoded []controllerBoxView
				if err := json.Unmarshal(raw, &decoded); err != nil {
					t.Fatal(err)
				}
				b = decoded[0]
			}
			rt := participantRuntime(b)
			if rt.Model.Value != "claude-opus-5-5" || rt.Effort.Value != "max" || rt.State.Kind != wantState || rt.Note != "" || rt.Unread || rt.Context == nil {
				t.Fatalf("member display %+v", rt)
			}
			if (rt.WaitState.Kind == observe.StateWaitingInput) != (name == "healthy") {
				t.Fatalf("action proof %+v", rt)
			}
		})
	}
	for name, mutate := range map[string]func(*controllerBoxView){
		"missing report": func(b *controllerBoxView) { b.Report = nil },
		"read unavailable": func(b *controllerBoxView) {
			b.Report.Live = "unavailable: skipped: this command's live-read budget is spent"
		},
		"not read": func(b *controllerBoxView) { b.Report.Live = "" },
		"reports gap": func(b *controllerBoxView) {
			b.State.Conversation.Observed.Health = "gap"
			b.Report = boxReportedValues(b.State.Conversation)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := currentObservation(cfg, "claude-opus-5-5", "max")
			mutate(&b)
			rt := participantRuntime(b)
			if rt.Model.Value != "" || rt.Effort.Value != "" || rt.Note == "" || rt.Context != nil || rt.WaitState.Kind != "" || rt.Unread != (name == "read unavailable" || name == "not read") {
				t.Fatalf("unavailable report %+v", rt)
			}
		})
	}
	for _, ended := range []boxstate.RuntimeState{boxstate.RuntimeStopped, boxstate.RuntimeRunning} {
		b := currentObservation(cfg, "claude-opus-5-5", "max")
		b.State.Runtime, b.State.Session.State = ended, boxstate.SessionExited
		rt := participantRuntime(b)
		if !rt.Historical || rt.Model.Value == "" || rt.Effort.Value == "" || rt.ReportAt.IsZero() || rt.WaitState.Kind != "" {
			t.Fatalf("historical report %+v", rt)
		}
	}
	if model, effort, note := values(currentObservation(cfg, "claude-opus-5-5", "")); model == "" || effort != "" || note == "" {
		t.Fatalf("partial report %q %q %q", model, effort, note)
	}
}

func runtimeHeader() chatstream.Header {
	return chatstream.Header{Bootstrap: managedchat.Bootstrap{RoomID: "room", Generation: 4, Identities: []managedchat.BootstrapIdentity{
		{ID: "m1", Account: "mopus", Name: "opus", BoxID: "box-opus", Role: "member"},
		{ID: "m2", Account: "mastra", Name: "astra", BoxID: "box-astra", Role: "member"},
		{ID: "m3", Account: "mgone", Name: "gone", BoxID: "box-gone", Role: "member", Revoked: true},
		{ID: "m4", Account: "mreused", Name: "reused", BoxID: "box-old", Role: "member"},
		{ID: "m5", Account: "mshell", Name: "shell", BoxID: "box-shell", Role: "member"},
		{ID: "h", Account: "mhuman", Name: "lee", Role: "human"},
	}}}
}

// Only observed values are shown, each with its own source; explicit launch
// arguments never fill a gap. Revoked, replaced and agentless boxes have
// none.
func TestParticipantRuntimeKeysByImmutableBoxID(t *testing.T) {
	astra := &agentbox.Config{Name: "astra", ID: "box-astra", Agent: "codex", AgentExtraArgs: []string{"--model", "gpt-6-astra", "-c", `model_reasoning_effort="xhigh"`}}
	astraView := currentObservation(astra, "gpt-6.1-sol", "")
	view := []controllerBoxView{
		currentObservation(&agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}, "claude-opus-5-5", "max"),
		astraView,
		currentObservation(&agentbox.Config{Name: "gone", ID: "box-gone", Agent: "claude"}, "claude-opus-5-5", "max"),
		currentObservation(&agentbox.Config{Name: "reused", ID: "box-new", Agent: "claude"}, "claude-opus-5-5", "max"),
		{Config: &agentbox.Config{Name: "shell", ID: "box-shell", Agent: "none"}},
	}
	got := chatParticipantRuntime(runtimeHeader(), view)
	if len(got) != 2 {
		t.Fatalf("only current members with agents: %+v", got)
	}
	opus := got["mopus"]
	if opus.Model.Value != "claude-opus-5-5" || opus.Model.Source != chatui.SourceStatusLine || opus.Model.At.IsZero() || opus.Effort.Source != chatui.SourceStatusLine ||
		opus.Context == nil || *opus.Context != (chatui.RuntimeContext{Size: 200000, Used: 84000, Percent: 42}) {
		t.Fatalf("observed: %+v", opus)
	}
	partial := got["mastra"]
	if partial.Model.Value != "gpt-6.1-sol" || partial.Model.Source != chatui.SourceStatusLine || partial.Model.At.IsZero() ||
		partial.Effort != (chatui.RuntimeValue{}) || partial.Note == "" {
		t.Fatalf("an unreported effort must stay unknown: %+v", partial)
	}
	// Without observation, --model in agent_extra_args yields nothing.
	astraView.State.Conversation = nil
	astraView.Report = nil
	none := chatParticipantRuntime(runtimeHeader(), []controllerBoxView{astraView})["mastra"]
	if none.Model != (chatui.RuntimeValue{}) || none.Effort != (chatui.RuntimeValue{}) || none.Context != nil || none.Note != "no agent reports for this box" {
		t.Fatalf("launch arguments shown as runtime: %+v", none)
	}
}

// One read at a time: a superseded read is discarded and asked again, a
// failure reports an error for staleness, and success carries its time.
func TestLoadAgentsIsBoundedAndDiscardsSupersededReads(t *testing.T) {
	header := runtimeHeader()
	s := &chatSession{ctx: t.Context(), header: header, agentsWake: make(chan struct{}, 1)}
	s.refreshAgents()
	s.refreshAgents()
	if len(s.agentsWake) != 1 {
		t.Fatal("refresh requests must coalesce")
	}
	<-s.agentsWake
	view := []controllerBoxView{currentObservation(&agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}, "claude-opus-5-5", "max")}
	before := time.Now()
	msg, ok := s.loadAgents(func(context.Context) ([]controllerBoxView, error) { return view, nil }).(chatui.AgentsMsg)
	if !ok || msg.Err != nil || msg.Agents["mopus"] != "claude" || msg.Runtime["mopus"].Model.Value != "claude-opus-5-5" || msg.At.Before(before) {
		t.Fatalf("read: %+v", msg)
	}
	// The catalog moves on during the read: discard, and read again.
	if msg := s.loadAgents(func(context.Context) ([]controllerBoxView, error) {
		s.mu.Lock()
		s.header.Generation++
		s.mu.Unlock()
		return view, nil
	}); msg != nil || len(s.agentsWake) != 1 {
		t.Fatalf("a superseded read was published: %+v", msg)
	}
	<-s.agentsWake
	if msg, ok := s.loadAgents(func(context.Context) ([]controllerBoxView, error) {
		return nil, errors.New("controller busy")
	}).(chatui.AgentsMsg); !ok || msg.Err == nil || msg.Runtime != nil {
		t.Fatalf("a failed read must report an error: %+v", msg)
	}
	// A read answering at its deadline is a failure, not current evidence.
	old := agentsReadTimeout
	agentsReadTimeout = 20 * time.Millisecond
	t.Cleanup(func() { agentsReadTimeout = old })
	if msg, ok := s.loadAgents(func(ctx context.Context) ([]controllerBoxView, error) {
		<-ctx.Done()
		return view, nil
	}).(chatui.AgentsMsg); !ok || msg.Err == nil {
		t.Fatalf("a late read was published: %+v", msg)
	}
}

// A click's lookup is bounded; a deadline is distinct from a missing box, and
// an answer for a membership that changed meanwhile is refused.
func TestResolveAttachIsBoundedAndRechecksMembership(t *testing.T) {
	old := attachLookupTimeout
	attachLookupTimeout = 20 * time.Millisecond
	t.Cleanup(func() { attachLookupTimeout = old })
	s := &chatSession{ctx: t.Context(), members: map[string]string{"mopus": "m1"}, header: runtimeHeader()}
	target := managedchat.AttachTarget{RoomID: "room", MemberID: "m1", Box: "opus", BoxID: "box-opus", State: "running"}
	answer := func(t managedchat.AttachTarget, err error) func(context.Context, string) (managedchat.AttachTarget, error) {
		return func(context.Context, string) (managedchat.AttachTarget, error) { return t, err }
	}
	msg := s.resolveAttachWith("mopus", answer(target, nil)).(chatui.AttachTargetMsg)
	if msg.Err != nil || msg.Target.State != "running" || msg.Target.Account != "mopus" {
		t.Fatalf("lookup: %+v", msg)
	}
	msg = s.resolveAttachWith("mopus", func(ctx context.Context, _ string) (managedchat.AttachTarget, error) {
		<-ctx.Done()
		return target, nil // an answer at the deadline is still too late
	}).(chatui.AttachTargetMsg)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "did not answer within") {
		t.Fatalf("deadline: %+v", msg)
	}
	msg = s.resolveAttachWith("mopus", answer(managedchat.AttachTarget{}, errors.New("participant lookup deadline reached; the controller is busy, try again"))).(chatui.AttachTargetMsg)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "controller is busy") {
		t.Fatalf("controller deadline: %+v", msg)
	}
	for name, mutate := range map[string]func(){
		"member replaced": func() { s.members["mopus"] = "m9" },
		"member revoked":  func() { delete(s.members, "mopus") },
		"room replaced":   func() { s.header.RoomID = "other" },
	} {
		s.members, s.header = map[string]string{"mopus": "m1"}, runtimeHeader()
		msg := s.resolveAttachWith("mopus", func(context.Context, string) (managedchat.AttachTarget, error) {
			s.mu.Lock()
			mutate()
			s.mu.Unlock()
			return target, nil
		}).(chatui.AttachTargetMsg)
		if msg.Err == nil {
			t.Fatalf("%s: answer used across a membership change", name)
		}
	}
	s.members, s.header = map[string]string{"mopus": "m1"}, runtimeHeader()
	wrong := target
	wrong.MemberID = "m2"
	if msg := s.resolveAttachWith("mopus", answer(wrong, nil)).(chatui.AttachTargetMsg); msg.Err == nil {
		t.Fatal("an answer for another member was accepted")
	}
}

// The agent CLI's version reaches the card's runtime with its source, like
// model and effort; a box without one keeps it unknown.
func TestParticipantRuntimeCarriesTheReportedVersion(t *testing.T) {
	cfg := &agentbox.Config{Name: "archyAstra", ID: "box-astra", Agent: "codex"}
	b := currentObservation(cfg, "gpt-6-astra", "high")
	b.State.Conversation.Observed.Version = &agentsession.ObservedValueView{Value: "0.166.0", Source: agentsession.SourceQuery, At: time.Now(), ReadAt: time.Now()}
	if rt := fixtureParticipantRuntime(b); rt.Version.Value != "0.166.0" || rt.Version.Source != agentsession.SourceQuery || rt.Version.At.IsZero() || rt.Hint != "" {
		t.Fatalf("version: %+v hint %q", rt.Version, rt.Hint)
	}
	b.State.Conversation.Observed.Live = ""
	if rt := fixtureParticipantRuntime(b); rt.Version.Value != "" {
		t.Fatalf("a launch not read now shows no version: %+v", rt.Version)
	}
}

func TestParticipantRuntimeCarriesReportedFailure(t *testing.T) {
	cfg := &agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}
	b := currentObservation(cfg, "claude-opus-5-5", "max")
	now := time.Now()
	b.State.Conversation.Observed.State = &agentsession.StateView{
		Kind: chatui.StateFailed, Source: agentsession.SourceHook, At: now, Category: "rate_limit",
	}
	if state := fixtureParticipantRuntime(b).State; state.Category != "rate_limit" || !state.At.Equal(now) {
		t.Fatalf("current failure: %+v", state)
	}
	b.State.Conversation.Observed.Generation--
	if rt := fixtureParticipantRuntime(b); rt.State.Category != "rate_limit" || rt.WaitState.Kind != "" {
		t.Fatalf("record generation changed display or authorized an action: %+v", rt)
	}
	b.State.Conversation.Observed.Live = "unavailable"
	if state := fixtureParticipantRuntime(b).State; state != (chatui.RuntimeState{}) {
		t.Fatalf("unread failure: %+v", state)
	}
}

// D0: a running agy launch whose reports are all empty (no-report) gets the
// tentative next step, naming the account, every box using it and the one
// command; other agents keep their plain note, and other reasons get none.
func TestReporterHintOnlyForAnAccountStatusLineAgentWithoutReports(t *testing.T) {
	noReport := func(agent string) controllerBoxView {
		cfg := &agentbox.Config{Name: agent, ID: "box-" + agent, Agent: agent, Account: "leogr", Space: "yolospace"}
		b := currentObservation(cfg, "", "")
		o := b.State.Conversation.Observed
		o.Health, o.Model, o.Effort, o.Context = "no-report", nil, nil, nil
		return b
	}
	rt := fixtureParticipantRuntime(noReport("agy"))
	want := "no usable report has been observed; the agy status line reporter may be off for account leogr. " +
		"To turn it on: stop every box that uses account leogr, run yoloctl account observe leogr agy --enable --space yolospace on the host, then start the boxes again."
	if rt.Hint != want || rt.Note != "agent reports are no-report" || rt.Model.Value != "" {
		t.Fatalf("agy hint:\n got %q\nwant %q (note %q)", rt.Hint, want, rt.Note)
	}
	for _, agent := range []string{"claude", "codex"} {
		if rt := fixtureParticipantRuntime(noReport(agent)); rt.Hint != "" || rt.Note == "" {
			t.Errorf("%s keeps its plain note: hint %q note %q", agent, rt.Hint, rt.Note)
		}
	}
	gap := noReport("agy")
	gap.State.Conversation.Observed.Health = "gap"
	stopped := noReport("agy")
	stopped.State.Runtime = boxstate.RuntimeStopped
	for name, b := range map[string]controllerBoxView{"gap": gap, "stopped": stopped} {
		if rt := fixtureParticipantRuntime(b); rt.Hint != "" {
			t.Errorf("%s: only a readable current launch without reports gets the hint: %q", name, rt.Hint)
		}
	}
}

// The agents loop reads once per interval and once per wake, publishes each
// read, and stops when the view closes; the production interval is 10 s.
func TestAgentsLoopReadsEveryIntervalAndStopsOnClose(t *testing.T) {
	if agentsRefresh != 10*time.Second {
		t.Fatalf("agentsRefresh = %v, want 10s", agentsRefresh)
	}
	ctx, cancel := context.WithCancel(t.Context())
	s := &chatSession{ctx: ctx, header: runtimeHeader(), agentsWake: make(chan struct{}, 1)}
	reads := make(chan struct{}, 64)
	sent := make(chan tea.Msg, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.agentsLoopEvery(15*time.Millisecond, func(context.Context) ([]controllerBoxView, error) {
			reads <- struct{}{}
			return nil, nil
		}, func(msg tea.Msg) { sent <- msg })
	}()
	for i := 0; i < 3; i++ {
		select {
		case <-reads:
		case <-time.After(5 * time.Second):
			t.Fatalf("tick %d: no read", i)
		}
		if msg, ok := (<-sent).(chatui.AgentsMsg); !ok || msg.Err != nil {
			t.Fatalf("tick %d: published %+v", i, msg)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop when the view closed")
	}
}

func (s *chatSession) resolveAttachWith(account string, lookup func(context.Context, string) (managedchat.AttachTarget, error)) tea.Msg {
	return s.resolveAttachFrom(s.ctx, account, lookup)
}

func TestChatWaitingReportSurvivesControllerUpdate(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	cfg.ID = strings.Repeat("d", 32)
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	marker := f.marker[cfg.Name]
	f.reports[1] = []observe.Observation{{Offset: 10, Event: observe.StatusLine, SessionID: rec.Assigned.ID, Model: "claude-opus-5-5", ModelName: "Opus 5.5", Effort: "high", SelectionRead: true, AgentTS: time.Unix(10, 0).UTC()},
		{Offset: 20, Event: "Notification", State: observe.StateWaitingPermission, AgentTS: time.Unix(20, 0).UTC()}}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	for _, build := range []boxstate.SessionBuild{boxstate.SessionBuildCurrent, boxstate.SessionBuildOther} {
		info := boxstate.SessionInfo{State: boxstate.SessionRunning, Build: build, Holder: marker.Identity(), LaunchToken: marker.LaunchToken, LaunchPolicy: "keep", Tracked: true}
		st := agentsession.DescribeLaunchContext(t.Context(), cfg, profile, true, info.LaunchToken, info.LaunchPolicy, info.Tracked)
		b := controllerBoxView{Config: cfg, State: boxstate.Box{Name: cfg.Name, Config: cfg, Runtime: boxstate.RuntimeRunning, Session: info, Conversation: st}}
		rt := fixtureParticipantRuntime(b)
		if rt.Model.Value != "claude-opus-5-5" || rt.Model.Label != "Opus 5.5" || rt.Effort.Value != "high" || rt.State.Kind != observe.StateWaitingPermission || rt.WaitState.Kind != observe.StateWaitingPermission {
			t.Fatalf("build %s lost waiting report: %+v", build, rt)
		}
	}
}
