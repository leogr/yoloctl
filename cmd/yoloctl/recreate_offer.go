package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// recreateOfferKind says which command asks, because each skips a different
// case: a running box's start returns as already running and an attach to a
// running box joins or decides in the worker.
type recreateOfferKind int

const (
	offerStart recreateOfferKind = iota
	offerRestart
	offerAttach
)

// recreateOfferInteractive is true only when a person can answer at the
// terminal, and never in a tab a chip opened: a recreate the chip did not
// show is a separate decision (its own chip or command); tests replace it.
var recreateOfferInteractive = func(cmd *cobra.Command) bool {
	return presented == nil && stdinIsTerminal(cmd.InOrStdin()) && term.IsTerminal(int(os.Stdout.Fd()))
}

const recreateOfferInspectTimeout = 30 * time.Second

// offerRecreate runs before the original request is sent, while the host
// still owns the terminal (no request, reader or view started yet). It reads
// the box through the read-only box.inspect (the same Diff as box diff) and,
// only for an affirmative recreate strategy, asks once. A yes sends `box recreate NAME --force --no-attach`
// through normal routing; the caller then sends its original request
// unchanged. A no, an unreadable inspect or any other strategy changes
// nothing: the original request is sent and the worker refuses drift before
// any image work.
func offerRecreate(cmd *cobra.Command, target controllerTarget, box string, kind recreateOfferKind, flags map[string][]string) error {
	return offerRecreateWithin(cmd.Context(), cmd, target, box, kind, flags, recreateOfferInspectTimeout)
}

func offerRecreateWithin(ctx context.Context, cmd *cobra.Command, target controllerTarget, box string, kind recreateOfferKind, flags map[string][]string, inspectWait time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !recreateOfferInteractive(cmd) {
		return nil
	}
	var report struct {
		Identity inspectIdentity  `json:"identity"`
		Manifest *inspectManifest `json:"manifest"`
		Runtime  *inspectRuntime  `json:"runtime"`
		Drift    inspectDrift     `json:"drift"`
	}
	raw := boundedBuffer{Limit: 4 << 20}
	probe, cancel := context.WithTimeout(ctx, inspectWait)
	inspect := controller.Request{ID: rand.Text(), Method: "box.inspect", Space: target.Space, Args: []string{box}, Dash: -1, Flags: map[string][]string{"json": {"true"}}}
	err := target.Call(probe, inspect, controller.ClientIO{Out: &raw, Err: &boundedBuffer{Limit: 64 << 10}})
	cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err != nil || json.Unmarshal(raw.Bytes(), &report) != nil {
		return nil // not evidence: the worker's early refusal still applies
	}
	if report.Identity.ChatMove != "" {
		// The old server box of a room that still has to move: no prompt.
		// The worker refuses the request with the one remedy.
		return nil
	}
	if report.Identity.LegacyRuntime {
		// A pre-native box is never started or restarted: the worker refuses
		// (stopping a running one first), and offerLegacyRecreate asks then.
		return nil
	}
	if !canOfferSession(report.Identity.Agent, report.Manifest, sessionOverride(flags)) {
		// The worker will refuse this override before it can launch.
		return nil
	}
	recreate := func() error {
		return sendRecreateWithContext(ctx, cmd, target, box, flagTrue(flags, "no-autoupdate"), false, sessionOverride(flags))
	}
	// No box recreate works on a damaged copy of this VM's box programs: in
	// place of a prompt, one warning names the space recreation, and the
	// command goes on as after "no".
	offer := func(facts, question string) (bool, error) {
		if report.Drift.ProgramSetDamage != "" {
			cliWarn(logging.Box, "%s", report.Drift.ProgramSetDamage)
			return false, nil
		}
		if recreateLaunchesPrivileged(report.Manifest, report.Runtime) {
			if target.Operator {
				return false, nil // only the host can: the worker answers the request
			}
			facts += "\n" + spaceview.PrivilegedStartWarning
		}
		return promptYesNo(ctx, facts+"\n"+question, cmd.InOrStdin(), cmd.ErrOrStderr())
	}
	running := report.Identity.RuntimeState == string(boxstate.RuntimeRunning)
	strategy := report.Drift.Strategy
	roomServer := report.Runtime != nil && report.Runtime.Labels[managedchat.RoleLabel] == "server"
	if report.Drift.DefaultHelperChange && !roomServer && startsManagedSession(report.Identity, report.Manifest, kind) {
		review := agentbox.DefaultHelperChange + "\n" + recreationEffects
		if report.Drift.Reason != "" {
			review += "\n" + report.Drift.Reason
		}
		ok, err := offer(review, fmt.Sprintf("Recreate box %s now using its saved declaration? [y/N]: ", box))
		if err != nil || !ok {
			return err
		}
		return recreate()
	}
	affirmative := strategy == "recreate"
	if !affirmative || running && (kind == offerStart || kind == offerAttach) {
		// Directive 56: a box created before the session launcher is offered its
		// recreate when this request starts a new managed session. Its own
		// rule, not the drift offer's running-box shortcut.
		if !launcherRecreateOffered(report.Identity, report.Manifest, report.Drift, kind) {
			return nil
		}
		ok, err := offer(agentbox.RecreateWarning(target.Space, box)+".", "Recreate now? [y/N]: ")
		if err != nil || !ok {
			return err
		}
		return recreate()
	}
	extra := ""
	if running {
		extra += "; its running session ends"
	}
	ok, err := offer(fmt.Sprintf("box %s requires recreation (%s).", box, report.Drift.Reason),
		fmt.Sprintf("Recreate it now? Its container is replaced: the workdir and the account's native data are kept, other files in the container are lost%s. [y/N]: ", extra))
	if err != nil || !ok {
		return err
	}
	return recreate()
}

// boxLegacyRecreateOffer selects a request whose refusal for a pre-native box
// is offered recreation: one that needs a new run (start, restart, attach,
// whatever its attach flags) or, with apply, a policy apply (set, reconcile)
// that restarts a running box. A chat-guarded attach is never offered.
func boxLegacyRecreateOffer(req controller.Request) (box string, apply, ok bool) {
	if len(req.Args) == 0 {
		return "", false, false
	}
	switch req.Method {
	case "box.start", "box.restart":
	case "box.attach":
		for _, name := range append([]string{"chat-allow-start"}, chatAttachIdentityFlags...) {
			if len(req.Flags[name]) > 0 {
				return "", false, false
			}
		}
	case "box.set", "box.reconcile":
		if flagTrue(req.Flags, "dry-run") {
			return "", false, false
		}
		apply = true
	default:
		return "", false, false
	}
	return req.Args[0], apply, true
}

type legacyBoxInspection struct {
	Identity inspectIdentity  `json:"identity"`
	Manifest *inspectManifest `json:"manifest"`
}

func inspectLegacyBox(cmd *cobra.Command, target controllerTarget, box string) (legacyBoxInspection, bool) {
	var report legacyBoxInspection
	raw := boundedBuffer{Limit: 4 << 20}
	ctx, cancel := context.WithTimeout(cmd.Context(), recreateOfferInspectTimeout)
	defer cancel()
	inspect := controller.Request{ID: rand.Text(), Method: "box.inspect", Space: target.Space, Args: []string{box}, Dash: -1, Flags: map[string][]string{"json": {"true"}}}
	if err := target.Call(ctx, inspect, controller.ClientIO{Out: &raw, Err: &boundedBuffer{Limit: 64 << 10}}); err != nil || json.Unmarshal(raw.Bytes(), &report) != nil {
		return legacyBoxInspection{}, false
	}
	return report, true
}

// legacyRuntimeRunning reports a read showing a running pre-native box.
func legacyRuntimeRunning(cmd *cobra.Command, target controllerTarget, box string) bool {
	report, ok := inspectLegacyBox(cmd, target, box)
	return ok && report.Identity.LegacyRuntime && report.Identity.RuntimeState == string(boxstate.RuntimeRunning)
}

// offerLegacyRecreate runs after a selected request for a pre-native box
// failed and its refusal was printed. It asks only a person at the terminal,
// only for the known outcome the worker typed on its final record (a
// pre-native refusal whose box a read showed stopped: ExitError.Remedy, with
// no uncertain state), and only when a fresh read still shows the box
// pre-native and stopped. A lost reply, an unknown result, an unrelated error
// or an unconfirmed stop asks nothing and is returned unchanged, whatever a
// later read shows. A requested fresh conversation keeps the refusal, asking
// nothing, unless the read shows an agent box that tracks its conversation.
// A yes sends one ordinary `box recreate NAME --force --no-attach
// --legacy-remedy`, carrying the same launch override: no
// request follows, so the recreate starts the agent session itself. A no,
// EOF or any other case keeps the refusal.
func offerLegacyRecreate(cmd *cobra.Command, target controllerTarget, box string, flags map[string][]string, refusal error) error {
	var exit *controller.ExitError
	if refusal == nil || !errors.As(refusal, &exit) || exit.State != "" || exit.Remedy != remedyLegacyRecreate {
		return refusal
	}
	if !recreateOfferInteractive(cmd) || cmd.Context().Err() != nil {
		return refusal
	}
	report, ok := inspectLegacyBox(cmd, target, box)
	if !ok || !report.Identity.LegacyRuntime || report.Identity.RuntimeState != string(boxstate.RuntimeStopped) {
		return refusal
	}
	override := sessionOverride(flags)
	if !canOfferSession(report.Identity.Agent, report.Manifest, override) {
		return refusal
	}
	privileged := recreateLaunchesPrivileged(report.Manifest, nil)
	if privileged && target.Operator {
		return refusal // only the host can
	}
	yes, err := promptYesNo(cmd.Context(), legacyRecreatePrompt(box, privileged), cmd.InOrStdin(), cmd.ErrOrStderr())
	if err != nil {
		return errors.Join(refusal, err)
	}
	if !yes {
		return refusal
	}
	return sendRecreate(cmd, target, box, flagTrue(flags, "no-autoupdate"), true, override)
}

// legacyRecreatePrompt is the one confirmation for a pre-native box.
func legacyRecreatePrompt(box string, privileged bool) string {
	launch := " "
	if privileged {
		launch = "\n" + spaceview.PrivilegedStartWarning + "\n"
	}
	return "Recreation deletes files stored only in the container. Workdir, declared cache and account state are preserved." + launch + "Recreate " + box + " now? [y/N]: "
}

// A stopped box can retire a lost holder's marker before starting fresh.
// The same marker on a running box prevents a second launch.
func startsManagedSession(id inspectIdentity, manifest *inspectManifest, kind recreateOfferKind) bool {
	managed := id.Agent != "" && id.Agent != "none" || manifest != nil && len(manifest.SessionCommand) > 0
	if !managed || kind == offerRestart {
		return managed
	}
	switch boxstate.SessionState(id.SessionState) {
	case boxstate.SessionNone, boxstate.SessionExited:
		return true
	case boxstate.SessionLost:
		return id.RuntimeState == string(boxstate.RuntimeStopped)
	default:
		return false
	}
}

// launcherRecreateOffered: the box carries the launcher_recreate reason
// (created before the session launcher, or the old upstream runtime), its session is
// managed (an agent or a declared session command) and this request starts a
// new one: a restart always does; a start or an attach does unless a session
// already runs (joining asks nothing).
func launcherRecreateOffered(id inspectIdentity, manifest *inspectManifest, drift inspectDrift, kind recreateOfferKind) bool {
	needs := false
	for _, reason := range drift.Reasons {
		needs = needs || strings.HasPrefix(reason, string(boxstate.ReasonLauncherRecreate)+":")
	}
	managed := id.Agent != "" && id.Agent != "none" || manifest != nil && len(manifest.SessionCommand) > 0
	newSession := kind == offerRestart || id.SessionState != string(boxstate.SessionRunning)
	return needs && managed && newSession
}

// recreateLaunchLine is the line on a privileged launch in the question of a
// typed box recreate, or "" when it needs none. A box operator gets the
// launch's refusal in its place: only the host can do what it would ask.
func recreateLaunchLine(ctx context.Context, cfg *agentbox.Config) (string, error) {
	if !cfg.Privileged {
		return "", nil
	}
	details, inspectErr := container.New(cfg.Space).Inspect(ctx, cfg.Name)
	if !hostLaunchAuthority(ctx) {
		return "", guardPrivilegedLaunch(ctx, cfg, launchRecreate, details, inspectErr)
	}
	if inspectErr == nil && runningPrivilegedLaunch(details) {
		return "", nil
	}
	return spaceview.PrivilegedStartWarning + "\n", nil
}

// recreateLaunchesPrivileged is presentWarning's rule for a recreate: declared
// privileged, and no running launch on the current endpoint to continue. rt is
// nil for a box without a running container.
func recreateLaunchesPrivileged(manifest *inspectManifest, rt *inspectRuntime) bool {
	continues := rt != nil && rt.Running && rt.RuntimeMode == string(agentbox.RuntimeModePrivileged) && rt.Launcher == boxendpoint.Launcher
	return manifest != nil && manifest.Privileged && !continues
}

// sessionFollowsFlag marks every recreate an ordinary offer sends: it keeps
// the container-only result. The recreation offer then sends the person's own
// request, which may ask for a new conversation that a resumed session would
// refuse.
const sessionFollowsFlag = "session-follows"

func sessionOverride(flags map[string][]string) string {
	if values := flags[sessionFlag]; len(values) > 0 {
		return values[0]
	}
	return ""
}

// sendRecreate sends that recreate; legacyRemedy marks one accepted from the
// pre-native remedy, whose failure after its replacement started stops that
// exact run. No request follows that remedy, so its recreate starts the agent
// session detached, honoring the same launch override.
func sendRecreate(cmd *cobra.Command, target controllerTarget, box string, noAutoupdate, legacyRemedy bool, override string) error {
	return sendRecreateWithContext(cmd.Context(), cmd, target, box, noAutoupdate, legacyRemedy, override)
}

func sendRecreateWithContext(ctx context.Context, cmd *cobra.Command, target controllerTarget, box string, noAutoupdate, legacyRemedy bool, override string) error {
	flags := map[string][]string{"force": {"true"}, "no-attach": {"true"}}
	if override != "" {
		flags[sessionFlag] = []string{override}
	}
	if legacyRemedy {
		flags[legacyRemedyFlag] = []string{"true"}
	} else {
		flags[sessionFollowsFlag] = []string{"true"}
	}
	if noAutoupdate {
		flags["no-autoupdate"] = []string{"true"}
	}
	recreate := controller.Request{ID: rand.Text(), Method: "box.recreate", Space: target.Space, Args: []string{box}, Dash: -1, Flags: flags}
	// As on the regular path: interrupts are forwarded to the operation
	// instead of abandoning it, and an interrupted shared image build keeps
	// its explicit retry question, which an interrupt ends.
	streams := controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}
	return callWithImageRetry(ctx, cmd, recreate, streams, func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		// The view can close while the user is answering a retry prompt.
		if err := ctx.Err(); err != nil {
			return err
		}
		signals := make(chan int, 4)
		streams.Signals = signals
		defer forwardCommandSignals(ctx, signals)()
		return target.Call(ctx, req, streams)
	})
}

// boxRecreateOffer selects the offer for an outgoing box request, or none:
// non-attaching scripts, structured use (routed before this) and chat-guarded
// attaches (their room/member/box identity is checked under the native lock)
// never get one.
func boxRecreateOffer(req controller.Request) (box string, kind recreateOfferKind, ok bool) {
	if len(req.Args) == 0 || flagTrue(req.Flags, "no-attach") {
		return "", 0, false
	}
	switch req.Method {
	case "box.start":
		kind = offerStart
	case "box.restart":
		kind = offerRestart
	case "box.attach":
		for _, name := range append([]string{"chat-allow-start"}, chatAttachIdentityFlags...) {
			if len(req.Flags[name]) > 0 {
				return "", 0, false
			}
		}
		kind = offerAttach
	default:
		return "", 0, false
	}
	return req.Args[0], kind, true
}

func flagTrue(flags map[string][]string, name string) bool {
	values := flags[name]
	return len(values) > 0 && values[len(values)-1] == "true"
}

// canOfferSession reports whether the recreated box could launch with the
// requested session mode. The worker would refuse it only after the yes.
func canOfferSession(agent string, manifest *inspectManifest, override string) bool {
	switch {
	case override == "":
		return true
	case !hasRealAgent(agent):
		return false
	case override == "unmanaged":
		return true
	case manifest == nil:
		return false
	case override == "keep":
		return manifest.ResumesConversation
	}
	return manifest.TracksConversation
}
