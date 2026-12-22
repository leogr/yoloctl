package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func planHour(hour int) time.Time { return time.Date(2026, 11, 28, hour, 0, 0, 0, time.UTC) }

// planBox is a running box of space dev whose container was created with
// account and agent, declared the same until a test edits it. used < 0
// means no record, else its saved record (written for that account and
// agent) holds a five-hour reading observed at hour. Its conversation is
// described from that record, as the resolver does.
func planBox(t *testing.T, name, agent, acct string, hour, used int) boxstate.Box {
	t.Helper()
	b := boxstate.Box{Space: "dev", Name: name, State: boxstate.DisplayRunning, Runtime: boxstate.RuntimeRunning,
		Config: &agentbox.Config{Space: "dev", Name: name, ID: "box-" + name, Agent: agent, Account: acct},
		Container: &container.Container{Name: name, Labels: agentbox.LabelAgentbox + "=" + name + "," +
			agentbox.LabelAccount + "=" + acct + "," + agentbox.LabelAgent + "=" + agent}}
	if used >= 0 && agent != account.None {
		at := planHour(hour)
		rec := agentsession.NewRecord(agentsession.Scope{BoxID: b.Config.ID, Account: acct, Provider: agent})
		rec.Observed = &agentsession.Observed{Plan: &agentsession.ObservedPlan{Windows: []agentsession.ObservedWindow{{Name: "5h", Used: used}},
			Source: agentsession.SourceStatusLine, At: at, ReadAt: at.Add(time.Minute)}}
		lock, err := agentsession.LockBox(b.Space, name)
		if err != nil {
			t.Fatal(err)
		}
		err = agentsession.Save(lock, rec)
		lock.Release()
		if err != nil {
			t.Fatal(err)
		}
	}
	describePlanBox(t, &b)
	return b
}

// describePlanBox reads b's conversation from its saved record for its current
// declaration, as the box-state resolver does.
func describePlanBox(t *testing.T, b *boxstate.Box) {
	t.Helper()
	if !b.Config.HasAgent() {
		b.Conversation = nil
		return
	}
	profile, err := agentprofile.Lookup(b.Config.Agent)
	if err != nil {
		t.Fatal(err)
	}
	b.Conversation = agentsession.DescribeContext(t.Context(), b.Config, profile, false, "")
}

// planTest points records at a fresh root.
func planTest(t *testing.T) { t.Setenv("XDG_CONFIG_HOME", t.TempDir()) }

// planOf is the shared reading box name gets: "35% 14:00 archy", or "".
func planOf(t *testing.T, shared map[agentplan.Key]agentplan.Shared, boxes []boxstate.Box, name string) string {
	t.Helper()
	for _, b := range boxes {
		if b.Name != name {
			continue
		}
		p := boxSharedPlan(shared, b)
		if p == nil {
			return ""
		}
		if len(p.Windows) != 1 || p.Agent != parseLabels(b.Container.Labels)[agentbox.LabelAgent] {
			t.Fatalf("%s: shared plan %+v", name, p)
		}
		return strconv.Itoa(p.Windows[0].Used) + "% " + p.At.Format("15:04") + " " + p.ObservedBy
	}
	t.Fatalf("no box %s", name)
	return ""
}

// The design's three boxes of one account: the two Claude boxes share
// Claude's newest reading, the Codex box keeps its own; its time stays the
// observed time, never the read time.
func TestSharedPlanIsTheNewestPerAccountAndAgent(t *testing.T) {
	planTest(t)
	boxes := []boxstate.Box{
		planBox(t, "opus", "claude", "leogr", 10, 29),
		planBox(t, "archy", "claude", "leogr", 14, 35),
		planBox(t, "sol", "codex", "leogr", 13, 41),
	}
	shared := sharedPlans(t.Context(), boxes)
	for name, want := range map[string]string{"opus": "35% 14:00 archy", "archy": "35% 14:00 archy", "sol": "41% 13:00 sol"} {
		if got := planOf(t, shared, boxes, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// A reopened view reads the same saved reports again: the same reading
	// and observed time.
	for i := range boxes {
		describePlanBox(t, &boxes[i])
	}
	if planOf(t, sharedPlans(t.Context(), boxes), boxes, "opus") != "35% 14:00 archy" {
		t.Fatal("a reread changed the reading or its observed time")
	}
}

func TestSharedPlanKeys(t *testing.T) {
	planTest(t)
	stopped := planBox(t, "stopped", "claude", "leogr", 15, 50)
	stopped.State, stopped.Runtime = boxstate.DisplayStopped, boxstate.RuntimeStopped
	missing := planBox(t, "missing", "claude", "leogr", 16, 60)
	missing.Container, missing.Runtime = nil, boxstate.RuntimeMissing
	shell := planBox(t, "shell", account.None, account.None, 19, 90)
	boxes := []boxstate.Box{
		planBox(t, "opus", "claude", "leogr", 10, 29),
		stopped, missing, shell,
		planBox(t, "fresh", "claude", "leogr", 0, -1),
		planBox(t, "work", "claude", "work", 11, 5),
	}
	elsewhere := planBox(t, "elsewhere", "claude", "leogr", 18, 80)
	elsewhere.Space = "lab"
	boxes = append(boxes, elsewhere)
	shared := sharedPlans(t.Context(), boxes)
	for name, want := range map[string]string{
		// A stopped container feeds the reading; a removed one neither feeds
		// nor gets one; another space and an agentless box stay apart.
		"opus":      "50% 15:00 stopped",
		"stopped":   "50% 15:00 stopped",
		"missing":   "",
		"fresh":     "50% 15:00 stopped",
		"work":      "5% 11:00 work",
		"elsewhere": "80% 18:00 elsewhere",
		"shell":     "",
	} {
		if got := planOf(t, shared, boxes, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// Equal times: the first box by name.
	tie := []boxstate.Box{planBox(t, "tie-b", "claude", "leogr", 9, 2), planBox(t, "tie-a", "claude", "leogr", 9, 1)}
	if got := planOf(t, sharedPlans(t.Context(), tie), tie, "tie-b"); got != "1% 09:00 tie-a" {
		t.Fatalf("tie: %q", got)
	}
}

// A declaration edited before a recreate changes nothing the existing
// container's reading counts for or receives: its account and agent come
// from the container, and its saved record still feeds while it was written
// for them. The conversation view keeps calling that record stale.
func TestSharedPlanFollowsTheExistingContainer(t *testing.T) {
	planTest(t)
	repointed := planBox(t, "repointed", "claude", "main", 10, 29)
	repointed.Config.Account = "other"
	describePlanBox(t, &repointed)
	if repointed.Conversation.Observed != nil || !strings.Contains(repointed.Conversation.Note, "stale record") {
		t.Fatalf("the conversation view keeps the stale-record rule: %+v", repointed.Conversation)
	}
	switched := planBox(t, "switched", "claude", "main", 9, 20)
	switched.Config.Agent = "codex"
	describePlanBox(t, &switched)
	// A container recreated for another account keeps an older record: it
	// feeds nothing, and gets the new account's reading.
	replaced := planBox(t, "replaced", "claude", "main", 12, 77)
	replaced.Container.Labels = strings.Replace(replaced.Container.Labels, agentbox.LabelAccount+"=main", agentbox.LabelAccount+"=other", 1)
	// A record of another box with the same name feeds nothing.
	reborn := planBox(t, "reborn", "claude", "main", 13, 88)
	reborn.Config.ID = "box-reborn-2"
	describePlanBox(t, &reborn)
	boxes := []boxstate.Box{repointed, switched, replaced, reborn,
		planBox(t, "peer", "codex", "main", 11, 41), planBox(t, "otherclaude", "claude", "other", 8, 3)}
	shared := sharedPlans(t.Context(), boxes)
	for name, want := range map[string]string{
		"repointed":   "29% 10:00 repointed",
		"switched":    "29% 10:00 repointed",
		"peer":        "41% 11:00 peer",
		"replaced":    "3% 08:00 otherclaude",
		"otherclaude": "3% 08:00 otherclaude",
		"reborn":      "29% 10:00 repointed",
	} {
		if got := planOf(t, shared, boxes, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// A declaration edited to an untracked or agentless agent, or to manual
// tracking, describes no conversation; the existing container still feeds
// what it observed.
func TestSharedPlanSurvivesAnyDeclarationEdit(t *testing.T) {
	for name, edit := range map[string]func(*agentbox.Config){
		"pi":        func(c *agentbox.Config) { c.Agent = "pi" },
		"agentless": func(c *agentbox.Config) { c.Agent, c.Account = account.None, account.None },
		"manual":    func(c *agentbox.Config) { c.AgentSession = &agentbox.AgentSession{Default: "unmanaged"} },
	} {
		t.Run(name, func(t *testing.T) {
			planTest(t)
			source := planBox(t, "source", "claude", "main", 10, 29)
			edit(source.Config)
			describePlanBox(t, &source)
			if source.Conversation != nil && source.Conversation.Observed != nil {
				t.Fatalf("the edited declaration still describes the record: %+v", source.Conversation)
			}
			boxes := []boxstate.Box{source, planBox(t, "peer", "claude", "main", 8, 7)}
			if got := planOf(t, sharedPlans(t.Context(), boxes), boxes, "peer"); got != "29% 10:00 source" {
				t.Fatalf("peer: %q", got)
			}
		})
	}
}

// The container's newest reading may still be only in its current reports:
// it feeds before and after a declaration edit.
func TestSharedPlanReadsTheContainersCurrentReports(t *testing.T) {
	f := newObserveFixture(t)
	t.Cleanup(resetObservationViewBudget)
	beginObservationViewBudget(t.Context())
	source := planBox(t, "source", "claude", "main", 10, 29)
	lock, err := agentsession.LockBox("dev", "source")
	if err != nil {
		t.Fatal(err)
	}
	rec, _, _ := agentsession.Load("dev", "source")
	rec.LastGeneration = 1
	rec.Assigned = &agentsession.Assigned{ID: "0f8fad5b-d9cb-469f-a165-70867728950e", At: planHour(9)}
	rec.Launch = &agentsession.Launch{Generation: 1, Kind: agentsession.KindResume, State: agentsession.StateLaunched, Token: strings.Repeat("c", 32), At: planHour(9)}
	err = agentsession.Save(lock, rec)
	lock.Release()
	if err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{{Offset: 10, Event: observe.StatusLine, AgentTS: planHour(11),
		Plan: &observe.Plan{Windows: []observe.PlanWindow{{Name: "5h", Used: 41}}}}}
	peer := planBox(t, "peer", "claude", "main", 8, 7)
	describePlanBox(t, &source)
	boxes := []boxstate.Box{source, peer}
	if got := planOf(t, sharedPlans(t.Context(), boxes), boxes, "peer"); got != "41% 11:00 source" {
		t.Fatalf("before the edit: %q", got)
	}
	source.Config.Account = "other"
	describePlanBox(t, &source)
	boxes = []boxstate.Box{source, peer}
	shared := sharedPlans(t.Context(), boxes)
	if got := planOf(t, shared, boxes, "peer"); got != "41% 11:00 source" {
		t.Fatalf("after the account edit: %q", got)
	}
	if plans := agentplan.ForAccount(shared, "dev", "main"); len(plans) != 1 || plans[0].Windows[0].Used != 41 {
		t.Fatalf("the original account: %+v", plans)
	}
}

// The chat's inventory carries the shared reading beside each box's own
// reading and session values.
func TestBoxInventoryCarriesTheSharedPlan(t *testing.T) {
	planTest(t)
	opus := planBox(t, "opus", "claude", "leogr", 10, 29)
	cost := 0.5
	opus.Conversation.Observed.Session = &agentsession.SessionView{CostUSD: &cost, At: planHour(10)}
	view := boxInventoryView(t.Context(), []boxstate.Box{opus, planBox(t, "archy", "claude", "leogr", 14, 35)})
	raw, err := json.Marshal(view[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		State struct {
			Conversation struct {
				Observed struct {
					Plan    agentplan.Reading        `json:"plan"`
					Session agentsession.SessionView `json:"session"`
				} `json:"observed"`
			} `json:"conversation"`
		} `json:"state"`
		Plan         map[string]json.RawMessage `json:"plan"`
		ChatDeclared *bool                      `json:"chat_declared"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.ChatDeclared == nil || *doc.ChatDeclared ||
		!slices.Equal(keys(t, raw), []string{"chat_declared", "config", "container", "plan", "report", "state"}) ||
		!slices.Equal(sortedKeys(doc.Plan), []string{"account", "agent", "at", "observed_by", "read_at", "source", "windows"}) {
		t.Fatalf("box view keys: %s", raw)
	}
	if o := doc.State.Conversation.Observed; o.Plan.Windows[0].Used != 29 || o.Session.CostUSD == nil || *o.Session.CostUSD != 0.5 {
		t.Fatalf("the box's own reading and session stay: %+v", o)
	}
	if string(doc.Plan["observed_by"]) != `"archy"` {
		t.Fatalf("shared plan: %s", raw)
	}
}

func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// The space view gets the same reading per box and one per agent per
// account, on its own copy of the account list.
func TestTelemetryInventoryCarriesSharedPlans(t *testing.T) {
	planTest(t)
	src := fakeTelemetrySource(t)
	boxes := []boxstate.Box{
		planBox(t, "opus", "claude", "leogr", 10, 29),
		planBox(t, "archy", "claude", "leogr", 14, 35),
		planBox(t, "sol", "codex", "leogr", 13, 41),
	}
	src.boxes = func(context.Context) ([]boxstate.Box, error) { return boxes, nil }
	src.runtime = func(context.Context, []string) (map[string]container.RuntimeState, error) { return nil, nil }
	accounts := []spacetelemetry.Account{{Name: "leogr", Agents: []string{"claude", "codex"}}, {Name: "work", Agents: []string{}}}
	src.space = "dev"
	inv, _ := src.inventory(t.Context(), accounts, nil)
	if p := inv.Boxes[0].Plan; p == nil || p.ObservedBy != "archy" || p.Windows[0].Used != 35 {
		t.Fatalf("opus plan: %+v", p)
	}
	if p := inv.Boxes[2].Plan; p == nil || p.ObservedBy != "sol" {
		t.Fatalf("sol plan: %+v", p)
	}
	plans := inv.Accounts[0].Plans
	if len(plans) != 2 || plans[0].Agent != "claude" || plans[0].ObservedBy != "archy" || plans[1].Agent != "codex" || plans[1].ObservedBy != "sol" {
		t.Fatalf("account plans: %+v", plans)
	}
	if inv.Accounts[1].Plans != nil || inv.Accounts[1].PlansError != "" || accounts[0].Plans != nil {
		t.Fatalf("an account without readings has none; the reused list is never changed: %+v %+v", inv.Accounts[1], accounts[0])
	}
	// An unreadable box runtime makes every account's readings unknown.
	unavailable := []boxstate.Box{{Space: "dev", Name: "opus", Runtime: boxstate.RuntimeUnavailable, Config: boxes[0].Config,
		Reasons: []boxstate.Reason{{Code: boxstate.ReasonRuntimeProbeFailed, Message: "engine unavailable"}}}}
	src.boxes = func(context.Context) ([]boxstate.Box, error) { return unavailable, nil }
	inv, _ = src.inventory(t.Context(), accounts, nil)
	if a := inv.Accounts[0]; a.Plans != nil || a.PlansError != "engine unavailable" || inv.Boxes[0].Plan != nil {
		t.Fatalf("unknown readings: %+v %+v", a, inv.Boxes[0])
	}
}

// Each inventory of an open space view gets its own live-read allowance,
// so a report newer than the view's first minute is still read.
func TestTelemetryInventoryReadsLiveReportsEveryRefresh(t *testing.T) {
	saved, savedResolve := readObservationFn, telemetryResolveSpace
	t.Cleanup(func() { readObservationFn, telemetryResolveSpace = saved, savedResolve; resetObservationViewBudget() })
	newObserveFixture(t)
	reads := 0
	readObservationFn = func(context.Context, string, uint64, observe.Cursor, int, time.Time) (observe.Result, error) {
		reads++
		return observe.Result{}, nil
	}
	telemetryResolveSpace = func(ctx context.Context, _ string) ([]boxstate.Box, error) {
		_, err := agentsession.ReadCurrentReports(ctx, "opus", 1, observe.Cursor{Generation: 1})
		return nil, err
	}
	// The stream's command spent its allowance a minute ago.
	beginObservationViewBudget(t.Context())
	viewReads.Lock()
	viewReads.start = time.Now().Add(-observationViewBudget - time.Second)
	viewReads.Unlock()
	if _, err := agentsession.ReadCurrentReports(t.Context(), "opus", 1, observe.Cursor{Generation: 1}); err == nil {
		t.Fatal("the spent allowance still read")
	}
	for range 2 {
		if _, err := telemetryBoxes(t.Context(), "dev"); err != nil {
			t.Fatal("an inventory past the first minute:", err)
		}
	}
	if reads != 2 {
		t.Fatalf("live reads = %d, want one per inventory", reads)
	}
}

// account show --json lists one shared reading per agent, and says when
// they are unavailable rather than showing none.
func TestAccountShowJSONCarriesSharedPlans(t *testing.T) {
	saved := accountSpaceBoxes
	t.Cleanup(func() { accountSpaceBoxes = saved })
	planTest(t)
	boxes := []boxstate.Box{
		planBox(t, "opus", "claude", "leogr", 10, 29),
		planBox(t, "sol", "codex", "leogr", 13, 41),
		planBox(t, "work", "claude", "work", 15, 5),
	}
	accountSpaceBoxes = func(context.Context, string) ([]boxstate.Box, error) { return boxes, nil }
	plans, err := accountPlans(t.Context(), "dev", "leogr")
	if err != nil || len(plans) != 2 || plans[0].ObservedBy != "opus" || plans[1].ObservedBy != "sol" {
		t.Fatalf("plans %+v %v", plans, err)
	}
	c := &account.Config{Space: "dev", Name: "leogr"}
	var out bytes.Buffer
	if err := writeAccountShowJSON(&out, c, "/state", []accountStateLeaf{}, plans, nil); err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	var shown []agentplan.Shared
	if err := json.Unmarshal(doc["plans"], &shown); err != nil || len(shown) != 2 || shown[1].Agent != "codex" || doc["plans_error"] != nil {
		t.Fatalf("account show plans: %s", out.Bytes())
	}

	accountSpaceBoxes = func(context.Context, string) ([]boxstate.Box, error) { return nil, errors.New("boxes unavailable") }
	plans, err = accountPlans(t.Context(), "dev", "leogr")
	out.Reset()
	if err := writeAccountShowJSON(&out, c, "/state", []accountStateLeaf{}, plans, err); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || string(doc["plans"]) != "[]" || string(doc["plans_error"]) != `"boxes unavailable"` {
		t.Fatalf("unavailable plans: %s", out.Bytes())
	}

	// The resolver keeps an unreadable container list as rows without an
	// error: the readings are unknown, and the other fields stay.
	accountSpaceBoxes = func(context.Context, string) ([]boxstate.Box, error) {
		return []boxstate.Box{{Space: "dev", Name: "opus", Runtime: boxstate.RuntimeUnavailable, Config: boxes[0].Config,
			Reasons: []boxstate.Reason{{Code: boxstate.ReasonRuntimeProbeFailed, Message: "engine unavailable"}}}}, nil
	}
	plans, err = accountPlans(t.Context(), "dev", "leogr")
	out.Reset()
	if err := writeAccountShowJSON(&out, c, "/state", []accountStateLeaf{}, plans, err); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || string(doc["plans"]) != "[]" || string(doc["plans_error"]) != `"engine unavailable"` || string(doc["name"]) != `"leogr"` {
		t.Fatalf("unknown plans: %s", out.Bytes())
	}
	// A readable space without readings: none, without an error.
	accountSpaceBoxes = func(context.Context, string) ([]boxstate.Box, error) {
		return []boxstate.Box{planBox(t, "quiet", "claude", "leogr", 0, -1)}, nil
	}
	if plans, err := accountPlans(t.Context(), "dev", "leogr"); err != nil || len(plans) != 0 {
		t.Fatalf("no readings: %+v %v", plans, err)
	}
}

// The chat card gets the shared reading in every case, and the session
// totals from the running box's readable reports.
func TestParticipantRuntimeCarriesPlanAndSession(t *testing.T) {
	cost, estimate := 0.52, true
	shared := &agentplan.Shared{Agent: "claude", ObservedBy: "archy", Reading: agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 35}}, At: planHour(14)}}
	b := currentObservation(&agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}, "claude-opus-5-5", "max")
	b.Plan = shared
	b.State.Conversation.Observed.Session = &agentsession.SessionView{CostUSD: &cost, CostEstimate: &estimate, At: planHour(14)}
	rt := fixtureParticipantRuntime(b)
	if rt.Plan != shared || rt.Session == nil || *rt.Session.CostUSD != 0.52 || !*rt.Session.CostEstimate {
		t.Fatalf("current launch: plan %+v session %+v", rt.Plan, rt.Session)
	}
	b.State.Session.State = boxstate.SessionNone
	if rt := fixtureParticipantRuntime(b); rt.Plan != shared || rt.Session == nil || !rt.Historical {
		t.Fatalf("not running: plan %+v session %+v", rt.Plan, rt.Session)
	}
}

// A declaration edited before a recreate: the card's plan names the running
// container's agent and account, and a declaration edited to no agent
// still shows that reading.
func TestParticipantRuntimeNamesTheContainersPlanOwner(t *testing.T) {
	planTest(t)
	source := planBox(t, "source", "claude", "first", 10, 29)
	source.Config.Agent, source.Config.Account = "pi", "second"
	describePlanBox(t, &source)
	boxes := []boxstate.Box{source}
	view := boxInventoryView(t.Context(), boxes)
	if rt := participantRuntime(view[0]); rt.Plan == nil || rt.PlanOwner != "claude @first" || rt.Plan.Windows[0].Used != 29 {
		t.Fatalf("edited to pi: %+v owner %q", rt.Plan, rt.PlanOwner)
	}
	source.Config.Agent, source.Config.Account = account.None, account.None
	describePlanBox(t, &source)
	view = boxInventoryView(t.Context(), []boxstate.Box{source})
	header := chatstream.Header{Bootstrap: managedchat.Bootstrap{Identities: []managedchat.BootstrapIdentity{{ID: "m1", Account: "msource", BoxID: "box-source", Role: "member"}}}}
	rt, ok := chatParticipantRuntime(header, view)["msource"]
	if !ok || rt.Plan == nil || rt.PlanOwner != "claude @first" || rt.Model.Value != "" {
		t.Fatalf("edited to no agent: %+v ok=%v", rt, ok)
	}
	// An agentless box without a reading has no runtime, as before.
	shell := planBox(t, "shell", account.None, account.None, 0, -1)
	shell.Config.ID = "box-shell"
	if _, ok := chatParticipantRuntime(chatstream.Header{Bootstrap: managedchat.Bootstrap{Identities: []managedchat.BootstrapIdentity{{ID: "m2", Account: "mshell", BoxID: "box-shell", Role: "member"}}}},
		boxInventoryView(t.Context(), []boxstate.Box{shell}))["mshell"]; ok {
		t.Fatal("an agentless box without a reading has a runtime")
	}
}

// account show's text has one Plan usage line per agent, and says when the
// readings are unavailable.
func TestAccountShowTextCarriesPlanUsage(t *testing.T) {
	c := &account.Config{Space: "dev", Name: "leogr"}
	plans := []agentplan.Shared{{Agent: "claude", ObservedBy: "archy", Reading: agentplan.Reading{
		Windows: []agentplan.Window{{Name: "5h", Used: 35, ResetsAt: planHour(18)}, {Name: "week", Used: 16}}, At: planHour(14)}}}
	leaves := []accountStateLeaf{{Agent: "claude", Path: "/s/claude"}, {Agent: "codex", Path: "/s/codex"}, {Agent: "pi", Path: "/s/pi"}}
	var out bytes.Buffer
	if err := writeAccountShow(&out, c, "/state", leaves, plans, nil, planHour(14).Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	want := "Plan usage (times UTC):\n" +
		"  claude   5h 35% (resets 18:00) · week 16% · observed 14:00 by archy\n" +
		"  codex    no plan report yet\n" +
		"  pi       not reported by this agent\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Fatalf("account show:\n%s\nwant suffix:\n%s", out.String(), want)
	}
	out.Reset()
	if err := writeAccountShow(&out, c, "/state", nil, nil, errors.New("engine unavailable"), planHour(14)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "State leaves: unavailable (space stopped or storage inaccessible)\nPlan usage: unavailable: engine unavailable\n") {
		t.Fatalf("unavailable:\n%s", out.String())
	}
}
