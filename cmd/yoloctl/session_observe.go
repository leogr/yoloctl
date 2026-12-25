package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// Agent observation of tracked launches. Each launch of a box whose container
// binds the observation root gets a fresh generation directory and
// YOLOCTL_AGENT_GEN; before the next launch is planned, the current launch's
// new reports are folded into the record under the box lock, so the next
// resume requests the conversation the agent last reported. Observation never fails or blocks a
// launch: an unsupported container or an unavailable root launches without
// the variable and records why.

// The container and filesystem steps are replaceable so tests run without a VM.
var (
	observationBoundFn = func(ctx context.Context, c *container.Client, cfg *agentbox.Config) (bool, error) {
		details, err := c.Inspect(ctx, cfg.Name)
		if err != nil {
			return false, err
		}
		return agentbox.ObservationBound(cfg, details)
	}
	prepareObservationFn = observe.Prepare
	readObservationFn    = observe.ReadWithin
	observationOwnerFn   = func() (uid, gid int, ok bool) {
		native := spaceenv.Current()
		if native == nil {
			return 0, 0, false
		}
		return native.UID, native.GID, true
	}
)

// observationViewBudget is one command's cooperative live-read budget: every
// read runs under a context ending at it, which ReadWithin checks between
// steps, so a read can overrun it by one step and a hung kernel call is not
// bounded (see ReadWithin). Each controller command has its own worker
// process. Past that worker's budget its live fields are unavailable.
var observationViewBudget = time.Minute

var viewReads struct {
	sync.Mutex
	start time.Time
	// parent, when set, is the caller's context the reads are canceled with.
	parent context.Context
}

// beginObservationViewBudget selects the command context for live reads.
// Its allowance starts when the first live read is needed.
func beginObservationViewBudget(ctx context.Context) {
	viewReads.Lock()
	viewReads.start, viewReads.parent = time.Time{}, ctx
	viewReads.Unlock()
}

// resetObservationViewBudget forgets the budget and its context, so the next
// read starts a budget of its own.
func resetObservationViewBudget() {
	viewReads.Lock()
	viewReads.start, viewReads.parent = time.Time{}, nil
	viewReads.Unlock()
}

// The controller reads current reports for views; on a host build the owner
// is unknown and views show only the persisted evidence.
func init() {
	agentsession.ReadCurrentReports = func(ctx context.Context, box string, gen uint64, cur observe.Cursor) (observe.Result, error) {
		ctx, cancel, err := observationReadContext(ctx)
		if err != nil {
			return observe.Result{}, err
		}
		defer cancel()

		dir, err := layout.AgentObserveDir(box)
		uid, _, ok := observationOwnerFn()
		if err != nil || !ok {
			return observe.Result{}, observe.ErrUnavailable
		}
		return readObservationFn(ctx, dir, gen, cur, uid, sessionNow())
	}
	agentsession.ReadLaunchReports = func(ctx context.Context, box, selector string) (observe.LaunchSnapshot, error) {
		ctx, cancel, err := observationReadContext(ctx)
		if err != nil {
			return observe.LaunchSnapshot{}, err
		}
		defer cancel()
		dir, err := layout.AgentObserveDir(box)
		uid, _, ok := observationOwnerFn()
		if err != nil || !ok {
			return observe.LaunchSnapshot{}, observe.ErrUnavailable
		}
		return observe.ReadLaunchSnapshot(ctx, dir, selector, uid, sessionNow())
	}
}

func observationReadContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	viewReads.Lock()
	if viewReads.start.IsZero() {
		viewReads.start = time.Now()
	}
	deadline := viewReads.start.Add(observationViewBudget)
	parent := viewReads.parent
	viewReads.Unlock()
	if parent != nil {
		if limit, ok := parent.Deadline(); ok && limit.Before(deadline) {
			deadline = limit
		}
	}
	if !time.Now().Before(deadline) {
		return nil, nil, errors.New("skipped: this command's live-read budget is spent")
	}

	ctx, cancel := context.WithDeadline(ctx, deadline)

	if parent != nil {
		stop := context.AfterFunc(parent, cancel)
		oldCancel := cancel
		cancel = func() { stop(); oldCancel() }
		if parent.Err() != nil {
			cancel()
		}
	}
	return ctx, cancel, nil
}

// foldLiveLaunch applies a live, launched session's new reports under the
// box lock when the command holds the space operation, as the holder bind
// does. A fast-path attach without it changes nothing; views still show the
// reports read-only.
func foldLiveLaunch(ctx context.Context, space, name string) {
	foldLaunchReports(ctx, space, name, foldJoin)
}

// foldOccasion says who applies a launch's reports.
type foldOccasion int

const (
	// foldJoin is a command that joins or starts the box's session.
	foldJoin foldOccasion = iota
	// foldStop is the drained space shutdown. It also accepts ended and
	// interrupted launches.
	foldStop
	// foldPass is the controller's report pass. It asks the container
	// nothing: the installed list that agy's effort needs is read at the next
	// start or join.
	foldPass
)

// foldLaunchReports applies one launch's new reports. The record's own
// generation scopes the read, and a reservation that has never been
// dispatched has no reports.
func foldLaunchReports(ctx context.Context, space, name string, occasion foldOccasion) {
	stoppingSpace := occasion == foldStop
	if !spaceOperationHeld(ctx) {
		return
	}
	rec, ok, err := agentsession.Load(space, name)
	if err != nil || !ok || !foldableLaunch(rec, stoppingSpace) {
		return
	}
	last, _ := agentsession.LoadLastLaunch(space, name)
	if last != nil && last.BoxID == rec.BoxID && last.Account == rec.Account && last.Provider == rec.Provider && !last.At.Before(rec.Launch.At) && (last.Generation != rec.Launch.Generation || last.Selector != observe.LaunchSelector(rec.Launch.Token)) {
		return
	}
	// The record's agent's fold rule: applied lines are never folded again,
	// so a fold that cannot resolve it waits for one that can.
	if stoppingSpace && spaceenv.Native() && !agentprofile.IsBuiltin(rec.Provider) && spaceenv.CatalogDirectory() == spaceenv.Current().CatalogDir {
		return
	}
	profile, err := lookupAgentProfile(rec.Provider)
	if err != nil {
		return
	}
	lock, err := lockSessionBoxFn(space, name)
	if err != nil {
		return
	}
	defer lock.Release()
	current, ok, err := agentsession.Load(space, name)
	if err != nil || !ok || !foldableLaunch(current, stoppingSpace) || current.Launch.Generation != rec.Launch.Generation || current.Launch.Token != rec.Launch.Token {
		return
	}
	gen := current.Launch.Generation
	dir, err := layout.AgentObserveDir(name)
	uid, _, owned := observationOwnerFn()
	if err != nil || !owned {
		return
	}
	res, err := readObservationFn(ctx, dir, gen, current.ObservationCursor(gen), uid, sessionNow())
	if err != nil || current.Provider != rec.Provider {
		return
	}
	changed := current.Apply(res, agentsession.FoldFor(profile))
	if occasion != foldPass && agentprofile.ModelAdapterFor(profile.Adapter) == agentprofile.ModelAgy {
		if cfg, err := agentbox.Load(space, name); err == nil && cfg.ID == current.BoxID {
			cfg.Agent, cfg.Account = current.Provider, current.Account
			changed = current.ResolveListEffort(ctx, cfg, profile) || changed
		}
	}
	if changed {
		_ = agentsession.Save(lock, current)
	}
}

// freezeSpaceReports retains the latest untracked sample before the VM
// loses its tmpfs. Tracked boxes already used the regular generation fold.
func freezeSpaceReports(ctx context.Context, cfg *agentbox.Config, ended bool) {
	if cfg == nil || !spaceOperationHeld(ctx) {
		return
	}
	last, err := agentsession.LoadLastLaunch(cfg.Space, cfg.Name)
	if err != nil || last == nil || last.Generation != 0 || last.BoxID != cfg.ID || last.Frozen {
		return
	}
	if spaceenv.Native() && !agentprofile.IsBuiltin(last.Provider) && spaceenv.CatalogDirectory() == spaceenv.Current().CatalogDir {
		return
	}
	profile, err := lookupAgentProfile(last.Provider)
	if err != nil {
		return
	}
	lock, err := lockSessionBoxFn(cfg.Space, cfg.Name)
	if err != nil {
		return
	}
	defer lock.Release()
	// Use the last holder's scope, even if a save has repointed the box.
	previous := *cfg
	previous.Account, previous.Agent = last.Account, last.Provider
	_ = agentsession.SaveLastLaunchSample(ctx, lock, &previous, profile, ended)
}

func foldableLaunch(rec *agentsession.Record, stoppingSpace bool) bool {
	if rec == nil || rec.Launch == nil || !rec.Observable(rec.Launch.Generation) {
		return false
	}
	return rec.Launch.State == agentsession.StateLaunched || stoppingSpace && rec.Launch.State != agentsession.StateAllocated
}

// unsupportedObservation is the note for a container created before the
// observation bind. The profile requires its reporter (session.observe.push),
// so the box's next recreate brings both; nothing changes a running box.
func unsupportedObservation(cfg *agentbox.Config) string {
	return "the container predates agent observation; it starts with the box's next yoloctl box recreate " + cfg.Name + " --space " + cfg.Space
}

// observationEnv prepares launch generation gen and returns its environment
// for the launch command. previousGone must be the record's own evidence that
// the previous launch ended (it was closed by its same-token tombstone or the
// fresh-sandbox proof); only then may Prepare drop that launch's directory to
// free space. A missing report is optional, but a bound container whose
// capped root cannot be verified fails closed: the error comes before the
// dispatching write, so no holder starts and the allocated launch is reused.
func (l *trackedLaunch) observationEnv(ctx context.Context, c *container.Client, cfg *agentbox.Config, gen uint64, previousGone bool) ([]string, error) {
	bound, err := observationBoundFn(ctx, c, cfg)
	switch {
	case errors.Is(err, agentbox.ErrObservationBind):
		return nil, fmt.Errorf("box %s: %w; nothing was launched — inspect it, or recover with yoloctl box recreate %s --space %s", cfg.Name, err, cfg.Name, cfg.Space)
	case err != nil:
		l.rec.BeginObservation(gen, observe.HealthUnavailable, "cannot inspect the container: "+err.Error())
		return nil, nil
	case !bound:
		l.rec.BeginObservation(gen, observe.HealthUnsupported, unsupportedObservation(cfg))
		return nil, nil
	}
	dir, err := layout.AgentObserveDir(cfg.Name)
	uid, gid, ok := observationOwnerFn()
	if err != nil || !ok {
		l.rec.BeginObservation(gen, observe.HealthUnavailable, "no observation root for this box")
		return nil, nil
	}
	dropped, err := prepareObservationFn(dir, gen, uid, gid, previousGone)
	if errors.Is(err, observe.ErrRootUnverified) {
		return nil, fmt.Errorf("box %s binds an agent observation root that cannot be verified (%v); nothing was launched — inspect it, or recover with yoloctl box recreate %s --space %s", cfg.Name, err, cfg.Name, cfg.Space)
	}
	if err != nil {
		l.rec.BeginObservation(gen, observe.HealthUnavailable, err.Error())
		return nil, nil
	}
	detail := ""
	if dropped {
		detail = "the previous launch's unread reports were discarded to free space (a gap)"
	}
	l.rec.BeginObservation(gen, observe.HealthNoReport, detail)
	return []string{observe.EnvGeneration + "=" + strconv.FormatUint(gen, 10)}, nil
}

func sourceLabel(source string) string {
	switch source {
	case "":
		return "unlabelled start"
	case agentsession.SourceStatusLine:
		return "status line report"
	}
	return source
}

// observeCurrentLaunch folds the current launch's new reports into the record
// before the next launch is planned. A box without a readable root has
// nothing to fold; that never stops the start.
func (l *trackedLaunch) observeCurrentLaunch(ctx context.Context, cfg *agentbox.Config) error {
	if !foldSessionObservation(ctx, cfg, l.rec, l.profile) {
		return nil
	}
	return l.save()
}

// A resume without a start can be called failed only after reading the
// same generation and folding all eligible reports.
func foldSessionObservation(ctx context.Context, cfg *agentbox.Config, rec *agentsession.Record, profile *agentprofile.Profile) bool {
	if rec == nil || rec.Launch == nil || !rec.Observable(rec.Launch.Generation) {
		return false
	}
	dir, err := layout.AgentObserveDir(cfg.Name)
	uid, _, ok := observationOwnerFn()
	if err != nil || !ok {
		return false
	}
	gen := rec.Launch.Generation
	res, err := readObservationFn(ctx, dir, gen, rec.ObservationCursor(gen), uid, sessionNow())
	if err != nil {
		return false
	}
	if res.Cursor.Generation != gen {
		return false
	}
	changed := rec.Apply(res, agentsession.FoldFor(profile))
	changed = rec.ResolveListEffort(ctx, cfg, profile) || changed
	return rec.SettleResume() || changed
}

// startupObservation samples only the newly settled launch's existing reports.
// The record stays unchanged for the regular observation paths.
func (l *trackedLaunch) startupObservation(ctx context.Context, cfg *agentbox.Config, generation uint64, token string) (agentsession.StartupObservation, error) {
	var empty agentsession.StartupObservation
	rec := l.rec
	if rec.Launch.Generation != generation || rec.Launch.Token != token {
		return empty, errors.New("the conversation record changed during startup")
	}
	if !rec.Observable(generation) {
		return empty, fmt.Errorf("%s: %s", rec.Observed.Health, rec.Observed.Detail)
	}
	dir, err := layout.AgentObserveDir(cfg.Name)
	if err != nil {
		return empty, err
	}
	uid, _, ok := observationOwnerFn()
	if !ok {
		return empty, errors.New("the observation directory owner could not be established")
	}
	reports, err := readObservationFn(ctx, dir, generation, rec.ObservationCursor(generation), uid, sessionNow())
	if err != nil {
		return empty, err
	}
	return rec.StartupObservation(reports, agentsession.FoldFor(l.profile)), nil
}

func startupConversationMessage(folded agentsession.StartupObservation, requested string) string {
	if requested != "" {
		if resume := folded.Resume; resume != nil && resume.Requested == requested {
			switch resume.Outcome {
			case agentsession.OutcomeResumed:
				return fmt.Sprintf("the agent resumed conversation %s.", requested)
			case agentsession.OutcomeMismatch:
				if folded.Deciding.ID == requested {
					return fmt.Sprintf("the agent reported starting conversation %s without confirming a resume.", requested)
				}
				if folded.Deciding.ID != "" {
					return fmt.Sprintf("requested conversation %s. The agent reported %s.", requested, folded.Deciding.ID)
				}
			case agentsession.OutcomeFailed:
				return fmt.Sprintf("the agent did not resume conversation %s. %s", requested, resume.Detail)
			}
		}
		return fmt.Sprintf("requested conversation %s. No confirmation at startup.", requested)
	}
	if folded.Current != nil {
		return fmt.Sprintf("the agent reported conversation %s.", folded.Current.ID)
	}
	return "started a new session. No conversation reported at startup."
}

// observationLaunchArgv goes inside the profile's environment wrapper so
// inherited or profile-supplied selectors cannot survive. env holds at most
// one controller-generated selector assignment for this actual launch.
func observationLaunchArgv(argv, env []string) []string {
	prefix := []string{"env", "-u", observe.EnvGeneration, "-u", observe.EnvLaunch}
	return append(append(prefix, env...), argv...)
}

var prepareUntrackedObservationFn = observe.PrepareLaunch

// prepareUntrackedObservation uses the same verified bind as a tracked
// launch. Missing optional support returns no selector. retain names the
// last proven untracked launch, whose evidence is still readable.
func prepareUntrackedObservation(ctx context.Context, c *container.Client, cfg *agentbox.Config, token, retain string) ([]string, error) {
	bound, err := observationBoundFn(ctx, c, cfg)
	if errors.Is(err, agentbox.ErrObservationBind) {
		return nil, fmt.Errorf("box %s: %w; nothing was launched — inspect it, or recover with yoloctl box recreate %s --space %s", cfg.Name, err, cfg.Name, cfg.Space)
	}
	if err != nil || !bound {
		return nil, nil
	}
	dir, err := layout.AgentObserveDir(cfg.Name)
	uid, gid, ok := observationOwnerFn()
	if err != nil || !ok {
		return nil, nil
	}
	selector := observe.LaunchSelector(token)
	err = prepareUntrackedObservationFn(dir, selector, retain, uid, gid)
	if errors.Is(err, observe.ErrRootUnverified) {
		return nil, fmt.Errorf("box %s binds an agent observation root that cannot be verified (%v); nothing was launched — inspect it, or recover with yoloctl box recreate %s --space %s", cfg.Name, err, cfg.Name, cfg.Space)
	}
	if err != nil {
		return nil, nil
	}
	return []string{observe.EnvLaunch + "=" + selector}, nil
}
