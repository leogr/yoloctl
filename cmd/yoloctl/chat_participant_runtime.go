package main

import (
	"fmt"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

// Model, effort, context window and state for the chat view's Participants panel:
// only the agent's own reports for the running box, as one finite
// box.inventory read exposes them. Nothing is inferred from an agent name, a
// provider default or the box's launch arguments.

// chatParticipantRuntime maps each trusted, non-revoked box member, by
// account, to its runtime evidence. A declaration counts only while its ID
// equals the member's immutable box ID, as for agent glyphs.
func chatParticipantRuntime(header chatstream.Header, view []controllerBoxView) map[string]chatui.AgentRuntime {
	byID := map[string]controllerBoxView{}
	for _, b := range view {
		if b.Config != nil && b.Config.ID != "" {
			byID[b.Config.ID] = b
		}
	}
	out := map[string]chatui.AgentRuntime{}
	for _, id := range header.Identities {
		b, ok := byID[id.BoxID]
		if id.Revoked || id.BoxID == "" || !ok {
			continue
		}
		if !b.Config.HasAgent() {
			// A declaration edited to no agent before a recreate: only the
			// running container's plan reading, with whose it is.
			if b.Plan != nil {
				out[id.Account] = chatui.AgentRuntime{Plan: b.Plan, PlanOwner: b.Plan.Owner(b.Config.Agent, b.Config.Account)}
			}
			continue
		}
		out[id.Account] = participantRuntime(b)
	}
	return out
}

// chatOutsideRuntime maps each agent box of the space that is not a trusted,
// non-revoked member of the room, by box name, to the evidence a member
// gets, bound to its exact session (outsideLaunch). A box that left the
// room keeps its declaration ID; one that never joined has none.
func chatOutsideRuntime(header chatstream.Header, view []controllerBoxView) map[string]chatui.AgentRuntime {
	members := map[string]bool{}
	for _, id := range header.Identities {
		if !id.Revoked && id.BoxID != "" {
			members[id.BoxID] = true
		}
	}
	out := map[string]chatui.AgentRuntime{}
	for _, b := range view {
		if b.Config == nil || !b.Config.HasAgent() || b.State.Name == "" || b.Config.ID != "" && members[b.Config.ID] {
			continue
		}
		rt := participantRuntime(b)
		rt.Launch = outsideLaunch(b, header.DiskID)
		out[b.State.Name] = rt
	}
	return out
}

// outsideLaunch is the running launch the inventory proves for a box
// outside the room (provenLaunch, which needs no declaration ID), named by
// the space's disk, the box's name and its declaration ID; zero when none
// is proven.
func outsideLaunch(b controllerBoxView, disk string) chatui.LaunchIdentity {
	generation, holder := provenLaunch(b.State)
	if holder == "" || b.Config == nil {
		return chatui.LaunchIdentity{}
	}
	return chatui.LaunchIdentity{BoxID: b.Config.ID, Generation: generation, Holder: holder, Box: b.State.Name, Disk: disk}
}

// participantRuntime is a box's observed values; a missing one stays
// unknown, with a note saying why.
func participantRuntime(b controllerBoxView) chatui.AgentRuntime {
	const partialReportNote = "the agent has not reported every value"
	o, note := observedRuntime(b)
	// A transient report read miss keeps display evidence for the same
	// observed holder. Recorded launch proof is independently used for actions.
	// The shared plan reading is not current-launch evidence: it carries
	// its own observed time and box, so it shows in every case.
	rt := chatui.AgentRuntime{Note: note, Unread: note == reportsUnreadNote, Launch: verifiedLaunch(b), ReportIdentity: reportIdentity(b), Plan: b.Plan, Historical: historicalReport(b)}
	if b.PiSnapshotRead {
		// The holder's snapshot can show that a failure cleared even when
		// the separate identity reports are unavailable.
		rt.Unread = false
	}
	if b.Plan != nil && b.Config != nil {
		rt.PlanOwner = b.Plan.Owner(b.Config.Agent, b.Config.Account)
	}
	if o == nil {
		if s := b.PiFailure; s != nil && !rt.Historical {
			rt.State = participantState(s)
			rt.Note = partialReportNote
			return rt
		}
		rt.Hint = reporterHint(b, note)
		return rt
	}
	value := func(v *agentsession.ObservedValueView) chatui.RuntimeValue {
		if v == nil {
			return chatui.RuntimeValue{}
		}
		return chatui.RuntimeValue{Value: v.Value, Source: v.Source, Provider: v.Provider, Label: v.Label, At: v.At}
	}
	rt.Model, rt.Effort, rt.Version, rt.LastTurn = value(o.Model), value(o.Effort), value(o.Version), value(o.LastTurn)
	for _, reason := range b.State.ViewReasons() {
		if reason.Code == boxstate.ReasonModelDiffers || reason.Code == boxstate.ReasonModelDrift {
			rt.Reasons = append(rt.Reasons, agentsession.ComparisonReason{Code: string(reason.Code), Message: reason.Message})
		}
	}
	latest := func(at time.Time) {
		if at.After(rt.ReportAt) {
			rt.ReportAt = at
		}
	}
	for _, v := range []chatui.RuntimeValue{rt.Model, rt.Effort, rt.Version, rt.LastTurn} {
		latest(v.At)
	}
	if c := o.Context; c != nil {
		rt.Context = &chatui.RuntimeContext{Size: c.Size, Used: -1, Percent: -1, At: c.At}
		latest(c.At)
		if c.Used != nil {
			rt.Context.Used = *c.Used
		}
		if c.Percent != nil {
			rt.Context.Percent = *c.Percent
		}
	}
	if s := b.PiFailure; s != nil && !rt.Historical {
		rt.State = participantState(s)
	} else if s := o.State; s != nil && (!b.PiSnapshotRead || rt.Historical || s.Kind != observe.StateFailed) {
		rt.State = participantState(s)
	}
	latest(rt.State.At)
	if st := b.State.Conversation; st != nil && st.Observed != nil && st.Observed.Plan != nil {
		latest(st.Observed.Plan.At)
	}
	if s := o.Session; s != nil {
		rt.Session = &chatui.RuntimeSession{CostUSD: s.CostUSD, CostEstimate: s.CostEstimate, LinesAdded: s.LinesAdded,
			LinesRemoved: s.LinesRemoved, CacheWarm: s.CacheWarm, CacheExpires: s.CacheExpires, At: s.At}
		latest(s.At)
	}
	if rt.Model.Value == "" || rt.Effort.Value == "" {
		rt.Note = partialReportNote
	}
	// The display uses the report read result. Exact terminal actions also
	// need the recorded launch and its report generation.
	_, holder := provenLaunch(b.State)
	if st := b.State.Conversation; !rt.Historical && holder != "" && st != nil && st.Observed != nil &&
		st.Launch != nil && st.Observed.Generation == st.Launch.Generation && st.Observed.Live == "current" &&
		st.Observed.Health == string(observe.HealthOK) && b.PiFailure == nil && st.Observed.State != nil {
		rt.WaitState = participantState(st.Observed.State)
	}
	return rt
}

func participantState(s *agentsession.StateView) chatui.RuntimeState {
	return chatui.RuntimeState{Kind: s.Kind, Source: s.Source, At: s.At, Category: s.Category}
}

// reportIdentity names the running holder observed directly in the box
// inventory. It allows display retention without conversation proof.
func reportIdentity(b controllerBoxView) chatui.ReportIdentity {
	if b.Config == nil || b.State.Runtime != boxstate.RuntimeRunning || b.State.Session.State != boxstate.SessionRunning || b.State.Session.Holder == "" {
		return chatui.ReportIdentity{}
	}
	id := chatui.ReportIdentity{BoxID: b.Config.ID, Box: b.State.Name, Holder: b.State.Session.Holder}
	if b.Container != nil {
		id.Container = b.Container.ID
	}
	return id
}

// observedRuntime returns the box's reports with their read result and health,
// independent of the conversation record and recorded launch.
const reportsUnreadNote = "the current reports could not be read"

func historicalReport(b controllerBoxView) bool {
	return b.State.Runtime == boxstate.RuntimeStopped || b.State.Runtime == boxstate.RuntimeMissing || b.State.Session.State == boxstate.SessionExited || b.State.Session.State == boxstate.SessionLost || b.State.Runtime == boxstate.RuntimeRunning && b.State.Session.State == boxstate.SessionNone
}

func observedRuntime(b controllerBoxView) (*boxReportView, string) {
	o := b.Report
	switch {
	case o == nil:
		return nil, "no agent reports for this box"
	case historicalReport(b):
		return o, ""
	case b.State.Runtime != boxstate.RuntimeRunning || b.State.Session.State != boxstate.SessionRunning:
		return nil, "the agent session is not running"
	case o.Live != "current":
		return nil, reportsUnreadNote
	case o.Health == string(observe.HealthGap) && (o.Model != nil || o.Context != nil || o.Session != nil):
		return o, "" // boxReportedValues left only what was reported after it
	case o.Health != string(observe.HealthOK):
		return nil, "agent reports are " + o.Health
	}
	return o, ""
}

// reporterHint is the next step for a running box whose reports were all
// readable but empty (health no-report), when the agent's reporter is the
// status line of its account's own settings (agy): it may be off for that
// account. Turning it on is the explicit `account observe` command, which
// refuses while any running box uses the account; nothing is changed here.
// Every other case keeps its plain note.
func reporterHint(b controllerBoxView, note string) string {
	if note != "agent reports are "+string(observe.HealthNoReport) || b.Config == nil {
		return ""
	}
	profile, err := agentprofile.Lookup(b.Config.Agent)
	if err != nil || profile.Session == nil || profile.Session.Observe == nil || profile.Session.Observe.AccountStatusLine == nil {
		return ""
	}
	account, space, agent := b.Config.Account, b.Config.Space, b.Config.Agent
	return fmt.Sprintf("no usable report has been observed; the %s status line reporter may be off for account %s. "+
		"To turn it on: stop every box that uses account %s, run yoloctl account observe %s %s --enable --space %s on the host, then start the boxes again.",
		agent, account, account, account, agent, space)
}

// verifiedLaunch is the running launch the inventory proves, independently
// of whether its reports could be read: runtime and session running, the
// recorded launch launched and bound to the holder whose marker the running
// session carries. Anything less is the zero identity.
func verifiedLaunch(b controllerBoxView) chatui.LaunchIdentity {
	return verifiedLaunchWithNote(b, "")
}

func verifiedLaunchWithNote(b controllerBoxView, note string) chatui.LaunchIdentity {
	generation, holder := provenLaunchWithNote(b.State, note)
	if b.Config == nil || b.Config.ID == "" || holder == "" {
		return chatui.LaunchIdentity{}
	}
	return chatui.LaunchIdentity{BoxID: b.Config.ID, Generation: generation, Holder: holder}
}
