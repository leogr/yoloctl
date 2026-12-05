package agentsession

import (
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

// The asynchronous hooks can append an outcome or a notification before the
// submit hook. Keep a small set of unmatched reports so lost submit lines or
// repeated new IDs from an agent cannot grow its durable record indefinitely.
const maxDeferredPrompts = 16

type deferredPromptState struct {
	State ObservedState `yaml:"state"`
	Final bool          `yaml:"final,omitempty"`
}

func (r *Record) applyReportedState(o *Observed, ob observe.Observation, rule Fold, source string) bool {
	state := ObservedState{Kind: ob.State, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}
	if rule.Errors == nil || rule.Errors.Source != agentprofile.StopFailureSource {
		o.State = &state
		return true
	}
	if ob.SessionID != "" && ob.SessionID != r.currentConversation() {
		return false
	}
	if ob.PromptID != "" {
		if ob.Event == "UserPromptSubmit" {
			return o.startPrompt(ob.PromptID, state)
		}
		if ob.Event == "StopFailure" {
			state.ErrorCode = ob.ErrorCode
		}
		report := deferredPromptState{State: state, Final: ob.Event != "Notification"}
		changed := o.foldPromptReport(ob.PromptID, report)
		// A notification can name a prompt even if the submit did not.
		// Until a tracked prompt starts, keep that wait visible as before.
		if !report.Final && o.PromptID == "" && (o.State == nil || !state.At.Before(o.State.At)) {
			o.State = &state
			return true
		}
		return changed
	}

	// Legacy reports can still show waits. Once an identified prompt starts,
	// an unscoped final or a reminder after a failure cannot replace its result.
	if o.PromptID != "" {
		switch ob.Event {
		case "Stop", "StopFailure":
			return false
		case "Notification":
			if o.State != nil && o.State.Kind == observe.StateFailed {
				return false
			}
		}
	}
	if o.State != nil && state.At.Before(o.State.At) {
		return false
	}
	if ob.Event == "UserPromptSubmit" && ob.SessionID != "" {
		o.resetPrompt()
	}
	o.State = &state
	return true
}

// applyCodexTurn folds one state for a tracked turn. A model attempt can
// update context but cannot settle the turn. Other observations may show
// live waits until the exact final arrives.
func (r *Record) applyCodexTurn(o *Observed, ob observe.Observation, source string) bool {
	state := ObservedState{Kind: ob.State, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}
	if ob.SessionID != "" && ob.SessionID != r.currentConversation() || state.At.Before(o.PromptStartedAt) {
		return false
	}
	switch ob.Event {
	case "UserPromptSubmit":
		if ob.SessionID == "" {
			return false
		}
		return o.startPrompt(ob.PromptID, state)
	case observe.CodexTurnFinal:
		if ob.SessionID == "" || ob.PromptID == "" || ob.PromptID != o.PromptID {
			return false
		}
		state.ErrorCode = ob.ErrorCode
		return o.foldPromptReport(ob.PromptID, deferredPromptState{State: state, Final: true})
	case "PostModelRequest":
		return false
	case observe.Query:
		if ob.PromptID != o.PromptID {
			return false
		}
	}
	if !o.PromptFinalAt.IsZero() || ob.PromptID != "" && ob.PromptID != o.PromptID ||
		o.State != nil && state.At.Before(o.State.At) {
		return false
	}
	o.State = &state
	return true
}

// classifyPromptFailure uses the version evidence available after the report
// has been folded. Deferred finals keep the code until their submit arrives.
func (o *Observed) classifyPromptFailure(mapping *agentprofile.ErrorObservation) bool {
	state := o.State
	if mapping == nil || state == nil || state.ErrorCode == "" {
		return false
	}
	version := ""
	if o.Version != nil {
		version = o.Version.Value
	}
	source := agentprofile.StopFailureSource
	switch state.Source {
	case SourceQuery:
		source = agentprofile.CodexFailedTurnSource
	case sourceOpenCode:
		source = agentprofile.OpenCodeRootFailureSource
	}
	category := mapping.Category(source, state.ErrorCode, version)
	if state.Category == category {
		return false
	}
	state.Category = category
	return true
}

func (o *Observed) resetPrompt() {
	o.PromptID = ""
	o.PromptStartedAt = time.Time{}
	o.PromptFinalAt = time.Time{}
	o.DeferredPrompts = nil
}

func (o *Observed) startPrompt(id string, state ObservedState) bool {
	if id == o.PromptID || state.At.Before(o.PromptStartedAt) {
		return false
	}
	o.PromptID, o.PromptStartedAt = id, state.At
	o.PromptFinalAt = time.Time{}
	o.State = &state

	pending, found := o.DeferredPrompts[id]
	delete(o.DeferredPrompts, id)
	for key, report := range o.DeferredPrompts {
		if report.State.At.Before(state.At) {
			delete(o.DeferredPrompts, key)
		}
	}
	if found {
		o.foldPromptReport(id, pending)
	}
	return true
}

func (o *Observed) foldPromptReport(id string, report deferredPromptState) bool {
	state := report.State
	if state.At.Before(o.PromptStartedAt) {
		return false
	}
	if id != o.PromptID {
		return o.deferPromptReport(id, report)
	}
	if report.Final {
		if state.At.Before(o.PromptFinalAt) {
			return false
		}
		o.PromptFinalAt = state.At
	} else if o.State != nil && (o.State.Kind == observe.StateFailed || state.At.Before(o.State.At)) {
		return false
	}
	o.State = &state
	return true
}

func (o *Observed) deferPromptReport(id string, report deferredPromptState) bool {
	if previous, ok := o.DeferredPrompts[id]; ok {
		// A final outcome takes precedence over notifications for that prompt.
		if (previous.Final && !report.Final) ||
			(previous.Final == report.Final && report.State.At.Before(previous.State.At)) {
			return false
		}
	} else if len(o.DeferredPrompts) >= maxDeferredPrompts {
		oldest := ""
		for prompt, pending := range o.DeferredPrompts {
			at := o.DeferredPrompts[oldest].State.At
			if oldest == "" || pending.State.At.Before(at) || (pending.State.At.Equal(at) && prompt < oldest) {
				oldest = prompt
			}
		}
		if report.State.At.Before(o.DeferredPrompts[oldest].State.At) {
			return false
		}
		delete(o.DeferredPrompts, oldest)
	}
	if o.DeferredPrompts == nil {
		o.DeferredPrompts = make(map[string]deferredPromptState)
	}
	o.DeferredPrompts[id] = report
	return true
}

func (o *Observed) validPromptState(format string) bool {
	if o.PromptID != "" && !agentprofile.ValidPromptID(format, o.PromptID) || len(o.DeferredPrompts) > maxDeferredPrompts {
		return false
	}
	for id, report := range o.DeferredPrompts {
		if !agentprofile.ValidPromptID(format, id) || !report.State.valid() {
			return false
		}
	}
	return true
}
