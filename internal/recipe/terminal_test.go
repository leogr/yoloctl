package recipe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// fakeAgent is a terminal that behaves like Claude's prompt: text typed on
// the empty prompt shows after it, Enter starts work, Escape closes a panel.
// Hooks let a test change what the session does next.
type fakeAgent struct {
	t      *testing.T
	frame  Frame
	events []string // what the run sent, in order
	// onText, when set, replaces how typed text shows: it returns the
	// frames the session goes through (the last one stays).
	onText func(f *fakeAgent, text string) []Frame
	queue  []Frame
	// beforeLook runs before every Look (a peer typing, a question opening).
	beforeLook func(f *fakeAgent)
	keyErr     map[string]error
	textErr    error
	// releaseAfter, when set, is how long a wait takes to see a held frame released.
	releaseAfter time.Duration
}

const promptLine = "❯ "

func claudeFrame(lines ...string) Frame {
	return Frame{Revision: 1, Lines: lines, Rows: len(lines), Cols: 100, CursorRow: len(lines) - 1, CursorCol: 2}
}

func newFakeAgent(t *testing.T, f Frame) *fakeAgent { return &fakeAgent{t: t, frame: wire(f)} }

func (f *fakeAgent) set(next Frame) {
	next.Revision = f.frame.Revision + 1
	f.frame = wire(next)
}

// wire is a frame as box use sends it: every row without trailing spaces
// (internal/boxuse/state.go boundLines).
func wire(f Frame) Frame {
	f.Lines = slices.Clone(f.Lines)
	for i, l := range f.Lines {
		f.Lines[i] = strings.TrimRight(l, " ")
	}
	return f
}

func (f *fakeAgent) Look(context.Context) (Frame, error) {
	if f.beforeLook != nil {
		f.beforeLook(f)
	}
	return wire(f.frame), nil
}

func (f *fakeAgent) Wait(ctx context.Context, since uint64, timeout time.Duration) (Frame, error) {
	if f.releaseAfter != 0 && f.frame.Holding {
		select {
		case <-time.After(f.releaseAfter):
			next := f.frame
			next.Holding = false
			f.set(next)
			return f.frame, nil
		case <-ctx.Done():
			return Frame{}, ctx.Err()
		}
	}
	if len(f.queue) > 0 {
		f.set(f.queue[0])
		f.queue = f.queue[1:]
		return f.frame, nil
	}
	if f.frame.Revision > since {
		return f.frame, nil
	}
	// Nothing more will change: the caller's deadline ends the wait.
	<-ctx.Done()
	return Frame{}, ctx.Err()
}

func (f *fakeAgent) Key(_ context.Context, name string) error {
	f.events = append(f.events, "key "+name)
	if err := f.keyErr[name]; err != nil {
		return err
	}
	switch name {
	case "enter":
		f.queue = append(f.queue, claudeFrame("· Working… (esc to interrupt)", promptLine))
	case "escape":
		f.queue = append(f.queue, claudeFrame("", promptLine))
	}
	return nil
}

func (f *fakeAgent) Text(_ context.Context, text string) error {
	f.events = append(f.events, "text "+text)
	if f.textErr != nil {
		return f.textErr
	}
	if f.onText != nil {
		f.queue = append(f.queue, f.onText(f, text)...)
		return nil
	}
	typed := f.frame
	typed.Lines = slices.Clone(typed.Lines)
	typed.Lines[typed.CursorRow] = promptLine + text
	typed.CursorCol += len([]rune(text))
	f.queue = append(f.queue, typed)
	return nil
}

// execute runs run with the caller's limit, or without one if it is 0. Time
// passes only while the run waits: a loaded machine cannot use up the limit,
// and a run that waits for it needs no real time.
func execute(t *testing.T, run *Run, limit time.Duration) (res Result) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		if limit != 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, limit)
			defer cancel()
		}
		res = run.Execute(ctx)
	})
	return res
}

func builtinRecipe(t *testing.T, name string) *Recipe {
	t.Helper()
	raw, err := os.ReadFile("builtin/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRecipe(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func runPrompt(t *testing.T, term Terminal, prompt string) Result {
	t.Helper()
	r := builtinRecipe(t, "prompt")
	in, err := r.ResolveInputs(map[string]string{"prompt": prompt})
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"name": "qa", "space": "dev", "agent": "claude", "adapter": "claude", "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "2"}
	run := &Run{Recipe: r, Name: "prompt", Source: SourceBuiltin, Inputs: in, Box: Box{Fields: fields, Terminal: term}}
	return execute(t, run, 2*time.Second)
}

// The prompt recipe on a free Claude prompt types the text, sees exactly
// it, and sends Enter once.
func TestPromptTypesSeesAndSubmitsOnce(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	res := runPrompt(t, f, "hello")
	if res.Outcome != OutcomeOK || res.Outputs["observed"] != "submitted" {
		t.Fatalf("result %+v", res)
	}
	if want := []string{"text hello", "key enter"}; !slices.Equal(f.events, want) {
		t.Fatalf("sent %q, want %q", f.events, want)
	}
}

// A frame the session holds may show stale lines: a held frame with the
// matching draft is not the text seen, and Enter waits for the session to
// release it (archyAstra, slice 3 plan case 3).
func TestHeldFrameWithTheDraftWaits(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	var releasedBeforeEnter bool
	f.onText = func(f *fakeAgent, text string) []Frame {
		held := claudeFrame("", promptLine+text)
		held.CursorCol += len(text)
		held.Holding = true
		released := held
		released.Holding = false
		return []Frame{held, held, released}
	}
	f.beforeLook = func(f *fakeAgent) {
		if len(f.events) == 1 && !f.frame.Holding && len(f.queue) == 0 {
			releasedBeforeEnter = true
		}
	}
	res := runPrompt(t, f, "hi")
	if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"text hi", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
	if !releasedBeforeEnter {
		t.Fatal("Enter was decided on a held frame")
	}
}

// Someone else's input moves the peer revision while the rows stay as they
// were: the built-in's guard stops before Enter (archyAstra, case 3).
func TestPeerOnlyDeltaStopsBeforeEnter(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.beforeLook = func(f *fakeAgent) {
		if len(f.events) == 1 { // after the text, before Enter
			next := f.frame
			next.PeerRevision = 7
			f.set(next)
		}
	}
	res := runPrompt(t, f, "hi")
	// The prompt is no longer only this run's text: the person guard (or
	// the peer guard after it) stops.
	if res.Outcome != OutcomeNeedsHuman || !slices.Equal(res.Sent, []string{"text", "enter not sent"}) {
		t.Fatalf("result %+v", res)
	}
	if !slices.Equal(f.events, []string{"text hi"}) {
		t.Fatalf("sent %q", f.events)
	}
}

// A lost reply to Enter is delivery_unknown: never sent again, and the text
// receipt is kept (archyAstra, case 3).
func TestLostEnterIsDeliveryUnknown(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.keyErr = map[string]error{"enter": fmt.Errorf("reply lost: %w", ErrInputUnknown)}
	res := runPrompt(t, f, "hi")
	if res.Outcome != OutcomeDeliveryUnknown || !slices.Equal(res.Sent, []string{"text", "enter (unknown)"}) {
		t.Fatalf("result %+v", res)
	}
	if !slices.Equal(f.events, []string{"text hi", "key enter"}) {
		t.Fatalf("sent %q", f.events)
	}
}

// Text the prompt never shows exactly (Claude's @ file picker keeps the
// draft open) is queued, and Enter is not sent.
func TestTextNotShownExactlyIsPartial(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.onText = func(f *fakeAgent, text string) []Frame {
		g := claudeFrame("  @notes.md", promptLine+text)
		g.CursorCol += len(text) - 1 // the picker took the cursor elsewhere
		return []Frame{g}
	}
	res := runPrompt(t, f, "see @notes")
	if res.Outcome != OutcomePartial || !strings.Contains(res.Reason, "text=queued enter=not_sent") {
		t.Fatalf("result %+v", res)
	}
	if !slices.Equal(f.events, []string{"text see @notes"}) {
		t.Fatalf("sent %q", f.events)
	}
}

// Text that would wrap cannot be seen whole on its row: nothing is typed
// (build note: a wrapped or clipped text gets zero keys).
func TestTextThatWouldWrapSendsNothing(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	res := runPrompt(t, f, strings.Repeat("x", 98))
	if res.Outcome != OutcomeNeedsHuman || len(f.events) != 0 {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A person's screen anywhere on the frame, someone's text already in the
// prompt, or the agent at work: the built-in sends nothing.
func TestPromptSendsNothingOnPersonOrBusyScreens(t *testing.T) {
	for _, c := range []struct {
		name    string
		frame   Frame
		outcome string
	}{
		{"a question", claudeFrame(" Do you want to make this edit?", " ❯ 1. Yes", promptLine), OutcomeNeedsHuman},
		{"someone's draft", func() Frame { f := claudeFrame("", promptLine+"half typed"); f.CursorCol = 12; return f }(), OutcomeNeedsHuman},
		{"working", claudeFrame("· Working… (esc to interrupt)", promptLine), "busy"},
	} {
		f := newFakeAgent(t, c.frame)
		res := runPrompt(t, f, "hi")
		if res.Outcome != c.outcome || len(f.events) != 0 {
			t.Errorf("%s: result %+v sent %q", c.name, res, f.events)
		}
	}
}

// A panel over the prompt is closed with its key first; then the text goes.
func TestPromptClosesAPanelFirst(t *testing.T) {
	panel := claudeFrame("  Settings  Status  Config  Usage  Stats", "")
	panel.CursorRow, panel.CursorCol = 0, 0
	f := newFakeAgent(t, panel)
	res := runPrompt(t, f, "hi")
	if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"key escape", "text hi", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A screen step without a running session ends the run before anything is
// sent, as unsupported.
func TestScreenStepWithoutASessionIsUnsupported(t *testing.T) {
	res := runPrompt(t, nil, "hi")
	if res.Outcome != OutcomeUnsupported {
		t.Fatalf("result %+v", res)
	}
}

func codexFrame(lines ...string) Frame {
	return Frame{Revision: 1, Lines: lines, Rows: len(lines), Cols: 100, CursorRow: len(lines) - 1, CursorCol: 2}
}

// Codex's empty prompt shows a placeholder after the cursor; the typed text
// replaces it, and the run sees exactly its text from the cursor on.
func TestPromptOnCodexReplacesThePlaceholder(t *testing.T) {
	f := newFakeAgent(t, codexFrame("", "› Ask Codex to do anything"))
	f.onText = func(f *fakeAgent, text string) []Frame {
		g := codexFrame("", "› "+text)
		g.CursorCol = 2 + len(text)
		return []Frame{g}
	}
	f.keyErr = map[string]error{}
	r := builtinRecipe(t, "prompt")
	in, _ := r.ResolveInputs(map[string]string{"prompt": "run the tests"})
	fields := map[string]string{"name": "cx", "space": "dev", "agent": "codex", "adapter": "codex", "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "0.164.0"}
	run := &Run{Recipe: r, Name: "prompt", Inputs: in, Box: Box{Fields: fields, Terminal: f}}
	res := run.Execute(t.Context())
	if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"text run the tests", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A question shown over two lines (build note 2) is still a person's
// screen: nothing is sent.
func TestMultiLineQuestionSendsNothing(t *testing.T) {
	f := newFakeAgent(t, claudeFrame(" Bash command", "   go test ./internal/chatui/ \\", "     -run TestLong", " Do you want to", " proceed?", " ❯ 1. Yes", promptLine))
	res := runPrompt(t, f, "hi")
	if res.Outcome != OutcomeNeedsHuman || len(f.events) != 0 {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

func customRecipe(t *testing.T, yaml string) *Recipe {
	t.Helper()
	r, err := ParseRecipe([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	if rep := Check(r); !rep.Valid() {
		t.Fatal(rep.Errors)
	}
	return r
}

func runCustom(t *testing.T, r *Recipe, agent string, term Terminal, inputs map[string]string) Result {
	t.Helper()
	in, err := r.ResolveInputs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"name": "qa", "space": "dev", "agent": agent, "adapter": agent, "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "2"}
	return execute(t, &Run{Recipe: r, Name: "custom", Inputs: in, Box: Box{Fields: fields, Terminal: term}}, 2*time.Second)
}

const typeAndSubmit = `version: 1
inputs:
  text: {required: true}
screens: {claude: claude}
steps:
  - type: {input: text, on: prompt_empty}
  - submit: {}
  - stop: {outcome: ok}
`

// Someone else's input between the accepted text and its first exact
// echo: even a recipe without a peer guard never sends Enter, since the
// draft's proof keeps the revision from before typing (archyAstra, r1 1).
func TestPeerInputWhileTypingNeverSubmits(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.onText = func(f *fakeAgent, text string) []Frame {
		g := claudeFrame("", promptLine+text)
		g.CursorCol += len(text)
		g.PeerRevision = 9
		return []Frame{g}
	}
	res := runCustom(t, customRecipe(t, typeAndSubmit), "claude", f, map[string]string{"text": "hello"})
	if res.Outcome != OutcomePartial || slices.Contains(f.events, "key enter") {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A trailing space is part of the text: seen through the cursor, then
// submitted (archyAstra, r1 1).
func TestTrailingSpaceIsSeenAndSubmitted(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	res := runPrompt(t, f, "hello ")
	if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"text hello ", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A wait's budget starts before its first look: a held frame released after
// it is an unmet look, and the next step still reads the screen on the same
// session (archyAstra, r1 2).
func TestWaitBudgetCoversAHeldFirstFrame(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - wait: {for: [prompt_empty], within: 10ms}
  - if: {var: {seen: "yes"}}
    then:
      - stop: {outcome: ok, reason: seen}
  - if: {screen: prompt_empty}
    then:
      - stop: {outcome: needs_human, reason: "not seen in time, then shown"}
  - stop: {outcome: needs_human, reason: "not seen"}
`)
	held := claudeFrame("", promptLine)
	held.Holding = true
	f := newFakeAgent(t, held)
	f.releaseAfter = 100 * time.Millisecond
	res := runCustom(t, r, "claude", f, nil)
	if res.Outcome != OutcomeNeedsHuman || res.Reason != "not seen in time, then shown" {
		t.Fatalf("result %+v", res)
	}
}

// A path that stops before any screen step needs no session (archyAstra,
// r1 3).
func TestNeedsScreenStopsAtAStop(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: none}}
    then:
      - stop: {outcome: ok, reason: "nothing to do"}
  - wait: {for: [prompt_empty], within: 3s}
  - stop: {outcome: ok}
`)
	if NeedsScreen(r, "none", "none") || !NeedsScreen(r, "claude", "claude") {
		t.Fatalf("none %v claude %v", NeedsScreen(r, "none", "none"), NeedsScreen(r, "claude", "claude"))
	}
	if NeedsScreen(builtinRecipe(t, "workdir-changes"), "claude", "claude") || !NeedsScreen(builtinRecipe(t, "prompt"), "codex", "codex") {
		t.Fatal("built-ins")
	}
}

// Text the session refuses before writing it was not sent: not an unknown
// delivery (archyAstra, r1 4); a lost acknowledgement stays one.
func TestRefusedTextIsNotSent(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.textErr = errors.New("text must be printable")
	res := runPrompt(t, f, "hi")
	if res.Outcome != OutcomeUnsupported || slices.Contains(res.Sent, "text (unknown)") || len(res.Sent) != 0 {
		t.Fatalf("refused: %+v", res)
	}
	g := newFakeAgent(t, claudeFrame("", promptLine))
	g.textErr = fmt.Errorf("lost: %w", ErrInputUnknown)
	if res := runPrompt(t, g, "hi"); res.Outcome != OutcomeDeliveryUnknown || !slices.Equal(res.Sent, []string{"text (unknown)"}) {
		t.Fatalf("lost: %+v", res)
	}
}

// Enter refused before it was written: the text is queued, Enter not sent
// (archyFable, r1 2).
func TestRefusedEnterIsPartial(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.keyErr = map[string]error{"enter": errors.New("key refused")}
	res := runCustom(t, customRecipe(t, typeAndSubmit), "claude", f, map[string]string{"text": "hi"})
	if res.Outcome != OutcomePartial || !slices.Equal(res.Sent, []string{"text", "enter not sent"}) {
		t.Fatalf("result %+v", res)
	}
}

// With no guards, the engine's own draft check decides: a prompt edited
// after the text was seen (no peer input recorded) gets no Enter
// (archyFable, r1 3).
func TestSubmitChecksTheDraftWithoutGuards(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.beforeLook = func(f *fakeAgent) {
		if len(f.events) == 1 { // text sent, before Enter's look
			g := f.frame
			g.Lines = slices.Clone(g.Lines)
			g.Lines[g.CursorRow] = promptLine + "hello!"
			g.CursorCol++
			f.set(g)
		}
	}
	res := runCustom(t, customRecipe(t, typeAndSubmit), "claude", f, map[string]string{"text": "hello"})
	if res.Outcome != OutcomePartial || slices.Contains(f.events, "key enter") {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// The engine refuses Enter as a plain key on a prompt screen even when a
// file reached it unchecked (Check refuses such a file first), so the rule
// does not rest on the check alone (archyFable, r1 3).
func TestPlainEnterOnThePromptIsRefusedByTheEngine(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	r := customRecipe(t, "version: 1\nscreens: {claude: claude}\nsteps:\n  - stop: {outcome: ok}\n")
	run := &Run{Recipe: r, Name: "custom", Inputs: map[string]string{}, Box: Box{Fields: map[string]string{"agent": "claude", "adapter": "claude"}, Terminal: f}}
	run.vars = map[string]string{}
	s := &Step{Key: &Key{Name: "enter", On: Names{"prompt_empty"}}}
	run.key(t.Context(), s)
	if run.result.Outcome != OutcomeInvalid || len(f.events) != 0 {
		t.Fatalf("result %+v sent %q", run.result, f.events)
	}
}

// box use sends rows without trailing spaces: "hello " is the row of
// "hello" with the cursor one column on. A final combining accent and a
// joined emoji are whole graphemes (archyAstra, r2 1).
func TestDraftOnTheWireRows(t *testing.T) {
	for _, text := range []string{"hello ", "hello  ", "修复错误 ", "café\u0301", "fix 👩\u200d💻"} {
		f := newFakeAgent(t, claudeFrame("", promptLine))
		f.onText = func(f *fakeAgent, text string) []Frame {
			g := claudeFrame("", strings.TrimRight(promptLine+text, " "))
			g.CursorCol = 2 + ansi.StringWidth(text)
			return []Frame{g}
		}
		res := runPrompt(t, f, text)
		if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"text " + text, "key enter"}) {
			t.Errorf("%q: result %+v sent %q", text, res, f.events)
		}
	}
	// The same row with the cursor where "hello" ends is not "hello ".
	f := newFakeAgent(t, claudeFrame("", promptLine))
	f.onText = func(f *fakeAgent, text string) []Frame {
		g := claudeFrame("", promptLine+"hello")
		g.CursorCol = 7
		return []Frame{g}
	}
	if res := runPrompt(t, f, "hello "); res.Outcome != OutcomePartial || slices.Contains(f.events, "key enter") {
		t.Fatalf("cursor short of the space: %+v %q", res, f.events)
	}
}

// A repeat without until whose first round stops, and an if whose agent
// test fails whatever else it tests, need no session (archyAstra, r2 2).
func TestNeedsScreenFollowsReachableSteps(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - repeat:
      max: 1
      steps:
        - if: {box: {agent: none}}
          then:
            - stop: {outcome: ok}
          else:
            - stop: {outcome: unsupported}
  - wait: {for: [prompt_empty], within: 3s}
`)
	if NeedsScreen(r, "none", "none") || NeedsScreen(r, "claude", "claude") {
		t.Fatal("a stopped first round still asks for a session")
	}
	r = customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude, state: running}}
    then:
      - wait: {for: [prompt_empty], within: 3s}
  - stop: {outcome: ok}
`)
	if NeedsScreen(r, "none", "none") || !NeedsScreen(r, "claude", "claude") {
		t.Fatalf("none %v claude %v", NeedsScreen(r, "none", "none"), NeedsScreen(r, "claude", "claude"))
	}
}

// A refusal the session confirmed is kept even when the caller stops at
// the same moment; a lost acknowledgement stays unknown (archyAstra, r2 3).
func TestConfirmedRefusalSurvivesCancel(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	ctx, cancel := context.WithCancel(t.Context())
	f.textErr = errors.New("text must be printable")
	f.onText = nil
	r := builtinRecipe(t, "prompt")
	in, _ := r.ResolveInputs(map[string]string{"prompt": "hi"})
	fields := map[string]string{"name": "qa", "space": "dev", "agent": "claude", "adapter": "claude", "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "2"}
	term := &cancelOnText{fakeAgent: f, cancel: cancel}
	res := (&Run{Recipe: r, Name: "prompt", Source: SourceBuiltin, Inputs: in, Box: Box{Fields: fields, Terminal: term}}).Execute(ctx)
	if res.Outcome != OutcomeUnsupported || len(res.Sent) != 0 {
		t.Fatalf("result %+v", res)
	}
}

// cancelOnText stops the caller as the session's refusal comes back.
type cancelOnText struct {
	*fakeAgent
	cancel context.CancelFunc
}

func (c *cancelOnText) Text(ctx context.Context, text string) error {
	err := c.fakeAgent.Text(ctx, text)
	c.cancel()
	return err
}

// Text with a control character (an Escape) is refused before anything is
// typed (archyFable, r2).
func TestControlCharactersAreNeverTyped(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	res := runPrompt(t, f, "hi\x1b[2J")
	if res.Outcome != OutcomeInvalid || len(f.events) != 0 {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// A repeat's else is reached only when a round can finish and an until
// decides; a body that stops on every path for this agent never gets there
// (archyAstra, r3).
func TestNeedsScreenRepeatElseOnlyAfterFinishedRounds(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - repeat:
      max: 2
      until: {var: {done: "yes"}}
      steps:
        - if: {box: {agent: none}}
          then:
            - exec: {run: [pwd]}
            - stop: {outcome: ok}
          else:
            - set: {done: "no"}
      else:
        - wait: {for: [prompt_empty], within: 3s}
  - stop: {outcome: ok}
`)
	if NeedsScreen(r, "none", "none") || !NeedsScreen(r, "claude", "claude") {
		t.Fatalf("none %v claude %v", NeedsScreen(r, "none", "none"), NeedsScreen(r, "claude", "claude"))
	}
}

// An unmet wait followed by a repeat with until goes on: the until is tested
// next, as an if would be (recipe-screens.md).
func TestUnmetWaitBeforeARepeatUntilGoesOn(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - wait: {for: [prompt_empty], within: 10ms}
  - repeat:
      max: 2
      until: {screen: prompt_empty}
      steps:
        - key: {name: escape, on: other_panel}
        - wait: {gone: other_panel}
  - stop: {outcome: ok}
`)
	panel := claudeFrame("  Settings  Status  Config  Usage  Stats", "")
	panel.CursorRow, panel.CursorCol = 0, 0
	f := newFakeAgent(t, panel)
	res := runCustom(t, r, "claude", f, nil)
	if res.Outcome != OutcomeOK || !slices.Equal(f.events, []string{"key escape"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// An unmet wait before a repeat without until is still not tested: the run
// ends unconfirmed before the loop sends anything.
func TestUnmetWaitBeforeAPlainRepeatStillEnds(t *testing.T) {
	r := customRecipe(t, `version: 1
screens: {claude: claude}
steps:
  - wait: {for: [prompt_empty], within: 10ms}
  - repeat:
      max: 2
      steps:
        - key: {name: escape, on: other_panel}
  - stop: {outcome: ok}
`)
	panel := claudeFrame("  Settings  Status  Config  Usage  Stats", "")
	panel.CursorRow, panel.CursorCol = 0, 0
	f := newFakeAgent(t, panel)
	res := runCustom(t, r, "claude", f, nil)
	if res.Outcome != OutcomeUnconfirmed || len(f.events) != 0 {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}
