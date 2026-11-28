package recipe

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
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
}

const promptLine = "❯ "

func claudeFrame(lines ...string) Frame {
	return Frame{Revision: 1, Lines: lines, Rows: len(lines), Cols: 100, CursorRow: len(lines) - 1, CursorCol: 2}
}

func newFakeAgent(t *testing.T, f Frame) *fakeAgent { return &fakeAgent{t: t, frame: f} }

func (f *fakeAgent) set(next Frame) {
	next.Revision = f.frame.Revision + 1
	f.frame = next
}

func (f *fakeAgent) Look(context.Context) (Frame, error) {
	if f.beforeLook != nil {
		f.beforeLook(f)
	}
	return f.frame, nil
}

func (f *fakeAgent) Wait(ctx context.Context, since uint64, timeout time.Duration) (Frame, error) {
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
	fields := map[string]string{"name": "qa", "space": "dev", "agent": "claude", "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "2"}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	run := &Run{Recipe: r, Name: "prompt", Inputs: in, Box: Box{Fields: fields, Terminal: term}}
	return run.Execute(ctx)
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
	if res.Outcome != OutcomeNeedsHuman || !slices.Equal(res.Sent, []string{"text"}) {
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
	fields := map[string]string{"name": "cx", "space": "dev", "agent": "codex", "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "0.164.0"}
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
