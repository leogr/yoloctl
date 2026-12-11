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
// and observation writers are independent.
type openCodeRuntime struct {
	Session     string           `yaml:"session"`
	PID         int              `yaml:"pid"`
	Sample      uint64           `yaml:"sample"`
	Home        bool             `yaml:"route_home,omitempty"`
	Directory   string           `yaml:"directory,omitempty"`
	Route       bool             `yaml:"route_verified,omitempty"`
	At          time.Time        `yaml:"at"`
	ReadAt      time.Time        `yaml:"read_at"`
	Model       string           `yaml:"model,omitempty"`
	ModelSource string           `yaml:"model_source,omitempty"`
	Effort      string           `yaml:"effort,omitempty"`
	Version     string           `yaml:"version,omitempty"`
	State       string           `yaml:"state,omitempty"`
	ErrorCode   string           `yaml:"error_code,omitempty"`
	Context     *observe.Context `yaml:"context,omitempty"`
}

const sourceOpenCode = "opencode"

func (s *openCodeRuntime) valid() bool {
	if s.PID < 1 || s.Sample == 0 || s.At.IsZero() || !observe.StorableTime(s.At) {
		return false
	}
	if s.Session == "" {
		return s.Route && s.Directory == "" && s.Model == "" && s.ModelSource == "" && s.Effort == "" && s.Version == "" &&
			s.State == "" && s.ErrorCode == "" && s.Context == nil
	}
	return !s.Home && (s.Directory == "" || path.IsAbs(s.Directory) && !strings.ContainsAny(s.Directory, "\x00\r\n")) && agentprofile.ValidSessionID(agentprofile.SessionIDFormatOpenCode, s.Session) &&
		(s.Model == "" && s.ModelSource == "" && s.Effort == "" ||
			observe.ValidModel(s.Model) && observe.ValidOpenCodeModelSource(s.ModelSource) &&
				(s.Effort == "" || observe.ValidEffort(s.Effort))) &&
		(s.Version == "" || observe.ValidVersion(s.Version)) &&
		(s.State == "" || observe.ValidState(s.State)) &&
		(s.ErrorCode == "" || s.State == observe.StateFailed && agentfailure.ValidCode(s.ErrorCode)) &&
		(s.Context == nil || s.Context.ValidOpenCode())
}

func (r *Record) foldOpenCodeRuntime(o *Observed, ob observe.Observation, rule Fold) bool {
	s := &openCodeRuntime{
		Session: ob.SessionID, PID: ob.PID, Sample: ob.OpenCodeSample, Route: ob.OpenCodeRouteVerified, Home: ob.OpenCodeRouteHome, Directory: ob.OpenCodeDirectory, At: ob.AgentTS, ReadAt: ob.ReadAt,
		Model: ob.Model, ModelSource: ob.Source, Effort: ob.Effort, Version: ob.Version,
		State: ob.State, ErrorCode: ob.ErrorCode, Context: ob.Context,
	}
	if !s.valid() {
		return false
	}
	if prev := o.OpenCodeRuntime; prev != nil {
		if s.PID == prev.PID && s.Sample <= prev.Sample || s.PID != prev.PID && !s.At.After(prev.At) {
			return false
		}
	}
	o.OpenCodeRuntime = s
	r.publishOpenCodeRuntime(o, rule.Errors)
	return true
}

func (r *Record) publishOpenCodeRuntime(o *Observed, mapping *agentprofile.ErrorObservation) {
	s := o.OpenCodeRuntime
	if s == nil || r.OpenCodeUnsupported || r.Current == nil ||
		r.Current.Generation != o.Generation || r.Current.ID != s.Session {
		return
	}
	value := func(v, source string) *ObservedValue {
		if v == "" {
			return nil
		}
		return &ObservedValue{Value: v, Source: source, At: s.At, ReadAt: s.ReadAt, Session: s.Session}
	}
	o.Model = value(s.Model, sourceOpenCode+"_"+s.ModelSource)
	o.Effort = value(s.Effort, sourceOpenCode)
	o.Version = value(s.Version, sourceOpenCode)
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
	o.Model, o.Effort, o.Version = nil, nil, nil
	o.State, o.Context = nil, nil
}
