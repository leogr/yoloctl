package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// Conversation identity for agent boxes whose profile declares a session
// block (internal/agentsession). Every record change happens under the box
// entity lock, which tracked starts take inside the command's native
// space-operation lock; nothing here takes or releases the space lock.

// sessionStartOptions applies to a single launch, never a join or a save.
type sessionStartOptions struct {
	Override string

	// piResumeAttachToken receives the token of a Pi resume that reached
	// socket readiness for this attach.
	piResumeAttachToken *string
	joinHolder          *string
}

// Seams for tests; production reads the VM and the native disk.
var (
	lockSessionBoxFn  = agentsession.LockBox
	readVMMarkerFn    = session.ReadVMMarker
	readVMTombstoneFn = session.ReadVMTombstone
	// Error-preserving probes for identity decisions: an unknown holder or
	// marker refuses instead of reading as absent.
	holderUnitStateFn = session.HolderUnitState
	probeVMMarkerFn   = session.ProbeVMMarker
	sessionNow        = func() time.Time { return time.Now().UTC() }
)

// conversationTracking is a tracked box's profile, policy and record scope.
type conversationTracking struct {
	profile *agentprofile.Profile
	policy  agentsession.Effective
	scope   agentsession.Scope
}

// sessionTrackingFor reads the default without requiring a launchable model.
func sessionTrackingFor(cfg *agentbox.Config) (*conversationTracking, agentsession.Effective, error) {
	return resolveSessionTracking(cfg, sessionStartOptions{}, false)
}

func trackingForLaunch(cfg *agentbox.Config, opts sessionStartOptions) (*conversationTracking, agentsession.Effective, error) {
	return resolveSessionTracking(cfg, opts, true)
}

func resolveSessionTracking(cfg *agentbox.Config, opts sessionStartOptions, launch bool) (*conversationTracking, agentsession.Effective, error) {
	if !cfg.HasAgent() {
		if opts.Override != "" {
			return nil, agentsession.Effective{}, asUserError(errAgentlessSessionLaunch)
		}
		return nil, agentsession.Effective{Policy: agentsession.PolicyUnsupported}, nil
	}
	profile, err := lookupBoxAgentProfile(cfg.Agent)
	if err != nil {
		return nil, agentsession.Effective{}, err
	}
	policy, err := agentsession.ResolvePolicy(profile.Session, cfg, opts.Override)
	if err != nil {
		return nil, agentsession.Effective{}, asUserError(err)
	}
	if launch && policy.Policy != agentsession.PolicyUnmanaged {
		if notice := cfg.ModelNotice(agentprofile.ModelAdapterFor(profile.Adapter)); notice != "" {
			return nil, policy, asUserError(errors.New(notice))
		}
	}
	if !policy.Tracked() {
		return nil, policy, nil
	}
	return &conversationTracking{profile: profile, policy: policy, scope: agentsession.Scope{BoxID: cfg.ID, Account: cfg.Account, Provider: cfg.Agent, IDFormat: profile.Session.RecordIDFormat()}}, policy, nil
}

func validateAgentSessionPolicy(cfg *agentbox.Config) error {
	return validateSessionSettings(cfg, false, false)
}

// A save checks the final declaration even when the first launch has an
// override. Upgrade and restore accept stored model keys and report them.
func validateSessionSettings(cfg *agentbox.Config, cli, save bool) error {
	if !cfg.HasAgent() {
		if cfg.AgentSession != nil {
			if cli {
				return asUserError(errAgentlessSessionDefault)
			}
			return asUserError(agentbox.ErrAgentlessSession)
		}
		return nil
	}
	profile, err := lookupBoxAgentProfile(cfg.Agent)
	if err != nil {
		return err
	}
	if profile.Session != nil && !profile.Session.Resumes() && (cfg.SessionDefault() == "" || cfg.SessionDefault() == agentbox.AgentSessionKeep) {
		if cli {
			return asUserError(fmt.Errorf("Agent profile %s declares no resume command. Set --agent-session-default=new to track new conversations or --agent-session-default=unmanaged to leave them to the agent.", cfg.Agent)) //nolint:staticcheck // approved sentence
		}
		return asUserError(&missingResumeCommand{cfg.Agent})
	}
	if save {
		if err := agentbox.ValidateModelProvider(agentprofile.ModelAdapterFor(profile.Adapter), cfg.Model); err != nil {
			return asUserError(err)
		}
	}
	return nil
}

// trackedLaunch carries one tracked box through ensureAgentSession under its
// box lock.
type trackedLaunch struct {
	*conversationTracking
	space, name  string
	lock         *agentsession.BoxLock
	rec          *agentsession.Record
	notice       io.Writer
	team         agentbox.PromptLaunch
	prepare      func(resumeID string) (agentbox.PromptLaunch, *modelcatalog.Catalog, modelcatalog.Resolution, error)
	previousExit session.Tombstone
	boundRun     session.RunIdentity
}

// beginTrackedSession takes the box lock inside the command's space lock and
// loads the record. The caller must Release the returned launch.
func beginTrackedSession(ctx context.Context, t *conversationTracking, space, name string) (*trackedLaunch, error) {
	if !spaceOperationHeld(ctx) {
		return nil, fmt.Errorf("internal error: tracked session start for %s without the space operation lock", name)
	}
	lock, err := lockSessionBoxFn(space, name)
	if err != nil {
		return nil, fmt.Errorf("lock box %s: %w", name, err)
	}
	rec, err := agentsession.LoadLocked(lock, t.scope, sessionNow())
	if err != nil {
		lock.Release()
		return nil, err
	}
	return &trackedLaunch{conversationTracking: t, space: space, name: name, lock: lock, rec: rec}, nil
}

func (l *trackedLaunch) Release() {
	if l != nil {
		l.lock.Release()
	}
}

func (l *trackedLaunch) save() error { return agentsession.Save(l.lock, l.rec) }

func (l *trackedLaunch) conversation() string {
	if l.rec != nil && l.rec.Assigned != nil {
		return l.rec.Assigned.ID
	}
	return ""
}

// noteExit closes the launch whose tombstone carries its token. It runs
// before the tombstone is cleared, so a crash in between repeats it.
func (l *trackedLaunch) noteExit(ts session.Tombstone) error {
	if l.rec == nil || l.rec.Launch == nil || ts.LaunchToken == "" || ts.LaunchToken != l.rec.Launch.Token {
		return nil
	}
	if err := l.rec.CloseExit(ts.LaunchToken, ts.ExitCode, ts.ExitedAt, sessionNow()); err != nil {
		return nil
	}
	return l.save()
}

// exitHint explains a nonzero exit right after a resume request: the exit
// status cannot tell a missing conversation from a resumed one that failed.
func (l *trackedLaunch) exitHint(ts session.Tombstone) string {
	if l.rec == nil || l.rec.Launch == nil || l.rec.Launch.Kind != agentsession.KindResume || ts.LaunchToken != l.rec.Launch.Token || ts.ExitCode == 0 {
		return ""
	}
	return fmt.Sprintf("notice: that session was resuming conversation %s. If the agent could not find it, request a new one with yoloctl box restart %s --space %s --agent-session=new", l.conversation(), l.name, l.space)
}

// plan follows a proven absence of a surviving holder. It selects a target
// without writing a retirement. Only the reservation can commit that choice.
func (l *trackedLaunch) plan(opts sessionStartOptions, errw io.Writer) (string, error) {
	l.notice = errw
	if opts.Override != "" {
		l.policy.Policy = agentsession.Policy(opts.Override)
	}
	if l.rec == nil {
		l.rec = agentsession.NewRecord(l.scope)
	}
	rec := l.rec
	if launch := rec.Launch; launch != nil {
		switch launch.State {
		case agentsession.StateAllocated:
			if launch.Kind != agentsession.KindResume || l.policy.Policy == agentsession.PolicyKeep {
				return launch.Kind, nil
			}
		case agentsession.StateDispatching, agentsession.StateLaunched:
			return "", errors.New("the previous launch still needs its holder or exit checked")
		}
	}
	if l.policy.Policy == agentsession.PolicyKeep && rec.Target() != "" {
		return agentsession.KindResume, nil
	}
	if len(l.profile.Session.AssignArgs) > 0 {
		return agentsession.KindAssign, nil
	}
	return agentsession.KindLearn, nil
}

// checkOwner refuses to resume a conversation that another box in this
// space may run: one with the same account and agent whose record holds the
// same ID, assigned or last observed, with a dispatched or bound holder. An unreadable record or
// unprobeable box refuses too.
func (l *trackedLaunch) checkOwner(ctx context.Context, c *container.Client, id string) error {
	names, err := listBoxNamesFn(l.space)
	if err != nil {
		return asUserError(fmt.Errorf("ownership inventory uncertain: %w", err))
	}
	for _, other := range names {
		if other == l.name {
			continue
		}
		rec, ok, err := agentsession.Load(l.space, other)
		if err != nil {
			return asUserError(fmt.Errorf("ownership inventory uncertain: box %s (%v)", other, err))
		}
		if !ok || rec.Account != l.scope.Account || rec.Provider != l.scope.Provider || rec.IDFormat != l.scope.IDFormat || rec.Launch == nil || !namesConversation(rec, id) {
			continue
		}
		var cause string
		switch rec.Launch.State {
		case agentsession.StateClosed, agentsession.StateAllocated:
			continue
		case agentsession.StateLaunched, agentsession.StateDispatching:
			running, err := sessionMayRun(ctx, c, other)
			if err != nil {
				return asUserError(fmt.Errorf("ownership inventory uncertain: box %s (%v)", other, err))
			}
			if !running {
				continue
			}
			cause = fmt.Sprintf("conversation %s is running in box %s", id, other)
		default:
			cause = fmt.Sprintf("conversation %s is %s in box %s", id, rec.Launch.State, other)
		}
		return asUserError(fmt.Errorf("%s. To request a new conversation for this box, run yoloctl box start %s --space %s --agent-session=new --no-attach", cause, l.name, l.space))
	}
	return nil
}

// namesConversation reports whether rec's assigned or last observed
// conversation is id.
func namesConversation(rec *agentsession.Record, id string) bool {
	return (rec.Assigned != nil && rec.Assigned.ID == id) || (rec.Current != nil && rec.Current.ID == id)
}

var listBoxNamesFn = agentbox.ListNames

// launch allocates, dispatches and starts the holder for kind, then binds the
// launch to the holder whose marker carries its token. The dispatching write
// precedes StartHolderUnit.
func (l *trackedLaunch) launch(ctx context.Context, c *container.Client, cfg *agentbox.Config, kind string, start func(argv []string, token string, selection *session.ModelSelection, resumeID string) (*controller.ListenerStart, error)) error {
	now := sessionNow()
	rec := l.rec
	// Only a closed previous launch proves its holder gone. Retiring an absent
	// target must retain this proof for observation generation preparation.
	previousClosed := rec.Launch != nil && rec.Launch.State == agentsession.StateClosed
	allocated := rec.Launch != nil && rec.Launch.State == agentsession.StateAllocated
	if !allocated && rec.Pending() {
		return errors.New("the previous launch is unresolved")
	}
	previousGeneration := uint64(0)
	if rec.Launch != nil {
		previousGeneration = rec.Launch.Generation
	}
	missing := ""
	var carried agentsession.Carried
	if kind == agentsession.KindResume {
		// The target, which Allocate adopts below.
		if err := l.checkOwner(ctx, c, rec.Target()); err != nil {
			return err
		}
		if l.profile.Session.ResumeFile != "" {
			present, err := resumeFilePresentFn(ctx, cfg, l.profile.Session, rec.Target())
			if err != nil {
				return err
			}
			if !present {
				missing = rec.Target()
				rec.Retire(agentsession.WhySavedConversationMissing, now)
				kind = agentsession.KindAssign
			}
		}
		if kind == agentsession.KindResume {
			// Read before this resume's new observation. A missing target
			// starts fresh, retaining only the box's own model/effort args.
			carried = rec.Carried(rec.Target())
		}
	}
	if kind == agentsession.KindResume {
		if r := rec.Resume; !allocated && r != nil && r.Outcome == agentsession.OutcomeFailed && rec.Launch != nil && r.Generation == rec.Launch.Generation && r.Requested == rec.Target() && l.notice != nil {
			cliWarn(logging.Session, "the previous resume of %s failed (%s). Retrying. To request a new conversation, run yoloctl box restart %s --space %s --agent-session=new. This stops running work in the box and clears its tmpfs contents.", r.Requested, r.Detail, l.name, l.space)
		} else if hint := l.exitHint(l.previousExit); hint != "" && l.notice != nil {
			cliNotice(logging.Session, "%s", hint)
		}
	} else if missing == "" && (!allocated || rec.Launch.Kind == agentsession.KindResume) {
		// Atomic with Allocate and the single save below. A failed
		// preparation can retry the same undispatched fresh assignment.
		rec.Retire(agentsession.WhyNewSession, now)
	}
	if err := rec.Allocate(kind, now); err != nil {
		return err
	}
	// A compatible legacy record may predate the declaration ID. Bind
	// only this undispatched generation, never a prior launch at load.
	if rec.BoxID == "" {
		rec.BoxID = cfg.ID
	}
	if err := l.save(); err != nil {
		return err
	}
	generation, token := rec.Launch.Generation, rec.Launch.Token
	env, err := l.observationEnv(ctx, c, cfg, generation, previousClosed && previousGeneration+1 == generation)
	if err != nil {
		return err
	}
	var piBinding string
	if agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.RecipeHolderExtension {
		piBinding, err = preparePiRecipeBinding(ctx, c, cfg, token)
		if err != nil {
			return err
		}
	}
	resumeID := ""
	if kind == agentsession.KindResume {
		resumeID = l.conversation()
	}
	var table *modelcatalog.Catalog
	var publication modelcatalog.Resolution
	if l.prepare != nil {
		l.team, table, publication, err = l.prepare(resumeID)
		if err != nil {
			return err
		}
	}
	profile, unset, err := sessionPromptProfile(cfg, l.profile, l.team)
	if err != nil {
		return err
	}
	prefix, err := agentsession.Argv(profile, kind, l.conversation(), nil)
	if err != nil {
		return err
	}
	adapter := agentprofile.ModelAdapterFor(profile.Adapter)
	if adapter == agentprofile.ModelOpenCode {
		// The pending v2 transport replaces this v1 assembly.
		prefix = append(prefix, cfg.AgentExtraArgs...)
	}
	model := resolveLaunchModel(ctx, cfg, profile, kind, prefix, table)
	argv, selection, profile := model.argv, model.selection, model.profile
	if kind == agentsession.KindResume {
		if adapter == agentprofile.ModelAgy {
			carried = verifiedAgyCarry(ctx, carried)
		}
		if args := agentsession.CarryArgs(profile, carried); len(args) > 0 {
			argv = append(argv, args...)
			selection = &session.ModelSelection{Model: carried.Model, Source: "resume"}
			if adapter == agentprofile.ModelClaude {
				selection.Effort = carried.Effort
			}
			if cfg.Model != "" || cfg.Effort != "" {
				selection.Reason = "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."
			}
		}
	} else if adapter == agentprofile.ModelCodex && (publication.Model != "" || publication.Effort != "") {
		model.request = publication
		selection = &session.ModelSelection{Model: publication.Model, Effort: publication.Effort, Version: publication.Version, Source: publication.Source, Reason: modelNotice(cfg, publication)}
	}
	if adapter != agentprofile.ModelOpenCode {
		argv = slices.Concat(argv, cfg.AgentExtraArgs)
	}
	piResume := resumeID != "" && adapter == agentprofile.ModelPi
	if adapter == agentprofile.ModelPi && (piBinding != "" || piResume || len(env) > 0) {
		flag := ""
		if piResume {
			flag = session.PiResumeValidatorFlag(token)
		}
		argv = piRecipeArgv(argv, piBinding, resumeID, flag)
	}
	argv = observationLaunchArgv(argv, env)
	argv = agentLaunchArgv(profile, cfg, len(env) > 0, resumeID, argv, l.team, unset...)
	incarnation := ""
	if current := spaceenv.Current(); current != nil {
		incarnation = current.Generation
	}
	if err := rec.Dispatch(generation, token, controllerRequestID(ctx), incarnation, sessionNow()); err != nil {
		return err
	}
	rec.Launch.Policy = string(l.policy.Policy)
	rec.FreezeRequest(model.request)
	if err := l.save(); err != nil {
		return err
	}
	if l.notice != nil {
		model.selection = selection
		model.notice(cfg)
	}
	if missing != "" && l.notice != nil {
		cliInfo(logging.Session, "no saved conversation found for %s; starting a new conversation %s", missing, rec.Assigned.ID)
	}
	listenerStart, startErr := start(argv, token, selection, resumeID)
	err = l.settle(ctx, c, generation, token, startErr)
	if rec.Launch.State == agentsession.StateLaunched || rec.Launch.ExitCode != nil {
		l.publishLaunch(ctx, cfg, selection)
	}
	var early *startupExitError
	if piResume && errors.As(err, &early) {
		// The holder recorded this launch's exit but its PTY may already be gone.
		if remedy := early.piResumeRefusal.Remedy(l.name, l.space); remedy != "" {
			err = errors.Join(err, errors.New(remedy))
		}
	}
	// Only a newly bound holder gets the pending-selection notice. The
	// optional startup read can already have a complete report for this launch.
	if startup := detachedStartupFrom(ctx); startup != nil && err == nil && rec.Launch.State == agentsession.StateLaunched {
		startup.selectionPending = !rec.Observed.CompleteSelection()
	}
	if report := reportDetachedStartup(ctx); report != nil {
		switch {
		case rec.Launch.State == agentsession.StateLaunched && err == nil:
			observed, reportErr := l.startupObservation(ctx, cfg, generation, token)
			if observed.SelectionReported {
				report.selectionPending = false
			}
			message := startupConversationMessage(observed, resumeID)
			if reportErr != nil {
				message = fmt.Sprintf("conversation reporting was unavailable at startup. %v", reportErr)
			}
			report.message = fmt.Sprintf("Box %s: %s", l.name, message)
		case rec.Launch.State == agentsession.StateClosed && resumeID != "" && errors.As(err, &early):
			observed, reportErr := l.startupObservation(ctx, cfg, generation, token)
			if reportErr == nil && observed.Resume != nil && observed.Resume.Outcome == agentsession.OutcomeFailed {
				report.failure = fmt.Sprintf("Box %s: %s.", l.name, startupConversationMessage(observed, resumeID))
			}
		}
	}
	if err == nil && rec.Launch.State == agentsession.StateLaunched && controller.LifecycleCaptureFrom(ctx).Record != nil {
		mode := kind
		if kind == agentsession.KindAssign {
			mode = "new"
		}
		reportSessionStarted(ctx, c, cfg, token, rec.Launch.Holder, generation, mode, l.profile.PushFeature(), listenerStart)
	}
	return err
}

// settle binds or closes the dispatched launch from same-token evidence, and
// otherwise preserves the attempt and its actual result.
func (l *trackedLaunch) settle(ctx context.Context, c *container.Client, generation uint64, token string, startErr error) error {
	now := sessionNow()
	if startup := detachedStartupFrom(ctx); startup != nil {
		marker, exit, outcome := detachedLaunchResult(ctx, c, l.name, token, startup, startErr)
		var err error
		switch {
		case exit != nil:
			err = l.rec.CloseExit(token, exit.Status, exit.At, now)
		case marker.LaunchToken == token:
			err = l.rec.Bind(token, marker.Identity(), now)
			if err == nil {
				l.boundRun = marker.Run
			}
		case (startup.dispatched || startErr == nil) && workerEffectsUncertain(outcome):
			return outcome
		default:
			err = l.rec.Close(token, outcome.Error(), now)
		}
		if err != nil {
			return errors.Join(outcome, err)
		}
		return errors.Join(outcome, l.save())
	}
	return errors.Join(startErr, l.settleAttached(ctx, c, token, startErr, now))
}

func (l *trackedLaunch) settleAttached(ctx context.Context, c *container.Client, token string, startErr error, now time.Time) error {
	var refused *holderRefusalError
	var before *beforeHolderStart
	var early *startupExitError
	switch {
	case errors.As(startErr, &refused) || errors.As(startErr, &before):
		if err := l.rec.Close(token, startErr.Error(), now); err != nil {
			return err
		}
	case errors.As(startErr, &early):
		if err := l.rec.CloseExit(token, early.Status, early.At, now); err != nil {
			return err
		}
	default:
		if ts, ok := readVMRecordedExitFn(ctx, c, l.name); ok && ts.LaunchToken == token {
			return l.noteExit(ts)
		}
		m, ok := readVMMarkerFn(ctx, c, l.name)
		if !ok || m.LaunchToken != token || m.Identity() == "" {
			return nil
		}
		if err := l.rec.Bind(token, m.Identity(), now); err != nil {
			return err
		}
		l.boundRun = m.Run
	}
	return l.save()
}

// Verify a reported label against this account's captured installation.
// An ambiguous or changed label cannot carry a different level. Without a
// captured list the label is agy's own report, and must name its level.
func verifiedAgyCarry(ctx context.Context, carried agentsession.Carried) agentsession.Carried {
	if carried.Model == "" {
		return agentsession.Carried{}
	}
	catalog, version := agyLaunchCatalog(ctx)
	if len(catalog) == 0 {
		if carried.Effort == "" || !strings.HasSuffix(strings.ToLower(carried.Model), " ("+carried.Effort+")") {
			return agentsession.Carried{}
		}
		return carried
	}
	c := catalog.Table(version)
	m, ok := c.Report("", carried.Model, "")
	if !ok {
		m, ok = c.Report("", "", carried.Model)
	}
	if !ok || m.NativeName == "" || m.Level == "" || m.Level != carried.Effort {
		return agentsession.Carried{}
	}
	match, ok := c.Report("", "", m.NativeName)
	if !ok || match.ID != m.ID {
		return agentsession.Carried{}
	}
	return agentsession.Carried{Model: m.NativeName, Effort: m.Level}
}

// bindLiveLaunch settles a launch left dispatching, for example
// by a lost reply, once its own holder is live: the marker must carry the
// launch's token. It is best effort and never blocks joining the session;
// without the space-operation lock or a pending record it does nothing, and
// it never mints a record for a session that predates tracking.
func bindLiveLaunch(ctx context.Context, c *container.Client, space, name string) {
	rec, ok, err := agentsession.Load(space, name)
	if err != nil || !ok || !rec.Pending() || rec.Launch.State == agentsession.StateAllocated || !spaceOperationHeld(ctx) {
		return
	}
	m, ok := readVMMarkerFn(ctx, c, name)
	if !ok || m.LaunchToken == "" || m.LaunchToken != rec.Launch.Token {
		return
	}
	lock, err := lockSessionBoxFn(space, name)
	if err != nil {
		return
	}
	defer lock.Release()
	current, ok, err := agentsession.Load(space, name)
	if err != nil || !ok || current.Bind(m.LaunchToken, m.Identity(), sessionNow()) != nil {
		return
	}
	if err := agentsession.Save(lock, current); err != nil {
		return
	}
	cfg, err := agentbox.Load(space, name)
	if err == nil {
		recordProvenLaunch(lock, cfg, current, m.ModelSelection, m.Run)
	}
}

// sessionMayRun reports whether a session of box name may still run: a live
// holder unit, or a marker its holder left. An undecidable probe is an
// error, never "not running".
func sessionMayRun(ctx context.Context, c *container.Client, name string) (bool, error) {
	active, err := holderUnitStateFn(ctx, c, name)
	if err != nil || active {
		return active, err
	}
	_, present, err := probeVMMarkerFn(ctx, c, name)
	return present, err
}

// Resolve the adapter where the declaration's catalog is available. The
// host consumes the notice sent by the controller, including for aliases.
func storedModelNotice(cfg *agentbox.Config) string {
	if cfg == nil || cfg.Model == "" || !cfg.HasAgent() {
		return ""
	}
	profile, err := lookupBoxAgentProfile(cfg.Agent)
	if err != nil {
		return ""
	} // The profile error has its own remedy.
	return cfg.ModelNotice(agentprofile.ModelAdapterFor(profile.Adapter))
}

func blocksModelLaunch(cfg *agentbox.Config, notice string) bool {
	return notice != "" && cfg != nil && cfg.SessionDefault() != agentbox.AgentSessionUnmanaged
}

type missingResumeCommand struct{ profile string }

func (e *missingResumeCommand) Error() string {
	return fmt.Sprintf("Agent profile %s declares no resume command. Set agent_session.default to new or unmanaged.", e.profile)
}

// Only the command that reserved and proved this generation can issue
// its first declaration ID. Joins and later settlement cannot do so.
func (l *trackedLaunch) publishLaunch(ctx context.Context, cfg *agentbox.Config, selection *session.ModelSelection) {
	if l.rec.BoxID == "" && cfg.ID == "" {
		if !ensureLaunchIdentity(ctx, cfg) {
			return
		}
		l.rec.BoxID = cfg.ID
		if err := l.save(); err != nil {
			l.rec.BoxID = ""
			return
		}
	}
	recordProvenLaunch(l.lock, cfg, l.rec, selection, l.boundRun)
}
