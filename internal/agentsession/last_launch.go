package agentsession

import (
	"context"
	"errors"
	"io/fs"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// LastLaunch identifies the last proven holder, independently of saved mode.
// A tracked holder refers to its generation and keeps a fallback sample
// before that generation is replaced. An untracked holder keeps its private
// report selector and sanitized sample without owning a conversation.
type LastLaunch struct {
	BoxID       string                   `yaml:"box_id"`
	Account     string                   `yaml:"account"`
	Provider    string                   `yaml:"provider"`
	Policy      string                   `yaml:"policy"`
	Selector    string                   `yaml:"selector"`
	ContainerID string                   `yaml:"container_id,omitempty"`
	Generation  uint64                   `yaml:"generation,omitempty"`
	At          time.Time                `yaml:"at"`
	Frozen      bool                     `yaml:"frozen,omitempty"`
	Sample      *Observed                `yaml:"sample,omitempty"`
	Inputs      *ModelInputs             `yaml:"inputs,omitempty"`
	Origin      *modelcatalog.Resolution `yaml:"origin,omitempty"`
}

func (l *LastLaunch) matches(boxID, account, provider string) bool {
	return l != nil && boxID != "" && l.BoxID == boxID && l.Account == account && l.Provider == provider
}

func (l *LastLaunch) validate() error {
	if l.BoxID == "" || l.Policy == "" || !session.ValidLaunchPolicy(l.Policy, l.Generation != 0) || !observe.ValidLaunchSelector(l.Selector) || l.At.IsZero() || !observe.StorableTime(l.At) {
		return errors.New("invalid last launch association")
	}
	if l.ContainerID != "" && container.ValidateContainerID(l.ContainerID) != nil {
		return errors.New("invalid last launch container")
	}
	if err := layout.ValidateName("account", l.Account); err != nil {
		return err
	}
	if err := layout.ValidateName("agent-profile", l.Provider); err != nil {
		return err
	}
	if l.Inputs != nil {
		clean := modelInputs(l.Inputs.Model, l.Inputs.Effort, l.Inputs.Provider, l.Inputs.Source)
		if clean == nil || *clean != *l.Inputs {
			return errors.New("invalid last launch inputs")
		}
	}
	if l.Origin != nil && (l.Generation == 0 || l.Sample == nil || !validRequest(*l.Origin)) {
		return errors.New("invalid last launch origin")
	}
	if o := l.Sample; o != nil {
		if o.Generation != l.Generation || o.ID != "" || o.PromptID != "" || !o.PromptStartedAt.IsZero() || !o.PromptFinalAt.IsZero() || o.Compaction != nil || o.OpenCodeRuntime != nil || len(o.OpenCodePrompts) != 0 || !o.OpenCodeLastPromptAt.IsZero() || len(o.DeferredPrompts) != 0 || o.Diverged != nil || len(o.Cursor) != 0 || len(o.Applied) != 0 || o.State != nil && o.State.ErrorCode != "" || o.Plan != nil && o.Plan.Session != "" || o.Session != nil && o.Session.Session != "" {
			return errors.New("last launch sample contains private conversation evidence")
		}
		for _, v := range []*ObservedValue{o.Model, o.Effort, o.Version, o.LastTurn} {
			if v != nil && (v.Session != "" || !observe.StorableTime(v.At) || v.At.IsZero() || !observe.StorableTime(v.ReadAt) || v.ReadAt.IsZero()) {
				return errors.New("invalid last launch reported value")
			}
		}
		r := NewRecord(Scope{BoxID: l.BoxID, Account: l.Account, Provider: l.Provider})
		r.Observed = o
		return r.Validate()
	}
	return nil
}

func LoadLastLaunch(space, box string) (*LastLaunch, error) {
	path, err := layout.BoxObservationPath(space, box)
	if err != nil {
		return nil, err
	}
	raw, err := manifestio.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var launch LastLaunch
	if err := strictyaml.Decode(raw, &launch); err != nil {
		return nil, err
	}
	if err := launch.validate(); err != nil {
		return nil, err
	}
	return &launch, nil
}

func saveLastLaunch(lock *BoxLock, launch *LastLaunch) error {
	if err := lock.held(); err != nil {
		return err
	}
	if err := launch.validate(); err != nil {
		return err
	}
	path, err := layout.BoxObservationPath(lock.space, lock.box)
	if err != nil {
		return err
	}
	raw, err := strictyaml.Marshal(launch)
	if err != nil {
		return err
	}
	return manifestio.Write(path, raw, 0o600)
}

// PublishLastLaunch is called under the box lock only on proven holder bind
// or exact exit evidence, never for a reserved or failed dispatch.
func PublishLastLaunch(lock *BoxLock, cfg *agentbox.Config, token, policy string, generation uint64, at time.Time, run session.RunIdentity, selection ...*session.ModelSelection) error {
	if err := lock.held(); err != nil {
		return err
	}
	if cfg == nil || cfg.Space != lock.space || cfg.Name != lock.box {
		return errors.New("last launch scope differs from box lock")
	}
	containerID := ""
	if run.Valid() {
		containerID = run.ContainerID
	}
	prior, _ := LoadLastLaunch(cfg.Space, cfg.Name)
	if prior.matches(cfg.ID, cfg.Account, cfg.Agent) && prior.Policy == policy && prior.Generation == generation && prior.Selector == observe.LaunchSelector(token) {
		changed := false
		if prior.Inputs == nil && len(selection) > 0 {
			prior.Inputs = launchInputs(selection[0])
			changed = prior.Inputs != nil
		}
		if prior.ContainerID == "" && containerID != "" && !prior.Frozen {
			prior.ContainerID, changed = containerID, true
		}
		if changed {
			return saveLastLaunch(lock, prior)
		}
		return nil
	}
	launch := &LastLaunch{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent,
		Selector: observe.LaunchSelector(token), Policy: policy, Generation: generation, At: at, ContainerID: containerID}
	if len(selection) > 0 {
		launch.Inputs = launchInputs(selection[0])
	}
	if generation != 0 && launch.Inputs == nil {
		rec, ok, err := Load(cfg.Space, cfg.Name)
		if err == nil && ok && rec.Launch != nil && rec.Launch.Generation == generation && rec.Launch.Token == token && rec.Launch.Request != nil {
			launch.Inputs = requestInputs(*rec.Launch.Request, agentprofile.ModelAdapterFor(agentprofile.AdapterOf(cfg.Agent)))
		}
	}
	return saveLastLaunch(lock, launch)
}

// RetainedLaunchSelector is used before preparing a replacement observation
// directory. A failed dispatch leaves the last proven association intact.
func RetainedLaunchSelector(cfg *agentbox.Config) (string, error) {
	launch, err := LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil {
		return "", err
	}
	if launch.matches(cfg.ID, cfg.Account, cfg.Agent) && launch.Generation == 0 && !launch.Frozen {
		return launch.Selector, nil
	}
	return "", nil
}

// ReadLaunchReports has the same command allowance as ReadCurrentReports.
var ReadLaunchReports func(context.Context, string, string) (observe.LaunchSnapshot, error)

func snapshotSource(ob *observe.Observation) string {
	switch ob.Event {
	case observe.StatusLine:
		return SourceStatusLine
	case observe.Query, observe.PlanLine, observe.CodexTurnFinal:
		return SourceQuery
	case observe.OpenCodeRuntime:
		return sourceOpenCode
	default:
		return SourceHook
	}
}

func snapshotValue(ob *observe.Observation, value, provider string) *ObservedValue {
	return &ObservedValue{Value: value, Provider: provider, Source: snapshotSource(ob), At: ob.AgentTS, ReadAt: ob.ReadAt}
}

func sampleLaunch(snapshot observe.LaunchSnapshot, rule Fold) *Observed {
	o := &Observed{Health: string(observe.HealthNoReport)}
	if ob := snapshot.Selection; ob != nil {
		applySelection(o, *ob, snapshotSource(ob), "", "", false)
	}
	o.SelectionEndedAt = snapshot.EndedAt
	if ob := snapshot.Version; ob != nil && ob.Version != "" {
		o.Version = snapshotValue(ob, ob.Version, "")
	}
	if ob := snapshot.Context; ob != nil {
		applyReportGroups(o, observe.Observation{AgentTS: ob.AgentTS, ReadAt: ob.ReadAt, Context: ob.Context}, snapshotSource(ob), "")
	}
	if ob := snapshot.Plan; ob != nil {
		applyReportGroups(o, observe.Observation{AgentTS: ob.AgentTS, ReadAt: ob.ReadAt, Plan: ob.Plan}, snapshotSource(ob), "")
	}
	if ob := snapshot.Session; ob != nil {
		applyReportGroups(o, observe.Observation{AgentTS: ob.AgentTS, ReadAt: ob.ReadAt, Session: ob.Session}, snapshotSource(ob), "")
	}
	if ob := snapshot.Turn; ob != nil && ob.TurnModel != "" {
		o.LastTurn = snapshotValue(ob, ob.TurnModel, ob.TurnProvider)
	}
	if ob := snapshot.State; ob != nil && ob.State != "" {
		source := snapshotSource(ob)
		o.State = &ObservedState{Kind: ob.State, Source: source, At: ob.AgentTS, ReadAt: ob.ReadAt}
		version := ""
		if o.Version != nil {
			version = o.Version.Value
		}
		if ob.State == observe.StateFailed {
			switch ob.Event {
			case "StopFailure":
				o.State.Category = rule.Errors.Category(agentprofile.StopFailureSource, ob.ErrorCode, version)
			case observe.CodexTurnFinal:
				o.State.Category = rule.Errors.Category(agentprofile.CodexFailedTurnSource, ob.ErrorCode, version)
			case observe.OpenCodeRuntime:
				o.State.Category = rule.Errors.Category(agentprofile.OpenCodeRootFailureSource, ob.ErrorCode, version)
			case observe.PiSettled:
				o.State.Category = rule.HolderFailure.Category(agentprofile.PiHolderFailureSource, ob.ErrorCode, version)
			}
		}
	}
	if snapshot.Selection != nil || snapshot.Version != nil || snapshot.Context != nil || snapshot.Plan != nil || snapshot.Session != nil || snapshot.State != nil || snapshot.Turn != nil {
		o.Health = string(observe.HealthOK)
	}
	return o
}

// ResolveListEffort retains a matching installed-list level in the tracked
// report at the existing locked fold. A changed or unknown installation
// supplies no evidence for a historical selection.
func (r *Record) ResolveListEffort(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile) bool {
	if r.Launch == nil || !needsListEffort(r.Observed) || agentprofile.ModelAdapterFor(profile.Adapter) != agentprofile.ModelAgy {
		return false
	}
	last, err := LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || !last.matches(cfg.ID, cfg.Account, cfg.Agent) || last.Generation != r.Launch.Generation ||
		last.Selector != observe.LaunchSelector(r.Launch.Token) || last.Frozen && last.Sample != nil && !r.Observed.Model.At.After(last.Sample.SelectionAt) {
		return false
	}
	if !resolveListEffort(ctx, cfg, profile, last.ContainerID, r.Observed) {
		return false
	}
	r.rememberSelection()
	return true
}

func needsListEffort(o *Observed) bool {
	return o.CompleteSelection() && o.Effort.Kind == observe.EffortDefault
}

func resolveListEffort(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, containerID string, o *Observed) bool {
	if !needsListEffort(o) || containerID == "" || ReadSelectionCatalog == nil || agentprofile.ModelAdapterFor(profile.Adapter) != agentprofile.ModelAgy {
		return false
	}
	catalog := ReadSelectionCatalog(WithSelectionRun(ctx, container.Run{ID: containerID}), cfg, profile)
	view := observedView(o)
	reportedSelection(view, agentprofile.ModelAdapterFor(profile.Adapter), catalog, true)
	if view.Effort.Kind != effortList {
		return false
	}
	o.Effort.Value, o.Effort.Kind, o.Effort.ListVersion, o.Effort.ListSource = view.Effort.Value, view.Effort.Kind, view.Effort.ListVersion, view.Effort.ListSource
	return true
}

// A reread of the same snapshot keeps the frozen result and original times.
func retainListEffort(o, previous *Observed) {
	if !needsListEffort(o) || !previous.CompleteSelection() || previous.Effort.Kind != effortList ||
		o.Model.Value != previous.Model.Value || o.Model.Provider != previous.Model.Provider || o.Model.Source != previous.Model.Source || !o.Model.At.Equal(previous.Model.At) {
		return
	}
	o.Model, o.Effort = previous.Model, previous.Effort
}

// FreezeLastLaunch runs at an existing locked lifecycle fold after definite
// end and before the old observation root can be replaced. An unavailable
// sample leaves the retained association available to a later locked fold.
func FreezeLastLaunch(ctx context.Context, lock *BoxLock, cfg *agentbox.Config, profile *agentprofile.Profile) error {
	return saveLastLaunchSample(ctx, lock, cfg, profile, true)
}

// SaveLastLaunchSample retains the last readable groups during space shutdown.
// A failed stop may still provide a final reachable sample before VM loss.
func SaveLastLaunchSample(ctx context.Context, lock *BoxLock, cfg *agentbox.Config, profile *agentprofile.Profile, ended bool) error {
	return saveLastLaunchSample(ctx, lock, cfg, profile, ended)
}

func saveLastLaunchSample(ctx context.Context, lock *BoxLock, cfg *agentbox.Config, profile *agentprofile.Profile, ended bool) error {
	if err := lock.held(); err != nil {
		return err
	}
	launch, err := LoadLastLaunch(lock.space, lock.box)
	if err != nil {
		return err
	}
	if !launch.matches(cfg.ID, cfg.Account, cfg.Agent) || launch.Frozen {
		return nil
	}
	if launch.Generation != 0 {
		// The regular locked fold precedes this copy. The tracked record
		// remains authoritative while it still names the last proven launch.
		// Keep the sample here too before a replacement reservation clears it.
		rec, ok, err := Load(lock.space, lock.box)
		if err != nil {
			return err
		}
		if !ok || rec.BoxID != launch.BoxID || rec.Account != launch.Account || rec.Provider != launch.Provider || rec.Launch == nil || rec.Launch.Generation != launch.Generation || observe.LaunchSelector(rec.Launch.Token) != launch.Selector || rec.Observed == nil || rec.Observed.Generation != launch.Generation {
			return nil
		}
		if started := rec.confirmedOrigin(); started != nil && (!rec.Observed.CompleteSelection() || started.ID == rec.Observed.Model.Session) {
			origin := started.Request
			launch.Origin = &origin
		} else {
			launch.Origin = nil
		}
		if rec.ResolveListEffort(ctx, cfg, profile) {
			if err := Save(lock, rec); err != nil {
				return err
			}
		}
		launch.Sample = retainedReport(rec.Observed)
	} else {
		if ReadLaunchReports == nil {
			return nil
		}
		snapshot, err := ReadLaunchReports(ctx, cfg.Name, launch.Selector)
		if err != nil {
			return err
		}
		sample := sampleLaunch(snapshot, FoldFor(profile))
		retainListEffort(sample, launch.Sample)
		resolveListEffort(ctx, cfg, profile, launch.ContainerID, sample)
		launch.Sample = sample
	}
	launch.Frozen = ended
	return saveLastLaunch(lock, launch)
}

// retainedReport projects the same sanitized groups from a tracked record
// before it is replaced. The durable tracked identity stays in its own record.
func retainedReport(o *Observed) *Observed {
	out := &Observed{Generation: o.Generation, Health: o.Health, SelectionAt: o.SelectionAt, SelectionConflict: o.SelectionConflict, SelectionEndedAt: o.SelectionEndedAt, Context: o.Context}
	value := func(v *ObservedValue) *ObservedValue {
		if v == nil {
			return nil
		}
		copy := *v
		copy.Session = ""
		return &copy
	}
	if o.CompleteSelection() {
		out.Model, out.Effort = value(o.Model), value(o.Effort)
	}
	out.Version, out.LastTurn = value(o.Version), value(o.LastTurn)
	if o.State != nil {
		state := *o.State
		state.ErrorCode = ""
		out.State = &state
	}
	if o.Plan != nil {
		plan := *o.Plan
		plan.Session = ""
		out.Plan = &plan
	}
	if o.Session != nil {
		usage := *o.Session
		usage.Session = ""
		out.Session = &usage
	}
	return out
}
