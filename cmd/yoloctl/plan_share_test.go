package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func planHour(hour int) time.Time { return time.Date(2026, 11, 28, hour, 0, 0, 0, time.UTC) }

// planBox is a running agent box of space dev whose container was created
// with account label; used < 0 means no reading of its own, else a five-hour
// reading observed at hour.
func planBox(name, agent, label string, hour, used int) boxstate.Box {
	b := boxstate.Box{Space: "dev", Name: name, State: boxstate.DisplayRunning, Runtime: boxstate.RuntimeRunning,
		Config:    &agentbox.Config{Space: "dev", Name: name, Agent: agent, Account: label},
		Container: &container.Container{Name: name, Labels: agentbox.LabelAgentbox + "=" + name + "," + agentbox.LabelAccount + "=" + label}}
	if used >= 0 {
		at := planHour(hour)
		b.Conversation = &agentsession.Status{Provider: agent, Observed: &agentsession.ObservedView{
			Plan: &agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: used}}, Source: "statusline", At: at, ReadAt: at.Add(time.Minute)}}}
	}
	return b
}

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
		if len(p.Windows) != 1 || p.Agent != b.Config.Agent {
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
	boxes := []boxstate.Box{
		planBox("opus", "claude", "leogr", 10, 29),
		planBox("archy", "claude", "leogr", 14, 35),
		planBox("sol", "codex", "leogr", 13, 41),
	}
	shared := sharedPlans(boxes)
	for name, want := range map[string]string{"opus": "35% 14:00 archy", "archy": "35% 14:00 archy", "sol": "41% 13:00 sol"} {
		if got := planOf(t, shared, boxes, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// A reopened view reads the same reports again: the same reading and time.
	again := sharedPlans(boxes)
	if planOf(t, again, boxes, "opus") != "35% 14:00 archy" || !boxSharedPlan(again, boxes[0]).ReadAt.Equal(planHour(14).Add(time.Minute)) {
		t.Fatal("a reread changed the reading or its times")
	}
}

func TestSharedPlanKeys(t *testing.T) {
	stopped := planBox("stopped", "claude", "leogr", 15, 50)
	stopped.State, stopped.Runtime = boxstate.DisplayStopped, boxstate.RuntimeStopped
	missing := planBox("missing", "claude", "leogr", 16, 60)
	missing.Container, missing.Runtime = nil, boxstate.RuntimeMissing
	repointed := planBox("repointed", "claude", "work", 17, 70)
	repointed.Config.Account = "leogr" // declared re-point, container not recreated
	other := planBox("elsewhere", "claude", "leogr", 18, 80)
	other.Space, other.Config.Space = "lab", "lab"
	shell := planBox("shell", "none", "leogr", 19, 90)
	boxes := []boxstate.Box{
		planBox("opus", "claude", "leogr", 10, 29),
		stopped, missing, repointed, other, shell,
		planBox("fresh", "claude", "leogr", 0, -1),
		planBox("work", "claude", "work", 11, 5),
	}
	shared := sharedPlans(boxes)
	for name, want := range map[string]string{
		// A stopped container feeds the reading; a removed one neither feeds
		// nor gets one; another space and an agentless box stay apart.
		"opus":    "50% 15:00 stopped",
		"stopped": "50% 15:00 stopped",
		"missing": "",
		"fresh":   "50% 15:00 stopped",
		// The container's account label decides, not the declaration.
		"repointed": "70% 17:00 repointed",
		"work":      "70% 17:00 repointed",
		"elsewhere": "80% 18:00 elsewhere",
		"shell":     "",
	} {
		if got := planOf(t, shared, boxes, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// Equal times: the first box by name.
	tie := []boxstate.Box{planBox("b", "claude", "leogr", 9, 2), planBox("a", "claude", "leogr", 9, 1)}
	if got := planOf(t, sharedPlans(tie), tie, "b"); got != "1% 09:00 a" {
		t.Fatalf("tie: %q", got)
	}
}

// The chat's inventory carries the shared reading beside each box's own
// reading and session values.
func TestBoxInventoryCarriesTheSharedPlan(t *testing.T) {
	opus := planBox("opus", "claude", "leogr", 10, 29)
	cost := 0.5
	opus.Conversation.Observed.Session = &agentsession.SessionView{CostUSD: &cost, At: planHour(10)}
	view := boxInventoryView([]boxstate.Box{opus, planBox("archy", "claude", "leogr", 14, 35)})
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
		Plan map[string]json.RawMessage `json:"plan"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys(t, raw), []string{"config", "container", "plan", "state"}) ||
		!slices.Equal(sortedKeys(doc.Plan), []string{"agent", "at", "observed_by", "read_at", "source", "windows"}) {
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
	src := fakeTelemetrySource(t)
	src.boxes = func(context.Context) ([]boxstate.Box, error) {
		return []boxstate.Box{
			planBox("opus", "claude", "leogr", 10, 29),
			planBox("archy", "claude", "leogr", 14, 35),
			planBox("sol", "codex", "leogr", 13, 41),
		}, nil
	}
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
	if inv.Accounts[1].Plans != nil || accounts[0].Plans != nil {
		t.Fatalf("an account without readings has none; the reused list is never changed: %+v %+v", inv.Accounts[1], accounts[0])
	}
}

// account show --json lists one shared reading per agent, and says when
// they are unavailable rather than showing none.
func TestAccountShowJSONCarriesSharedPlans(t *testing.T) {
	saved := accountSpaceBoxes
	t.Cleanup(func() { accountSpaceBoxes = saved })
	accountSpaceBoxes = func(context.Context, string) ([]boxstate.Box, error) {
		return []boxstate.Box{
			planBox("opus", "claude", "leogr", 10, 29),
			planBox("sol", "codex", "leogr", 13, 41),
			planBox("work", "claude", "work", 15, 5),
		}, nil
	}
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
}
