package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentbox"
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
		Launch: &agentsession.LaunchView{Generation: 3, Kind: "resume", State: agentsession.StateLaunched},
		Observed: &agentsession.ObservedView{Generation: 3, Health: "ok", Live: "current", Model: value(model), Effort: value(effort),
			Context: &agentsession.ContextView{Size: 200000, Used: &used, Percent: &percent, Source: agentsession.SourceStatusLine}}}
	return controllerBoxView{Config: cfg, State: boxstate.Box{Name: cfg.Name, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning}, Conversation: st}}
}

// values is a box's displayed model, effort and note.
func values(b controllerBoxView) (model, effort, note string) {
	rt := participantRuntime(b)
	return rt.Model.Value, rt.Effort.Value, rt.Note
}

func TestChatPiFailureUsesCurrentHolder(t *testing.T) {
	cfg := &agentbox.Config{Name: "pi", ID: "box-pi", Agent: "pi"}
	box := boxstate.Box{
		Name: cfg.Name, Config: cfg, Runtime: boxstate.RuntimeRunning,
		Session:      boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "holder", LaunchToken: "report-owner"},
		Conversation: &agentsession.Status{Policy: "manual"},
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

// Observations count only for the running, recorded, current launch with a
// usable read; a model event from an hour ago is still current evidence.
func TestObservedRuntimeIsCurrentLaunchOnly(t *testing.T) {
	cfg := &agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}
	model, effort, note := values(currentObservation(cfg, "claude-opus-5-5", "max"))
	if model != "claude-opus-5-5" || effort != "max" || note != "" {
		t.Fatalf("current launch: %q %q %q", model, effort, note)
	}
	if model, effort, note := values(currentObservation(cfg, "claude-opus-5-5", "")); model == "" || effort != "" || note == "" {
		t.Fatalf("model only: %q %q %q", model, effort, note)
	}
	for name, mutate := range map[string]func(*controllerBoxView){
		"no record":        func(b *controllerBoxView) { b.State.Conversation = nil },
		"box stopped":      func(b *controllerBoxView) { b.State.Runtime = boxstate.RuntimeStopped },
		"session ended":    func(b *controllerBoxView) { b.State.Session.State = boxstate.SessionExited },
		"untracked holder": func(b *controllerBoxView) { b.State.Conversation.Note = agentsession.Untracked },
		"earlier launch":   func(b *controllerBoxView) { b.State.Conversation.Observed.Generation = 2 },
		"launch closed":    func(b *controllerBoxView) { b.State.Conversation.Launch.State = "closed" },
		"read unavailable": func(b *controllerBoxView) {
			b.State.Conversation.Observed.Live = "unavailable: skipped: this command's live-read budget is spent"
		},
		"not read":    func(b *controllerBoxView) { b.State.Conversation.Observed.Live = "" },
		"reports gap": func(b *controllerBoxView) { b.State.Conversation.Observed.Health = "gap" },
	} {
		b := currentObservation(cfg, "claude-opus-5-5", "max")
		mutate(&b)
		if model, effort, note := values(b); model != "" || effort != "" || note == "" || participantRuntime(b).Context != nil {
			t.Errorf("%s: stale evidence shown as current: %q %q %q", name, model, effort, note)
		}
		// Only a live read that missed the current launch is transient: the
		// view keeps its last values then (leogr's blink, e.g. a spent
		// live-read budget). Every other case replaces them.
		if want := name == "read unavailable" || name == "not read"; participantRuntime(b).Unread != want {
			t.Errorf("%s: Unread %v, want %v", name, participantRuntime(b).Unread, want)
		}
	}
	if participantRuntime(currentObservation(cfg, "claude-opus-5-5", "max")).Unread {
		t.Error("a current read is not a miss")
	}
}

// The card's conversation row is the running verified launch's conversation
// with how it came to be; anything less certain has no row.
func TestParticipantConversationIsCertainOnly(t *testing.T) {
	const assigned, other = "0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d", "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	cfg := &agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}
	at := time.Now()
	box := func(kind, outcome, pending, current, source string, gen uint64) controllerBoxView {
		b := currentObservation(cfg, "claude-opus-5-5", "max")
		st := b.State.Conversation
		st.ID, st.Launch.Kind, st.Observed.PendingOutcome = assigned, kind, pending
		if outcome != "" {
			st.Resume = &agentsession.ResumeView{Requested: assigned, Generation: 3, Outcome: outcome}
		}
		if current != "" {
			st.Current = &agentsession.CurrentView{ID: current, Source: source, At: at, ReadAt: at, Generation: gen}
		}
		return b
	}
	for name, tc := range map[string]struct {
		b    controllerBoxView
		want string
	}{
		"fresh":              {box("assign", "", "", assigned, "startup", 3), "0b8f6e3c… · fresh"},
		"resumed":            {box("resume", "resumed", "", assigned, "resume", 3), "0b8f6e3c… · resumed"},
		"resumed, pending":   {box("resume", "unverified", "resumed", assigned, "resume", 3), "0b8f6e3c… · resumed"},
		"learned":            {box("learn", "", "", assigned, "startup", 3), "0b8f6e3c… · learned"},
		"switched":           {box("resume", "resumed", "", other, "clear", 3), "7c9e6679… · switched"},
		"switched at start":  {box("assign", "", "", other, "startup", 3), "7c9e6679… · switched"},
		"resume unverified":  {box("resume", "unverified", "", assigned, "resume", 3), ""},
		"resume mismatch":    {box("resume", "mismatch", "", assigned, "resume", 3), ""},
		"no report":          {box("assign", "", "", "", "", 0), ""},
		"earlier launch":     {box("resume", "resumed", "", assigned, "resume", 2), ""},
		"assign, unlabelled": {box("assign", "", "", assigned, "", 3), ""},
	} {
		if got := participantRuntime(tc.b).Conversation; got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	for name, mutate := range map[string]func(*controllerBoxView){
		"box stopped":      func(b *controllerBoxView) { b.State.Runtime = boxstate.RuntimeStopped },
		"untracked holder": func(b *controllerBoxView) { b.State.Conversation.Note = agentsession.Untracked },
		"launch closed":    func(b *controllerBoxView) { b.State.Conversation.Launch.State = "closed" },
		"not read":         func(b *controllerBoxView) { b.State.Conversation.Observed.Live = "" },
	} {
		b := box("resume", "resumed", "", assigned, "resume", 3)
		mutate(&b)
		if got := participantRuntime(b).Conversation; got != "" {
			t.Errorf("%s: a row without a running verified launch: %q", name, got)
		}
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
	if opus.Model != (chatui.RuntimeValue{Value: "claude-opus-5-5", Source: chatui.SourceStatusLine}) || opus.Effort.Source != chatui.SourceStatusLine ||
		opus.Context == nil || *opus.Context != (chatui.RuntimeContext{Size: 200000, Used: 84000, Percent: 42}) {
		t.Fatalf("observed: %+v", opus)
	}
	partial := got["mastra"]
	if partial.Model != (chatui.RuntimeValue{Value: "gpt-6.1-sol", Source: chatui.SourceStatusLine}) ||
		partial.Effort != (chatui.RuntimeValue{}) || partial.Note == "" {
		t.Fatalf("an unreported effort must stay unknown: %+v", partial)
	}
	// Without observation, --model in agent_extra_args yields nothing.
	astraView.State.Conversation = nil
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
	if rt := participantRuntime(b); rt.Version != (chatui.RuntimeValue{Value: "0.166.0", Source: agentsession.SourceQuery}) || rt.Hint != "" {
		t.Fatalf("version: %+v hint %q", rt.Version, rt.Hint)
	}
	b.State.Conversation.Observed.Live = ""
	if rt := participantRuntime(b); rt.Version.Value != "" {
		t.Fatalf("a launch not read now shows no version: %+v", rt.Version)
	}
}

func TestParticipantRuntimeCarriesOnlyCurrentFailure(t *testing.T) {
	cfg := &agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}
	b := currentObservation(cfg, "claude-opus-5-5", "max")
	now := time.Now()
	b.State.Conversation.Observed.State = &agentsession.StateView{
		Kind: chatui.StateFailed, Source: agentsession.SourceHook, At: now, Category: "rate_limit",
	}
	if state := participantRuntime(b).State; state.Category != "rate_limit" || !state.At.Equal(now) {
		t.Fatalf("current failure: %+v", state)
	}
	b.State.Conversation.Observed.Generation--
	if state := participantRuntime(b).State; state != (chatui.RuntimeState{}) {
		t.Fatalf("previous launch projected a failure: %+v", state)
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
	rt := participantRuntime(noReport("agy"))
	want := "no usable report has been observed for this launch; the agy status line reporter may be off for account leogr. " +
		"To turn it on: stop every box that uses account leogr, run yoloctl account observe leogr agy --enable --space yolospace, then start the boxes again."
	if rt.Hint != want || rt.Note != "agent reports are no-report" || rt.Model.Value != "" {
		t.Fatalf("agy hint:\n got %q\nwant %q (note %q)", rt.Hint, want, rt.Note)
	}
	for _, agent := range []string{"claude", "codex"} {
		if rt := participantRuntime(noReport(agent)); rt.Hint != "" || rt.Note == "" {
			t.Errorf("%s keeps its plain note: hint %q note %q", agent, rt.Hint, rt.Note)
		}
	}
	gap := noReport("agy")
	gap.State.Conversation.Observed.Health = "gap"
	stopped := noReport("agy")
	stopped.State.Runtime = boxstate.RuntimeStopped
	for name, b := range map[string]controllerBoxView{"gap": gap, "stopped": stopped} {
		if rt := participantRuntime(b); rt.Hint != "" {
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
