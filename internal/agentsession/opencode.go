package agentsession

import (
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

type openCodePrompt struct {
	Session string    `yaml:"session,omitempty"`
	PID     int       `yaml:"pid"`
	At      time.Time `yaml:"at"`
	Event   string    `yaml:"event"`
}

func (p openCodePrompt) valid(id string) bool {
	const format = agentprofile.SessionIDFormatOpenCode
	return p.PID > 0 && !p.At.IsZero() && observe.IsOpenCodePromptEvent(p.Event) &&
		agentprofile.ValidPromptID(format, id) && (p.Session == "" || agentprofile.ValidSessionID(format, p.Session))
}

func (r *Record) foldOpenCodePrompt(o *Observed, ob observe.Observation, rule Fold) bool {
	p := openCodePrompt{Session: ob.SessionID, PID: ob.PID, At: ob.AgentTS, Event: ob.Event}
	if !p.valid(ob.PromptID) || !p.At.After(o.OpenCodeLastPromptAt) {
		return false
	}
	if previous, ok := o.OpenCodePrompts[ob.PromptID]; ok {
		if previous.PID != p.PID || previous.Session != p.Session || !previous.At.Equal(p.At) ||
			previous.Event == p.Event {
			return false
		}
		first := r.Assigned == nil && o.OpenCodeLastPromptAt.IsZero()
		o.OpenCodeLastPromptAt = p.At
		for id, pending := range o.OpenCodePrompts {
			if !pending.At.After(p.At) {
				delete(o.OpenCodePrompts, id)
			}
		}
		r.OpenCodeUnsupported = p.Session == ""
		if r.OpenCodeUnsupported {
			o.clearOpenCodeValues()
			return true
		}
		if r.Current == nil || r.Current.Generation != o.Generation || r.Current.ID != p.Session {
			o.clearOpenCodeValues()
			ob.Event, ob.Source = "SessionStart", "startup"
			if r.Resume != nil && r.Resume.Requested == p.Session {
				ob.Source = "resume"
			}
			r.applyLine(o, ob, rule)
			if first {
				r.learnOpenCodeOrigin(ob)
			}
		}
		r.publishOpenCodeRuntime(o, rule.Errors)
		return true
	}
	if len(o.OpenCodePrompts) >= maxDeferredPrompts {
		// Prefer recent accepted prompts if a missing counterpart left old
		// evidence behind. An unpaired line never selects a conversation.
		oldest := ob.PromptID
		at := p.At
		for id, pending := range o.OpenCodePrompts {
			if pending.At.Before(at) {
				oldest, at = id, pending.At
			}
		}
		if oldest == ob.PromptID {
			return false
		}
		delete(o.OpenCodePrompts, oldest)
	}
	if o.OpenCodePrompts == nil {
		o.OpenCodePrompts = make(map[string]openCodePrompt)
	}
	o.OpenCodePrompts[ob.PromptID] = p
	return true
}
