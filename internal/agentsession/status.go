package agentsession

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

// Status is a box's conversation identity as views show it: the one public
// JSON shape that box show, box list and box session share. It is read
// without locks from the atomically replaced record and decides nothing. Its
// sections are explicit view types projected from the record, so a record
// field (such as the launch token or an observation cursor) never reaches a
// view unless a view type names it.
type Status struct {
	Provider string `json:"provider"`
	// Policy and Tracked describe the saved default. An override can give
	// the current holder a different mode without replacing that default.
	Policy  string `json:"policy"`
	Tracked bool   `json:"tracked"`
	// ID is the assigned conversation; empty until one is assigned.
	ID         string     `json:"id,omitempty"`
	AssignedAt *time.Time `json:"assigned_at,omitempty"`
	// AssignedSource is how ID became the record's: chosen, learned or
	// switched; records predating sources say chosen.
	AssignedSource string `json:"assigned_source,omitempty"`
	// Current is the last conversation the agent reported starting; the
	// next resume requests it.
	Current *CurrentView `json:"current,omitempty"`
	// Selection is whether the agent reports every in-app conversation
	// switch (reported) or not (unknown), as its profile declares.
	Selection     string         `json:"selection,omitempty"`
	Launch        *LaunchView    `json:"launch,omitempty"`
	Resume        *ResumeView    `json:"resume,omitempty"`
	Observed      *ObservedView  `json:"observed,omitempty"`
	Previous      []PreviousView `json:"previous,omitempty"`
	Saved         *ModelInputs   `json:"saved,omitempty"`
	OriginRequest *ModelInputs   `json:"origin_request,omitempty"`
	LaunchInputs  *ModelInputs   `json:"launch_inputs,omitempty"`
	comparisons   []ComparisonReason
	// Note explains a state without a record: an untracked running session,
	// a stale record or an unreadable one.
	Note string `json:"note,omitempty"`

	// liveLaunch reports that the running holder's marker carries the
	// recorded launch's token. It is not part of the JSON shape.
	liveLaunch   bool
	LaunchPolicy string `json:"-"`
	// pendingTurn is private input for the exact live App Server read.
	pendingTurn string
	// learns reports that the agent names new conversations itself (the
	// profile has no assign_args). It is not part of the JSON shape.
	learns   bool
	idFormat string
	// plan is the record's plan reading and the account and agent the
	// record was written for (PlanReading). It is not part of the JSON shape.
	plan                   *agentplan.Reading
	planAccount, planAgent string
}

// CurrentView is the public view of Record.Current.
type CurrentView struct {
	ID         string    `json:"id"`
	Source     string    `json:"source,omitempty"`
	At         time.Time `json:"at"`
	ReadAt     time.Time `json:"read_at"`
	Generation uint64    `json:"generation"`
}

// LaunchView is the public view of Record.Launch, without its token.
type LaunchView struct {
	Generation  uint64    `json:"generation"`
	Kind        string    `json:"kind"`
	State       string    `json:"state"`
	Operation   string    `json:"operation,omitempty"`
	Incarnation string    `json:"incarnation,omitempty"`
	Holder      string    `json:"holder,omitempty"`
	At          time.Time `json:"at"`
	Detail      string    `json:"detail,omitempty"`
}

// ResumeView is the public view of Record.Resume.
type ResumeView struct {
	Requested  string    `json:"requested"`
	Generation uint64    `json:"generation"`
	At         time.Time `json:"at"`
	Outcome    string    `json:"outcome"`
	Detail     string    `json:"detail,omitempty"`
}

// ObservedView is the public view of agent-reported evidence, without the
// reader's cursor or applied position. Every value is labelled by its source
// and times: At is the agent's timestamp, ReadAt the controller's read time.
// The times use omitzero (Go 1.24+), so an unset time is left out rather
// than printed as year 1.
type ObservedView struct {
	ID         string             `json:"id,omitempty"`
	At         time.Time          `json:"at,omitzero"`
	ReadAt     time.Time          `json:"read_at,omitzero"`
	Source     string             `json:"source,omitempty"`
	Generation uint64             `json:"generation,omitempty"`
	Health     string             `json:"health,omitempty"`
	Detail     string             `json:"detail,omitempty"`
	Model      *ObservedValueView `json:"model,omitempty"`
	Effort     *ObservedValueView `json:"effort,omitempty"`
	LastTurn   *ObservedValueView `json:"last_turn,omitempty"`
	Version    *ObservedValueView `json:"version,omitempty"`
	Context    *ContextView       `json:"context,omitempty"`
	State      *StateView         `json:"state,omitempty"`
	Diverged   *DivergenceView    `json:"diverged,omitempty"`
	Compaction *CompactionView    `json:"compaction,omitempty"`
	// OpenCodeRoot follows the selected TUI route, including before a prompt.
	OpenCodeRoot      string    `json:"opencode_root,omitempty"`
	OpenCodeDirectory string    `json:"opencode_directory,omitempty"`
	OpenCodeHome      bool      `json:"opencode_home,omitempty"`
	OpenCodeRouteAt   time.Time `json:"opencode_route_at,omitzero"`
	// Plan is this box's own plan reading; the reading every box of its
	// space, creating account and agent shares comes from the space's
	// views (agentplan.Fold).
	Plan    *agentplan.Reading `json:"plan,omitempty"`
	Session *SessionView       `json:"session,omitempty"`
	// Live says whether this view read the running launch's reports:
	// "current", or "unavailable: why"; absent when no read was attempted.
	Live string `json:"live,omitempty"`
	// PendingOutcome is an outcome the latest reports would decide. It is
	// agent-reported and pending the persisted fold at the next start.
	PendingOutcome string `json:"pending_outcome,omitempty"`
	// brought, requested and meaning are set for a live launch only.
	brought broughtGroups
	// requested is the model name that started the conversation, meaning the
	// ID it stands for (Record.switchedFrom).
	requested, meaning string
}

// Current is what a view may show as the running launch's present values.
// After a gap that is only what a status line of this read brought.
func (o *ObservedView) Current() ObservedView {
	current := *o
	if o.Live != "current" || o.Health != string(observe.HealthGap) {
		return current
	}
	current.Version, current.LastTurn, current.State = nil, nil, nil
	if !o.brought.selection {
		current.Model, current.Effort = nil, nil
	}
	if !o.brought.context {
		current.Context = nil
	}
	if !o.brought.session {
		current.Session = nil
	}
	return current
}

type CompactionView struct {
	Session   string    `json:"session"`
	At        time.Time `json:"at"`
	Manual    bool      `json:"manual,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
}

// SessionView is the agent's own totals for its conversation: cost
// (cost_estimate absent when the billing is unknown), lines changed and the
// prompt cache, with the report that set them.
type SessionView struct {
	CostUSD      *float64  `json:"cost_usd,omitempty"`
	CostEstimate *bool     `json:"cost_estimate,omitempty"`
	LinesAdded   *int64    `json:"lines_added,omitempty"`
	LinesRemoved *int64    `json:"lines_removed,omitempty"`
	CacheWarm    *bool     `json:"cache_warm,omitempty"`
	CacheExpires time.Time `json:"cache_expires,omitzero"`
	Source       string    `json:"source,omitempty"`
	At           time.Time `json:"at"`
	ReadAt       time.Time `json:"read_at"`
}

// DivergenceView is the launch's first agent report of a conversation other
// than the assigned one: evidence of a switch, which refuses nothing.
type DivergenceView struct {
	ID     string    `json:"id"`
	Source string    `json:"source,omitempty"`
	At     time.Time `json:"at"`
	ReadAt time.Time `json:"read_at"`
	// Pending marks a divergence seen only by this view, not yet folded.
	Pending bool `json:"pending,omitempty"`
}

// ObservedValueView is one agent-reported runtime value and the report that
// set it (hook or statusline; absent in records predating sources). Launch
// values are never shown here: observed means the agent reported it.
type ObservedValueView struct {
	Value       string    `json:"value"`
	Label       string    `json:"label,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	ListVersion string    `json:"list_version,omitempty"`
	ListSource  string    `json:"list_source,omitempty"`
	Provider    string    `json:"provider,omitempty"`
	Source      string    `json:"source,omitempty"`
	At          time.Time `json:"at"`
	ReadAt      time.Time `json:"read_at"`
}

// ContextView is the agent-reported context window: size and used
// percentage, and used tokens when reported. An agent that reports only the
// tokens used has no size or percentage.
type ContextView struct {
	Size    int64     `json:"size,omitempty"`
	Used    *int64    `json:"used,omitempty"`
	Percent *int      `json:"percent,omitempty"`
	Source  string    `json:"source,omitempty"`
	At      time.Time `json:"at"`
	ReadAt  time.Time `json:"read_at"`
}

// StateView is the agent's reported state: working, idle,
// waiting_permission, waiting_input, waiting_dialog or failed.
type StateView struct {
	Category agentfailure.Category `json:"category,omitempty"`
	Kind     string                `json:"kind"`
	Source   string                `json:"source,omitempty"`
	At       time.Time             `json:"at"`
	ReadAt   time.Time             `json:"read_at"`
}

// Text is the state as text views print it, such as "waiting for
// permission".
func (s *StateView) Text() string {
	if s.Kind == observe.StateFailed {
		if labels, ok := s.Category.Labels(); ok {
			return labels.Detail
		}
	}
	return StateText(s.Kind)
}

// StateText names a state for people.
func StateText(kind string) string {
	switch kind {
	case observe.StateWaitingPermission:
		return "waiting for permission"
	case observe.StateWaitingInput:
		return "waiting for input"
	case observe.StateWaitingDialog:
		return "waiting for a dialog"
	}
	return kind
}

// PreviousView is the public view of a replaced conversation; a switched one
// names its successor and the reported start's source.
type PreviousView struct {
	ID      string    `json:"id"`
	EndedAt time.Time `json:"ended_at"`
	Why     string    `json:"why"`
	To      string    `json:"to,omitempty"`
	Source  string    `json:"source,omitempty"`
}

// Text is the replacement as text views print it, such as
// "switched to <id> (clear)".
func (p PreviousView) Text() string {
	if p.Why == WhySavedConversationMissing {
		return "saved resume target missing; new conversation selected"
	}
	if p.Why == WhySwitched && p.To != "" {
		return fmt.Sprintf("switched to %s (%s)", p.To, sourceOr(p.Source))
	}
	return p.Why
}

// LiveLaunch reports whether the running holder belongs to the recorded
// launch (its marker carries the launch token).
func (s *Status) LiveLaunch() bool { return s != nil && s.liveLaunch }

// LearnsID reports that the agent names new conversations itself, so a
// record without one learns it from the agent's first report.
func (s *Status) LearnsID() bool { return s != nil && s.learns }

// SelectionNeedsPrompt reports that a prompt establishes the selected root.
func (s *Status) SelectionNeedsPrompt() bool {
	return s != nil && s.idFormat == agentprofile.SessionIDFormatOpenCode
}

const openCodeAwaitingPrompt = "OpenCode remembers the selected conversation after an accepted prompt"

// AwaitingOpenCodePrompt identifies a fresh learn launch whose root will be
// named by its first accepted prompt. Only a tracked launch learns, also when
// the box's saved default is unmanaged. It works on the inventory JSON view too.
func (s *Status) AwaitingOpenCodePrompt() bool {
	return s != nil && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(s.Provider)) == agentprofile.RecipeRoutedRoot && s.Note == openCodeAwaitingPrompt &&
		s.ID == "" && s.Current == nil && s.Launch != nil && s.Launch.Kind == KindLearn
}

// PendingTurnID names a tracked turn that still needs a final result.
func (s *Status) PendingTurnID() string { return s.pendingTurn }

// PlanReading is the plan reading this view read and the account and agent
// its record was written for, set only when that record matched the
// declaration (a tracked agent, its account and box ID); empty otherwise,
// when ContainerPlan reads it by the container's identity instead.
func (s *Status) PlanReading() (account, agent string, plan *agentplan.Reading) {
	if s == nil {
		return "", "", nil
	}
	return s.planAccount, s.planAgent, s.plan
}

// ContainerPlan is the plan reading of a box's existing container: its
// record's plan when that record was written for the container's account and
// agent and not for another box ID, with the current launch's unread reports
// applied on a copy under the views' read allowance, as views apply them. The
// declaration plays no part: an edit before a recreate changes neither the
// container nor what it observed. Nil when there is no such record or
// reading; it decides and writes nothing.
func ContainerPlan(ctx context.Context, space, box, boxID, account, agent string) *agentplan.Reading {
	return ContainerLaunchPlan(ctx, space, box, boxID, account, agent, false, "", "", false)
}

func ContainerLaunchPlan(ctx context.Context, space, box, boxID, account, agent string, live bool, token, policy string, tracked bool) *agentplan.Reading {
	profile, err := agentprofile.Lookup(agent)
	if err != nil {
		return nil
	}
	last, err := LoadLastLaunch(space, box)
	if err != nil {
		return nil
	}
	if !last.matches(boxID, account, agent) {
		last = nil
	}
	if live && policy != "" && !tracked {
		selector := observe.LaunchSelector(token)
		if last == nil || last.Selector != selector || last.Generation != 0 {
			last = &LastLaunch{Selector: selector, Policy: policy}
		}
	}
	if last != nil && last.Generation == 0 && (!live || policy != "" && !tracked) {
		st := &Status{}
		cfg := &agentbox.Config{Space: space, Name: box, ID: boxID, Account: account, Agent: agent}
		st.describeUntracked(ctx, cfg, profile, last, live)
		return st.plan
	}
	rec, ok, err := Load(space, box)
	if err != nil || !ok || rec.Account != account || rec.Provider != agent || rec.IDFormat != profile.Session.RecordIDFormat() || rec.BoxID != "" && boxID != "" && rec.BoxID != boxID {
		return nil
	}
	if live && (rec.Launch == nil || token == "" || rec.Launch.Token != token) {
		return nil
	}
	if !live && last != nil && (rec.Launch == nil || last.Generation != rec.Launch.Generation || last.Selector != observe.LaunchSelector(rec.Launch.Token)) {
		if last.Sample != nil {
			return planReading(last.Sample.Plan)
		}
		return nil
	}
	rec.foldForView(ctx, box, FoldFor(profile))
	if rec.Observed == nil {
		return nil
	}
	return planReading(rec.Observed.Plan)
}

// Switched reports that the last observed conversation differs from the
// assigned one, so the next start resumes it.
func (s *Status) Switched() bool { return s != nil && s.Current != nil && s.Current.ID != s.ID }

// Selection values: whether every in-app conversation switch is reported.
const (
	SelectionReported = agentprofile.SelectionReported
	SelectionUnknown  = agentprofile.SelectionUnknown
)

func launchView(l *Launch) *LaunchView {
	if l == nil {
		return nil
	}
	return &LaunchView{Generation: l.Generation, Kind: l.Kind, State: l.State, Operation: l.Operation, Incarnation: l.Incarnation, Holder: l.Holder, At: l.At, Detail: l.Detail}
}

func resumeView(r *Resume) *ResumeView {
	if r == nil {
		return nil
	}
	return &ResumeView{Requested: r.Requested, Generation: r.Generation, At: r.At, Outcome: r.Outcome, Detail: r.Detail}
}

func observedView(o *Observed) *ObservedView {
	if o == nil {
		return nil
	}
	value := func(v *ObservedValue) *ObservedValueView {
		if v == nil {
			return nil
		}
		// Every field but Session, which only scopes a resume's carry (see
		// Carried) and is not part of the view's output.
		view := ObservedValueView{Value: v.Value, Label: v.Name, Kind: v.Kind, ListVersion: v.ListVersion, ListSource: v.ListSource, Provider: v.Provider, Source: v.Source, At: v.At, ReadAt: v.ReadAt}
		if v.Kind == observe.EffortDefault || v.Kind == observe.EffortUnreported {
			view.Value = "default"
		}
		return &view
	}
	view := &ObservedView{ID: o.ID, At: o.At, ReadAt: o.ReadAt, Source: o.Source, Generation: o.Generation,
		Health: o.Health, Detail: o.Detail, Version: value(o.Version), LastTurn: value(o.LastTurn)}
	if o.CompleteSelection() {
		view.Model, view.Effort = value(o.Model), value(o.Effort)
	}
	if c := o.Context; c != nil {
		// A conversion, as for values.
		cv := ContextView(*c)
		if c.Used != nil {
			used := *c.Used
			cv.Used = &used
		}
		if c.Percent != nil {
			percent := *c.Percent
			cv.Percent = &percent
		}
		view.Context = &cv
	}
	if s := o.State; s != nil {
		view.State = &StateView{Category: s.Category, Kind: s.Kind, Source: s.Source, At: s.At, ReadAt: s.ReadAt}
	}
	if d := o.Diverged; d != nil {
		view.Diverged = &DivergenceView{ID: d.ID, Source: d.Source, At: d.At, ReadAt: d.ReadAt}
	}
	if c := o.Compaction; c != nil {
		view.Compaction = &CompactionView{Session: c.Session, At: c.At, Manual: c.Manual, StartedAt: c.StartedAt}
	}
	if s := o.OpenCodeRuntime; s != nil && s.Route {
		view.OpenCodeRoot = s.Session
		view.OpenCodeDirectory = s.Directory
		view.OpenCodeHome = s.Home
		view.OpenCodeRouteAt = s.At
	}
	view.Plan = planReading(o.Plan)
	if s := o.Session; s != nil {
		// Every field but Session, the conversation the report named.
		view.Session = &SessionView{CostUSD: clonePtr(s.CostUSD), CostEstimate: clonePtr(s.CostEstimate),
			LinesAdded: clonePtr(s.LinesAdded), LinesRemoved: clonePtr(s.LinesRemoved), CacheWarm: clonePtr(s.CacheWarm),
			CacheExpires: s.CacheExpires, Source: s.Source, At: s.At, ReadAt: s.ReadAt}
	}
	return view
}

// planReading is the public view of a box's plan: every field but Session,
// the conversation the report named.
func planReading(p *ObservedPlan) *agentplan.Reading {
	if p == nil {
		return nil
	}
	r := &agentplan.Reading{Name: p.Name, ResetCredits: p.ResetCredits, UsageAllowed: clonePtr(p.UsageAllowed),
		Source: p.Source, At: p.At, ReadAt: p.ReadAt}
	for _, w := range p.Windows {
		// A conversion, so a field added to ObservedWindow fails to compile
		// here until the view decides whether to show it.
		r.Windows = append(r.Windows, agentplan.Window(w))
	}
	if c := p.Credits; c != nil {
		r.Credits = &agentplan.Credits{Unlimited: clonePtr(c.Unlimited), Balance: c.Balance}
	}
	return r
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func previousViews(ps []Previous) []PreviousView {
	var out []PreviousView
	for _, p := range ps {
		// IDFormat is record validation state, kept out of the public view.
		out = append(out, PreviousView{ID: p.ID, EndedAt: p.EndedAt, Why: p.Why, To: p.To, Source: p.Source})
	}
	return out
}

// Untracked is the note for a live session no record launched.
const Untracked = "untracked (the running session predates conversation tracking; restart the box to track it)"

// Describe builds a box's status. live reports a running holder and
// liveToken the launch token in its marker ("" for a tokenless or unread
// marker). A record that cannot be read is named, never shown as empty.
func Describe(cfg *agentbox.Config, profile *agentprofile.Profile, live bool, liveToken string) *Status {
	return DescribeContext(context.Background(), cfg, profile, live, liveToken)
}

// DescribeContext applies the view's cancellation to its optional live fold.
func DescribeContext(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, live bool, liveToken string) *Status {
	return DescribeLaunchContext(ctx, cfg, profile, live, liveToken, "", false)
}

// DescribeLaunchContext selects the independently verified live holder, or
// the controller's last proven association after an exit.
func DescribeLaunchContext(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, live bool, liveToken, launchPolicy string, launchTracked bool, selection ...*session.ModelSelection) *Status {
	if cfg == nil || !cfg.HasAgent() || profile == nil {
		return nil
	}
	st := &Status{Provider: cfg.Agent, idFormat: profile.Session.RecordIDFormat()}
	var origin *modelcatalog.Resolution
	defer func() { st.finishComparison(ctx, cfg, profile, origin, live) }()
	policy, err := EffectivePolicy(profile.Session, cfg)
	st.Policy = cfg.SessionDefault()
	if st.Policy == "" {
		st.Policy = "keep (not set)"
	}
	if err != nil {
		st.Note = err.Error()
	}
	st.Tracked = err == nil && policy.Tracked()
	if profile.Session == nil {
		st.Note = "This profile has no conversation tracking."
	}
	if policy.Tracked() {
		st.Selection, st.learns = profile.Session.SelectionReport(), len(profile.Session.AssignArgs) == 0
	}
	last, lastErr := LoadLastLaunch(cfg.Space, cfg.Name)
	if !last.matches(cfg.ID, cfg.Account, cfg.Agent) {
		last = nil
	}
	var untracked *LastLaunch
	if live {
		st.LaunchPolicy = launchPolicy
		if len(selection) > 0 {
			st.LaunchInputs = launchInputs(selection[0])
		}
		if launchPolicy != "" && !launchTracked {
			if st.Note == "" {
				st.Note = "yoloctl is not tracking a conversation for this launch."
			}
			selector := observe.LaunchSelector(liveToken)
			if last == nil || last.Selector != selector || last.Generation != 0 || last.Policy != launchPolicy {
				last = &LastLaunch{Selector: selector, Policy: launchPolicy}
			}
			untracked = last
		}
	} else if last != nil {
		st.LaunchPolicy = last.Policy
		st.LaunchInputs = last.Inputs
		if last.Generation == 0 {
			untracked = last
		}
	}
	if untracked != nil {
		st.describeUntracked(ctx, cfg, profile, untracked, live)
		if !st.Tracked {
			return st
		}
	}
	lastUnavailable := lastErr != nil && !live
	if lastUnavailable {
		st.Note = ReportReadFailureNote
	}
	actualTracked := live && launchTracked || !live && last != nil && last.Generation != 0
	if actualTracked && profile.Session != nil {
		st.Selection, st.learns = profile.Session.SelectionReport(), len(profile.Session.AssignArgs) == 0
	}
	if !actualTracked && (!lastUnavailable || profile.Session == nil) {
		switch policy.Policy {
		case PolicyUnsupported:
			st.Note = "This profile has no conversation tracking."
			return st
		case PolicyUnmanaged:
			st.Note = "with --agent-session-default=unmanaged, the agent chooses the conversation"
			return st
		}
	}
	rec, ok, err := Load(cfg.Space, cfg.Name)
	switch {
	case err != nil:
		st.Note = "record unavailable: " + err.Error()
		return st
	case !ok:
		if live && untracked == nil {
			st.Note = "yoloctl could not verify the current launch."
		}
		return st
	case rec.Account != cfg.Account || rec.Provider != cfg.Agent || rec.IDFormat != profile.Session.RecordIDFormat() || (rec.BoxID != "" && cfg.ID != "" && rec.BoxID != cfg.ID):
		st.Note = fmt.Sprintf("stale record of account %s and agent %s; the next start replaces it", rec.Account, rec.Provider)
		return st
	}
	// The saved identity survives a different holder or a newer reservation.
	// Project it after any eligible fold, even when the report is independent.
	defer st.describeIdentity(rec)
	if untracked != nil {
		return st
	}
	if !live && last != nil && (rec.Launch == nil || rec.Launch.Generation != last.Generation || observe.LaunchSelector(rec.Launch.Token) != last.Selector) {
		if last.Frozen && last.Sample != nil {
			st.Observed = observedView(last.Sample)
			st.planAccount, st.planAgent, st.plan = last.Account, last.Provider, st.Observed.Plan
			origin = last.Origin
			return st
		}
		st.Note = "No report from the last launch."
		return st
	}
	st.liveLaunch = live && rec.Launch != nil && liveToken != "" && liveToken == rec.Launch.Token
	if !live && !lastUnavailable && last == nil && rec.Launch != nil && rec.Launch.Holder != "" {
		st.LaunchPolicy = rec.Launch.Policy
		if rec.Launch.Request != nil {
			st.LaunchInputs = requestInputs(*rec.Launch.Request, agentprofile.ModelAdapterFor(profile.Adapter))
		}
	}
	rule := FoldFor(profile)
	var fold viewFold
	if !live && !lastUnavailable || st.liveLaunch {
		fold = rec.foldForView(ctx, cfg.Name, rule)
		if !live {
			fold.live = ""
		}
	}
	st.Launch, st.Resume, st.Observed = launchView(rec.Launch), resumeView(rec.Resume), observedView(rec.Observed)
	if lastUnavailable {
		// The conversation record is independent of the last-launch slot.
		// Keep its identity while withholding the unverified last sample.
		st.Observed = nil
	}
	if st.Observed != nil {
		st.Observed.Live, st.Observed.PendingOutcome = fold.live, fold.pendingOutcome
		if live {
			st.Observed.brought = rec.Observed.brought
			st.Observed.requested, st.Observed.meaning = rec.switchedFrom()
		}
		if st.Observed.Diverged != nil {
			st.Observed.Diverged.Pending = fold.pendingDivergence
		}
	}
	st.planAccount, st.planAgent = rec.Account, rec.Provider
	if st.Observed != nil {
		st.plan = st.Observed.Plan
	}
	if live && st.Observed != nil && rec.Launch != nil && st.Observed.Generation != rec.Launch.Generation {
		st.Observed, st.plan = nil, nil
	}
	if st.liveLaunch && st.Observed != nil && rec.Observed != nil && !rec.Observed.SelectionEndedAt.IsZero() {
		st.Observed.Model, st.Observed.Effort = nil, nil
	}
	if st.liveLaunch && rule.Errors != nil && rule.Errors.Source == agentprofile.CodexFailedTurnSource &&
		rec.Observed != nil && rec.Observed.Generation == rec.Launch.Generation && rec.Observed.PromptFinalAt.IsZero() {
		st.pendingTurn = rec.Observed.PromptID
	}
	if started := rec.confirmedOrigin(); (!live || st.liveLaunch) && started != nil && rec.Launch != nil && (st.liveLaunch || rec.Launch.Holder != "" || last != nil) {
		st.OriginRequest = requestInputs(started.Request, agentprofile.ModelAdapterFor(profile.Adapter))
		if rec.Observed != nil && rec.Observed.CompleteSelection() && rec.Observed.Model.Session == started.ID {
			origin = &started.Request
		}
	}
	if live && !st.liveLaunch {
		st.Observed, st.plan, st.LaunchInputs = nil, nil, nil
		st.LaunchPolicy = ""
		st.Note = "the running session has no matching tracked launch"
		if liveToken == "" {
			st.Note = "yoloctl could not verify the current launch."
		}
		if liveToken != "" && agentprofile.BuiltinRecipeAdapter(profile.Adapter) == agentprofile.RecipeHolderExtension {
			// Pi's untracked attachment requires confirmed record absence.
			st.Note = "the running Pi holder does not match the saved launch"
		}
	}
	if st.Note == "" && rec.OpenCodeUnsupported {
		st.Note = "OpenCode selection cannot be saved for managed resume"
	}
	if st.Note == "" && rec.Assigned != nil && len(rec.Previous) > 0 {
		previous := rec.Previous[len(rec.Previous)-1]
		if previous.Why == WhySavedConversationMissing {
			st.Note = fmt.Sprintf("no saved conversation found for %s; selected new conversation %s", previous.ID, rec.Assigned.ID)
		}
	}
	if st.Note == "" {
		st.Note = unlearnedNote(cfg, profile, rec)
	}
	if st.Note == "" && rec.IDFormat == agentprofile.SessionIDFormatOpenCode {
		o := st.Observed
		if o == nil || o.Model == nil && o.Version == nil && o.State == nil && o.Context == nil {
			st.Note = openCodeAwaitingPrompt
		}
	}
	return st
}

func (st *Status) describeIdentity(rec *Record) {
	if rec.Assigned != nil {
		st.ID = rec.Assigned.ID
		at := rec.Assigned.At
		st.AssignedAt = &at
		st.AssignedSource = rec.Assigned.Source
		if st.AssignedSource == "" {
			st.AssignedSource = AssignedChosen
		}
	}
	if c := rec.Current; c != nil {
		// A conversion, so a field added to Current fails to compile here
		// until the view decides whether to show it.
		cv := CurrentView(*c)
		st.Current = &cv
	}
	st.Previous = previousViews(rec.Previous)
}

// describeUntracked reads only this holder's private selection sample. A
// stopped view may use the retained directory but never labels it live.
func (st *Status) describeUntracked(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, launch *LastLaunch, live bool) {
	o := launch.Sample
	if o == nil {
		o = &Observed{Health: string(observe.HealthNoReport)}
	}
	read := ""
	if !launch.Frozen && ReadLaunchReports != nil && observe.ValidLaunchSelector(launch.Selector) {
		snapshot, err := ReadLaunchReports(ctx, cfg.Name, launch.Selector)
		if err == nil {
			o = sampleLaunch(snapshot, FoldFor(profile))
			retainListEffort(o, launch.Sample)
			if live {
				read = "current"
			}
		} else if live {
			read = "unavailable: " + err.Error()
		}
	}
	st.Observed = observedView(o)
	st.Observed.Live = read
	if live && !o.SelectionEndedAt.IsZero() {
		st.Observed.Model, st.Observed.Effort = nil, nil
	}
	st.planAccount, st.planAgent, st.plan = cfg.Account, cfg.Agent, st.Observed.Plan
}

// unlearnedNote explains a closed learn launch that named no conversation:
// nothing was learned, so the next start begins a new one. When its reports
// were readable but empty and the agent reports through the status line of
// its account's own settings (agy), that reporter may be off: turning it on
// is the explicit account observe command, with its conditions; nothing is
// changed here. A gap or unavailable root keeps its own health note.
func unlearnedNote(cfg *agentbox.Config, profile *agentprofile.Profile, rec *Record) string {
	l, o := rec.Launch, rec.Observed
	if rec.Assigned != nil || l == nil || l.Kind != KindLearn || l.State != StateClosed || (o != nil && o.Generation == l.Generation && o.ID != "") {
		return ""
	}
	note := fmt.Sprintf("launch %d reported no conversation, so none was learned; the next start begins a new one", l.Generation)
	if o != nil && o.Generation == l.Generation && o.Health == string(observe.HealthNoReport) &&
		profile.Session != nil && profile.Session.Observe != nil && profile.Session.Observe.AccountStatusLine != nil {
		note += fmt.Sprintf(". The %s status line reporter may be off for account %s: stop every box that uses it, "+
			"run yoloctl account observe %s %s --enable --space %s on the host (it needs the account's existing settings), then start again",
			cfg.Agent, cfg.Account, cfg.Account, cfg.Agent, cfg.Space)
	}
	return note
}

// notes are the observation's explanations shared by every text view.
func (o *ObservedView) notes() []string {
	var notes []string
	if d := o.Diverged; d != nil {
		note := "the agent switched from the assigned conversation to " + d.ID + " (" + sourceOr(d.Source) + ")"
		if d.Pending {
			note += ", not yet folded"
		}
		notes = append(notes, note)
	}
	if o.PendingOutcome != "" {
		notes = append(notes, "reported "+o.PendingOutcome+", not yet folded")
	}
	if strings.HasPrefix(o.Live, "unavailable") {
		notes = append(notes, "live reports "+o.Live)
	}
	if o.Detail != "" {
		notes = append(notes, o.Detail)
	}
	return notes
}

// Lines renders the whole observation for text views (box session): the
// evidence line, each agent-reported value with its event and read times,
// whether this view's live read succeeded, and the shared notes.
func (o *ObservedView) Lines() []string {
	if o == nil {
		return nil
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	lines := []string{fmt.Sprintf("%s · %s · generation %d · %s (agent-reported)", dash(o.ID), dash(o.Source), o.Generation, dash(o.Health))}
	reported := func(source string, t time.Time) string {
		if source == "" {
			return "agent-reported at " + at(t)
		}
		return "agent-reported by " + source + " at " + at(t)
	}
	for _, v := range []struct {
		name  string
		value *ObservedValueView
	}{{"model", o.Model}, {"effort", o.Effort}, {"version", o.Version}} {
		if v.value != nil {
			lines = append(lines, fmt.Sprintf("%s %s (%s, read %s)", v.name, v.value.Value, reported(v.value.Source, v.value.At), at(v.value.ReadAt)))
		}
	}
	if c := o.Context; c != nil {
		lines = append(lines, fmt.Sprintf("context %s (%s, read %s)", c.text(), reported(c.Source, c.At), at(c.ReadAt)))
	}
	if st := o.State; st != nil && st.Text() != "" {
		lines = append(lines, fmt.Sprintf("state %s (%s, read %s)", st.Text(), reported(st.Source, st.At), at(st.ReadAt)))
	}
	if o.Live == "current" {
		lines = append(lines, "live reports read by this view")
	}
	return append(lines, o.notes()...)
}

// text is the context in tokens, such as "39763 of 1000000 tokens, 4%".
func (c *ContextView) text() string {
	switch {
	case c.Percent == nil && c.Used != nil:
		return fmt.Sprintf("%d tokens used", *c.Used)
	case c.Percent == nil:
		return "-"
	case c.Used == nil:
		return fmt.Sprintf("%d%% of %d tokens", *c.Percent, c.Size)
	}
	return fmt.Sprintf("%d of %d tokens, %d%%", *c.Used, c.Size, *c.Percent)
}

// Line is the one-line box show summary.
func (s *Status) Line() string {
	if s == nil {
		return ""
	}
	parts := []string{s.Provider}
	if s.ID != "" {
		parts = append(parts, s.ID)
	}
	if l := s.Launch; l != nil {
		parts = append(parts, fmt.Sprintf("launch %d %s %s", l.Generation, l.Kind, l.State))
	}
	if r := s.Resume; r != nil && s.Launch != nil && r.Generation == s.Launch.Generation {
		parts = append(parts, "resume "+r.Outcome)
	}
	notes := []string{}
	if o := s.Observed; o != nil && (s.Launch == nil || o.Generation == s.Launch.Generation) {
		parts = append(parts, "observation "+o.Health)
		notes = append(notes, o.notes()...)
	}
	parts = append(parts, "policy "+s.Policy)
	line := strings.Join(parts, " · ")
	if s.Note != "" {
		notes = append([]string{s.Note}, notes...)
	}
	if len(notes) > 0 {
		line += " — " + strings.Join(notes, "; ")
	}
	return line
}

// ReportReadFailureNote describes an unreadable report for a known launch.
const ReportReadFailureNote = "yoloctl could not read the agent report for this launch."
