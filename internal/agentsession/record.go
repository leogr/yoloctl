// Package agentsession keeps the controller-owned conversation identity of an
// agent box: the conversation yoloctl assigned or resumes, the launch that
// carries it, and what holder evidence says about that launch. The record lives
// on the native disk beside the declarations, never in the manifest. It is
// evidence for argv and display; it grants nothing and stops nothing.
//
// A launch moves allocated → dispatching → launched | closed. The
// dispatching write precedes StartHolderUnit and is the proof boundary: a
// launch cannot have started without it. The holder writes the launch token
// into its marker and tombstone, so only evidence carrying the same token
// promotes or closes a launch. Closing a launch never ends its conversation;
// previous lists only conversations that a new one replaced.
package agentsession

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// SchemaVersion is the only record schema this build reads or writes.
const SchemaVersion = 1

// MaxPrevious bounds the replaced conversations a record keeps.
const MaxPrevious = 8

// Launch kinds: a new conversation under a fresh ID, the recorded one, or a
// new conversation whose ID the agent chooses and its first report names.
const (
	KindAssign = "assign"
	KindResume = "resume"
	KindLearn  = "learn"
)

// Assignment sources: how the assigned conversation became the record's.
// Records written before sources existed have none, which means chosen.
const (
	AssignedChosen   = "chosen"
	AssignedLearned  = "learned"
	AssignedSwitched = "switched"
)

// Launch states.
const (
	StateAllocated   = "allocated"
	StateDispatching = "dispatching"
	StateLaunched    = "launched"
	StateClosed      = "closed"
	legacyUncertain  = "uncertain"
)

// Resume outcomes. Only agent-reported evidence (D2) leaves unverified.
const (
	OutcomeUnverified = "unverified"
	OutcomeResumed    = "resumed"
	OutcomeMismatch   = "mismatch"
	// OutcomeFailed: the resume launch exited nonzero without any report of
	// a main-session start. Failure alone does not select a fresh ID; the
	// next start retains its ordinary pre-dispatch presence check.
	OutcomeFailed = "failed"
)

// Reasons a conversation was replaced.
const (
	WhyNewSession               = "new-session"
	legacyNever                 = "never"
	legacyLaunchUncertain       = "launch-uncertain"
	WhyAccountChanged           = "account-changed"
	WhySavedConversationMissing = "saved-conversation-missing"
	// WhySwitched: the agent last reported another conversation, which the
	// next resume adopted.
	WhySwitched = "switched"
)

// Record is one box's conversation identity. Account and Provider scope it:
// a record whose account or agent differs from the box's declaration is
// stale and never selects argv.
type Record struct {
	Selection     *SavedSelection `yaml:"saved_selection,omitempty"`
	SchemaVersion int             `yaml:"schema_version"`
	BoxID         string          `yaml:"box_id,omitempty"`
	Account       string          `yaml:"account"`
	Provider      string          `yaml:"provider"`
	IDFormat      string          `yaml:"id_format,omitempty"`
	// LastGeneration is the highest launch generation ever issued for this
	// record. It survives retirement, so a generation is never reused: the
	// observation directories and cursors of earlier launches can never be
	// attributed to a newer one.
	LastGeneration uint64    `yaml:"last_generation,omitempty"`
	Assigned       *Assigned `yaml:"assigned,omitempty"`
	// Current is the conversation the agent last reported starting, across
	// launches; the next resume requests it. It is the last observed
	// conversation, never a claim about what the agent shows now.
	Current  *Current  `yaml:"current,omitempty"`
	Launch   *Launch   `yaml:"launch,omitempty"`
	Resume   *Resume   `yaml:"resume,omitempty"`
	Observed *Observed `yaml:"observed,omitempty"`

	Origin *Origin `yaml:"origin,omitempty"`

	OpenCodeUnsupported bool `yaml:"opencode_unsupported,omitempty"`

	Previous []Previous `yaml:"previous,omitempty"`
}

// Assigned is the record's conversation: the ID yoloctl passed when it was
// first launched (chosen), the ID a learn launch's first report named
// (learned), or the last observed conversation a resume adopted (switched).
// A resume requests Current when it differs, and adopts it here first.
type Assigned struct {
	ID     string    `yaml:"id"`
	At     time.Time `yaml:"at"`
	Source string    `yaml:"source,omitempty"`
}

// Current is the last main-session start the agent reported in a launch of
// this record: its conversation, the start's source, the agent's timestamp,
// the controller's read time and the launch generation of that report. It
// is agent-reported evidence; it selects the next resume and grants nothing.
type Current struct {
	ID         string    `yaml:"id"`
	Source     string    `yaml:"source,omitempty"`
	At         time.Time `yaml:"at"`
	ReadAt     time.Time `yaml:"read_at"`
	Generation uint64    `yaml:"generation"`
}

// Origin binds the inputs of a fresh launch to its own conversation.
// A later foreground switch never transfers the request to another ID.
type Origin struct {
	ID         string                  `yaml:"id"`
	Generation uint64                  `yaml:"generation"`
	Request    modelcatalog.Resolution `yaml:"request"`
	// Created is the OpenCode server's creation time in milliseconds.
	Created uint64 `yaml:"created,omitempty"`
}

// Launch is the latest launch of the current conversation.
type Launch struct {
	Policy     string                   `yaml:"policy,omitempty"`
	Request    *modelcatalog.Resolution `yaml:"request,omitempty"`
	Generation uint64                   `yaml:"generation"`
	Kind       string                   `yaml:"kind"`
	State      string                   `yaml:"state"`
	Token      string                   `yaml:"launch_token"`
	// Operation and Incarnation name the controller request and controller
	// generation that wrote dispatching, for inspection.
	Operation   string    `yaml:"operation,omitempty"`
	Incarnation string    `yaml:"incarnation,omitempty"`
	Holder      string    `yaml:"holder,omitempty"`
	At          time.Time `yaml:"at"`
	Detail      string    `yaml:"detail,omitempty"`
	// ExitCode is the agent's exit status from the launch's own tombstone;
	// absent when it closed otherwise.
	ExitCode *int `yaml:"exit_code,omitempty"`
}

// Resume describes the latest resume request. Exit status and holder
// evidence are details, never a verdict.
type Resume struct {
	Requested  string    `yaml:"requested"`
	Generation uint64    `yaml:"generation"`
	At         time.Time `yaml:"at"`
	Outcome    string    `yaml:"outcome"`
	Detail     string    `yaml:"detail,omitempty"`
}

// Observed is agent-reported evidence about one launch generation. Apply
// (apply.go) owns its updates; it never authorizes anything. At is the
// agent's timestamp of the latest main-session start, ReadAt the
// controller's read time. Cursor and Applied are the reader's position and
// the highest line already applied, so rereads and re-emitted lines change
// nothing.
type Observed struct {
	OpenCodePrompts      map[string]openCodePrompt `yaml:"opencode_prompts,omitempty"`
	OpenCodeLastPromptAt time.Time                 `yaml:"opencode_last_prompt_at,omitempty"`
	OpenCodeRuntime      *openCodeRuntime          `yaml:"opencode_runtime,omitempty"`
	Compaction           *ObservedCompaction       `yaml:"compaction,omitempty"`

	ID                string         `yaml:"id,omitempty"`
	At                time.Time      `yaml:"at,omitempty"`
	ReadAt            time.Time      `yaml:"read_at,omitempty"`
	Source            string         `yaml:"source,omitempty"`
	Generation        uint64         `yaml:"generation,omitempty"`
	Health            string         `yaml:"health,omitempty"`
	Detail            string         `yaml:"detail,omitempty"`
	Model             *ObservedValue `yaml:"model,omitempty"`
	Effort            *ObservedValue `yaml:"effort,omitempty"`
	SelectionAt       time.Time      `yaml:"selection_at,omitempty"`
	SelectionConflict bool           `yaml:"selection_conflict,omitempty"`
	SelectionEndedAt  time.Time      `yaml:"selection_ended_at,omitempty"`
	// RequestMeaning is the full ID that the requested model name stands for,
	// SwitchedTo the last switch's target (Claude; see learnMeaning).
	RequestMeaning string         `yaml:"request_meaning,omitempty"`
	SwitchedTo     string         `yaml:"switched_to,omitempty"`
	LastTurn       *ObservedValue `yaml:"last_turn,omitempty"`
	// Version is the agent CLI's: from status line reports, or a query of
	// the agent's own server (applied only for its own thread).
	Version *ObservedValue   `yaml:"version,omitempty"`
	Context *ObservedContext `yaml:"context,omitempty"`
	// State is the agent's reported state in this launch (see Apply).
	State *ObservedState `yaml:"state,omitempty"`
	// PromptID names the latest main prompt started in the current conversation.
	PromptID        string                         `yaml:"prompt_id,omitempty"`
	PromptStartedAt time.Time                      `yaml:"prompt_started_at,omitempty"`
	PromptFinalAt   time.Time                      `yaml:"prompt_final_at,omitempty"`
	DeferredPrompts map[string]deferredPromptState `yaml:"deferred_prompts,omitempty"`
	// Plan and Session are the latest plan and session reports of this
	// launch, each replaced whole only by a report that carries it.
	Plan    *ObservedPlan    `yaml:"plan,omitempty"`
	Session *ObservedSession `yaml:"session,omitempty"`
	// Diverged is the generation's first main-session report of a
	// conversation other than the assigned one: evidence that the agent
	// switched. A later report of the assigned ID never clears it; a new
	// launch or retirement does.
	Diverged *Divergence `yaml:"diverged,omitempty"`
	Cursor   []byte      `yaml:"cursor,omitempty"`
	Applied  []byte      `yaml:"applied,omitempty"`
	// brought is about the latest Apply alone and is never saved.
	brought broughtGroups
}

// broughtGroups notes the groups of values that a status line newly applied by
// one read set itself. After a gap only those are current: a saved value, or
// one carried on from it, can have changed in the lost reports. A status line
// comes from the conversation in front. A query asks about the one known
// before, and a hook can report it.
type broughtGroups struct{ selection, context, session bool }

// Divergence is an agent-reported conversation other than the assigned one.
// It is shown as a switch and decides nothing; Current selects the resume.
type Divergence struct {
	ID     string    `yaml:"id"`
	Source string    `yaml:"source,omitempty"`
	At     time.Time `yaml:"at"`
	ReadAt time.Time `yaml:"read_at"`
}

// ObservedCompaction is the last native completion for a foreground
// conversation in the observation's launch generation.
type ObservedCompaction struct {
	Session string    `yaml:"session"`
	At      time.Time `yaml:"at"`
	// OpenCode also reports who asked for it and when it started.
	Manual    bool      `yaml:"manual,omitempty"`
	StartedAt time.Time `yaml:"started_at,omitempty"`
}

func (c ObservedCompaction) valid(format string) bool {
	return agentprofile.ValidSessionID(format, c.Session) && !c.At.IsZero() && observe.StorableTime(c.At) &&
		observe.StorableTime(c.StartedAt) && !c.StartedAt.After(c.At)
}

// Observation sources: which agent report last set a value. Records written
// before sources existed have none.
const (
	SourceHook       = "hook"
	SourceStatusLine = "statusline"
	// SourceQuery is the Codex writer's read of the box's own daemon.
	SourceQuery = "query"
)

// ObservedValue is one agent-reported runtime value with its source, the
// agent's timestamp and the controller's read time.
type ObservedValue struct {
	Value       string    `yaml:"value"`
	Name        string    `yaml:"name,omitempty"` // the agent's own name for a model whose ID is Value
	Kind        string    `yaml:"kind,omitempty"`
	ListVersion string    `yaml:"list_version,omitempty"`
	ListSource  string    `yaml:"list_source,omitempty"`
	Provider    string    `yaml:"provider,omitempty"`
	Source      string    `yaml:"source,omitempty"`
	At          time.Time `yaml:"at"`
	ReadAt      time.Time `yaml:"read_at"`
	// Session is the conversation the report that set the value named, when
	// it named a valid one: a resume carries only its own conversation's
	// values (see Carried).
	Session string `yaml:"session,omitempty"`
}

const effortList = "list"

func (v *ObservedValue) validEffort() bool {
	if v.Kind == effortList {
		return observe.ValidEffort(v.Value) && observe.ValidVersion(v.ListVersion) && observe.ValidModel(v.ListSource)
	}
	return v.ListVersion == "" && v.ListSource == "" && observe.ValidEffortResult(v.Value, v.Kind)
}

// CompleteSelection reports one current model and effort read. Older partial
// reports and pairs assembled from separate events are historical evidence.
func (o *Observed) CompleteSelection() bool {
	if o == nil || o.Model == nil || o.Effort == nil || o.SelectionConflict {
		return false
	}
	m, e := o.Model, o.Effort
	return observe.ValidModel(m.Value) && e.validEffort() &&
		!m.At.IsZero() && m.At.Equal(e.At) && m.ReadAt.Equal(e.ReadAt) && m.Session == e.Session && m.Source == e.Source &&
		(o.SelectionAt.Equal(m.At) || o.SelectionAt.IsZero() && (m.Source == SourceStatusLine || m.Source == SourceQuery))
}

// ObservedContext is the agent-reported context window: its size and used
// percentage as reported, and the used tokens when the report had them.
// An agent that reports only the tokens used leaves Size 0 and Percent nil.
type ObservedContext struct {
	Size    int64     `yaml:"size,omitempty"`
	Used    *int64    `yaml:"used,omitempty"`
	Percent *int      `yaml:"percent,omitempty"`
	Source  string    `yaml:"source,omitempty"`
	At      time.Time `yaml:"at"`
	ReadAt  time.Time `yaml:"read_at"`
}

// ObservedPlan is an agent's report of its account's plan: usage windows
// and the plan's name, with the report that set it. A report without plan
// fields keeps it and its time: the time says when a box observed it.
// ResetCredits (above zero) and UsageAllowed (only false) are Codex's and
// saved only when they say something: a controller older than these fields
// refuses a record that holds one.
type ObservedPlan struct {
	Windows      []ObservedWindow `yaml:"windows,omitempty"`
	Name         string           `yaml:"name,omitempty"`
	Credits      *ObservedCredits `yaml:"credits,omitempty"`
	ResetCredits int64            `yaml:"reset_credits,omitempty"`
	UsageAllowed *bool            `yaml:"usage_allowed,omitempty"`
	Source       string           `yaml:"source,omitempty"`
	// Session is the conversation the report named, when valid.
	Session string    `yaml:"session,omitempty"`
	At      time.Time `yaml:"at"`
	ReadAt  time.Time `yaml:"read_at"`
}

// ObservedCredits is a plan's credits (Codex): unlimited, and the balance
// as the provider's decimal text.
type ObservedCredits struct {
	Unlimited *bool  `yaml:"unlimited,omitempty"`
	Balance   string `yaml:"balance,omitempty"`
}

// ObservedWindow is one plan usage window: its name, the used percent (a
// reading may exceed 100) and its reset time when reported.
type ObservedWindow struct {
	Name     string    `yaml:"name"`
	Used     int       `yaml:"used"`
	ResetsAt time.Time `yaml:"resets_at,omitempty"`
}

// ObservedSession is an agent's own totals for its conversation: cost
// (CostEstimate nil when the billing is unknown), lines changed and prompt
// cache, with the report that set them, replaced whole by the next report
// that carries any of them.
type ObservedSession struct {
	CostUSD      *float64  `yaml:"cost_usd,omitempty"`
	CostEstimate *bool     `yaml:"cost_estimate,omitempty"`
	LinesAdded   *int64    `yaml:"lines_added,omitempty"`
	LinesRemoved *int64    `yaml:"lines_removed,omitempty"`
	CacheWarm    *bool     `yaml:"cache_warm,omitempty"`
	CacheExpires time.Time `yaml:"cache_expires,omitempty"`
	Source       string    `yaml:"source,omitempty"`
	Session      string    `yaml:"session,omitempty"`
	At           time.Time `yaml:"at"`
	ReadAt       time.Time `yaml:"read_at"`
}

// valid reports whether p is within the reader's bounds.
func (p *ObservedPlan) valid() bool {
	if c := p.Credits; c != nil && (c.Unlimited == nil && c.Balance == "" || c.Balance != "" && !observe.ValidBalance(c.Balance)) {
		return false
	}
	if p.ResetCredits < 0 || p.UsageAllowed != nil && *p.UsageAllowed {
		return false
	}
	if len(p.Windows) == 0 && p.Name == "" && p.Credits == nil && p.ResetCredits == 0 && p.UsageAllowed == nil ||
		p.Name != "" && !observe.ValidPlanName(p.Name) ||
		!validSource(p.Source) || p.Session != "" && !ValidID(p.Session) {
		return false
	}
	seen := map[string]bool{}
	for _, w := range p.Windows {
		if !observe.ValidWindowName(w.Name) || seen[w.Name] || w.Used < 0 || w.Used > observe.PercentLimit || !observe.StorableTime(w.ResetsAt) {
			return false
		}
		seen[w.Name] = true
	}
	return true
}

// valid reports whether s is within the reader's bounds.
func (s *ObservedSession) valid() bool {
	switch {
	case s.CostUSD == nil && s.CostEstimate == nil && s.LinesAdded == nil && s.LinesRemoved == nil && s.CacheWarm == nil && s.CacheExpires.IsZero(),
		s.CostUSD != nil && (*s.CostUSD < 0 || *s.CostUSD > observe.CostLimit),
		s.CostEstimate != nil && s.CostUSD == nil,
		s.LinesAdded != nil && (*s.LinesAdded < 0 || *s.LinesAdded > observe.LinesLimit),
		s.LinesRemoved != nil && (*s.LinesRemoved < 0 || *s.LinesRemoved > observe.LinesLimit),
		!observe.StorableTime(s.CacheExpires),
		!validSource(s.Source), s.Session != "" && !ValidID(s.Session):
		return false
	}
	return true
}

// context is c in the reader's terms, for its bounds.
func (c *ObservedContext) context() observe.Context {
	used, percent := int64(-1), -1
	if c.Used != nil {
		used = *c.Used
	}
	if c.Percent != nil {
		percent = *c.Percent
	}
	return observe.Context{Size: c.Size, Used: used, Percent: percent}
}

func (r *Record) validObservedContext(c *ObservedContext) bool {
	if c.Used != nil && *c.Used < 0 {
		return false
	}
	// The last launch's sample names no conversation and has no ID format.
	if c.Source == sourceOpenCode {
		return c.context().ValidOpenCode()
	}
	return c.context().Valid()
}

// ObservedState is the agent's reported state: one of the observe
// package's states, with the report that set it.
type ObservedState struct {
	// ErrorCode is the private symbolic code of a scoped final failure.
	// It is kept for the launch's version guard, and the view projects Category.
	ErrorCode string                `yaml:"error_code,omitempty"`
	Category  agentfailure.Category `yaml:"category,omitempty"`
	Kind      string                `yaml:"kind"`
	Source    string                `yaml:"source,omitempty"`
	At        time.Time             `yaml:"at"`
	ReadAt    time.Time             `yaml:"read_at"`
}

func (s ObservedState) valid() bool {
	if !observe.ValidState(s.Kind) || s.Source == "" || !validSource(s.Source) {
		return false
	}
	if s.ErrorCode != "" && (s.Kind != observe.StateFailed || (s.Source != SourceHook && s.Source != SourceQuery && s.Source != sourceOpenCode) || !agentfailure.ValidCode(s.ErrorCode)) {
		return false
	}
	_, known := s.Category.Labels()
	return s.Category == "" || (s.Kind == observe.StateFailed && known)
}

func validSource(s string) bool {
	modelSource, found := strings.CutPrefix(s, sourceOpenCode+"_")
	return s == "" || s == SourceHook || s == SourceStatusLine || s == SourceQuery ||
		s == sourceOpenCode || found && observe.ValidOpenCodeModelSource(modelSource)
}

// Previous is a conversation a newer one replaced. A switched one names the
// conversation that replaced it and the reported start's source.
type Previous struct {
	IDFormat string    `yaml:"id_format,omitempty"`
	ID       string    `yaml:"id"`
	EndedAt  time.Time `yaml:"ended_at"`
	Why      string    `yaml:"why"`
	To       string    `yaml:"to,omitempty"`
	Source   string    `yaml:"source,omitempty"`
}

// Validate checks the record's shape: known schema, states and reasons, and
// conversation IDs and tokens in their canonical forms.
func (r *Record) Validate() error { return r.validate(false) }

func (r *Record) validate(legacy bool) error {
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported session record schema %d", r.SchemaVersion)
	}
	if err := layout.ValidateName("account", r.Account); err != nil {
		return err
	}
	if err := layout.ValidateName("agent-profile", r.Provider); err != nil {
		return err
	}
	if r.IDFormat != "" && r.IDFormat != agentprofile.SessionIDFormatOpenCode {
		return fmt.Errorf("unsupported session record id format %q", r.IDFormat)
	}
	if r.OpenCodeUnsupported && r.IDFormat != agentprofile.SessionIDFormatOpenCode {
		return errors.New("OpenCode selection evidence belongs to another ID format")
	}
	if a := r.Assigned; a != nil {
		if !agentprofile.ValidSessionID(r.IDFormat, a.ID) {
			return errors.New("session record has an invalid conversation id")
		}
		switch a.Source {
		case "", AssignedChosen, AssignedLearned, AssignedSwitched:
		default:
			return fmt.Errorf("session record has an invalid assignment source %q", a.Source)
		}
	}
	if c := r.Current; c != nil {
		if !agentprofile.ValidSessionID(r.IDFormat, c.ID) || c.Generation == 0 || c.Generation > r.LastGeneration {
			return errors.New("session record has an invalid current conversation")
		}
		if !recordedCurrentSource(c.Source) {
			return fmt.Errorf("session record has an invalid current conversation source %q", c.Source)
		}
	}
	if l := r.Launch; l != nil {
		if r.Assigned == nil && l.Kind != KindLearn {
			return errors.New("session record has a launch without a conversation")
		}
		if l.Generation == 0 || l.Generation > r.LastGeneration || !session.ValidLaunchToken(l.Token) {
			return errors.New("session record has an invalid launch generation or token")
		}
		if l.Kind != KindAssign && l.Kind != KindResume && l.Kind != KindLearn {
			return fmt.Errorf("session record has an invalid launch kind %q", l.Kind)
		}
		if l.Policy != "" && (l.State == StateAllocated || l.Policy != string(PolicyKeep) && l.Policy != string(PolicyNew)) {
			return errors.New("invalid effective conversation policy")
		}
		if l.Request != nil && (l.State == StateAllocated || l.Kind == KindResume || !validRequest(*l.Request)) {
			return errors.New("session record has invalid launch inputs")
		}
		switch l.State {
		case StateAllocated, StateDispatching, StateLaunched, StateClosed:
		case legacyUncertain:
			if !legacy {
				return errors.New("obsolete launch state")
			}
		default:
			return fmt.Errorf("session record has an invalid launch state %q", l.State)
		}
	}
	if s := r.Selection; s != nil && (s.ID == "" || s.ID != r.Target() || s.Generation == 0 || s.Generation > r.LastGeneration || !observe.ValidModel(s.Model) || s.Effort != "" && !observe.ValidEffort(s.Effort)) {
		return errors.New("invalid saved conversation selection")
	}
	if origin := r.Origin; origin != nil {
		if origin.Generation == 0 || origin.Generation > r.LastGeneration || !agentprofile.ValidSessionID(r.IDFormat, origin.ID) || !validRequest(origin.Request) ||
			origin.Created != 0 && r.IDFormat != agentprofile.SessionIDFormatOpenCode {
			return errors.New("session record has invalid conversation inputs")
		}
	}
	if s := r.Resume; s != nil {
		if !agentprofile.ValidSessionID(r.IDFormat, s.Requested) {
			return errors.New("session record has an invalid resume request")
		}
		switch s.Outcome {
		case OutcomeUnverified, OutcomeResumed, OutcomeMismatch, OutcomeFailed:
		default:
			return fmt.Errorf("session record has an invalid resume outcome %q", s.Outcome)
		}
	}
	if o := r.Observed; o != nil {
		if o.ID != "" && !agentprofile.ValidSessionID(r.IDFormat, o.ID) {
			return errors.New("session record has an invalid observed id")
		}
		if o.Health != "" && !observe.ValidHealth(observe.Health(o.Health)) {
			return fmt.Errorf("session record has an invalid observation health %q", o.Health)
		}
		if (o.Model != nil && !observe.ValidModel(o.Model.Value)) || (o.Effort != nil && !o.Effort.validEffort()) ||
			(o.Version != nil && !observe.ValidVersion(o.Version.Value)) || (o.Context != nil && !r.validObservedContext(o.Context)) {
			return errors.New("session record has an invalid observed model, effort, version or context")
		}
		if o.Model != nil && (o.Model.Kind != "" || o.Model.ListVersion != "" || o.Model.ListSource != "" || o.Model.Provider != "" && !observe.ValidModel(o.Model.Provider) || o.Model.Name != "" && !observe.ValidModel(o.Model.Name)) ||
			o.Effort != nil && (o.Effort.Provider != "" || o.Effort.Name != "") || o.LastTurn != nil && (o.LastTurn.Name != "" || o.LastTurn.ListVersion != "" || o.LastTurn.ListSource != "" || !observe.ValidModel(o.LastTurn.Value) || o.LastTurn.Provider != "" && !observe.ValidModel(o.LastTurn.Provider) || !validSource(o.LastTurn.Source)) || o.Version != nil && (o.Version.Name != "" || o.Version.Kind != "" || o.Version.ListVersion != "" || o.Version.ListSource != "" || o.Version.Provider != "") ||
			!o.SelectionAt.IsZero() && !observe.StorableTime(o.SelectionAt) || !o.SelectionEndedAt.IsZero() && !observe.StorableTime(o.SelectionEndedAt) || o.SelectionConflict && (o.Model != nil || o.Effort != nil) {
			return errors.New("session record has invalid selection evidence")
		}
		if o.RequestMeaning != "" && !observe.ValidModel(o.RequestMeaning) || o.SwitchedTo != "" && !observe.ValidModel(o.SwitchedTo) {
			return errors.New("session record has an invalid model switch")
		}
		for _, v := range []*ObservedValue{o.Model, o.Effort, o.Version} {
			if v != nil && !validSource(v.Source) {
				return fmt.Errorf("session record has an invalid observation source %q", v.Source)
			}
			if v != nil && v.Session != "" && !agentprofile.ValidSessionID(r.IDFormat, v.Session) {
				return errors.New("session record has an invalid observed value session")
			}
		}
		if o.Context != nil && !validSource(o.Context.Source) {
			return fmt.Errorf("session record has an invalid observation source %q", o.Context.Source)
		}
		if o.State != nil && !o.State.valid() {
			return errors.New("session record has an invalid observed state")
		}
		if o.Compaction != nil && !o.Compaction.valid(r.IDFormat) {
			return errors.New("session record has invalid compaction evidence")
		}
		if len(o.OpenCodePrompts) > maxDeferredPrompts || r.IDFormat != agentprofile.SessionIDFormatOpenCode &&
			(len(o.OpenCodePrompts) != 0 || !o.OpenCodeLastPromptAt.IsZero()) {
			return errors.New("session record has invalid OpenCode prompt evidence")
		}
		if s := o.OpenCodeRuntime; s != nil && (r.IDFormat != agentprofile.SessionIDFormatOpenCode || !s.valid()) {
			return errors.New("session record has invalid OpenCode runtime evidence")
		}
		for id, prompt := range o.OpenCodePrompts {
			if !prompt.valid(id) || !prompt.At.After(o.OpenCodeLastPromptAt) {
				return errors.New("session record has invalid pending OpenCode prompt")
			}
		}
		if !o.validPromptState(r.IDFormat) {
			return errors.New("session record has invalid prompt evidence")
		}
		if o.Diverged != nil && !agentprofile.ValidSessionID(r.IDFormat, o.Diverged.ID) {
			return errors.New("session record has an invalid diverged conversation id")
		}
		if o.Plan != nil && !o.Plan.valid() {
			return errors.New("session record has an invalid observed plan")
		}
		if o.Session != nil && !o.Session.valid() {
			return errors.New("session record has an invalid observed session")
		}
	}
	if len(r.Previous) > MaxPrevious {
		return errors.New("session record keeps too many previous conversations")
	}
	for _, p := range r.Previous {
		if !agentprofile.ValidSessionID(p.IDFormat, p.ID) {
			return errors.New("session record has an invalid previous conversation id")
		}
		switch p.Why {
		case WhyNewSession, WhyAccountChanged, WhySwitched, WhySavedConversationMissing:
		case legacyNever, legacyLaunchUncertain:
			if !legacy {
				return errors.New("obsolete replacement reason")
			}
		default:
			return fmt.Errorf("session record has an invalid replacement reason %q", p.Why)
		}
		if (p.To != "" && !agentprofile.ValidSessionID(p.IDFormat, p.To)) || !recordedCurrentSource(p.Source) || (p.Why != WhySwitched && (p.To != "" || p.Source != "")) {
			return errors.New("session record has an invalid switched conversation")
		}
	}
	return nil
}

// CurrentSource reports whether a main-session start of this source sets the
// current conversation: a new, resumed, cleared or forked conversation, or an
// unlabelled start. A compaction continues the same conversation.
func CurrentSource(source string) bool {
	switch source {
	case "", "startup", "resume", "clear", "fork":
		return true
	}
	return false
}

// recordedCurrentSource reports whether a recorded current conversation (or
// the switch to one) may carry source: a start's, or statusline for a
// conversation a status line named (see Fold).
func recordedCurrentSource(source string) bool {
	return CurrentSource(source) || source == SourceStatusLine
}

// ValidID checks the UUID used by the original reporters.
func ValidID(id string) bool {
	return agentprofile.ValidSessionID(agentprofile.SessionIDFormatUUID, id)
}

// NewID returns a fresh random (version 4) conversation ID.
func NewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

// NewToken returns a fresh 128-bit launch correlation token.
func NewToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Load reads a box's record. A missing record is (nil, false, nil); an
// unreadable or invalid one is an error, never an empty record.
func Load(space, box string) (*Record, bool, error) {
	path, err := layout.BoxSessionPath(space, box)
	if err != nil {
		return nil, false, err
	}
	raw, err := manifestio.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read session record of box %s: %w", box, err)
	}
	var r Record
	if err := strictyaml.Decode(raw, &r); err != nil {
		return nil, false, fmt.Errorf("session record of box %s: %w", box, err)
	}
	if err := r.validate(true); err != nil {
		return nil, false, fmt.Errorf("session record of box %s: %w", box, err)
	}
	// Older attempts still require evidence. Normalization is in memory
	// only, so status reads never rewrite an existing record.
	if l := r.Launch; l != nil && l.State == legacyUncertain {
		l.State, l.Detail = StateDispatching, ""
	}
	for i, p := range r.Previous {
		if p.Why == legacyNever || p.Why == legacyLaunchUncertain {
			r.Previous[i].Why = WhyNewSession
		}
	}
	return &r, true, nil
}

// Remove deletes a box's record; a missing one is fine. Box destruction
// calls it so a later box of the same name starts untracked.
func Remove(space, box string) error {
	path, err := layout.BoxSessionPath(space, box)
	if err != nil {
		return err
	}
	observation, err := layout.BoxObservationPath(space, box)
	if err != nil {
		return err
	}
	for _, file := range []string{path, observation} {
		if err := manifestio.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// save atomically replaces a box's record. Readers never take locks, so a
// record is only ever replaced whole.
func save(space, box string, r *Record) error {
	if err := r.Validate(); err != nil {
		return err
	}
	raw, err := strictyaml.Marshal(r)
	if err != nil {
		return err
	}
	path, err := layout.BoxSessionPath(space, box)
	if err != nil {
		return err
	}
	return manifestio.Write(path, raw, 0o600)
}

// retire moves the assigned conversation, and the last observed one when it
// differs, to Previous and clears every launch field, keeping the newest
// MaxPrevious entries.
func (r *Record) retire(why string, at time.Time) {
	if r.Assigned != nil {
		r.addPrevious(Previous{ID: r.Assigned.ID, EndedAt: at, Why: why})
	}
	if c := r.Current; c != nil && (r.Assigned == nil || c.ID != r.Assigned.ID) {
		r.addPrevious(Previous{ID: c.ID, EndedAt: at, Why: why})
	}
	r.Assigned, r.Current, r.Launch, r.Resume, r.Observed = nil, nil, nil, nil, nil
	r.Origin = nil
	r.Selection = nil
	r.OpenCodeUnsupported = false
}

func (r *Record) addPrevious(p Previous) {
	p.IDFormat = r.IDFormat
	r.Previous = append(r.Previous, p)
	if n := len(r.Previous) - MaxPrevious; n > 0 {
		r.Previous = r.Previous[n:]
	}
}

// Target is the conversation the next resume requests: the last observed one
// when the agent reported one, else the assigned one; "" when there is none.
func (r *Record) Target() string {
	switch {
	case r == nil:
		return ""
	case r.Current != nil:
		return r.Current.ID
	case r.Assigned != nil:
		return r.Assigned.ID
	}
	return ""
}

// Keep only display-safe structured inputs. An unrecognized literal can
// still be submitted without becoming comparable evidence.
func validRequest(r modelcatalog.Resolution) bool {
	return (r.Model != "" || r.Effort != "") &&
		(r.Model == "" || observe.ValidModel(r.Model)) &&
		(r.Key == "" || r.Model != "" && observe.ValidModel(r.Key)) &&
		(r.Effort == "" || observe.ValidModel(r.Effort)) &&
		(r.Level == "" || observe.ValidEffort(r.Level)) &&
		(r.Source == "" || observe.ValidModel(r.Source)) &&
		(r.Version == "" || observe.ValidVersion(r.Version))
}

// FreezeRequest runs at dispatch, before the launch is published. A learn
// launch waits for a positively associated new ID in the report fold.
func (r *Record) FreezeRequest(request modelcatalog.Resolution) {
	l := r.Launch
	if l == nil || l.State != StateDispatching || l.Kind == KindResume || l.Request != nil || !validRequest(request) {
		return
	}
	l.Request = &request
	if l.Kind == KindAssign && r.Assigned != nil {
		r.Origin = &Origin{ID: r.Assigned.ID, Generation: l.Generation, Request: request}
	}
}
