package chatui

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/timefmt"
)

// AgentRuntime is what the box agent reported of its model, effort, CLI
// version and context window. Every value is the
// agent's own report; an unknown one is empty.
type AgentRuntime struct {
	Model, Effort RuntimeValue
	LastTurn      RuntimeValue
	Reasons       []agentsession.ComparisonReason
	Historical    bool
	ReportAt      time.Time
	// Version is the agent CLI's version as the agent reported it (a status
	// line, or its own server); the card shows it, the panel line never.
	Version RuntimeValue
	// Context is nil when unknown.
	Context *RuntimeContext
	// Note explains missing or unusable observation, for the details card.
	Note string
	// Hint is a next step the card shows in full even when it has no other
	// row: an agent whose reporter may be off for its account, with the one
	// command that turns it on. Empty for everything else.
	Hint string
	// State is the agent's reported state; an empty Kind is unknown.
	State RuntimeState
	// Unread marks a transient report read miss. Display retains earlier
	// values only for the same directly observed holder.
	Unread         bool
	ReportIdentity ReportIdentity
	// Launch and WaitState are the separate proof for terminal actions.
	// A displayed report alone does not establish that proof.
	Launch    LaunchIdentity
	WaitState RuntimeState
	// Plan is the plan reading every box of this box's space, account and
	// agent shares, with the box that observed it and when; nil when none.
	// It is not current-launch evidence: it carries its own time.
	Plan *agentplan.Shared
	// PlanOwner names the running container's agent and account the plan
	// belongs to when the box's declaration says otherwise (an edit before a
	// recreate), such as "claude @first"; empty when they agree.
	PlanOwner string
	// Session is the agent's own totals for the running launch; nil when
	// unknown.
	Session *RuntimeSession
	// at is when the read that produced these values happened.
	at time.Time
}

// ReportIdentity names the box and holder directly observed in inventory,
// independent of the conversation record. A missing holder proves no retention.
type ReportIdentity struct {
	BoxID, Box, Container, Holder string
}

// LaunchIdentity names one running launch of a box: its immutable box ID,
// the launch generation and the holder incarnation (marker identity). An
// action on a terminal wait is bound to it and refused for any other run.
type LaunchIdentity struct {
	BoxID      string
	Generation uint64
	Holder     string
	// Box and Disk are set for a box outside the chat, named by its exact
	// session instead of a membership: its name and the space's disk; BoxID
	// is then its declaration ID, empty when it has none.
	Box, Disk string
}

// RuntimeState is the agent's reported state (StateWorking … StateFailed),
// the report that carried it and the agent's time of that report.
type RuntimeState struct {
	Category     agentfailure.Category
	Kind, Source string
	At           time.Time
}

// Agent states, as the observation record names them.
const (
	StateWorking           = "working"
	StateIdle              = "idle"
	StateWaitingPermission = "waiting_permission"
	StateWaitingInput      = "waiting_input"
	StateWaitingDialog     = "waiting_dialog"
	StateFailed            = "failed"
)

// SourceActivity marks a state taken from the box's activity because the
// agent reported none: working or idle only, never a wait or a failure.
const SourceActivity = "activity"

// RuntimeValue is one model or effort value the agent reported and the
// report that carried it: SourceStatusLine, SourceHook, or "" when the
// record predates sources. An empty Value is unknown.
type RuntimeValue struct {
	Value    string
	Source   string
	Provider string
	Label    string
	At       time.Time
}

// Report sources, as the observation record names them.
const (
	SourceHook       = "hook"
	SourceStatusLine = "statusline"
	SourceQuery      = "query"
)

// RuntimeContext is the reported context window: its size and used
// percentage, and the used tokens (Used < 0 when not reported). An agent
// that reports only the tokens used leaves Size 0 and Percent -1.
type RuntimeContext struct {
	At         time.Time
	Size, Used int64
	Percent    int
}

// planText is the Plan row: the reading, when and by which box it was
// observed, after the running container's agent and account when the
// declaration names others.
func (rt AgentRuntime) planText(now time.Time) string {
	text := rt.Plan.Observed(now)
	if line := rt.Plan.Line(now, true); line != "" {
		text = line + " · " + text
	}
	if rt.PlanOwner != "" {
		text = rt.PlanOwner + ": " + text
	}
	return text
}

// RuntimeSession is the agent's own totals for its conversation: the cost
// (CostEstimate nil when the billing is unknown), lines changed and the
// prompt cache. A nil field is unknown.
type RuntimeSession struct {
	At                       time.Time
	CostUSD                  *float64
	CostEstimate             *bool
	LinesAdded, LinesRemoved *int64
	CacheWarm                *bool
	CacheExpires             time.Time
}

// text is the Session row, such as "≈ $0.52 at API prices · +120/−8 lines ·
// cache warm 47 min": an estimated cost is what the same work costs at API
// prices, not money owed on a subscription.
func (s RuntimeSession) text(now time.Time) string {
	var parts []string
	if s.CostUSD != nil {
		cost := fmt.Sprintf("$%.2f", *s.CostUSD)
		switch {
		case s.CostEstimate == nil:
			cost = "≈ " + cost
		case *s.CostEstimate:
			cost = "≈ " + cost + " at API prices"
		}
		parts = append(parts, cost)
	}
	// Each count only when reported; a reported zero is shown.
	switch added, removed := s.LinesAdded, s.LinesRemoved; {
	case added != nil && removed != nil:
		parts = append(parts, fmt.Sprintf("+%d/−%d lines", *added, *removed))
	case added != nil:
		parts = append(parts, fmt.Sprintf("+%d lines", *added))
	case removed != nil:
		parts = append(parts, fmt.Sprintf("−%d lines", *removed))
	}
	if s.CacheWarm != nil {
		left := s.CacheExpires.Sub(now) // saturates for far times
		switch {
		case !*s.CacheWarm:
			parts = append(parts, "cache cold")
		case s.CacheExpires.IsZero():
			parts = append(parts, "cache warm")
		case left > 24*time.Hour:
			parts = append(parts, "cache warm until "+timefmt.ClockWithToday(s.CacheExpires.In(now.Location()), now, "15:04", "Mon 2 Jan 2006 15:04"))
		case left > 0:
			mins := left / time.Minute
			if left%time.Minute != 0 {
				mins++
			}
			parts = append(parts, fmt.Sprintf("cache warm %d min", mins))
		default:
			parts = append(parts, "cache expired "+timefmt.Clock(s.CacheExpires.In(now.Location()), now, "15:04"))
		}
	}
	return strings.Join(parts, " · ")
}

// runtimeFreshness is how long a successful host read stays current: about a
// dozen of the host's 10-second agent reads (cmd/yoloctl agentsRefresh), so a
// few slow or skipped reads do not blank the line. A failed read, or one
// that missed a box's reports, keeps the last good values until this age.
const runtimeFreshness = 2 * time.Minute

// maxRuntimeText bounds a displayed model or effort value.
const maxRuntimeText = 64

// modelNames are the friendly names of known model IDs. Any other ID is
// shown as reported, sanitized and bounded; nothing is inferred from it.
var modelNames = map[string]string{
	"claude-opus-5-5":   "Opus 5.5",
	"claude-sonnet-5-5": "Sonnet 5.5",
	"claude-haiku-5-5":  "Haiku 5.5",
	"claude-fable-5-1":  "Fable 5.1",
}

func modelName(id string) string {
	if name, ok := modelNames[id]; ok {
		return name
	}
	return runtimeText(id)
}

// runtimeText makes a reported value safe for one cell row: one line,
// printable, bounded. This fixed metadata bound is independent of terminal
// negotiation; the resulting text is laid out with the model's width method.
func runtimeText(v string) string {
	return ansi.TruncateWc(oneLine(v), maxRuntimeText, "…")
}

// agents applies a host read of the members' agents and their runtime.
// A failed read, or one that could not read a box's current reports, keeps
// the last values: they stay shown until they are older than
// runtimeFreshness, and the details card says the latest read failed.
func (m *Model) agents(msg AgentsMsg) {
	if msg.Session != m.opts.Session {
		return // read for an earlier session: it proves nothing here
	}
	if msg.Err != nil {
		m.runtimeErr = oneLine(msg.Err.Error())
		return
	}
	identities := make(map[string]Identity, len(m.opts.Identities))
	for account, id := range m.opts.Identities {
		if agent, ok := msg.Agents[account]; ok && !id.Human {
			id.Agent = agent
		}
		identities[account] = id
	}
	m.opts.Identities = identities
	// An open card names the agent its new declaration says, beside the
	// Plan row whose owner label depends on it.
	m.refreshParticipantLabels()
	m.eachView(m.touch)
	if msg.Runtime == nil {
		return
	}
	at := msg.At
	if at.IsZero() {
		at = time.Now()
	}
	m.runtime, m.runtimeAt, m.runtimeErr = mergeRuntime(m.runtime, msg.Runtime, at), at, ""
	m.outside = mergeRuntime(m.outside, msg.Outside, at)
}

// mergeRuntime retains display values and their age on a missed report read
// for the same directly observed holder. The new read always supplies action
// proof. A prior wait may survive only with the same proven recorded launch.
func mergeRuntime(prev, read map[string]AgentRuntime, at time.Time) map[string]AgentRuntime {
	next := maps.Clone(read)
	for key, rt := range next {
		if old, ok := prev[key]; ok && rt.Unread && !old.Unread && rt.ReportIdentity.Holder != "" && rt.ReportIdentity == old.ReportIdentity {
			old.Plan, old.PlanOwner = rt.Plan, rt.PlanOwner
			old.Reasons = nil
			if rt.Launch.Holder == "" || rt.Launch != old.Launch {
				old.WaitState = RuntimeState{}
			}
			old.Launch = rt.Launch
			next[key] = old
			continue
		}
		rt.at = at
		next[key] = rt
	}
	return next
}

// runtimeStale reports whether a participant's values are no longer current
// evidence: read more than runtimeFreshness ago. A failed later read alone
// does not make them stale.
func runtimeStale(rt AgentRuntime, now time.Time) bool {
	return now.Sub(rt.at) > runtimeFreshness
}

// runtimeOf returns a trusted box member's runtime evidence, if any.
func (m *Model) runtimeOf(w who) (AgentRuntime, bool) {
	if !w.trusted || w.human || !w.box || w.account == "" {
		return AgentRuntime{}, false
	}
	rt, ok := m.runtime[w.account]
	return rt, ok
}

// runtimeSummary is a participant's observed model and effort, such as
// "Opus 5.5 (max)". It is "" whenever that is not certain: without an
// observed model, or once the last read failed or is no longer current.
// An effort alone or an unknown value is never shown, and nothing marks
// what is left out; the details card shows the evidence, including the
// context window, which this line leaves out.
func (m *Model) runtimeSummary(w who, now time.Time) string {
	rt, ok := m.runtimeOf(w)
	if !ok || runtimeStale(rt, now) {
		return ""
	}
	if rt.Historical && (rt.Model.Value == "" || rt.Effort.Value == "") {
		return rt.historicalSummary(now)
	}
	if rt.Model.Value == "" {
		return ""
	}
	s := runtimeModelName(rt.Model)
	if rt.Effort.Value != "" {
		s += " (" + runtimeText(rt.Effort.Value) + ")"
	}
	if rt.Historical {
		return fmt.Sprintf("Last reported %s at %s", s, timefmt.Clock(rt.Model.At.Local(), now, "15:04"))
	}
	return s
}

func runtimeModelName(v RuntimeValue) string {
	if v.Label != "" {
		return runtimeText(v.Label)
	}
	name := modelName(v.Value)
	if v.Provider != "" {
		name = runtimeText(v.Provider) + "/" + name
	}
	return name
}

func (rt AgentRuntime) historicalSummary(now time.Time) string {
	if rt.ReportAt.IsZero() {
		return "No report from the last launch."
	}
	return "Last reported at " + timefmt.Clock(rt.ReportAt.Local(), now, "15:04")
}

func (m *Model) comparisonReasons(w who, now time.Time) []agentsession.ComparisonReason {
	rt, ok := m.runtimeOf(w)
	if !ok || rt.Unread || runtimeStale(rt, now) || m.runtimeErr != "" {
		return nil
	}
	return rt.Reasons
}

// reportedBy names a value's report for the details card.
func reportedBy(source string) string {
	switch source {
	case SourceStatusLine:
		return "reported by the agent's status line"
	case SourceHook:
		return "reported by an agent hook"
	case SourceQuery:
		return "read from the agent's own server"
	case SourceActivity:
		return "from the box's activity; the agent reported no state"
	}
	return "agent-reported"
}

// tokens is a token count in short form: 812, 84k, 1M, 1.5M.
func tokens(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10)
	case n < 999_500:
		return strconv.FormatInt((n+500)/1000, 10) + "k"
	}
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/1e6, 'f', 1, 64), ".0") + "M"
}

// text is the context row's value, such as "84k of 200k, 42%", or
// "42% of 200k" without reported used tokens.
func (c RuntimeContext) text() string {
	if c.Size == 0 {
		return tokens(c.Used) + " used"
	}
	if c.Used < 0 {
		return fmt.Sprintf("%d%% of %s", c.Percent, tokens(c.Size))
	}
	return fmt.Sprintf("%s of %s, %d%%", tokens(c.Used), tokens(c.Size), c.Percent)
}

// agentBox reports a box whose agent is known and real (not "none"): only
// those have a model to show.
func agentBox(agent string) bool { return agent != "" && agent != "none" }

// runtimeRows are the details card's model, effort, context and state
// lines: each observed raw value with the report that carried it, then how
// current the read is and why a value is missing. Unknown values have no row,
// context only has one beside an observed model, and with none observed there
// are no rows at all.
func (m *Model) runtimeRows(w who, now time.Time) [][2]string {
	rt, _ := m.runtimeOf(w)
	if !agentBox(w.agent) {
		// A declaration edited to no agent before a recreate: the running
		// container's reading is still its own.
		if rt.Plan != nil {
			return [][2]string{{"Plan", rt.planText(now)}}
		}
		return nil
	}
	var rows [][2]string
	for _, f := range []struct {
		name string
		v    RuntimeValue
	}{{"Model", rt.Model}, {"Effort", rt.Effort}, {"Last reported turn", rt.LastTurn}, {"Version", rt.Version}} {
		if f.v.Value == "" {
			continue
		}
		value := runtimeText(f.v.Value) + " (" + reportedBy(f.v.Source) + ")"
		if name, ok := modelNames[f.v.Value]; ok && f.name == "Model" {
			value = name + " · " + value
		}
		if f.v.Provider != "" {
			value = f.v.Provider + "/" + value
		}
		if rt.Historical && !f.v.At.IsZero() {
			value = fmt.Sprintf("Last reported %s at %s", value, timefmt.Clock(f.v.At.Local(), now, "15:04:05"))
		}
		rows = append(rows, [2]string{f.name, value})
	}
	if rt.Context != nil {
		value := rt.Context.text()
		if rt.Historical && !rt.Context.At.IsZero() {
			value = fmt.Sprintf("Last reported %s at %s", value, timefmt.Clock(rt.Context.At.Local(), now, "15:04:05"))
		}
		rows = append(rows, [2]string{"Context", value})
	}
	if rt.Plan != nil {
		rows = append(rows, [2]string{"Plan", rt.planText(now)})
	} else if len(rows) > 0 && agentplan.Reports(agentprofile.AdapterOf(w.agent)) {
		rows = append(rows, [2]string{"Plan", "no plan report yet"})
	}
	if rt.Session != nil {
		if text := rt.Session.text(now); text != "" {
			if rt.Historical && !rt.Session.At.IsZero() {
				text = fmt.Sprintf("Last reported %s at %s", text, timefmt.Clock(rt.Session.At.Local(), now, "15:04:05"))
			}
			rows = append(rows, [2]string{"Session", text})
		}
	}
	if rt.Historical && rt.State.Kind != "" {
		rows = append(rows, [2]string{"State", fmt.Sprintf("Last reported %s at %s", stateText(rt.State, now), timefmt.Clock(rt.State.At.Local(), now, "15:04:05"))})
	} else if s, ok := m.stateOf(w, now); ok {
		if text := stateText(s, now); text != "" {
			rows = append(rows, [2]string{"State", text + " (" + reportedBy(s.Source) + ")"})
		}
	}
	for _, reason := range m.comparisonReasons(w, now) {
		rows = append(rows, [2]string{"Note", reason.Message})
	}
	if len(rows) == 0 {
		if rt.Hint != "" {
			// Nothing was observed, but there is a next step: shown whole,
			// never truncated, since it carries a command to run.
			return [][2]string{{"Note", oneLine(rt.Hint)}}
		}
		return nil
	}
	switch {
	case runtimeStale(rt, now):
		rows = append(rows, [2]string{"Evidence", "stale: last read " + timefmt.Clock(rt.at.Local(), now, "15:04")})
	case m.runtimeErr != "":
		rows = append(rows, [2]string{"Evidence", "read " + timefmt.Clock(rt.at.Local(), now, "15:04:05") + "; the last refresh failed: " + m.runtimeErr})
	case rt.at.Before(m.runtimeAt):
		rows = append(rows, [2]string{"Evidence", "read " + timefmt.Clock(rt.at.Local(), now, "15:04:05") + "; the last refresh could not read its reports"})
	default:
		rows = append(rows, [2]string{"Evidence", "read " + timefmt.Clock(rt.at.Local(), now, "15:04:05")})
	}
	if rt.Note != "" {
		// Keep the metadata safety bound stable across terminal reports.
		rows = append(rows, [2]string{"Note", ansi.TruncateWc(oneLine(rt.Note), 4*maxRuntimeText, "…")})
	}
	if rt.Hint != "" {
		rows = append(rows, [2]string{"Note", oneLine(rt.Hint)})
	}
	return rows
}

// stateOf is a participant's state: the agent's own report while the last
// read is current, else, for a box that reported none, its activity
// (working or idle; unknown activity is no state). A stale report (older
// than runtimeFreshness) is no state, and activity never stands in for a wait.
func (m *Model) stateOf(w who, now time.Time) (RuntimeState, bool) {
	rt, ok := m.runtimeOf(w)
	if !ok || !agentBox(w.agent) || rt.Historical {
		return RuntimeState{}, false
	}
	if rt.State.Kind != "" {
		if runtimeStale(rt, now) {
			return RuntimeState{}, false
		}
		return rt.State, true
	}
	switch m.boxActivity(w.account) {
	case spacetelemetry.ActivityActive:
		return RuntimeState{Kind: StateWorking, Source: SourceActivity}, true
	case spacetelemetry.ActivityIdle:
		return RuntimeState{Kind: StateIdle, Source: SourceActivity}, true
	}
	return RuntimeState{}, false
}

// stateText is the State row's value, such as "waiting for permission
// since 14:02".
func stateText(s RuntimeState, now time.Time) string {
	since := ""
	if !s.At.IsZero() {
		since = " since " + timefmt.Clock(s.At.Local(), now, "15:04")
	}
	switch s.Kind {
	case StateWaitingPermission:
		return "waiting for permission" + since
	case StateWaitingInput:
		return "waiting for input" + since
	case StateWaitingDialog:
		return "waiting for a dialog" + since
	case StateFailed:
		labels := s.failureLabels()
		if !s.At.IsZero() {
			return labels.Detail + " · reported at " + timefmt.Clock(s.At.Local(), now, "15:04")
		}
		return labels.Detail
	}
	return runtimeText(s.Kind)
}

// stateTag is the Participants panel's tag beside a box's name: only for a
// reported wait; failures use the model row instead.
func (m *Model) stateTag(w who, now time.Time) (string, bool) {
	s, ok := m.stateOf(w, now)
	if !ok {
		return "", false
	}
	switch s.Kind {
	case StateWaitingPermission:
		return "⏳ needs permission", true
	case StateWaitingInput:
		return "⏳ needs input", true
	case StateWaitingDialog:
		return "⏳ dialog", true
	}
	return "", false
}

// failureLabels supplies chat's display text for a reported failure.
func (s RuntimeState) failureLabels() agentfailure.Labels {
	if labels, ok := s.Category.Labels(); ok {
		return labels
	}
	return agentfailure.Labels{
		Short:  "stopped",
		Detail: "The agent's last turn ended with an error it didn't explain",
	}
}
