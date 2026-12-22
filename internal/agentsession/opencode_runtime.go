package agentsession

import (
	"path"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

// openCodeRuntime is the most recent foreground snapshot in the generation.
// It can arrive before the pair that identifies the root, since the prompt
// and observation writers are independent. The picker's selection, the last
// executed step and the root's creation keep their last reading while the
// same process shows the same conversation.
type openCodeRuntime struct {
	Session   string           `yaml:"session"`
	PID       int              `yaml:"pid"`
	Sample    uint64           `yaml:"sample"`
	Home      bool             `yaml:"route_home,omitempty"`
	Directory string           `yaml:"directory,omitempty"`
	Route     bool             `yaml:"route_verified,omitempty"`
	At        time.Time        `yaml:"at"`
	ReadAt    time.Time        `yaml:"read_at"`
	Version   string           `yaml:"version,omitempty"`
	State     string           `yaml:"state,omitempty"`
	ErrorCode string           `yaml:"error_code,omitempty"`
	Context   *observe.Context `yaml:"context,omitempty"`

	// Selection is one read of the picker. A read without a model leaves both
	// values nil: the picker had no selection then.
	SelectionAt time.Time      `yaml:"selection_at,omitempty"`
	Picked      *ObservedValue `yaml:"picked,omitempty"`
	Level       *ObservedValue `yaml:"level,omitempty"`
	Turn        *ObservedValue `yaml:"turn,omitempty"`
	// Created is the server's creation time of Session in milliseconds.
	Created uint64 `yaml:"created,omitempty"`

	// OpenCode 1 records. They are read, never shown or written again.
	Model       string `yaml:"model,omitempty"`
	ModelSource string `yaml:"model_source,omitempty"`
	Effort      string `yaml:"effort,omitempty"`
}

const sourceOpenCode = "opencode"

func (s *openCodeRuntime) valid() bool {
	if s.PID < 1 || s.Sample == 0 || s.At.IsZero() || !observe.StorableTime(s.At) || !observe.StorableTime(s.SelectionAt) {
		return false
	}
	if (s.Picked == nil) != (s.Level == nil) || s.Picked != nil && (s.SelectionAt.IsZero() || !s.Picked.validModel() || !s.Level.validEffort()) ||
		s.Turn != nil && !s.Turn.validModel() {
		return false
	}
	if s.Session == "" {
		if !s.Route || !s.Home && s.Directory != "" || s.Created != 0 {
			return false
		}
	} else if s.Home || !agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, s.Session) {
		return false
	}
	return (s.Directory == "" || path.IsAbs(s.Directory) && !strings.ContainsAny(s.Directory, "\x00\r\n")) &&
		(s.Version == "" || observe.ValidVersion(s.Version)) &&
		(s.State == "" || observe.ValidState(s.State)) &&
		(s.ErrorCode == "" || s.State == observe.StateFailed && agentfailure.ValidCode(s.ErrorCode)) &&
		(s.Context == nil || s.Context.ValidOpenCode())
}

func (v *ObservedValue) validModel() bool {
	return observe.ValidModel(v.Value) && (v.Provider == "" || observe.ValidModel(v.Provider)) &&
		v.Kind == "" && v.ListVersion == "" && v.ListSource == "" && !v.At.IsZero() && observe.StorableTime(v.At)
}

func (r *Record) foldOpenCodeRuntime(o *Observed, ob observe.Observation, rule Fold) bool {
	s := &openCodeRuntime{
		Session: ob.SessionID, PID: ob.PID, Sample: ob.OpenCodeSample, Route: ob.OpenCodeRouteVerified, Home: ob.OpenCodeRouteHome, Directory: ob.OpenCodeDirectory, At: ob.AgentTS, ReadAt: ob.ReadAt,
		Version: ob.Version, State: ob.State, ErrorCode: ob.ErrorCode, Context: ob.Context,
		Created: ob.OpenCodeCreated,
	}
	if ob.SelectionRead {
		s.SelectionAt = ob.AgentTS
		if ob.Model != "" {
			s.Picked = &ObservedValue{Value: ob.Model, Provider: ob.ModelProvider, Source: sourceOpenCode, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: ob.SessionID}
			s.Level = &ObservedValue{Value: ob.Effort, Kind: ob.EffortKind, Source: sourceOpenCode, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: ob.SessionID}
		}
	}
	if ob.TurnModel != "" {
		s.Turn = &ObservedValue{Value: ob.TurnModel, Provider: ob.TurnProvider, Source: sourceOpenCode, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: ob.SessionID}
	}
	if prev := o.OpenCodeRuntime; prev != nil {
		if s.PID == prev.PID && s.Sample <= prev.Sample || s.PID != prev.PID && !s.At.After(prev.At) {
			return false
		}
		if s.PID == prev.PID && s.Session == prev.Session && (s.Created == 0 || prev.Created == 0 || s.Created == prev.Created) {
			if s.SelectionAt.IsZero() {
				s.SelectionAt, s.Picked, s.Level = prev.SelectionAt, prev.Picked, prev.Level
			}
			if s.Turn == nil {
				s.Turn = prev.Turn
			}
			if s.Created == 0 {
				s.Created = prev.Created
			}
		}
	}
	if !s.valid() {
		return false
	}
	o.OpenCodeRuntime = s
	r.dropReplacedOrigin(s)
	// The account's plan belongs to no conversation.
	applyReportGroups(o, observe.Observation{AgentTS: ob.AgentTS, ReadAt: ob.ReadAt, Plan: ob.Plan}, sourceOpenCode, ob.SessionID)
	r.publishOpenCodeRuntime(o, rule.Errors)
	return true
}

// publishOpenCodeRuntime shows the snapshot of the conversation a prompt pair
// named, or of the tab whose route the reporter confirmed. Only the pair
// selects what a later start resumes.
func (r *Record) publishOpenCodeRuntime(o *Observed, mapping *agentprofile.ErrorObservation) {
	s := o.OpenCodeRuntime
	if s == nil {
		return
	}
	if s.Session == "" && !s.Home {
		// The page in front is no confirmed conversation. A picker read there
		// ends the earlier pair; without one, a subagent's page changes nothing.
		if !s.SelectionAt.IsZero() {
			o.Model, o.Effort, o.SelectionAt = nil, nil, s.SelectionAt
		}
		return
	}
	paired := !r.OpenCodeUnsupported && r.Current != nil && r.Current.Generation == o.Generation && r.Current.ID == s.Session
	if !paired && !s.Route {
		return
	}
	o.Model, o.Effort, o.LastTurn = clonePtr(s.Picked), clonePtr(s.Level), clonePtr(s.Turn)
	o.SelectionAt, o.SelectionConflict = s.SelectionAt, false
	if s.Version != "" {
		o.Version = &ObservedValue{Value: s.Version, Source: sourceOpenCode, At: s.At, ReadAt: s.ReadAt, Session: s.Session}
	}
	o.State = nil
	if s.State != "" {
		o.State = &ObservedState{Kind: s.State, Source: sourceOpenCode, At: s.At, ReadAt: s.ReadAt, ErrorCode: s.ErrorCode}
		o.classifyPromptFailure(mapping)
	}
	o.Context = nil
	if c := s.Context; c != nil {
		o.Context = &ObservedContext{Size: c.Size, Used: &c.Used, Source: sourceOpenCode, At: s.At, ReadAt: s.ReadAt}
		if c.Percent >= 0 {
			o.Context.Percent = &c.Percent
		}
	}
}

func (o *Observed) clearOpenCodeValues() {
	o.Model, o.Effort, o.Version, o.LastTurn = nil, nil, nil, nil
	o.SelectionAt, o.SelectionConflict = time.Time{}, false
	o.State, o.Context = nil, nil
}

// learnOpenCodeOrigin binds a fresh launch's request to the conversation its
// first message began. Only that message's own proof of the creation counts,
// so a deleted or replaced conversation never gets the request back.
func (r *Record) learnOpenCodeOrigin(ob observe.Observation) {
	a, l := r.Assigned, r.Launch
	if ob.OpenCodeFresh && ob.OpenCodeCreated != 0 && a != nil && a.Source == AssignedLearned && a.ID == ob.SessionID &&
		l.Kind == KindLearn && l.Request != nil {
		r.Origin = &Origin{ID: ob.SessionID, Generation: l.Generation, Request: *l.Request, Created: ob.OpenCodeCreated}
	}
}

// dropReplacedOrigin ends the association when the server names another
// creation time under the same ID.
func (r *Record) dropReplacedOrigin(s *openCodeRuntime) {
	if o := r.Origin; o != nil && s.Route && s.Created != 0 && o.ID == s.Session && o.Created != s.Created {
		r.Origin = nil
	}
}

// confirmedOrigin is the request that started the current conversation. An
// OpenCode ID can be used again after a deletion, so there the running
// report must also name the same creation time.
func (r *Record) confirmedOrigin() *Origin {
	origin := r.Origin
	if origin == nil || origin.ID != r.currentConversation() {
		return nil
	}
	if r.IDFormat != agentprofile.SessionIDFormatOpenCode {
		return origin
	}
	if r.Observed == nil || r.Launch == nil || r.Observed.Generation != r.Launch.Generation {
		return nil
	}
	if s := r.Observed.OpenCodeRuntime; s == nil || !s.Route || s.Created == 0 || s.Session != origin.ID || s.Created != origin.Created {
		return nil
	}
	return origin
}
