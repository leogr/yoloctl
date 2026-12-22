package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/vmservice"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var ensureVMBinaryFn = session.EnsureVMBinary
var holderUnitActiveFn = session.HolderUnitActive
var dialSessionVMFn = session.DialVM
var nativeSessionTransportFn = spaceenv.Native

var ownedHolderStartupTimeout = 2 * time.Minute

type preparedSessionBinaryKey struct{}
type controllerViewKey struct{}

// hostTerminalKey marks a request whose terminal is the person's own shell.
type hostTerminalKey struct{}

func ensureSessionBinary(ctx context.Context, c *container.Client) error {
	if space, ok := ctx.Value(preparedSessionBinaryKey{}).(string); ok && space == c.Env() {
		return nil
	}
	return ensureVMBinaryFn(ctx, c)
}

// prepareAutoAttach keeps the viewer-only preflight.
func prepareAutoAttach(cmd *cobra.Command, space, name string, noAttach, replacing bool) error {
	return prepareLifecycleSession(cmd, space, name, noAttach, replacing, false)
}

// The preflight memo belongs to this command's space-locked operation.
func prepareLifecycleSession(cmd *cobra.Command, space, name string, noAttach, replacing, detachedAgent bool) error {
	if !detachedAgent && (noAttach || !stdinIsTerminalFn(cmd.InOrStdin())) {
		return nil
	}
	ctx, err := prepareSessionLaunch(cmd.Context(), space, name, replacing)
	if err != nil {
		return err
	}
	cmd.SetContext(ctx)
	return nil
}

func prepareSessionLaunch(ctx context.Context, space, name string, replacing bool) (context.Context, error) {
	protected, err := operatorManagedServerTargetFn(ctx, space, name)
	if err != nil {
		return ctx, err
	}
	if protected {
		return ctx, nil // finite lifecycle remains available without server attachment
	}
	c := container.New(space)
	if !replacing && holderUnitActiveFn(ctx, c, name) {
		return ctx, nil
	}
	if err := ensureSessionBinary(ctx, c); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, preparedSessionBinaryKey{}, space), nil
}

// Host side of the session layer: dialing an agentbox's
// session holder, and the ensure ladder that makes `box attach`
// kubectl-attach-shaped (replay + live, lazily reviving the session
// when the box has none).

func selectSessionTransport(ctx context.Context, space, name string, prepare func() error) (io.ReadWriteCloser, error) {
	if err := guardOperatorChatExecution(ctx, space, name); err != nil {
		return nil, err
	}
	dialCtx := ctx
	cancel := func() {}
	if nativeSessionTransportFn() {
		// Every native selection uses its own dial context, including guarded
		// human attachments that hold the space lock: attach's owned setup can
		// outlive its client, so the fail-safe ends a dial nothing else ends.
		// The host bridge subprocess needs the parent context for its entire
		// stream.
		dialCtx, cancel = context.WithTimeout(ctx, attachSetupFailSafe)
	}
	transport, err := dialSessionVMFn(dialCtx, space, name)
	cancel()
	if err != nil {
		return nil, sessionDialError{err}
	}
	// The native target socket is now selected. Releasing before DialVM could
	// let a delayed attachment follow a name replaced by the managed server.
	// The worker must also prepare its terminal before releasing held input.
	if prepare != nil {
		if err := prepare(); err != nil {
			_ = transport.Close()
			return nil, err
		}
	}
	if err := releaseSpaceOperation(ctx); err != nil {
		_ = transport.Close()
		return nil, err
	}
	return transport, nil
}

// attachToSession attaches the local terminal to the agentbox's agent
// session: raw mode, SIGWINCH→RESIZE forwarding, replay-then-live
// stream. Returns nil when the agent exits 0, *session.ExitError for a
// nonzero exit (classifyError propagates the status as yoloctl's own
// exit code), and session.ErrSessionClosed when the holder goes away
// mid-attach.
func attachToSession(ctx context.Context, space, name string) error {
	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	expect := expectedHolder(ctx)
	fd := int(os.Stdin.Fd())
	var rawState *term.State
	makeRaw := func() error {
		if rawState != nil || !term.IsTerminal(fd) {
			return nil
		}
		state, err := term.MakeRaw(fd)
		if err == nil {
			rawState = state
		}
		return err
	}
	defer func() {
		if rawState != nil {
			_ = term.Restore(fd, rawState)
		}
	}()
	// Controller workers receive setup typeahead when the operation is
	// released. Set their PTY raw after selecting the socket and before
	// that release, in either frontend mode. Direct attach retains the
	// existing raw-mode timing.
	var prepare func() error
	if ctx.Value(controllerReleaseKey{}) != nil {
		prepare = makeRaw
	}
	transport, err := selectSessionTransport(ctx, space, name, prepare)
	if err != nil {
		// Only a holder that is gone is a changed session; a guard refusal,
		// a checkpoint error or the person's cancellation stay what they are.
		var dial sessionDialError
		if expect != "" && ctx.Err() == nil && errors.As(err, &dial) {
			return errChatSessionChanged
		}
		return err
	}
	if view, ok := ctx.Value(controllerViewKey{}).(*os.File); ok {
		if err := makeRaw(); err != nil {
			_ = transport.Close()
			return err
		}
		return staleSessionGuidance(ctx, space, name, session.RelayExpect(ctx, transport, view, os.Stdin, expect))
	}
	aio := session.AttachIO{Stdin: os.Stdin, Stdout: os.Stdout, Expect: expect}
	// A direct attach owns the real host terminal, so it is the OSC 52
	// enforcement point. A child launched inside the embedded TUI has only a
	// nested PTY (YOLOCTL_TUI=1): leave OSC 52 intact there so the outer TUI
	// can apply the same policy and emit an allowed sequence to the actual
	// host terminal rather than letting midterm consume it.
	embedded := os.Getenv("YOLOCTL_TUI") == "1"
	var filter *termio.OSC52Filter
	if !embedded {
		tuiCfg, cfgErr := config.LoadTUI()
		if cfgErr != nil {
			_ = transport.Close()
			return cfgErr
		}
		var disabledNotice sync.Once
		filter = termio.NewOSC52Filter(os.Stdout, func(event termio.OSC52) {
			sequence, notice := termio.EvaluateOSC52(event, tuiCfg.ClipboardEnabled())
			if sequence != "" {
				_, _ = io.WriteString(os.Stdout, sequence)
				return
			}
			if notice == "" {
				return
			}
			writeNotice := func() {
				cliWarn(logging.Session, "%s", notice)
			}
			if notice == termio.OSC52DisabledNotice {
				disabledNotice.Do(writeNotice)
			} else {
				writeNotice()
			}
		})
		aio.Stdout = filter
		defer func() { _ = filter.Flush() }()
	}
	// Track whether the agent painted anything: the post-attach terminal
	// reset below is pointless (and would jump the cursor to the bottom of
	// a clean screen) when the stream died before a single output byte.
	painted := &paintedWriter{w: aio.Stdout}
	aio.Stdout = painted
	if term.IsTerminal(fd) {
		if rawErr := makeRaw(); rawErr == nil {
			if writerIsTerminal(os.Stderr) {
				// A notice starts below the application's current line; MakeRaw
				// also disables LF output processing. Route only diagnostics,
				// never the session/clipboard bytes, through this adapter.
				defer logging.Logger().Route(&attachLogWriter{rawTerminalStderr{out: os.Stderr}}, nil)()
			}
		}
		resize := make(chan terminal.Geometry, 1)
		aio.Resize = resize
		push := func() {
			cols, rows, sizeErr := term.GetSize(fd)
			if sizeErr != nil {
				return
			}
			// Latest geometry wins: drop a queued update, never block.
			select {
			case <-resize:
			default:
			}
			select {
			case resize <- terminal.Geometry{Cols: cols, Rows: rows}:
			default:
			}
		}
		push() // the holder's PTY starts at default size; correct it now
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, syscall.SIGWINCH)
		defer signal.Stop(winch)
		go func() {
			for range winch {
				push()
			}
		}()
	}
	err = session.Attach(ctx, transport, aio)
	// The worker always counts as embedded: the host filters its OSC 52. Whose
	// screen it leaves behind is what the request says.
	inTab := embedded && ctx.Value(hostTerminalKey{}) == nil
	if reset := postAttachReset(err, term.IsTerminal(int(os.Stdout.Fd())), painted.painted(), inTab); reset != "" {
		// Drain any partial OSC 52 first: an unterminated escape trailing
		// the reset would swallow the error/notice printed after it. The
		// deferred Flush then finds nothing left.
		if filter != nil {
			_ = filter.Flush()
		}
		_, _ = io.WriteString(os.Stdout, reset)
	}
	return staleSessionGuidance(ctx, space, name, err)
}

// postAttachReset returns the terminal-normalization bytes to emit after
// session.Attach returned err, or "" when none are needed. An agent that
// ends without restoring the screen — holder killed by box stop/restart
// (ErrSessionClosed), agent killed inside the box (ExitError), or a detach
// (context.Canceled) — leaves the terminal mid-frame with the cursor parked
// inside its dead UI; every message yoloctl prints next (Cobra's "Error:",
// finishAttach's detach notice) would otherwise splice into leftover frame
// rows. The reset re-parks on the bottom row and the trailing newlines put
// a blank separator between the corpse and the message. Embedded in a TUI
// tab, the reset stays on whichever screen the agent died on so the outer
// tab keeps showing the final frame above the message; standalone it also
// returns the host terminal to the main screen so the shell resumes
// normally. Skipped when the agent exited cleanly (it restored the screen
// itself; err == nil prints nothing), when stdout is not a terminal
// (redirected output must not collect escapes), and when the agent never
// painted (pre-HELLO failures on a clean screen).
func postAttachReset(err error, stdoutIsTerminal, agentPainted, embedded bool) string {
	if err == nil || !stdoutIsTerminal || !agentPainted {
		return ""
	}
	if embedded {
		return termio.SessionEndResetInPlace + "\r\n\r\n"
	}
	return termio.SessionEndResetHost + "\r\n\r\n"
}

// paintedWriter passes bytes through and remembers that at least one write
// happened. Atomic because the attach reader goroutine may still be writing
// when Attach returns on a detach (ctx cancellation).
type paintedWriter struct {
	w   io.Writer
	set atomic.Bool
}

func (p *paintedWriter) Write(b []byte) (int, error) {
	if len(b) > 0 {
		p.set.Store(true)
	}
	return p.w.Write(b)
}

func (p *paintedWriter) painted() bool { return p.set.Load() }

// finishAttach translates an interactive attach's outcome: context
// cancellation (SIGINT/SIGTERM — closing the terminal, `kill`, a
// wrapping `timeout`) is a DETACH, the normal way to leave a session,
// not an error. Say what detaching means and exit 0. Everything else
// (session exit status, holder loss) passes through. Runs after
// attachToSession restored the terminal, so the notice renders sanely.
// The reattach hint is always space-qualified so it works verbatim
// regardless of the caller's pinned/default space.
func finishAttach(err error, space, name string) error {
	if errors.Is(err, context.Canceled) {
		cliNotice(logging.Session, "detached — the session keeps running; reattach: yoloctl box attach %s --space %s", name, space)
		return nil
	}
	return err
}

// shouldWarnPostAutoupdate reports whether an attach outcome right after an
// autoupdate deserves warnPostAutoupdateFailure: the update actually ran AND
// the session ended with a nonzero exit (a fresh agent version rejecting
// on-disk state an older one wrote is the usual culprit). A detach
// (finishAttach → nil) or a clean exit warns nothing. ExitError implements
// error on the pointer receiver, so the errors.As target must be **ExitError.
func shouldWarnPostAutoupdate(updated bool, attachErr error) bool {
	if !updated {
		return false
	}
	var exitErr *session.ExitError
	return errors.As(attachErr, &exitErr)
}

// ensureAndAttachSession is the ensure-then-attach tail shared by `box
// attach` and the lifecycle auto-attach
// (create/copy/start/restart/recreate): revive the session as needed, attach
// this terminal, translate a detach into exit 0, and surface the
// post-autoupdate failure correlation. alreadyUpdated seeds that correlation
// for callers whose own pipeline autoupdated the box before attaching
// (ensureAgentSession only updates when IT revives the container).
func ensureAndAttachSession(ctx context.Context, c *container.Client, space, name string, errw io.Writer, noAutoupdate, alreadyUpdated bool, opts sessionStartOptions) error {
	if err := guardOperatorChatExecution(ctx, space, name); err != nil {
		return err
	}
	agentUpdated := alreadyUpdated
	var piResumeToken string
	opts.piResumeAttachToken = &piResumeToken
	agentName, err := ensureAgentSession(ctx, c, space, name, errw, noAutoupdate, &agentUpdated, opts)
	if result, early := startupExitResult(err); early {
		return result
	}
	if err != nil {
		return err
	}
	attachErr := attachToSession(ctx, space, name)
	var dial sessionDialError
	if piResumeToken != "" && ctx.Err() == nil && errors.As(attachErr, &dial) {
		// The holder can close its socket after the readiness check, and it
		// records its exit only after that. Use only a recorded refusal for
		// this launch.
		exit, ok := awaitRecordedExitAfterDial(ctx, c, name)
		if ctx.Err() == nil && ok && exit.LaunchToken == piResumeToken && exit.ExitCode == 1 {
			if remedy := exit.PiResumeRefusal.Remedy(name, space); remedy != "" {
				early := &startupExitError{Box: name, Status: exit.ExitCode, At: exit.ExitedAt, failed: attachErr}
				result, _ := startupExitResult(errors.Join(early, errors.New(remedy)))
				return result
			}
		}
	}
	attachErr = finishAttach(attachErr, space, name)
	if shouldWarnPostAutoupdate(agentUpdated, attachErr) {
		var se *session.ExitError
		if errors.As(attachErr, &se) {
			warnPostAutoupdateFailure(name, agentName, se.Status)
		}
	}
	return attachErr
}

// checkSessionRunRead keeps identification failures distinct from failures
// preparing or running a session on the identified container.
func checkSessionRunRead(ctx context.Context, name, next string, d *container.Details, err error) error {
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
			cliUncertain(err) || workerEffectsUncertain(err) {
			return err
		}
		if isContainerGone(err) {
			return &container.StoppedDuringOperation{Box: name, Next: next}
		}
		return fmt.Errorf("%w: %w", &container.RunUnknown{Box: name, Next: next}, err)
	}
	if !d.Running {
		return &container.StoppedDuringOperation{Box: name, Next: next}
	}
	if d.ID == "" || d.StartedAt == "" {
		return &container.RunUnknown{Box: name, Next: next}
	}
	return nil
}

// inspectSessionRun checks an existing expectation using the same read as
// the prompt or launcher. An unbound caller keeps its ordinary inspection.
func inspectSessionRun(ctx context.Context, c *container.Client, name, next string) (*container.Details, error) {
	d, err := c.Inspect(ctx, name)
	runs := container.ExpectedRunsFrom(ctx)
	if !runs.Has(name) {
		return d, err
	}
	if err := checkSessionRunRead(ctx, name, next, d, err); err != nil {
		return nil, err
	}
	return d, runs.Check(name, d, next)
}

// checkBoundSessionRun reads only when this operation has an existing target.
func checkBoundSessionRun(ctx context.Context, c *container.Client, name, next string) error {
	if !container.ExpectedRunsFrom(ctx).Has(name) {
		return nil
	}
	_, err := inspectSessionRun(ctx, c, name, next)
	return err
}

// Bind to the running container before any later effect through its name.
func bindExpectedSessionRun(ctx context.Context, c *container.Client, name string) error {
	runs := container.ExpectedRunsFrom(ctx)
	if runs == nil {
		return nil
	}
	const next = "the session start"
	d, err := c.Inspect(ctx, name)
	if err := checkSessionRunRead(ctx, name, next, d, err); err != nil {
		return err
	}
	runs.ExpectIfUnset(name, container.RunOf(d))
	return runs.Check(name, d, next)
}

// ensureAgentSession makes the named agentbox have a live session,
// reviving box and session as needed (the deliberate divergence from
// strict kubectl-attach: the session IS the box's main process, so
// ensure-semantics keep day-2 UX one command):
//
//  1. Holder unit active → done.
//  2. Tombstone present → report the detached exit once, clear it.
//  3. Marker without a live unit while the container runs → the holder
//     died and the session is an unrecoverable orphan (spike F2): error,
//     pointing at recreate. yoloctl cannot adopt it and must not start
//     a second session next to it.
//  4. Container stopped → start it (same steps as `box start`,
//     autoupdate included) and clear now-stale session state: a fresh
//     sandbox means the previous session is definitively gone.
//  5. Start the holder unit (argv resolved from the agent definition plus
//     the box's persistent extra args — or the built-in login shell for a
//     generic-shell box) and wait for its socket.
func ensureAgentSession(ctx context.Context, c *container.Client, space, name string, errw io.Writer, noAutoupdate bool, updated *bool, opts sessionStartOptions) (agent string, err error) {
	if !opts.NewSession && holderUnitActiveFn(ctx, c, name) {
		if container.ExpectedRunsFrom(ctx).Has(name) {
			if err := bindExpectedSessionRun(ctx, c, name); err != nil {
				return "", err
			}
		}
		if err := gateWithoutImageBuild(ctx); err != nil {
			return "", err
		}
		bindLiveLaunch(ctx, c, space, name)
		foldLiveLaunch(ctx, space, name)
		if report := reportDetachedStartup(ctx); report != nil {
			report.message = fmt.Sprintf("Box %s: kept the existing session.", name)
		}
		return "", nil
	}

	resolved, err := newBoxStateResolver().ResolveOne(ctx, space, name, boxstate.RuntimeSummary)
	if err != nil {
		return "", err
	}
	if resolved.Declaration == boxstate.DeclarationMissing {
		if resolvedBoxMissing(resolved) {
			// Summary can synthesize an empty row after a failed inventory.
			// Require a missing leaf and a strict read before changing the message.
			_, loadErr := agentbox.Load(space, name)
			if missingBoxAfterLookup(ctx, space, name, loadErr) {
				return "", missingBox(space, name)
			}
		}
		return "", asUserError(fmt.Errorf(
			"no box %q in space %q — create one with `yoloctl box create %s --agent AGENT`",
			name, space, name))
	}
	if resolved.Declaration == boxstate.DeclarationInvalid {
		return "", asUserError(fmt.Errorf("box %q declaration is invalid: %s", name, resolved.ConfigError))
	}
	cfg := resolved.Config
	running := resolved.Runtime == boxstate.RuntimeRunning
	if !running {
		// Start the box only the first time or after this operation's own
		// stop: an expected run that stopped or vanished beside it is not
		// started again. Decided here, before any check or start.
		if err := container.ExpectedRunsFrom(ctx).StartAllowed(name, "starting it again for the session"); err != nil {
			return "", err
		}
	}
	if running {
		if err := bindExpectedSessionRun(ctx, c, name); err != nil {
			return "", err
		}
	}
	// Directive 56: a running privileged box whose endpoint predates the
	// main-session request is restarted by its next managed session start
	// when nothing else runs in it, before this session takes the box's lock.
	if running && !opts.NewSession && (cfg.HasAgent() || len(cfg.SessionCommand) > 0) {
		restarted, err := restartPrivilegedForMainSessionFn(ctx, c, space, name, errw)
		if err != nil {
			return "", sessionEndpointRestartError{err}
		}
		if restarted {
			return ensureAgentSession(ctx, c, space, name, errw, noAutoupdate, updated, opts)
		}
	}

	// A tracked box's conversation record changes only under its box lock,
	// taken inside the command's space-operation lock and held until the
	// holder is bound; agentless, unsupported and manual boxes take no lock.
	tracking, policy, err := sessionTrackingFor(cfg)
	if err != nil {
		return "", err
	}
	if opts.NewSession && tracking == nil {
		return "", asUserError(fmt.Errorf("box %s does not track its agent conversation (resume policy manual or unsupported); --new-session has nothing to replace", name))
	}
	// A stopped box refuses recreate-only drift before any image work; the
	// running branch begins effects only after its holder decisions and the
	// fresh-session image guard below.
	if !running {
		// A pre-native box takes its own remedy before any drift refusal.
		if err := legacyRuntimeFirst(ctx, c, space, name); err != nil {
			return "", refuseLegacyRun(ctx, c, space, name, io.Discard, err, legacyStart)
		}
		if err := refuseRecreateBeforeImageWork(ctx, space, cfg); err != nil {
			return "", err
		}
		warmCtx := ctx
		if resolved.Runtime == boxstate.RuntimeMissing {
			// Creation must retain even a cached image before apply begins.
			// Existing containers instead use their recorded runtime generation.
			warmCtx = defaultCreationContext(ctx, cfg)
		}
		if err := warmBoxBeforeEffects(warmCtx, c, cfg, true); err != nil {
			return "", err
		}
	}
	// Identity decisions need definite holder evidence: an undecidable unit
	// or marker probe refuses before any record change or launch, and
	// --new-session refuses a live holder (only restart replaces one).
	var tracked *trackedLaunch
	var trackedMarker session.Marker
	trackedMarkerPresent := false
	if tracking != nil {
		active, err := holderUnitStateFn(ctx, c, name)
		if err != nil {
			return "", asUserError(fmt.Errorf("cannot tell whether a session runs in box %s (%v); nothing was changed", name, err))
		}
		if active {
			if opts.NewSession {
				return "", asUserError(fmt.Errorf("a session is running in box %s; replace its conversation with yoloctl box restart %s --new-session", name, name))
			}
			if running {
				if err := gateWithoutImageBuild(ctx); err != nil {
					return "", err
				}
			}
			bindLiveLaunch(ctx, c, space, name)
			foldLiveLaunch(ctx, space, name)
			if report := reportDetachedStartup(ctx); report != nil {
				report.message = fmt.Sprintf("Box %s: kept the existing session.", name)
			}
			return "", nil
		}
		// Running or stopped: a stopped box's marker is a holder lost while
		// its box stopped with its session (stop-box), recorded below before
		// it is removed.
		if running || resolved.Runtime == boxstate.RuntimeStopped {
			m, present, err := probeVMMarkerFn(ctx, c, name)
			if err != nil {
				return "", asUserError(fmt.Errorf("cannot tell whether a session of box %s survives (%v); nothing was changed — inspect it, or recover with yoloctl box recreate %s", name, err, name))
			}
			trackedMarker, trackedMarkerPresent = m, present
		}
	}
	// A living holder was handled above. Before any fresh launch, record change,
	// stopped-container start or npm maintenance, classify recipe-image drift
	// through the shared full resolver. A proven tracked marker still takes the
	// existing lost-holder path rather than being treated as a fresh launch.
	if (!trackedMarkerPresent || !running) && (resolved.Runtime == boxstate.RuntimeRunning || resolved.Runtime == boxstate.RuntimeStopped) {
		if err := guardFreshSessionImageFn(ctx, space, name); err != nil {
			return "", err
		}
	}
	if running {
		if err := gateWithoutImageBuild(ctx); err != nil {
			return "", err
		}
	}
	var prepared nativePreparedStart
	defer func() { closeNativeStart(prepared) }()
	stoppedNative := false
	if resolved.Runtime == boxstate.RuntimeStopped {
		prepared, stoppedNative, err = prepareNativeExistingStart(ctx, c, cfg, true)
		if err != nil {
			return "", refuseLegacyRun(ctx, c, space, name, io.Discard, err, legacyStart)
		}
	}
	if tracking != nil {
		if tracked, err = beginTrackedSession(ctx, tracking, space, name); err != nil {
			return "", err
		}
		defer tracked.Release()
	}

	if stoppedNative {
		if err := withdrawNativeStartForwards(ctx, c, name); err != nil {
			return "", err
		}
	}

	// Report the previous session's exit exactly once, then clear the
	// tombstone. The holder writes it on every real exit — also when a
	// client observed the exit live — so the wording must not claim
	// the user was detached. A tracked launch closes first, so a crash
	// before the removal only repeats the close.
	if ts, ok := readVMTombstoneFn(ctx, c, name); ok {
		cliNotice(logging.Session, "previous session exited with status %d at %s; starting a fresh one", ts.ExitCode, ts.ExitedAt.Format(time.RFC3339))
		if tracked != nil {
			cliNotice(logging.Session, "%s", tracked.exitHint(ts))
			if err := tracked.noteExit(ts); err != nil {
				return "", err
			}
		}
		_ = c.Shell(ctx, "sudo", "rm", "-f", session.TombstonePath(name))
	}

	markerPresent := trackedMarkerPresent
	if tracked == nil {
		markerPresent = c.Shell(ctx, "sudo", "test", "-f", session.MarkerPath(name)) == nil
	}
	if running && markerPresent {
		// Box up, marker on disk, no live unit: the holder died (spike
		// F2). The session command may still be running headless, its
		// output drained and its exit status lost; openshell-sandbox has
		// no reattach API, so it cannot be adopted — and starting a
		// second session next to it would be worse.
		if tracked != nil {
			if err := tracked.noteHolderLost(trackedMarker); err != nil {
				return "", err
			}
		}
		return "", asUserError(fmt.Errorf(
			"the session holder for %q died and its session cannot be re-attached (no reattach API in openshell-sandbox). "+
				"Recreate the box to recover — workdir and account state survive: yoloctl box recreate %s",
			name, name))
	}
	if !running && markerPresent {
		// The holder was lost and the box stopped with its session
		// (stop-box): record the lost launch, remove its stale marker, go on.
		if tracked != nil {
			if err := tracked.noteHolderLost(trackedMarker); err != nil {
				return "", err
			}
		}
		if err := removeVMMarkerFn(ctx, c, name); err != nil {
			return "", fmt.Errorf("remove the lost session's marker of %s: %w", name, err)
		}
		cliNotice(logging.Session, "the previous session's holder was lost and the box stopped; starting a fresh one")
	}

	// A missing/mismatched bundle or incompatible Linux loader must fail
	// before starting/rebuilding the container or running npm maintenance.
	if err := ensureSessionBinary(ctx, c); err != nil {
		return "", err
	}

	if !running {
		fresh := false
		switch resolved.Runtime {
		case boxstate.RuntimeMissing:
			if err := preflightAgentboxRuntime(ctx, c, cfg, true); err != nil {
				return "", err
			}
			inspector := agentbox.LiveInspector{Client: c}
			applier := newManagedLiveApplier(c, errw)
			if _, err := agentbox.Reconcile(ctx, cfg, inspector, applier); err != nil {
				return "", err
			}
			fresh = true
		case boxstate.RuntimeStopped:
			if err := preflightAgentboxRuntimeQualified(ctx, c, cfg, true, func(check context.Context, declared *agentbox.Config) (bool, error) {
				if prepared != nil {
					return true, prepared.Check(check, declared)
				}
				return false, nil
			}); err != nil {
				return "", err
			}
			if err := startExistingAgentboxContainerPrepared(ctx, c, cfg, prepared); err != nil {
				return "", err
			}
			fresh = true
		case boxstate.RuntimeUnavailable:
			return "", asUserError(fmt.Errorf("box %q runtime is unavailable in space %q: %s",
				name, space, boxStateReasonField(resolved)))
		default:
			if err := startExistingAgentboxContainer(ctx, c, cfg); err != nil {
				return "", err
			}
		}
		if fresh && tracked != nil {
			if err := tracked.noteSandboxReplaced("the box was started from a stopped or missing runtime"); err != nil {
				return "", err
			}
		}
		if fresh {
			connectStartedChatParticipantFn(ctx, cfg, errw)
		}
		if !noAutoupdate {
			if err := autoupdateAgentboxIfNeeded(ctx, c, name, cfg.Agent, updated); err != nil {
				return "", fmt.Errorf("autoupdate %s: %w", name, err)
			}
		}
		// A fresh sandbox means any leftover marker is stale.
		_ = c.Shell(ctx, "sudo", "rm", "-rf", session.StateDirFor(name))
	}

	// A server child can exit normally while its container keeps running.
	// Such holder-only revival bypasses container preparation, so verify the
	// same current publication here before launching a new server process.
	if spaceenv.Native() && cfg.HasAgent() {
		if details, err := c.Inspect(ctx, name); err == nil && details != nil &&
			details.Name == name && details.Labels[agentbox.LabelSpace] == space &&
			details.Labels[agentbox.LabelAgentbox] == name {
			cfg.ObserveChatLayout(details)
		}
	}
	if err := agentbox.VerifyChatServerStart(cfg, func() (*container.Details, error) {
		return c.Inspect(ctx, name)
	}); err != nil {
		return "", err
	}
	team, err := prepareSessionPromptFn(ctx, c, cfg, errw)
	if err != nil {
		return "", err
	}
	termName, cols, rows := sessionTermGeometry()
	ringBytes, titleTemplate, titleStrip := sessionHolderTuning(ctx, name, space, cfg.Agent, cfg.Account)
	// A managed launch (an agent or a declared session command) learns how
	// its box starts a session (directive 56); a plain shell never asks.
	managed := cfg.HasAgent() || len(cfg.SessionCommand) > 0
	prepareRun := sync.OnceValues(func() (sessionLaunchRun, error) {
		if managed {
			return sessionStartModeFn(ctx, c, name)
		}
		run, programs := runIdentityFn(ctx, c, name)
		return sessionLaunchRun{mode: startExec, run: run, programs: programs}, nil
	})
	ctx = context.WithValue(ctx, agyLaunchCatalogKey{}, agyCatalogLookup(func() (modelcatalog.AgyCatalog, string) {
		prepared, err := prepareRun()
		if err != nil {
			return nil, ""
		}
		installed, models := readAgySelection(ctx, cfg, prepared.run.ContainerID)
		return models, installed.Version
	}))
	var piResumeSpace string
	start := func(argv []string, token string, selection *session.ModelSelection, resumeID string) (*controller.ListenerStart, error) {
		if !managed {
			cliInfo(logging.Session, "%s", plainShellInfo(name))
		}
		prepared, err := prepareRun()
		if err != nil {
			return nil, err
		}
		mode, run, programs := prepared.mode, prepared.run, prepared.programs
		live := promptLaunchConfig(cfg, team)
		listener, err := planCodexResumeListener(ctx, live, prepared.details, opts.NewSession, resumeID)
		if err != nil {
			return nil, err
		}
		var mainRecord, mainRecordSHA string
		if mode == startMain {
			// The holder's exit-status fallback reads PID 1's record for
			// exactly this run's generation, selected and verified here.
			if mainRecord, mainRecordSHA, err = mainRecordFn(ctx, c, name); err != nil {
				return nil, fmt.Errorf("read the runtime generation of box %s: %w", name, err)
			}
		}
		err = startSessionHolder(ctx, c, name, session.UnitSpec{
			Agentbox:         name,
			Argv:             sessionTerminalIdentity(ctx).Command(argv),
			Term:             termName,
			Cols:             cols,
			Rows:             rows,
			RingBytes:        ringBytes,
			TitleTemplate:    titleTemplate,
			TitleStrip:       titleStrip,
			HostIntegration:  true,
			BrowserMount:     programs.Browser,
			ImagePasteMount:  programs.ImagePaste,
			HostWorkdir:      sessionHostWorkdir(cfg.Workdir),
			Run:              run,
			LaunchToken:      token,
			PiResumeSpace:    piResumeSpace,
			CodexListener:    listener,
			ModelSelection:   selection,
			StartMain:        mode == startMain,
			MarkMain:         mode == startMarked,
			MainRecord:       mainRecord,
			MainRecordSHA256: mainRecordSHA,
		})
		if err == nil && piResumeSpace != "" && opts.piResumeAttachToken != nil {
			*opts.piResumeAttachToken = token
		}
		// If setup's reply is lost, settlement can still prove this launch
		// using its exact marker and report the same starter decision.
		return sessionListenerStart(ctx, live, prepared.details, opts.NewSession, resumeID), err
	}
	if tracked != nil {
		if err := tracked.observeCurrentLaunch(ctx, cfg); err != nil {
			return "", err
		}
		kind, err := tracked.plan(opts, errw)
		if err != nil {
			return "", err
		}
		if kind != "" {
			if kind == agentsession.KindResume && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.RecipeHolderExtension {
				piResumeSpace = space
			}
			tracked.team = team
			return cfg.Agent, tracked.launch(ctx, c, cfg, kind, start)
		}
	}
	err = startUntracked(func(token string) error {
		var binding string
		if managed && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.RecipeHolderExtension {
			var err error
			binding, err = preparePiRecipeBinding(ctx, c, cfg, token)
			if err != nil {
				return err
			}
		}
		argv, selection, err := resolveSessionArgvWithPiBinding(ctx, cfg, binding, team)
		if err != nil {
			return err
		}
		listenerStart, startErr := start(argv, token, selection, "")
		capture := controller.LifecycleCaptureFrom(ctx).Record != nil
		var marker session.Marker
		if startup := detachedStartupFrom(ctx); managed && startup != nil {
			marker, _, startErr = detachedLaunchResult(ctx, c, name, token, startup, startErr)
		} else if startErr == nil && managed && capture {
			marker, _ = readVMMarkerFn(ctx, c, name)
		}
		if startErr != nil {
			return startErr
		}
		if marker.LaunchToken == token {
			if capture {
				mode := ""
				if cfg.HasAgent() {
					mode = "manual"
				}
				reportSessionStarted(ctx, c, cfg, token, marker.Identity(), 0, mode, "", listenerStart)
			}
			if report := reportDetachedStartup(ctx); report != nil {
				report.message = fmt.Sprintf("Box %s: conversation tracking is off (%s).", name, policyPhrase(policy.Describe()))
			}
		}
		return nil
	})
	return cfg.Agent, err
}

// startUntracked gives an untracked launch its own token too, so its
// startup exit can be told apart from an older session's record. Nothing
// reserves or settles it.
func startUntracked(start func(string) error) error {
	token, err := agentsession.NewToken()
	if err != nil {
		return err
	}
	return start(token)
}

// startupExitResult is the attach's result for a session that ran and ended
// before the attach connected: its own status, as if it had been attached
// (0 is success), with one sentence saying so. Nothing else is started or
// dialed. Only the attach translates it; any other caller keeps the startup
// failure. Joined with another error (a failed settlement), that error stays
// shown and the status still classifies the exit.
func startupExitResult(err error) (error, bool) {
	var early *startupExitError
	if !errors.As(err, &early) {
		return nil, false
	}
	cliInfo(logging.Session, "%s", early.sentence())
	// The evidence a client acts on (box use) must cross at every log level:
	// a detail record always does, and is displayed only at debug.
	logging.L().LogAttrs(context.Background(), slog.LevelInfo, fmt.Sprintf("recorded startup exit status %d", early.Status),
		prettylog.Actor(logging.Session), slog.Bool(prettylog.KeyDetail, true), slog.Int(StartupExitKey, early.Status))
	rest := withoutStartupExit(err)
	switch {
	case rest == nil && early.Status == 0:
		return nil, true
	case rest == nil:
		// Shown once: the sentence above is its presentation.
		return &cliRenderedError{&startupExitStatus{Status: early.Status}}, true
	case early.Status == 0:
		return rest, true
	}
	return &startupExitStatus{Status: early.Status, Err: rest}, true
}

// StartupExitKey marks the worker's record of a session that exited before
// its attach connected; its value is the recorded status.
const StartupExitKey = "startup_exit"

// startupExitStatus is the attach's nonzero result for a startup exit. It
// classifies as that status; with Err (a failed settlement) only Err is shown.
type startupExitStatus struct {
	Status int
	Err    error
}

func (e *startupExitStatus) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return (&session.ExitError{Status: e.Status}).Error()
}

func (e *startupExitStatus) Unwrap() []error {
	errs := []error{&session.ExitError{Status: e.Status}}
	if e.Err != nil {
		errs = append(errs, e.Err)
	}
	return errs
}

// withoutStartupExit is err without its startup exit (errors.Join of it and
// other errors keeps the others); nil when nothing else is left.
func withoutStartupExit(err error) error {
	if _, ok := err.(*startupExitError); ok {
		return nil
	}
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var rest []error
		for _, e := range j.Unwrap() {
			if e = withoutStartupExit(e); e != nil {
				rest = append(rest, e)
			}
		}
		return errors.Join(rest...)
	}
	return err
}

func sessionHostWorkdir(w agentbox.Workdir) string {
	if w.IsHost() {
		return w.MountSource()
	}
	return ""
}

// resolveSessionArgv rebuilds the persisted session command line: for a real
// agent, the profile command + the profile's DefaultArgs + the box's
// AgentExtraArgs, with the profile's required_env prefix applied (so claude's
// ~/.claude.json relocation also holds on recreate/attach, not just on the
// initial run). A generic-shell box (agent none) revives yoloctl's built-in
// login shell unless SessionCommand supplies explicit argv. A box originally
// run with a custom positional `-- COMMAND` revives with these defaults —
// argv is not persisted (documented in `box attach --help`).
func resolveSessionArgv(ctx context.Context, cfg *agentbox.Config) ([]string, *session.ModelSelection, error) {
	return resolveSessionArgvWithPiBinding(ctx, cfg, "", agentbox.PromptLaunch{})
}

func resolveSessionArgvWithPiBinding(ctx context.Context, cfg *agentbox.Config, piBinding string, team agentbox.PromptLaunch) ([]string, *session.ModelSelection, error) {
	if !cfg.HasAgent() {
		if len(cfg.SessionCommand) > 0 {
			return applyRequiredEnv(nil, append([]string(nil), cfg.SessionCommand...)), nil, nil
		}
		return applyRequiredEnv(nil, genericShellArgv()), nil, nil
	}
	profile, err := lookupBoxAgentProfile(cfg.Agent)
	if err != nil {
		return nil, nil, err
	}
	prompt := team
	if agentprofile.ModelAdapterFor(profile.Adapter) == agentprofile.ModelPi && piSubcommand(slices.Concat(profile.DefaultArgs, cfg.AgentExtraArgs)) {
		prompt.File, piBinding = "", ""
	}
	profile, unset, err := sessionPromptProfile(cfg, profile, prompt)
	if err != nil {
		return nil, nil, err
	}
	argv := append([]string{profile.Command}, profile.DefaultArgs...)
	argv = append(argv, cfg.AgentExtraArgs...)
	argv, selection, profile := selectManagedModel(ctx, cfg, profile, "", argv)
	if piBinding != "" {
		argv = piRecipeArgv(argv, piBinding, "", "")
	}
	return agentLaunchArgv(profile, cfg, false, "", argv, team, unset...), selection, nil
}

// sessionHolderTuning reads tui.yaml for a new holder: the replay-ring
// size and the box title template, expanded for this box's identity and
// agent icon, plus the icon the holder strips from agent titles.
// Zero values (no file / unset / unreadable) keep the holder defaults —
// 1 MiB ring, "<box>: <title>" composition. An invalid template or icon
// warns once and falls back to the default composition rather than
// blocking the session. Applied at holder start only — never
// retroactively.
func sessionHolderTuning(ctx context.Context, box, space, agent, account string) (ringBytes int, titleTemplate, titleStrip string) {
	t := &config.TUI{}
	icons := t.AgentIconGlyphs()
	if spaceenv.Native() {
		if prefs, _ := ctx.Value(controllerSessionKey{}).(*controller.SessionPreferences); prefs != nil {
			t.Session = config.TUISession{RingBufferBytes: prefs.RingBytes, BoxTitleTemplate: prefs.TitleTemplate}
			icons = prefs.AgentIcons // already resolved against the defaults host-side
		}
	} else {
		var err error
		t, err = config.LoadTUI()
		if err != nil {
			return 0, "", ""
		}
		icons = t.AgentIconGlyphs()
	}
	expanded, strip, err := session.ExpandBoxTitleTemplate(t.GetBoxTitleTemplate(), box, space, agent, account, icons[agent])
	if err != nil {
		cliWarn(logging.Session, "Using the default tab title. Check box_title_template and agent_icons in tui.yaml: %v", err)
		expanded, strip = "", ""
	}
	return t.Session.RingBufferBytes, expanded, strip
}

// sessionTermGeometry reports the local terminal's TERM and size for a
// holder's initial PTY. Zero values let the holder defaults apply (the
// first attach RESIZE corrects geometry anyway).
func sessionTermGeometry() (termName string, cols, rows int) {
	termName = os.Getenv("TERM")
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		if c, r, err := term.GetSize(fd); err == nil {
			cols, rows = c, r
		}
	}
	return termName, cols, rows
}

// sessionStatus is the probed session state for `box show`.
type sessionStatus struct {
	// State: "running" (holder unit active), "exited" (tombstone — the
	// agent ended while detached and nobody attached since), "lost"
	// (marker without a live holder while the box runs: the holder died
	// and the agent is an unrecoverable orphan, spike F2), or "none".
	State    string
	ExitCode int
	ExitedAt time.Time
}

// sessionSummaryLine renders a sessionStatus for the human-readable
// `box show` view.
func sessionSummaryLine(s sessionStatus, name string) string {
	switch s.State {
	case "running":
		return fmt.Sprintf("running (join it: yoloctl box attach %s)", name)
	case "exited":
		return fmt.Sprintf("session exited with status %d at %s (next attach starts fresh)",
			s.ExitCode, s.ExitedAt.Format(time.RFC3339))
	case "lost":
		return fmt.Sprintf("lost — holder died, session unrecoverable (recover: yoloctl box recreate %s)", name)
	default:
		return "none (start one: yoloctl box attach " + name + ")"
	}
}

// startupExitError is a session that exited before its attach connected,
// proven by a complete tombstone carrying this launch's token. To every
// caller but the attach it is the startup failure it always was.
type startupExitError struct {
	Box             string
	Status          int
	At              time.Time
	failed          error
	piResumeRefusal session.PiResumeRefusal
}

func (e *startupExitError) sentence() string {
	return fmt.Sprintf("The session of %s exited with status %d at %s before the attach connected.", e.Box, e.Status, e.At.Format(time.RFC3339))
}

func (e *startupExitError) Error() string { return e.failed.Error() }

// holderRefusalError carries a refusal proven by the holder's own record.
type holderRefusalError struct{ error }

func (e *holderRefusalError) Unwrap() error { return e.error }

// detachedLaunchResult decides the startup outcome from evidence scoped to
// this dispatch. An exit takes precedence while the holder removes its marker.
func detachedLaunchResult(ctx context.Context, c *container.Client, name, token string, startup *detachedStartup, startErr error) (session.Marker, *startupExitError, error) {
	var refused *holderRefusalError
	if (startErr != nil && !startup.dispatched) || errors.As(startErr, &refused) {
		return session.Marker{}, nil, startErr
	}
	var early *startupExitError
	if errors.As(startErr, &early) {
		return session.Marker{}, early, startErr
	}
	marker, hasMarker := readVMMarkerFn(ctx, c, name)
	if ts, ok := readVMRecordedExitFn(ctx, c, name); ok && ts.LaunchToken == token {
		early = &startupExitError{
			Box: name, Status: ts.ExitCode, At: ts.ExitedAt, piResumeRefusal: ts.PiResumeRefusal,
			failed: errors.New("the holder recorded its exit"),
		}
		return session.Marker{}, early, errors.Join(startErr, early)
	}
	if hasMarker && marker.LaunchToken == token && marker.Identity() != "" {
		return marker, nil, startErr
	}
	message := fmt.Sprintf("could not determine whether the session for box %s started (no matching holder marker or recorded exit)", name)
	if operation := controllerRequestID(ctx); operation != "" {
		message += " in operation " + operation
	}
	cause := errors.New(message)
	if startErr != nil {
		cause = fmt.Errorf("%s: %w", message, startErr)
	}
	return session.Marker{}, nil, &controller.EffectsUncertain{Cause: cause}
}

// waitForAttachSocket waits for a freshly started holder to bring up
// its attach socket, failing fast when the unit died on startup. A holder
// that recorded this launch's exit (token) reports that exit instead.
func waitForAttachSocket(ctx context.Context, c *container.Client, name, token string) (err error) {
	if ctx.Value(controllerOwnedSetupKey{}) == true {
		// An authorized attach setup can outlive its client while it holds
		// the operation guard. A silent holder must release that wait.
		timeout := ownedHolderStartupTimeout
		expired := fmt.Errorf("session holder for %s did not open its attach socket within %s", name, timeout)
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, timeout, expired)
		defer func() {
			if errors.Is(err, context.DeadlineExceeded) && context.Cause(ctx) == expired {
				err = expired
			}
			cancel()
		}()
	}
	for ctx.Err() == nil {
		if c.Shell(ctx, "sudo", "test", "-S", session.SocketPath(name)) == nil {
			return ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !session.HolderUnitActive(ctx, c, name) {
			if err := ctx.Err(); err != nil {
				return err
			}
			// Directive 61: the holder's own refusal names the reason.
			r, refused := session.ReadVMRefusal(ctx, c, name)
			if err := ctx.Err(); err != nil {
				return err
			}
			if refused && r.Reason == session.RefusalNoMkfifo {
				_ = c.Shell(ctx, "sudo", "rm", "-f", session.RefusalPath(name))
				return &holderRefusalError{asUserError(fmt.Errorf("box %s's image has no mkfifo (install coreutils in the image); a session cannot be started in it", name))}
			}
			failed := fmt.Errorf("session holder for %s exited during startup (unit %s; logs: `%s` in the space VM)",
				name, session.UnitName(name), vmservice.LogHint(c, session.UnitName(name)))
			if token != "" {
				ts, ok := readVMRecordedExitFn(ctx, c, name)
				if err := ctx.Err(); err != nil {
					return err
				}
				if ok && ts.LaunchToken == token {
					return &startupExitError{
						Box: name, Status: ts.ExitCode, At: ts.ExitedAt, failed: failed,
						piResumeRefusal: ts.PiResumeRefusal,
					}
				}
			}
			return failed
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return ctx.Err()
}

// Identity is captured at launch. Reattaching cannot change a running process's
// environment; it does not change the holder's TERM or terminal query ownership.
func sessionTerminalIdentity(ctx context.Context) termio.TerminalIdentity {
	if spaceenv.Native() {
		if prefs, _ := ctx.Value(controllerSessionKey{}).(*controller.SessionPreferences); prefs != nil {
			return prefs.Terminal
		}
		return termio.TerminalIdentity{}
	}
	return termio.CurrentTerminalIdentity()
}

// startSessionHolder starts the box's holder and waits for its socket. The
// holder is started by box name and dials the name-based socket, so a
// replacement would accept it: the box's container is compared with the run
// the operation read or started right before (no holder starts otherwise).
func startSessionHolder(ctx context.Context, c *container.Client, name string, spec session.UnitSpec) error {
	if err := checkBoundSessionRun(ctx, c, name, "the session start"); err != nil {
		return err
	}
	// Only this start's holder may leave a refusal record (directive 61).
	if err := c.Shell(ctx, "sudo", "rm", "-f", session.RefusalPath(name)); err != nil {
		return fmt.Errorf("remove the previous session refusal of %s: %w", name, err)
	}
	if startup := detachedStartupFrom(ctx); startup != nil {
		startup.dispatched = true
	}
	if err := startHolderUnitFn(ctx, c, spec); err != nil {
		return fmt.Errorf("start session holder for %s: %w", name, err)
	}
	return waitForAttachSocket(ctx, c, name, spec.LaunchToken)
}

// readVMRecordedExitFn reads a complete tombstone; tests replace it.
var readVMRecordedExitFn = session.ReadVMRecordedExit

// attachSocketPresentFn reports whether the holder's attach socket exists;
// tests replace it.
var attachSocketPresentFn = func(ctx context.Context, c *container.Client, name string) bool {
	return c.Shell(ctx, "sudo", "test", "-S", session.SocketPath(name)) == nil
}

// recordedExitRecheck is the pause between reads while a holder that closed
// its socket has not yet recorded its exit.
var recordedExitRecheck = 200 * time.Millisecond

// awaitRecordedExitAfterDial reads the recorded exit after a failed dial.
// A holder closes its attach socket when the agent's output ends, then
// waits for the exit status and records it. While the socket is gone and
// the holder still runs, the exit is on its way: read again, under the
// caller's context. A present socket (another dial failure) or an ended
// holder gets no further wait.
func awaitRecordedExitAfterDial(ctx context.Context, c *container.Client, name string) (session.Tombstone, bool) {
	if ctx.Value(controllerOwnedSetupKey{}) == true {
		// An owned attach setup can outlive its client while it holds the
		// operation guard: as for the socket wait and the dial, the
		// fail-safe ends this one wait.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, attachSetupFailSafe)
		defer cancel()
	}
	for {
		exit, ok := readVMRecordedExitFn(ctx, c, name)
		if ok || ctx.Err() != nil || attachSocketPresentFn(ctx, c, name) {
			return exit, ok
		}
		if !holderUnitActiveFn(ctx, c, name) {
			// The holder may have ended after the read: its record, if
			// any, is complete now.
			return readVMRecordedExitFn(ctx, c, name)
		}
		select {
		case <-ctx.Done():
			return session.Tombstone{}, false
		case <-time.After(recordedExitRecheck):
		}
	}
}

// startHolderUnitFn starts the holder unit; tests replace it.
var startHolderUnitFn = session.StartHolderUnit

// guardFreshSessionImageFn and removeVMMarkerFn are seams of the session
// start; tests replace them.
var guardFreshSessionImageFn = guardFreshSessionImage

var removeVMMarkerFn = func(ctx context.Context, c *container.Client, name string) error {
	return c.Shell(ctx, "sudo", "rm", "-f", session.MarkerPath(name))
}

// plainShellInfo is the info line of an attach that starts a box's plain
// shell (no agent, no session_command): the box does not stop with it.
func plainShellInfo(name string) string {
	return fmt.Sprintf("box %s has no session process: this shell is temporary and the box keeps running after it (stop it with: yoloctl box stop %s)", name, name)
}

// sessionStartMode is how a managed session starts in a box's current run
// (contract M-b sections 2, 7 and 8).
type sessionStartMode int

const (
	// startMain: the box's main process takes the session (launcher or
	// privileged main-session request); the box stops when it ends.
	startMain sessionStartMode = iota + 1
	// startExec: today's start; the box does not stop with the session.
	startExec
	// startMarked: a privileged box's main session: today's exec after the
	// endpoint's main-session request; the endpoint stops the box after it.
	startMarked
)

// mainRecordFn names a main start's selected generation (record.json and the
// verified record's hash) for the box's current container; tests replace it.
// runIdentityOf names the box run a new holder serves, for the sign-in
// callback check; a stopped or unnamed container leaves it empty.
func runIdentityOf(d *container.Details) session.RunIdentity {
	if d == nil {
		return session.RunIdentity{}
	}
	run := session.RunIdentity{ContainerID: d.ID, PID: d.PID, StartedAt: d.StartedAt}
	if !d.Running || !run.Valid() {
		return session.RunIdentity{}
	}
	return run
}

// runIdentityFailSafe ends the one optional inspect a plain shell's start
// makes for the callback check, where an attach can outlive its viewer;
// earlier cancellation still applies and expiry leaves the identity empty.
const runIdentityFailSafe = 2 * time.Minute

// runIdentityFn reads the run identity for a start that made no inspect of
// its own (a plain shell); the session starts either way.
var runIdentityFn = func(ctx context.Context, c *container.Client, name string) (session.RunIdentity, agentbox.HostPrograms) {
	ctx, cancel := context.WithTimeout(ctx, runIdentityFailSafe)
	defer cancel()
	d, err := c.Inspect(ctx, name)
	if err != nil {
		return session.RunIdentity{}, agentbox.HostPrograms{}
	}
	run := runIdentityOf(d)
	if !run.Valid() {
		return run, agentbox.HostPrograms{}
	}
	return run, agentbox.HostProgramsReady(d)
}

var mainRecordFn = func(ctx context.Context, c *container.Client, name string) (string, string, error) {
	d, err := inspectSessionRun(ctx, c, name, "the session start")
	if err != nil {
		return "", "", fmt.Errorf("read box %s before its session: %w", name, err)
	}
	return agentbox.MainRecord(ctx, c, name, d)
}

// boxLauncherFn reads what a box offers a managed session; tests replace it.
var boxLauncherFn = agentbox.BoxLauncher

type sessionLaunchRun struct {
	mode     sessionStartMode
	run      session.RunIdentity
	programs agentbox.HostPrograms
	details  *container.Details
}

// sessionStartModeFn decides a managed launch's start mode; tests replace it.
var sessionStartModeFn = sessionStartModeOf

// sessionStartModeOf uses one inspection for the mode, holder identity and
// listener plan. An unreadable record is an error, never "old".
func sessionStartModeOf(ctx context.Context, c *container.Client, name string) (sessionLaunchRun, error) {
	d, err := inspectSessionRun(ctx, c, name, "the session start")
	if err != nil {
		return sessionLaunchRun{}, fmt.Errorf("read box %s before its session: %w", name, err)
	}
	run := sessionLaunchRun{mode: startMain, run: runIdentityOf(d), details: d}
	support, err := boxLauncherFn(ctx, c, name, d)
	if err != nil {
		return sessionLaunchRun{}, fmt.Errorf("read how box %s starts a session: %w", name, err)
	}
	if run.run.Valid() {
		run.programs = agentbox.HostProgramsReady(d)
	}
	if support.RuntimeNeedsRecreate {
		warnStartModeOnce(ctx, agentbox.RecreateWarningFor(name, damagedProgramSetFn(c.Env())))
	}
	switch {
	case support.NeedsRecreate:
		warnStartModeOnce(ctx, agentbox.RecreateWarningFor(name, damagedProgramSetFn(c.Env())))
		run.mode = startExec
	case support.NeedsRestart:
		warnStartModeOnce(ctx, agentbox.RestartWarning(name))
		run.mode = startExec
	case support.Privileged:
		run.mode = startMarked
	}
	return run, nil
}

// restartPrivilegedForMainSessionFn is the directive-56 automatic restart;
// tests replace it.
var restartPrivilegedForMainSessionFn = restartPrivilegedForMainSession

// restartPrivilegedForMainSession restarts a running privileged box whose
// endpoint predates the main-session request, with one info line, when
// nothing else runs in it: no live holder (the caller checked) and no
// process in the container besides its PID 1, from one complete read tied to
// the same run. Any read failure or change is "something may run": the
// warning only, no restart. It reports whether it restarted.
func restartPrivilegedForMainSession(ctx context.Context, c *container.Client, space, name string, errw io.Writer) (bool, error) {
	d, err := c.Inspect(ctx, name)
	if err != nil {
		return false, nil // the session's own reads decide
	}
	support, err := boxLauncherFn(ctx, c, name, d)
	if err != nil || !support.NeedsRestart {
		return false, nil
	}
	others, err := otherContainerProcessesFn(d.PID)
	after, afterErr := c.Inspect(ctx, name)
	sameRun := afterErr == nil && after.ID == d.ID && after.PID == d.PID && after.StartedAt == d.StartedAt && after.Running
	if err != nil || !sameRun || others != 0 {
		warnStartModeOnce(ctx, agentbox.RestartWarning(name))
		return false, nil
	}
	if err := restartForMainSessionFn(ctx, c, space, name, errw); err != nil {
		return true, err
	}
	cliInfo(logging.Box, "box %s was restarted to run this yoloctl version", name)
	return true, nil
}

// otherContainerProcessesFn counts a container's other processes; tests
// replace it.
var otherContainerProcessesFn = agentbox.OtherContainerProcesses

// restartForMainSessionFn is the ordinary box restart without attach; tests
// replace it.
var restartForMainSessionFn = restartForMainSession

// A failed endpoint restart is a box lifecycle error.
type sessionEndpointRestartError struct{ error }

func (e sessionEndpointRestartError) Unwrap() error { return e.error }

// restartForMainSession uses the shared stop and start core under the
// privileged-restart authorization. The current session setup owns the
// preflight and launch.
func restartForMainSession(ctx context.Context, c *container.Client, space, name string, errw io.Writer) error {
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetOut(errw)
	cmd.SetErr(errw)
	restartCtx, err := authorizePrivilegedRestart(ctx, c, space, name)
	if err != nil {
		return err
	}
	if err := preflightAgentboxRestart(ctx, c, space, name, false, nil); err != nil {
		return refuseLegacyRun(ctx, c, space, name, errw, err, legacyRestart)
	}
	if err := checkBoundSessionRun(ctx, c, name, "the restart's stop"); err != nil {
		return err
	}
	if err := stopAgentboxRuntime(ctx, c, space, name, errw); err != nil && !containerAbsenceProven(ctx, name, err) {
		return err
	}
	cmd.SetContext(restartCtx)
	return startAgentboxCore(cmd, space, name, true, true, false, nil, false)
}

type expectedHolderKey struct{}

// withExpectedHolder binds an attachment to the holder incarnation a chat
// action observed: the holder admits the view only if it is that one.
func withExpectedHolder(ctx context.Context, holder string) context.Context {
	return context.WithValue(ctx, expectedHolderKey{}, holder)
}

func expectedHolder(ctx context.Context) string {
	holder, _ := ctx.Value(expectedHolderKey{}).(string)
	return holder
}

// sessionDialError is a failure to reach the holder's socket.
type sessionDialError struct{ err error }

func (e sessionDialError) Error() string { return e.err.Error() }
func (e sessionDialError) Unwrap() error { return e.err }
