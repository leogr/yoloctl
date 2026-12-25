package agentsession

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
)

// Observation of the current launch. Every value here is agent-reported:
// a sandbox process can write any line into its generation directory, so a
// report decides only display, the resume outcome label and, for a profile
// that declares session.resume_carry, the effort (an allowlisted value) and
// model (a plain id, never an option) appended to the next resume of the
// conversation that reported them (see Carried). A hostile writer can at most
// make the user choose --agent-session=new or have that conversation resume with
// another allowed effort or model.

// ReadCurrentReports reads a box's unread reports of generation gen for
// read-only views. The controller sets it; elsewhere it is nil and views show
// only the persisted evidence.
var ReadCurrentReports func(ctx context.Context, box string, gen uint64, cur observe.Cursor) (observe.Result, error)

// Fold is the profile's rule for which reports name the conversation. Every
// fold of a record (the persisted one before a start, the live one of an
// attach and a view's read-only one) uses its profile's rule; the zero value
// is the default: only a main-session start names it.
type Fold struct {
	// StatusLineIdentity: a main-session status line naming a valid
	// conversation also learns and sets it (session.observe.identity:
	// statusline). It never verifies a resume; another conversation is a
	// mismatch.
	StatusLineIdentity bool
	PiSavedIdentity    bool
	// ModelMeaning: the agent's reports say which model a requested name
	// stands for (Claude; see learnMeaning).
	ModelMeaning  bool
	Errors        *agentprofile.ErrorObservation
	HolderFailure *agentprofile.ErrorObservation
}

// FoldFor is profile's fold rule.
func FoldFor(profile *agentprofile.Profile) Fold {
	if profile == nil {
		return Fold{}
	}
	rule := Fold{
		StatusLineIdentity: profile.Session != nil && profile.Session.StatusLineIdentity(),
		PiSavedIdentity:    agentprofile.BuiltinRecipeAdapter(profile.Adapter) == agentprofile.RecipeHolderExtension,
		ModelMeaning:       agentprofile.ModelAdapterFor(profile.Adapter) == agentprofile.ModelClaude,
		HolderFailure:      profile.HolderFailure,
	}
	if profile.Session != nil && profile.Session.Observe != nil {
		rule.Errors = profile.Session.Observe.Errors
	}
	return rule
}

// viewFold is what a read-time fold adds to a view.
type viewFold struct {
	// live is "current" after a successful read, or "unavailable: why";
	// empty when no read was attempted (no reader, or nothing observable).
	live string
	// pendingOutcome is an outcome the unfolded reports would decide; the
	// view shows it beside the persisted one and never decides it.
	pendingOutcome string
	// pendingDivergence marks a divergence seen only at view time.
	pendingDivergence bool
}

// foldForView applies the current launch's unread reports to this freshly
// loaded record, which a view never saves: show, list and session see what
// the running agent reported without writes or locks, under the same rules
// and the persisted high-water mark. Values keep the agent's event time;
// read_at is this read's sampling time. The persisted outcome stands: a
// report that would change it is returned as pending, and a divergence seen
// only now is marked pending. The next start's persisted fold decides both.
func (r *Record) foldForView(ctx context.Context, box string, rule Fold) viewFold {
	if ReadCurrentReports == nil || r.Launch == nil || !r.Observable(r.Launch.Generation) {
		return viewFold{}
	}
	gen := r.Launch.Generation
	res, err := ReadCurrentReports(ctx, box, gen, r.ObservationCursor(gen))
	if err != nil {
		return viewFold{live: "unavailable: " + err.Error()}
	}
	var persisted *Resume
	if r.Resume != nil {
		saved := *r.Resume
		persisted = &saved
	}
	diverged := r.Divergence() != nil
	r.Apply(res, rule)
	r.SettleResume()
	fold := viewFold{live: "current", pendingDivergence: !diverged && r.Divergence() != nil}
	if persisted != nil && r.Resume.Outcome != persisted.Outcome {
		fold.pendingOutcome = r.Resume.Outcome
		*r.Resume = *persisted
	}
	return fold
}

// BeginObservation starts the record's observation of launch generation gen
// with the health its preparation reached (no-report once the directory is
// ready, unsupported or unavailable otherwise). Values of an earlier
// generation are never carried into a new launch, except what the requested
// model name means and the last switch's target: a resume continues with
// both, while a new conversation's Allocate already dropped them.
func (r *Record) BeginObservation(gen uint64, health observe.Health, detail string) {
	next := &Observed{Generation: gen, Health: string(health), Detail: detail}
	if o := r.Observed; o != nil {
		next.RequestMeaning, next.SwitchedTo = o.RequestMeaning, o.SwitchedTo
	}
	r.Observed = next
}

// learnMeaning keeps the full ID that the requested model name stands for:
// the model of the start that yoloctl requested, or the target of an accepted
// switch that asked for that same name. The ID must contain the name, without
// an ending such as "[1m]": opusplan stands for two models and learns none. A
// switch the agent made by itself ("auto") is a target and teaches nothing.
func (r *Record) learnMeaning(o *Observed, ob observe.Observation) bool {
	if !observe.ValidModel(ob.Model) {
		return false
	}
	meaning, target := o.RequestMeaning, o.SwitchedTo
	name, id := "", ""
	if r.Origin != nil {
		name, id = r.Origin.Request.Model, r.Origin.ID
	}
	family := name
	if i := strings.LastIndex(name, "["); i > 0 && strings.HasSuffix(name, "]") {
		family = name[:i]
	}
	named := name != "" && strings.Contains(ob.Model, family)
	switch {
	case ob.Event == "SessionStart":
		if ob.Source == "startup" && ob.SessionID == id && named {
			meaning = ob.Model
		}
	case slices.Contains([]string{"command", "picker", "sdk", "auto"}, ob.Source):
		target = ob.Model
		if ob.Source != "auto" && ob.RequestedModel == name && named {
			meaning = ob.Model
		}
	}
	if meaning == o.RequestMeaning && target == o.SwitchedTo {
		return false
	}
	o.RequestMeaning, o.SwitchedTo = meaning, target
	return true
}

// switchedFrom gives the requested name and the model it means while the
// reported model is the last switch's target. Only then does the report say
// that the model was changed, and not just how the agent names it.
func (r *Record) switchedFrom() (name, meaning string) {
	o := r.Observed
	if r.Origin == nil || o == nil || o.Model == nil || o.RequestMeaning == "" || o.Model.Value != o.SwitchedTo {
		return "", ""
	}
	return r.Origin.Request.Model, o.RequestMeaning
}

// ObservationCursor is where the next read of generation gen starts.
func (r *Record) ObservationCursor(gen uint64) observe.Cursor {
	var cur observe.Cursor
	if o := r.Observed; o != nil && o.Generation == gen && len(o.Cursor) > 0 && cur.UnmarshalText(o.Cursor) == nil && cur.Generation == gen {
		return cur
	}
	return observe.Cursor{Generation: gen}
}

// Observable reports whether generation gen's directory can hold reports:
// a launch whose preparation found the container unsupported or the root
// unavailable has none to read.
func (r *Record) Observable(gen uint64) bool {
	if r.Launch != nil && r.Launch.State == StateAllocated && r.Launch.Generation == gen {
		return false
	}
	o := r.Observed
	return o == nil || o.Generation != gen || (o.Health != string(observe.HealthUnsupported) && o.Health != string(observe.HealthUnavailable))
}

// Apply folds one read of the current launch's reports into the record and
// reports whether the record changed.
//
//   - Only the current launch's generation counts; reports of any other
//     generation never promote or change it.
//   - Subagent-tagged lines are kept out of identity, outcome, model and
//     effort: their session ID can name a later conversation.
//   - Lines at or before the highest one already applied are ignored, so a
//     reread or a rewritten file never re-stamps or changes applied values.
//   - The resume outcome is decided once per generation, by the first main
//     SessionStart naming a conversation: resumed only for source resume with
//     the requested ID, mismatch otherwise. A later report never changes it.
//   - Every main SessionStart naming a conversation with a source other than
//     compact sets Current, the last observed conversation that the next
//     resume requests; the same conversation again only refreshes its times
//     and generation. A learn launch's first one also becomes the assigned
//     conversation (learned).
//   - Separately, the first main report of a conversation other than the
//     assigned one is kept as the generation's divergence, even if a later
//     report returns to the assigned one. It is evidence of a switch shown
//     to the user; it refuses nothing.
//   - Model and effort change only when a report carries them; an absent
//     field leaves the value unknown or as last reported in this generation.
//     Hooks report the model on a startup SessionStart or a PostModelSwitch
//     and the effort on a Stop; every status line reports model, effort,
//     version and context. A query of the agent's own server reports model
//     and effort and may carry its version, and context also comes from
//     query and PostModelRequest lines; a query applies only while its
//     thread is the conversation. Status lines never change conversation
//     identity or the resume outcome, unless rule.StatusLineIdentity:
//     then a status line naming a valid conversation names it as a start
//     would (learned, Current and divergence, with source statusline). It
//     never verifies a resume: showing the requested conversation does not
//     prove that its history was restored, so only another conversation
//     decides the outcome, as a mismatch. The same conversation again in
//     the same generation changes nothing; in a later one it only refreshes
//     Current's times and generation.
//   - Health keeps the worst read of the generation and never changes the
//     outcome.
func (r *Record) Apply(res observe.Result, rule Fold) bool {
	return r.apply(res, rule, nil)
}

// StartupObservation folds the launch's sampled reports on a private record.
// The report that decides a resume can differ from the final Current.
type StartupObservation struct {
	SelectionReported bool
	Resume            *Resume
	Deciding          Current
	Current           *Current
}

func (r *Record) StartupObservation(res observe.Result, rule Fold) StartupObservation {
	var result StartupObservation
	if r.Launch == nil || res.Cursor.Generation != r.Launch.Generation {
		return result
	}
	view := *r
	launch := *r.Launch
	view.Launch = &launch
	if r.Current != nil {
		current := *r.Current
		view.Current = &current
	}
	if r.Resume != nil && r.Resume.Generation == launch.Generation {
		resume := *r.Resume
		view.Resume = &resume
	} else {
		view.Resume = nil
	}
	if r.Observed != nil {
		observed := *r.Observed
		observed.OpenCodePrompts = maps.Clone(observed.OpenCodePrompts)
		observed.DeferredPrompts = maps.Clone(observed.DeferredPrompts)
		if observed.State != nil {
			state := *observed.State
			observed.State = &state
		}
		view.Observed = &observed
	}
	view.apply(res, rule, &result.Deciding)
	view.SettleResume()
	result.Resume = view.Resume
	result.SelectionReported = view.Observed.CompleteSelection() && view.Observed.Generation == launch.Generation
	if view.Current != nil && view.Current.Generation == launch.Generation {
		result.Current = view.Current
	}
	return result
}

func (r *Record) apply(res observe.Result, rule Fold, deciding *Current) bool {
	if r.Launch == nil || res.Cursor.Generation != r.Launch.Generation {
		return false
	}
	gen := r.Launch.Generation
	changed := false
	o := r.Observed
	if o == nil || o.Generation != gen {
		r.BeginObservation(gen, observe.HealthNoReport, "")
		o, changed = r.Observed, true
	}
	o.brought = broughtGroups{}
	applied := observe.Cursor{Generation: gen}
	if len(o.Applied) > 0 {
		var c observe.Cursor
		if c.UnmarshalText(o.Applied) == nil && c.Generation == gen {
			applied = c
		}
	}
	high := applied
	for _, ob := range res.Observations {
		if ob.Generation != gen || !after(ob, applied) {
			continue
		}
		if after(ob, high) {
			high = observe.Cursor{Generation: gen, K: ob.K, Offset: ob.Offset}
		}
		if ob.Subagent {
			continue
		}
		learnsOrigin := r.Assigned == nil && r.Launch.Kind == KindLearn && r.Launch.Request != nil
		pending := deciding != nil && r.Resume != nil && r.Resume.Outcome == OutcomeUnverified
		if ob.Event == observe.OpenCodeCompacted || ob.Event == "SessionStart" && ob.Source == "compact" {
			changed = r.applyCompaction(o, ob) || changed
		}
		switch {
		case r.IDFormat == agentprofile.SessionIDFormatOpenCode && ob.Event == observe.OpenCodeDeleted:
			if r.Origin != nil && r.Origin.ID == ob.SessionID {
				r.Origin, changed = nil, true
			}
		case r.IDFormat == agentprofile.SessionIDFormatOpenCode && ob.Event == observe.OpenCodeRuntime:
			changed = r.foldOpenCodeRuntime(o, ob, rule) || changed
		case r.IDFormat == agentprofile.SessionIDFormatOpenCode:
			changed = r.foldOpenCodePrompt(o, ob, rule) || changed
		case ob.Event != observe.OpenCodeRuntime && !observe.IsOpenCodePromptEvent(ob.Event):
			changed = r.applyLine(o, ob, rule) || changed
		}
		if learnsOrigin && r.Assigned != nil && r.Assigned.Source == AssignedLearned && r.IDFormat != agentprofile.SessionIDFormatOpenCode && ob.Source != "resume" && (!rule.PiSavedIdentity || ob.PiFresh) {
			r.Origin = &Origin{ID: r.Assigned.ID, Generation: gen, Request: *r.Launch.Request}
			changed = true
		}
		if r.IDFormat != agentprofile.SessionIDFormatOpenCode {
			changed = r.rememberSelection() || changed
		}
		if pending && r.Resume.Outcome != OutcomeUnverified {
			*deciding = Current{ID: o.ID, Source: o.Source, At: o.At, ReadAt: o.ReadAt, Generation: gen}
		}
	}
	if !res.Whole {
		o.brought = broughtGroups{}
	}
	if high != applied {
		o.Applied, _ = high.MarshalText()
		changed = true
	}
	if h := string(observe.Worse(observe.Health(o.Health), res.Health)); h != o.Health {
		o.Health, changed = h, true
	}
	if cursor, _ := res.Cursor.MarshalText(); string(cursor) != string(o.Cursor) {
		o.Cursor, changed = cursor, true
	}
	return changed
}

func (r *Record) applyCompaction(o *Observed, ob observe.Observation) bool {
	if ob.Event == observe.OpenCodeCompacted {
		if r.IDFormat != agentprofile.SessionIDFormatOpenCode || o.OpenCodeRuntime == nil ||
			!o.OpenCodeRuntime.Route || o.OpenCodeRuntime.Session != ob.SessionID {
			return false
		}
	} else if r.Current == nil || r.Current.Generation != o.Generation || r.Current.ID != ob.SessionID {
		return false
	}
	c := ObservedCompaction{Session: ob.SessionID, At: ob.AgentTS, Manual: ob.OpenCodeCompactionManual}
	if ob.OpenCodeCompactionStarted != 0 {
		c.StartedAt = time.UnixMilli(int64(ob.OpenCodeCompactionStarted)).UTC()
	}
	if !c.valid(r.IDFormat) || o.Compaction != nil && !c.At.After(o.Compaction.At) {
		return false
	}
	o.Compaction = &c
	return true
}

// Divergence reports the current launch's recorded divergence: the agent
// named another conversation than the assigned one at some point of this
// launch. Views show it as a switch. A new launch, or retiring the
// conversation, clears it; a report returning to the assigned ID never does.
func (r *Record) Divergence() *Divergence {
	if o := r.Observed; o != nil && r.Launch != nil && o.Generation == r.Launch.Generation {
		return o.Diverged
	}
	return nil
}

// currentConversation is the conversation folded so far: the current one,
// else the assigned one, else none.
func (r *Record) currentConversation() string {
	switch {
	case r.Current != nil:
		return r.Current.ID
	case r.Assigned != nil:
		return r.Assigned.ID
	}
	return ""
}

func after(ob observe.Observation, c observe.Cursor) bool {
	return ob.K > c.K || (ob.K == c.K && ob.Offset > c.Offset)
}

// applySelection decides both fields together, including clearing a stale
// selection on a foreground change or a partial switch report. The later
// query's arrival time is not its observation time.
func applySelection(o *Observed, ob observe.Observation, source, session, current string, switched bool) bool {
	fullRead := ob.SelectionRead || (ob.Event == observe.StatusLine || ob.Event == observe.Query) && ob.Model != "" && ob.Effort != ""
	// Older status lines may supply just one field. An explicit contradiction
	// of the same foreground withdraws the pair without filling either half.
	contradicts := ob.Event == observe.StatusLine && !fullRead && o.CompleteSelection() && session == current && session == o.Model.Session &&
		(ob.Model != "" && ob.Model != o.Model.Value || ob.Effort != "" && ob.Effort != o.Effort.Value || ob.ModelProvider != "" && ob.ModelProvider != o.Model.Provider)
	invalidates := switched || ob.Event == "PostModelSwitch" || ob.Event == "SessionEnd" || contradicts
	if !fullRead && !invalidates {
		return false
	}
	last := o.SelectionAt
	if last.IsZero() && o.CompleteSelection() {
		last = o.Model.At
	}
	if !switched && ob.AgentTS.Before(last) {
		return false
	}
	if !switched && session != "" && current != "" && session != current {
		if ob.Event == observe.StatusLine && fullRead {
			o.Model, o.Effort, o.SelectionAt, o.SelectionConflict = nil, nil, ob.AgentTS, false
			return true
		}
		return false
	}
	if ob.Event == "SessionEnd" {
		if session == current && !ob.AgentTS.Before(o.SelectionEndedAt) {
			o.SelectionEndedAt = ob.AgentTS
			return true
		}
		return false
	}
	if !switched && !o.SelectionEndedAt.IsZero() && !ob.AgentTS.After(o.SelectionEndedAt) {
		return false
	}
	o.SelectionEndedAt = time.Time{}
	complete := fullRead && observe.ValidModel(ob.Model) && observe.ValidEffortResult(ob.Effort, ob.EffortKind) &&
		(session == current || current == "" || session == "" && ob.SelectionRead && ob.Event == observe.StatusLine)
	if !switched && o.SelectionAt.Equal(ob.AgentTS) && o.SelectionConflict {
		return false
	}
	if complete && !switched && last.Equal(ob.AgentTS) && o.CompleteSelection() {
		sameEffort := o.Effort.Value == ob.Effort && o.Effort.Kind == ob.EffortKind ||
			o.Effort.Kind == effortList && ob.Effort == "" && ob.EffortKind == observe.EffortDefault
		if o.Model.Value == ob.Model && o.Model.Provider == ob.ModelProvider && sameEffort && o.Model.Session == session {
			return false
		}
		o.Model, o.Effort, o.SelectionConflict = nil, nil, true
		return true
	}
	o.SelectionAt, o.SelectionConflict = ob.AgentTS, false
	if !complete {
		o.Model, o.Effort = nil, nil
		return true
	}
	o.Model = &ObservedValue{Value: ob.Model, Name: ob.ModelName, Provider: ob.ModelProvider, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: session}
	o.Effort = &ObservedValue{Value: ob.Effort, Kind: ob.EffortKind, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: session}
	o.brought.selection = ob.Event == observe.StatusLine
	return true
}

// applyLine applies one main-session report of the current generation.
func (r *Record) applyLine(o *Observed, ob observe.Observation, rule Fold) bool {
	if (ob.Event == observe.Query || ob.Event == observe.PlanLine) && (ob.SessionID == "" || ob.SessionID != r.currentConversation()) {
		// A read of another thread (a switch since, or before it was
		// folded) is not this conversation's evidence.
		return false
	}
	changed := false
	source := SourceHook
	switch ob.Event {
	case observe.StatusLine:
		source = SourceStatusLine
	case observe.Query, observe.PlanLine, observe.CodexTurnFinal:
		source = SourceQuery
	}
	session := ""
	if agentprofile.ValidSessionID(r.IDFormat, ob.SessionID) {
		session = ob.SessionID
	}
	value := func(v string) *ObservedValue {
		return &ObservedValue{Value: v, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt, Session: session}
	}
	previousConversation := r.currentConversation()
	switch ob.Event {
	case "SessionStart":
		// Pi uses startup even when its native selector opened a transcript.
		// Later saved selections change the current ID independently.
		settlesResume := !rule.PiSavedIdentity || ob.Source == "startup"
		if rule.PiSavedIdentity && settlesResume && r.Launch.Kind == KindResume &&
			r.Resume != nil && r.Resume.Generation == o.Generation && ob.SessionID == r.Resume.Requested {
			ob.Source = "resume"
		}
		if ob.SessionID != "" {
			o.ID, o.Source, o.At, o.ReadAt = ob.SessionID, ob.Source, ob.AgentTS, ob.ReadAt
			changed = true
			if r.Assigned == nil && r.Launch.Kind == KindLearn {
				r.Assigned = &Assigned{ID: ob.SessionID, At: ob.AgentTS, Source: AssignedLearned}
			}
			if CurrentSource(ob.Source) {
				if c := r.Current; c != nil && c.ID == ob.SessionID {
					c.At, c.ReadAt, c.Generation = ob.AgentTS, ob.ReadAt, o.Generation
				} else {
					r.Current = &Current{ID: ob.SessionID, Source: ob.Source, At: ob.AgentTS, ReadAt: ob.ReadAt, Generation: o.Generation}
				}
			}
			if r.Assigned != nil && ob.SessionID != r.Assigned.ID && o.Diverged == nil {
				o.Diverged = &Divergence{ID: ob.SessionID, Source: ob.Source, At: ob.AgentTS, ReadAt: ob.ReadAt}
			}
			if s := r.Resume; settlesResume && s != nil && s.Generation == o.Generation && s.Outcome == OutcomeUnverified {
				if ob.Source == "resume" && ob.SessionID == s.Requested {
					s.Outcome = OutcomeResumed
					s.Detail = fmt.Sprintf("the agent reported resuming %s at %s", ob.SessionID, ob.AgentTS.UTC().Format("2006-01-02T15:04:05Z"))
				} else {
					s.Outcome = OutcomeMismatch
					s.Detail = fmt.Sprintf("the agent reported a %s start of conversation %s instead of %s", sourceOr(ob.Source), ob.SessionID, s.Requested)
				}
			}
		}
	case observe.Query:
		if ob.Version != "" && (o.Version == nil || !ob.AgentTS.Before(o.Version.At)) {
			o.Version, changed = value(ob.Version), true
		}
	case observe.StatusLine:
		if rule.StatusLineIdentity && ValidID(ob.SessionID) {
			changed = r.statusLineIdentity(o, ob) || changed
		}
		if ob.Version != "" && (o.Version == nil || !ob.AgentTS.Before(o.Version.At)) {
			o.Version, changed = value(ob.Version), true
		}
	}
	foreground := r.currentConversation()
	switched := previousConversation != foreground
	if rule.PiSavedIdentity && session != "" {
		// Pi selects a foreground before that session has a saved file.
		// Its extension reports that foreground without changing the saved
		// resume target; carry and origin still use the saved identity.
		if o.Model != nil && ob.Event == observe.StatusLine && !ob.AgentTS.Before(o.SelectionAt) && o.Model.Session != session {
			switched = true
		}
		// Saving the foreground already reported by the picker changes the
		// resume target, but does not change the active selection.
		if switched && ob.Event == "SessionStart" && foreground == session && o.CompleteSelection() &&
			o.Model.Session == session && o.SelectionEndedAt.IsZero() {
			switched = false
		}
		if ob.Event == observe.StatusLine || ob.Event == "SessionEnd" && o.Model != nil && o.Model.Session == session || ob.Event == observe.PiSettled {
			foreground = session
		}
	}
	accepted := applySelection(o, ob, source, session, foreground, switched)
	if rule.ModelMeaning && (ob.Event == "SessionStart" || ob.Event == "PostModelSwitch" && accepted && session != "" && session == foreground) {
		changed = r.learnMeaning(o, ob) || changed
	}
	if accepted {
		// An accepted invalidation also rules out carrying the old pair
		// into a resume of this conversation. An end alone leaves it intact.
		if ob.Event != "SessionEnd" && !o.CompleteSelection() && r.Selection != nil && r.Selection.ID == foreground {
			r.Selection = nil
		}
		changed = true
	}
	if switched {
		o.LastTurn, o.Context, o.Session = nil, nil, nil
	}
	if ob.Event == observe.PiSettled && rule.PiSavedIdentity && session != "" {
		if ob.TurnModel != "" && (o.LastTurn == nil || !ob.AgentTS.Before(o.LastTurn.At)) {
			o.LastTurn = value(ob.TurnModel)
			o.LastTurn.Provider = ob.TurnProvider
			changed = true
		}
	}
	if rule.Errors != nil && previousConversation != r.currentConversation() {
		o.resetPrompt()
		if o.State != nil && (o.State.Category != "" || o.State.ErrorCode != "") {
			o.State = nil
		}
	}
	if session != "" && foreground != "" && session != foreground {
		ob.Context, ob.Session = nil, nil // of a conversation left before
	}
	changed = applyReportGroups(o, ob, source, session) || changed
	switch {
	case ob.Event == observe.PiSettled:
		if rule.PiSavedIdentity && session != "" && (o.State == nil || !ob.AgentTS.Before(o.State.At)) {
			category := rule.HolderFailure.Category(agentprofile.PiHolderFailureSource, ob.ErrorCode, "")
			o.State = &ObservedState{Kind: ob.State, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt, Category: category}
			changed = true
		}
	case rule.Errors != nil && rule.Errors.Source == agentprofile.CodexFailedTurnSource &&
		ob.State != "" && (o.PromptID != "" || ob.Event == observe.CodexTurnFinal ||
		ob.Event == "UserPromptSubmit" && ob.PromptID != ""):
		changed = r.applyCodexTurn(o, ob, source) || changed
	case ob.Event == observe.CodexTurnFinal || ob.Event == observe.Query && ob.PromptID != "":
		// Only a profile declaring this source consumes Codex turn state.
	case ob.Event == "PostModelRequest" && ob.State == observe.StateWorking:
		// A completed model request only clears a failed one of this
		// conversation: Codex, the only writer of these lines, retries a
		// failed request itself. An async completion landing after a Stop or
		// a wait changes nothing.
		if o.State != nil && o.State.Kind == observe.StateFailed && ob.SessionID != "" && ob.SessionID == r.currentConversation() {
			o.State, changed = &ObservedState{Kind: ob.State, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}, true
		}
	case ob.State != "":
		changed = r.applyReportedState(o, ob, rule, source) || changed
	case (ob.Event == observe.StatusLine || ob.Event == observe.Query) && o.State != nil && observe.Waiting(o.State.Kind):
		// The agent is running again: Claude's status line hides while a
		// prompt is open and runs on the next assistant message.
		o.State, changed = &ObservedState{Kind: observe.StateWorking, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}, true
	}
	return o.classifyPromptFailure(rule.Errors) || changed
}

func applyReportGroups(o *Observed, ob observe.Observation, source, session string) bool {
	changed := false
	// Each group is replaced whole, only by a report that carries it and was
	// observed no earlier than the stored one (a delayed older report never
	// replaces a newer reading; equal times follow the file order): a report
	// without plan fields keeps the plan and the time it was observed.
	if p := ob.Plan; p != nil && (o.Plan == nil || !ob.AgentTS.Before(o.Plan.At)) {
		plan := &ObservedPlan{Name: p.Name, ResetCredits: p.ResetCredits, Source: source, Session: session, At: ob.AgentTS, ReadAt: ob.ReadAt}
		if p.UsageBlocked {
			plan.UsageAllowed = new(bool)
		}
		if c := p.Credits; c != nil {
			plan.Credits = &ObservedCredits{Unlimited: c.Unlimited, Balance: c.Balance}
		}
		for _, w := range p.Windows {
			plan.Windows = append(plan.Windows, ObservedWindow{Name: w.Name, Used: w.Used, ResetsAt: w.ResetsAt})
		}
		o.Plan, changed = plan, true
	}
	if s := ob.Session; s != nil && (o.Session == nil || !ob.AgentTS.Before(o.Session.At)) {
		o.Session = &ObservedSession{CostUSD: s.CostUSD, CostEstimate: s.CostEstimate, LinesAdded: s.LinesAdded,
			LinesRemoved: s.LinesRemoved, CacheWarm: s.CacheWarm, CacheExpires: s.CacheExpires,
			Source: source, Session: session, At: ob.AgentTS, ReadAt: ob.ReadAt}
		o.brought.session, changed = ob.Event == observe.StatusLine, true
	}
	if c := ob.Context; c != nil && (o.Context == nil || !ob.AgentTS.Before(o.Context.At)) {
		o.Context = &ObservedContext{Size: c.Size, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}
		if c.Percent >= 0 {
			percent := c.Percent
			o.Context.Percent = &percent
		}
		if c.Used >= 0 {
			used := c.Used
			o.Context.Used = &used
		}
		o.brought.context, changed = ob.Event == observe.StatusLine, true
	}
	return changed
}

// statusLineIdentity applies a main-session status line naming conversation
// ob.SessionID, for a profile whose status line names it: as a start report
// it learns a learn launch's conversation, sets Current and records a
// divergence, labelled statusline. Unlike a start it never verifies a
// resume: only another conversation decides it, as a mismatch. A status
// line runs on every state change, so only a new conversation, or a known
// one first seen in a later generation, changes anything.
func (r *Record) statusLineIdentity(o *Observed, ob observe.Observation) bool {
	id := ob.SessionID
	changed := false
	if o.ID != id {
		o.ID, o.Source, o.At, o.ReadAt = id, SourceStatusLine, ob.AgentTS, ob.ReadAt
		changed = true
	}
	if r.Assigned == nil && r.Launch.Kind == KindLearn {
		r.Assigned = &Assigned{ID: id, At: ob.AgentTS, Source: AssignedLearned}
		changed = true
	}
	switch c := r.Current; {
	case c == nil || c.ID != id:
		r.Current = &Current{ID: id, Source: SourceStatusLine, At: ob.AgentTS, ReadAt: ob.ReadAt, Generation: o.Generation}
		changed = true
	case c.Generation != o.Generation:
		c.At, c.ReadAt, c.Generation = ob.AgentTS, ob.ReadAt, o.Generation
		changed = true
	}
	if r.Assigned != nil && id != r.Assigned.ID && o.Diverged == nil {
		o.Diverged = &Divergence{ID: id, Source: SourceStatusLine, At: ob.AgentTS, ReadAt: ob.ReadAt}
		changed = true
	}
	// Another conversation is evidence that the requested one is not the
	// active one (a refused ID or a later switch alike); the requested one
	// proves only the selection, so it leaves the outcome unverified.
	if s := r.Resume; s != nil && s.Generation == o.Generation && s.Outcome == OutcomeUnverified && id != s.Requested {
		s.Outcome = OutcomeMismatch
		s.Detail = fmt.Sprintf("the agent's status line reported conversation %s active instead of the requested %s", id, s.Requested)
		changed = true
	}
	return changed
}

func sourceOr(source string) string {
	if source == "" {
		return "unlabelled"
	}
	return source
}
