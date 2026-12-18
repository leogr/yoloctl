package recipe

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

// Outcomes of screen steps, beside the engine's other ones.
const (
	OutcomeUnexpectedScreen = "unexpected_screen"
	OutcomeUnconfirmed      = "unconfirmed"
	OutcomePartial          = "partial"
)

// KindOwnDraft is the kind a prompt screen has while it shows exactly the
// text this run typed, nobody else has typed since and it was not submitted.
const KindOwnDraft = "own_draft"

// Terminal is the box's running session as a run drives it through box use.
// Every method follows the caller's ctx.
type Terminal interface {
	// Look returns a fresh full frame.
	Look(ctx context.Context) (Frame, error)
	// Wait returns once the session's revision moves past since, or after
	// at most timeout; the frame it returns is fresh and full.
	Wait(ctx context.Context, since uint64, timeout time.Duration) (Frame, error)
	// Key and Text return once the session accepted the input; an
	// ErrInputUnknown (wrapped) means it may or may not have, and any other
	// error means no input was sent.
	Key(ctx context.Context, name string) error
	Text(ctx context.Context, text string) error
}

// ErrInputUnknown means input may have reached the session: never resent.
var ErrInputUnknown = errors.New("the input may have reached the session")

// waitSlice is one try of a longer wait: the session's own wait is bounded
// (box use allows at most a minute), and the loop rechecks its deadline.
const waitSlice = 30 * time.Second

var errScreenWaitFailSafe = errors.New("the screen wait reached its fail-safe")

// ScreenWaitContext adds a fail-safe to one wait if it has no deadline.
func ScreenWaitContext(ctx context.Context, failSafe time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || failSafe == 0 {
		return ctx, func() {}
	}
	return context.WithTimeoutCause(ctx, failSafe, errScreenWaitFailSafe)
}

// draft is the text this run typed and saw, not yet submitted.
type draft struct {
	row          int    // the cursor row it was typed on
	line         string // that row as it showed the text (trailing spaces trimmed)
	col          int    // the cursor column after it
	peer         uint64 // the peer revision when it was seen
	text         string
	beforeTyping Frame
	border       *regexp.Regexp
}

type submission struct {
	command      string
	beforeTyping Frame
	beforeEnter  Frame
}

// session is the run's view of the terminal.
type session struct {
	t       Terminal
	screens *Screens
	frame   Frame
	looked  bool
	peer0   uint64 // the peer revision when the run first looked
	// showing and matches are the frame's screen and every match, after the
	// own-draft rule; kinds maps each to its kind.
	showing string
	matches []string
	draft   *draft
	// submitted is the text Enter was sent for, while the prompt may still
	// show it.
	submitted *draft
	// typing is the text being typed until the prompt shows it whole: its
	// echo, whole or in part, is this run's own text too.
	typing *draft
	// pending is the text a one-input submission sent until the prompt
	// first shows its whole echo. Until then a frame can still show the
	// unchanged prompt or a beginning of the echo; neither is a draft.
	pending *draft
	// pendingShown is set once a beginning of that echo was shown: a free
	// prompt after it ends pending, so the echo is never reclaimed.
	pendingShown bool
	start        string // the cursor row before typing (trailing spaces trimmed)
	lastSubmit   *submission
	sent         []string
	conversation *conversationCapture
	newSession   *newSessionProof
}

func (run *Run) screenSession(s *Step) (*session, bool) {
	if run.term != nil {
		return run.term, true
	}
	if run.Box.Terminal == nil {
		run.end(s, OutcomeUnsupported, "a screen step needs the box's running session")
		return nil, false
	}
	screens, ok, err := run.Recipe.ScreensFor(run.Box.Fields["adapter"])
	switch {
	case err != nil:
		run.end(s, OutcomeInvalid, err.Error())
		return nil, false
	case !ok:
		run.end(s, OutcomeUnsupported, "no screens for agent "+run.Box.Fields["agent"])
		return nil, false
	}
	run.term = &session{t: run.Box.Terminal, screens: screens}
	return run.term, true
}

// look takes a fresh frame for step s (one the session does not hold),
// classifies it and applies the guards that hold at phase ("key" before a
// key, "wait" during a wait, "" otherwise). ok is false when the run ended.
func (run *Run) look(ctx context.Context, s *Step, phase string) bool {
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	ss, ok := run.screenSession(s)
	if !ok {
		return false
	}
	f, err := ss.unheldFrame(ctx)
	if err != nil {
		run.sessionError(ctx, s, err)
		return false
	}
	return run.observe(ctx, s, f, phase)
}

func (ss *session) unheldFrame(ctx context.Context) (Frame, error) {
	f, err := ss.t.Look(ctx)
	for err == nil && f.Holding {
		f, err = ss.t.Wait(ctx, f.Revision, waitSlice)
	}
	return f, err
}

// lookWithin is a wait's first look: under wctx, the wait's budget, so a
// held frame past it is an unmet look (the run's frame stays the earlier
// one), never a failure; the caller's own stop still ends the run.
func (run *Run) lookWithin(ctx, wctx context.Context, s *Step) (ok, observed bool) {
	ss, ok := run.screenSession(s)
	if !ok {
		return false, false
	}
	f, err := ss.unheldFrame(wctx)
	if err != nil {
		if ctx.Err() == nil && wctx.Err() != nil {
			return true, false // the budget ended first: unmet
		}
		run.sessionError(ctx, s, err)
		return false, false
	}
	return run.observe(wctx, s, f, "wait"), true
}

// observe makes f the run's frame, classifies it and applies the guards.
func (run *Run) observe(ctx context.Context, s *Step, f Frame, phase string) bool {
	if !run.classify(s, f, phase) {
		return false
	}
	if run.Source == SourceBuiltin && !run.prepareScreen(ctx, s, phase) {
		return false
	}
	return true
}

// classify applies the recipe guards to the observed frame, before any
// built-in action on an informational panel or a working composer.
func (run *Run) classify(s *Step, f Frame, phase string) bool {
	ss := run.term
	if !ss.looked {
		ss.looked, ss.peer0 = true, f.PeerRevision
	}
	ss.frame = f
	if d := ss.submitted; d != nil && !f.Holding && !d.echoOn(f) {
		// The echo is over once any frame no longer shows it: the same
		// text shown again later is someone's draft.
		ss.submitted = nil
	}
	showing, all, err := ss.screens.Showing(f, run.Inputs)
	if err != nil {
		run.end(s, OutcomeInvalid, err.Error())
		return false
	}
	ss.showing, ss.matches = showing, all
	ss.followPending(f)
	run.vars["screen"] = showing
	if showing == "" {
		run.vars["screen"] = "none"
	}
	run.vars["peer_input"] = run.peerInput()
	for _, g := range run.Recipe.Guards {
		if g.If.While != "" && g.If.While != phase {
			continue
		}
		if run.screenCond(g.If) {
			if run.Source == SourceBuiltin && g.If.AnyKind == "person" {
				run.stopForPerson(s)
				if phase == "wait" {
					run.setStatusWaitRemedy(s, false)
				}
				return false
			}
			run.stopAt(s, g.Stop)
			if run.armListener != nil && g.If.PeerInput == "yes" && (ss.draft != nil || ss.typing != nil) {
				run.noteUnsent()
			}
			if phase == "wait" {
				run.setStatusWaitRemedy(s, false)
			}
			return false
		}
	}
	return true
}

func (run *Run) peerInput() string {
	if ss := run.term; ss != nil && ss.looked && ss.frame.PeerRevision != ss.peer0 {
		return "yes"
	}
	return "no"
}

// ownDraft reports whether the frame shows this run's draft or its pending
// echo, with no one else's input since it was seen.
func (ss *session) ownDraft() bool {
	f := ss.frame
	if d := ss.draft; d != nil {
		return !f.Holding && d.shownOn(f)
	}
	if d := ss.submitted; d != nil && !f.Holding && d.echoOn(f) {
		// Just submitted: until the agent takes it in, the prompt still
		// shows exactly this run's text, which is no one else's draft.
		return true
	}
	if d := ss.pending; d != nil && !f.Holding && d.partialOn(f, ss.start) {
		return true // a one-input submission's echo, drawn so far
	}
	if d := ss.typing; d != nil {
		// Its echo so far: the row as it was, then a beginning of the text,
		// up to the cursor.
		line := strings.TrimRight(cursorLine(f), " ")
		return f.PeerRevision == d.peer && d.typingOn(f) && strings.HasPrefix(line, strings.TrimRight(ss.start, " ")) &&
			strings.HasPrefix(d.line, line)
	}
	return false
}

// showsExactly reports a cursor row that is want up to the cursor at col,
// trailing spaces included, and nothing but padding after it.
//
// box use sends rows without their trailing spaces, so a text that ends in
// spaces shows as the same row: the cursor's column tells them apart. A row
// that may be cut is never matched (cursorLine).
func showsExactly(f Frame, want string, col int) bool {
	line := cursorLine(f)
	return line != "" && f.CursorCol == col && strings.TrimRight(line, " ") == strings.TrimRight(want, " ")
}

// partialOn reports a beginning of this text, at least one cell of it,
// drawn after start where it was typed, with no one else's input since.
func (d *draft) partialOn(f Frame, start string) bool {
	line, start := strings.TrimRight(cursorLine(f), " "), strings.TrimRight(start, " ")
	return f.PeerRevision == d.peer && d.typingOn(f) && len(line) > len(start) &&
		strings.HasPrefix(line, start) && strings.HasPrefix(d.line, line)
}

// followPending follows a one-input submission's echo on a fresh frame.
// Its first whole echo makes it the submitted text and joins the reply's
// earlier frames. A beginning of it stays this run's own. An empty free
// prompt before any of it is the prompt not yet redrawn, or a reply that
// came with no echo. Anything else ends it: the echo is never reclaimed.
func (ss *session) followPending(f Frame) {
	d := ss.pending
	if d == nil || f.Holding {
		return
	}
	switch {
	case d.echoOn(f):
		ss.pending, ss.submitted = nil, d
		if ss.lastSubmit != nil {
			ss.lastSubmit.beforeEnter = f
		}
	case d.partialOn(f, ss.start):
		ss.pendingShown = true
	case !ss.pendingShown && f.PeerRevision == d.peer && ss.matchFreePrompt():
	default:
		ss.pending = nil
	}
}

// matchFreePrompt reports an empty free prompt among the frame's matches.
func (ss *session) matchFreePrompt() bool {
	for _, name := range ss.matches {
		if sc, _ := ss.screens.Get(name); sc.Prompt && sc.Kind == "free" {
			return true
		}
	}
	return false
}

// shownOn reports whether f shows exactly this text where it was typed, with
// no one else's input since.
func (d *draft) shownOn(f Frame) bool {
	return f.CursorRow == d.row && d.echoOn(f)
}

// echoOn allows a bordered composer to move while it still shows the whole
// echo. Before Enter, shownOn also checks the draft's saved row.
func (d *draft) echoOn(f Frame) bool {
	return f.PeerRevision == d.peer && d.typingOn(f) && showsExactly(f, d.line, d.col)
}

func (d *draft) typingOn(f Frame) bool {
	if d.border == nil {
		return f.CursorRow == d.row
	}
	return f.Cols == d.beforeTyping.Cols && f.Rows == d.beforeTyping.Rows && cursorBorder(f, d.border)
}

// freshDraft reports the draft this run typed and saw, not yet submitted:
// the only text Enter may go on. The echo of a submitted text keeps guards
// quiet (ownDraft) but never allows a second Enter.
func (ss *session) freshDraft() bool {
	d, f := ss.draft, ss.frame
	return d != nil && !f.Holding && d.shownOn(f)
}

// kind is the kind of a matched screen; a prompt screen showing this run's
// own draft is KindOwnDraft.
func (ss *session) kind(name string) string {
	sc, _ := ss.screens.Get(name)
	if sc.Prompt && sc.Kind == "person" && ss.ownDraft() {
		return KindOwnDraft
	}
	return sc.Kind
}

// screenCond evaluates a screen test on the run's frame.
func (run *Run) screenCond(c Cond) bool {
	ss := run.term
	switch {
	case c.Screen != "":
		return ss.showing == c.Screen
	case len(c.ScreenIn) > 0:
		return ss.showing != "" && slices.Contains(c.ScreenIn, ss.showing)
	case c.Kind != "":
		return ss.showing != "" && ss.kind(ss.showing) == c.Kind
	case c.AnyKind != "":
		for _, m := range ss.matches {
			if ss.kind(m) == c.AnyKind {
				return true
			}
		}
		return false
	case c.PeerInput != "":
		return run.peerInput() == c.PeerInput
	}
	return false
}

// isScreenCond reports a test that looks at the screen.
func isScreenCond(c Cond) bool {
	return c.Screen != "" || len(c.ScreenIn) > 0 || c.Kind != "" || c.AnyKind != "" || c.PeerInput != ""
}

// sessionError ends the run on a terminal failure: the caller's own stop,
// or the session ending under it.
func (run *Run) sessionError(ctx context.Context, s *Step, err error) {
	switch {
	case errors.Is(context.Cause(ctx), errScreenWaitFailSafe):
		run.end(s, OutcomeUnconfirmed, errScreenWaitFailSafe.Error())
	case ctx.Err() != nil:
		run.end(s, OutcomeUnconfirmed, "the caller stopped the run")
	default:
		run.end(s, OutcomeUnconfirmed, "the session ended or could not be read: "+err.Error())
		if run.Source == SourceBuiltin {
			run.result.Remedy = run.sessionInspection()
		}
		run.setStatusWaitRemedy(s, true)
		return
	}
	if run.Source == SourceBuiltin && s.Wait != nil {
		run.reportStoppedWait(s)
	}
	run.setStatusWaitRemedy(s, false)
}

// expectOn ends the run unless the frame shows one of on.
func (run *Run) expectOn(s *Step, on Names) bool {
	if slices.Contains(on, run.term.showing) {
		return true
	}
	saw := run.term.showing
	if saw == "" {
		saw = "no known screen"
	}
	if run.Source == SourceBuiltin {
		run.end(s, OutcomeUnexpectedScreen, fmt.Sprintf("Expected %s, saw %s. Inspect the current terminal at this step.", strings.Join(on, " or "), saw))
	} else {
		run.end(s, OutcomeUnexpectedScreen, fmt.Sprintf("expected %s, saw %s", strings.Join(on, " or "), saw))
	}
	return false
}

// wait runs a wait step: for one of For, or for Gone to go, within Within or
// the caller's deadline.
func (run *Run) wait(ctx context.Context, s *Step) {
	w := s.Wait
	if w.Within == "" {
		var cancel context.CancelFunc
		ctx, cancel = ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
		defer cancel()
	}
	wctx := ctx
	if w.Within != "" {
		d, _ := time.ParseDuration(w.Within) // checked by Check
		var cancel context.CancelFunc
		wctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	// The budget covers the first look too, a held frame included.
	ok, fresh := run.lookWithin(ctx, wctx, s)
	if !ok {
		return
	}
	met := func() bool {
		return run.waitReached(w)
	}
	since := run.term.frame.Revision
	for fresh && !met() {
		if wctx.Err() != nil {
			break
		}
		f, err := run.term.t.Wait(wctx, since, waitSlice)
		if err != nil {
			if ctx.Err() == nil && wctx.Err() != nil {
				break // within passed: an unmet look, not a failure
			}
			run.sessionError(ctx, s, err)
			return
		}
		since = f.Revision // past a held frame too, never matched
		if f.Holding {
			continue
		}
		if !run.observe(wctx, s, f, "wait") {
			return
		}
		since = run.term.frame.Revision
	}
	if fresh && met() {
		run.vars["seen"] = "yes"
		return
	}
	run.vars["seen"] = "no"
	if ctx.Err() != nil {
		run.sessionError(ctx, s, ctx.Err())
		return
	}
	if w.Gone != "" {
		run.end(s, OutcomeUnconfirmed, w.Gone+" did not go")
		if run.Source == SourceBuiltin && run.term.panel() != "" {
			run.panelStillVisible(s, w.Gone, w.Gone == "usage_panel")
		}
		return
	}
	// An unmet look ends the run unless the next step tests it.
	run.unmetWait = s
}

// checkUnmetWait ends the run at an unmet wait unless next, the next step
// on the run's path, is an if (or tested is set: a repeat's until follows).
func (run *Run) checkUnmetWait(next *Step, tested bool) {
	w := run.unmetWait
	if w == nil || run.stopped {
		return
	}
	run.unmetWait = nil
	if tested || next != nil && next.If != nil {
		return
	}
	want := w.Wait.For
	saw := run.vars["screen"]
	run.end(w, OutcomeUnconfirmed, fmt.Sprintf("waited for %s, saw %s", strings.Join(want, " or "), saw))
	if run.Source == SourceBuiltin {
		run.reportStoppedWait(w)
		run.setStatusWaitRemedy(w, false)
	}
}

func (run *Run) key(ctx context.Context, s *Step) {
	if !run.look(ctx, s, "key") {
		return
	}
	if run.Source == SourceBuiltin && s.Key.Name == "escape" && run.term.panel() == "" {
		sc, _ := run.term.screens.Get(s.Key.On[0])
		if sc.CloseKey == "escape" {
			if p := run.armListener; p != nil {
				p.statusOpen = false
			}
			return // the panel disappeared before this close
		}
	}
	if !run.expectOn(s, s.Key.On) {
		return
	}
	screen, _ := run.term.screens.Get(run.term.showing)
	if run.Source == SourceBuiltin && screen.CloseKey != "" && s.Key.Name == screen.CloseKey {
		ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
		defer cancel()
		run.closePanel(ctx, s, "key", run.term.showing)
		return
	}
	if run.Box.CheckListenerTarget != nil && (!run.refreshArmPanel(ctx, s, "key") || !run.expectOn(s, s.Key.On)) {
		return
	}
	if s.Key.Name == "enter" {
		if sc, _ := run.term.screens.Get(run.term.showing); sc.Prompt || sc.Kind == "free" {
			run.end(s, OutcomeInvalid, "Enter on the prompt is only submit, on text this run typed")
			return
		}
	}
	if err := run.term.t.Key(ctx, s.Key.Name); err != nil {
		run.inputError(ctx, s, "key "+s.Key.Name, err)
		return
	}
	run.term.draft = nil
	run.term.sent = append(run.term.sent, "key "+s.Key.Name)
}

// inputError ends the run on input whose delivery failed or is unknown.
func (run *Run) inputError(ctx context.Context, s *Step, what string, err error) {
	switch {
	case errors.Is(err, ErrInputUnknown):
		run.result.Sent = append(run.term.sent, what+" (unknown)")
		run.end(s, OutcomeDeliveryUnknown, what+" may have reached the box; nothing is sent again")
		if run.Source == SourceBuiltin {
			run.result.Remedy = "Inspect its effect in the current session before sending anything else."
		}
	case what == "enter":
		// The text stays queued when Enter was not sent.
		run.result.Sent = append(run.term.sent, "enter not sent")
		run.end(s, OutcomePartial, "text=queued enter=not_sent: "+err.Error())
		if run.Source == SourceBuiltin {
			run.result.Reason = "The text was queued. Enter was refused before delivery: " + err.Error()
			run.result.Remedy = "Inspect the draft in the same composer."
		}
	case what == "text":
		run.result.Sent = run.term.sent
		run.end(s, OutcomeUnsupported, "text was not sent: "+err.Error())
	default:
		run.result.Sent = run.term.sent
		run.end(s, OutcomeUnsupported, what+" was not sent: "+err.Error())
	}
}

func (run *Run) typeText(ctx context.Context, s *Step) {
	t := s.Type
	text := t.Text
	if t.Input != "" {
		text = run.vars["input."+t.Input]
	} else {
		text = run.expand(text)
	}
	d, ok := run.prepareTyping(ctx, s, text)
	if !ok {
		return
	}
	ss := run.term
	f, want, col := d.beforeTyping, d.line, d.col
	ss.typing = d
	defer func() { ss.typing = nil }()
	if err := ss.t.Text(ctx, text); err != nil {
		run.inputError(ctx, s, "text", err)
		return
	}
	ss.sent = append(ss.sent, "text")
	// Wait until the prompt shows exactly this text, under the caller's
	// deadline; guards still apply to every frame.
	ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
	defer cancel()
	for {
		g := ss.frame
		if g.PeerRevision != f.PeerRevision {
			// Someone else's input since the text was typed: this run cannot
			// prove the draft is only its own, so Enter is never sent.
			run.result.Sent = append(ss.sent, "enter not sent")
			run.end(s, OutcomePartial, "text=queued enter=not_sent: someone else's input reached the session while this run typed")
			return
		}
		if !g.Holding && ss.typing.typingOn(g) && showsExactly(g, want, col) {
			// The proof keeps the peer revision from before typing.
			ss.typing.row = g.CursorRow
			ss.draft, ss.typing = ss.typing, nil
			return
		}
		next, err := ss.t.Wait(ctx, g.Revision, waitSlice)
		if err != nil {
			run.noteUnsent()
			if ctx.Err() != nil {
				run.end(s, OutcomePartial, "text=queued enter=not_sent: the prompt never showed exactly the typed text")
				if run.Source == SourceBuiltin {
					run.result.Remedy = "Inspect the draft in that same composer."
				}
				return
			}
			run.end(s, OutcomePartial, "text=queued enter=not_sent: "+err.Error())
			if run.Source == SourceBuiltin {
				run.result.Remedy = run.sessionInspection()
			}
			return
		}
		if next.Holding {
			ss.frame = next
			continue
		}
		if !run.observe(ctx, s, next, "") {
			run.noteUnsent()
			return
		}
	}
}

// submitStatus sends /status and Enter as one input on the free prompt
// that typing would use, after the same checks. The holder queues both
// parts together. The read that follows needs no echo.
func (run *Run) submitStatus(ctx context.Context, s *Step) {
	d, ok := run.prepareTyping(ctx, s, statusCommand)
	if !ok {
		return
	}
	ss := run.term
	submitter, ok := ss.t.(StatusSubmitter)
	if !ok {
		run.result.Sent = ss.sent
		run.end(s, OutcomeUnsupported, statusSubmitLabel+" was not sent: this terminal cannot send them together")
		return
	}
	if err := submitter.SubmitStatus(ctx); err != nil {
		run.inputError(ctx, s, statusSubmitLabel, err)
		return
	}
	// The final free frame is the reply's baseline until a whole echo is
	// seen; the receipt alone can move the revision before any redraw.
	ss.lastSubmit = &submission{command: statusCommand, beforeTyping: d.beforeTyping, beforeEnter: d.beforeTyping}
	ss.pending, ss.pendingShown = d, false
	ss.sent = append(ss.sent, "text", "enter")
}

// prepareTyping waits for and checks the free prompt text goes on: the
// guards, an empty prompt of the step's screens and a line that fits. It
// returns the text as it will show, typed on the run's current frame.
func (run *Run) prepareTyping(ctx context.Context, s *Step, text string) (*draft, bool) {
	t := s.Type
	if !run.awaitInput(ctx, s, text, t.On) || !run.expectOn(s, t.On) {
		return nil, false
	}
	ss := run.term
	if k := ss.kind(ss.showing); k != "free" {
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("text is typed only on an empty prompt; %s is %s", ss.showing, k))
		return nil, false
	}
	composer, _ := ss.screens.Get(ss.showing)
	if run.Source == SourceBuiltin && agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeHolderExtension {
		// Pi replaces a composer border while working. Draft proof still
		// checks both borders, exact text, cursor and peer input.
		composer, _ = ss.screens.Get("prompt_draft")
	}
	var border *regexp.Regexp
	if composer.CursorBorder != "" {
		var err error
		border, err = Pattern(composer.CursorBorder, run.Inputs)
		if err != nil {
			run.end(s, OutcomeInvalid, err.Error())
			return nil, false
		}
	}
	f := ss.frame
	// Text goes in at the cursor: what the row shows from there on (an
	// empty prompt's placeholder, say) is not part of it.
	start := cellPrefix(cursorLine(f), f.CursorCol)
	want := start + text
	col := f.CursorCol + ansi.StringWidth(text)
	if text == "" || strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		run.end(s, OutcomeInvalid, "the text to type is empty or holds control characters (line breaks, tabs)")
		if run.Source == SourceBuiltin {
			run.result.Reason = "No text was typed. Supply a nonempty single-line prompt without control characters."
		}
		return nil, false
	}
	if f.Cols == 0 || col >= f.Cols {
		// It would wrap: the run could not see it whole on its row.
		run.end(s, OutcomeNeedsHuman, "the text would wrap on the prompt; this run cannot check it, so nothing was typed")
		if run.Source == SourceBuiltin {
			run.result.Remedy = "Widen the current view until the line fits."
			if p := ss.newSession; run.builtin("new-session") && p != nil && p.fresh && !p.armSubmitted &&
				agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeHolderExtension &&
				text == "/airc-listen "+p.wake {
				run.result.Remedy = "The replacement is open. No listener request was typed. Widen the view and confirm you are in that conversation. Check airc status space. If the composer is empty and the client is connected with no waiter, consumer or pending delivery, run " + text + " there once. Do not repeat /new."
			}
		}
		return nil, false
	}
	ss.start = start
	return &draft{
		row: f.CursorRow, line: want, col: col, peer: f.PeerRevision,
		text: text, beforeTyping: f, border: border,
	}, true
}

func (run *Run) submit(ctx context.Context, s *Step) {
	ss := run.term
	command := ""
	if ss != nil && ss.draft != nil {
		command = ss.draft.text
	}
	if !run.awaitInput(ctx, s, command, nil) {
		return
	}
	ss = run.term
	for s.Submit.NewSession != "" && ss.freshDraft() {
		if !run.checkNewSessionSubmit(ctx, s) || !run.look(ctx, s, "key") {
			return
		}
		if ss.matchKind("busy") == "" || !ss.freshDraft() {
			break
		}
		// If we wait here, refresh the handoff evidence again before Enter.
		if !run.awaitInput(ctx, s, command, nil) {
			return
		}
	}
	if !ss.freshDraft() {
		run.result.Sent = append(ss.sent, "enter not sent")
		run.end(s, OutcomePartial, "text=queued enter=not_sent: the prompt no longer shows exactly the text this run typed")
		if run.Source == SourceBuiltin {
			run.result.Remedy = "Inspect the draft in that same composer."
		}
		return
	}
	before := ss.frame
	if err := ss.t.Key(ctx, "enter"); err != nil {
		if run.armListener != nil && command != "/status" && errors.Is(err, ErrInputUnknown) {
			delete(run.vars, "observed")
		}
		run.inputError(ctx, s, "enter", err)
		return
	}
	ss.lastSubmit = &submission{
		command: ss.draft.text, beforeTyping: ss.draft.beforeTyping, beforeEnter: before,
	}
	switch s.Submit.NewSession {
	case "switch":
		ss.newSession.switchSubmit = ss.lastSubmit
	case "arm":
		ss.newSession.armSubmitted = true
	}
	if p := run.armListener; p != nil {
		if command == "/status" {
			p.statusOpen = true
		} else {
			p.submitted = true
			run.vars["observed"] = "submitted"
		}
	}
	ss.draft, ss.submitted = nil, ss.draft
	ss.sent = append(ss.sent, "enter")
}

// pendingEchoShown reports a beginning of a one-input submission's echo on
// the current frame.
func (ss *session) pendingEchoShown() bool {
	d := ss.pending
	return d != nil && !ss.frame.Holding && d.partialOn(ss.frame, ss.start)
}

func (ss *session) submittedReply(match NewBlock) ([]string, bool, error) {
	submitted := ss.lastSubmit
	if submitted == nil {
		return nil, false, errors.New("new_block reads the reply to a submit, and none was sent")
	}
	// A reply without its command echo can only belong to the exact
	// command this run submitted, once the draft has cleared.
	if ss.submitted != nil || ss.pendingEchoShown() || submitted.command != match.AfterCommand {
		match.ClippedPrefix = nil
		if match.Standalone {
			return nil, false, nil
		}
	}
	return NewReply(submitted.beforeEnter, ss.frame, match, submitted.beforeTyping)
}

// readScreen reads fields from the screen or from the reply a submit added.
func (run *Run) readScreen(ctx context.Context, s *Step) {
	phase := ""
	if s.Read.NewBlock != nil {
		phase = "wait" // waiting for the reply: wait guards apply first
	}
	if !run.look(ctx, s, phase) {
		return
	}
	ss := run.term
	var lines []string
	if nb := s.Read.NewBlock; nb != nil {
		// The reply comes after Enter: wait for it on fresh frames, under
		// the caller's deadline; the guards apply to each before its reply
		// is taken.
		ctx, cancel := ScreenWaitContext(ctx, run.ScreenWaitFailSafe)
		defer cancel()
		since := ss.frame.Revision
		for {
			block, ok, err := ss.submittedReply(*nb)
			if err != nil {
				run.end(s, OutcomeInvalid, err.Error())
				return
			}
			if ok {
				lines = block
				break
			}
			f, err := ss.t.Wait(ctx, since, waitSlice)
			if err != nil {
				if ctx.Err() != nil {
					run.end(s, OutcomeUnconfirmed, "the reply to "+nb.AfterCommand+" was not seen")
					if run.builtin("quota") && agentprofile.BuiltinRecipeAdapter(run.Box.Fields["adapter"]) == agentprofile.RecipeStatusPanel {
						run.result.Reason = "/status was submitted. No new usage block was confirmed."
						run.result.Remedy = "Check available quota with yoloctl box list --space " + run.Box.Fields["space"] + " --json."
					} else if run.builtin("compact") {
						run.result.Reason = "/compact was submitted. Completion in the original conversation could not be confirmed."
						run.result.Remedy = "Inspect its result in that conversation."
					}
					return
				}
				run.sessionError(ctx, s, err)
				return
			}
			since = f.Revision // past a held frame too, never matched
			if f.Holding {
				continue
			}
			if !run.observe(ctx, s, f, "wait") {
				return
			}
			since = ss.frame.Revision
		}
	} else {
		if !run.expectOn(s, s.Read.On) {
			return
		}
		screen, _ := ss.screens.Get(ss.showing)
		var err error
		lines, err = screen.readLines(ss.frame, run.Inputs)
		if err != nil {
			run.end(s, OutcomeInvalid, err.Error())
			return
		}
	}
	run.setScreenFields(s, lines)
}

func (run *Run) setScreenFields(s *Step, lines []string) {
	vals, err := ReadFields(lines, s.Read.Fields, run.Inputs)
	if err != nil {
		run.end(s, OutcomeInvalid, err.Error())
		return
	}
	for k, v := range vals {
		run.vars[k] = v
	}
}

// cellPrefix is line's first col cells, whole graphemes only, padded with
// the spaces the row's trailing blanks lost on the wire.
func cellPrefix(line string, col int) string {
	head := ansi.Truncate(line, col, "")
	if w := ansi.StringWidth(head); w < col {
		head += strings.Repeat(" ", col-w)
	}
	return head
}

// cursorLine is the frame's line at the cursor row, or "" when it is not
// among the lines (or may be cut).
func cursorLine(f Frame) string {
	i := f.CursorRow - f.StartRow
	if i < 0 || i >= f.certain() {
		return ""
	}
	return f.Lines[i]
}

// NeedsScreen reports whether a run for adapter can reach a screen step (a
// wait, key, type, submit, screen read or screen test): such a run needs
// the box's running session before its first step. An if on the box's
// adapter follows only its branch for adapter, and steps after a stop on every
// path that reaches them are not reached.
func NeedsScreen(r *Recipe, adapter string) bool {
	needs, _ := stepsNeedScreen(r.Steps, adapter)
	return needs
}

// stepsNeedScreen reports whether steps can reach a screen step, and
// whether every path through them stops.
func stepsNeedScreen(steps []Step, agent string) (needs, stops bool) {
	for _, s := range steps {
		switch {
		case s.Stop != nil:
			return false, true
		case s.Wait != nil || s.Key != nil || s.Type != nil || s.Submit != nil || s.Restart != nil:
			return true, false
		case s.Read != nil && s.Read.From == "":
			return true, false
		case s.If != nil:
			if isScreenCond(*s.If) {
				return true, false
			}
			if a, ok := dispatchValue(s.If.Box); ok && a != agent {
				// Another agent: only else can run, whatever else it tests.
				n, st := stepsNeedScreen(s.Else, agent)
				if n || st {
					return n, st
				}
				continue
			}
			if a, ok := dispatchValue(s.If.Box); ok && a == agent && len(s.If.Box) == 1 {
				n, st := stepsNeedScreen(s.Then, agent)
				if n || st {
					return n, st
				}
				continue
			}
			n1, st1 := stepsNeedScreen(s.Then, agent)
			n2, st2 := stepsNeedScreen(s.Else, agent)
			if n1 || n2 {
				return true, false
			}
			if st1 && st2 {
				return false, true
			}
		case s.Repeat != nil:
			if s.Repeat.Until != nil && isScreenCond(*s.Repeat.Until) {
				return true, false
			}
			n, st := stepsNeedScreen(s.Repeat.Steps, agent)
			switch {
			case n:
				return true, false
			case s.Repeat.Until == nil && st:
				// No until: the first round runs, and every path through it
				// stops. Without until there is no else either.
				return false, true
			case s.Repeat.Until != nil && !st:
				// A round can finish, so the rounds can run out and reach
				// else (run.repeat); an until true on entry skips past.
				if n, _ := stepsNeedScreen(s.Repeat.Else, agent); n {
					return true, false
				}
			}
			// Otherwise the path goes on after the repeat (an until true on
			// entry, or rounds that finish without until).
		}
	}
	return false, false
}
