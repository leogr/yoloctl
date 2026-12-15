package recipe

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxuse"
)

// Only the confirmed composer rows from the Claude 2.1.347 startup capture
// are retained. The suffix styles come from replaying those same renders.
func claudeStartupHintFrames(t *testing.T) []Frame {
	t.Helper()
	f, err := os.Open("testdata/claude-startup-suffix.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	frames, err := ReadFrames(f)
	if err != nil || len(frames) != 4 {
		t.Fatalf("startup frames = %d, error = %v", len(frames), err)
	}
	return frames
}

func TestClaudeStartupHintPersonalRecipe(t *testing.T) {
	r, err := ParseRecipe([]byte(`version: 1
screens: {claude: claude}
extra_screens:
  claude:
    hint_text: {line: 'Try "fix typecheck errors"'}
    reply_only: {not_line: 'Try "fix typecheck errors"', cursor_row: '^❯\x{00a0}$'}
steps: []
`))
	if err != nil {
		t.Fatal(err)
	}
	screens, ok, err := r.ScreensFor("claude")
	if err != nil || !ok {
		t.Fatalf("screens resolved: %v, error: %v", ok, err)
	}
	frames := claudeStartupHintFrames(t)
	if !slices.Equal(frames[0].Lines, frames[1].Lines) || frames[0].CursorSuffixStyle.Style != (boxuse.CellStyle{Faint: true}) || frames[1].CursorSuffixStyle.Style != (boxuse.CellStyle{}) {
		t.Fatal("expected the same plain startup row in faint and default styles")
	}
	for i, want := range [][]string{{"hint_text", "prompt_empty"}, {"hint_text", "prompt_draft"}, {"prompt_draft"}, {"hint_text", "prompt_draft"}} {
		f := frames[i]
		original := cursorLine(f)
		first, all, err := screens.Showing(f, nil)
		if err != nil || !slices.Equal(all, want) || first != want[0] || cursorLine(f) != original {
			t.Fatalf("frame %d: showing = %q, matches = %v, error = %v", i, first, all, err)
		}
	}
}

func TestCursorHintKeepsUncertainOrEditableText(t *testing.T) {
	frames := claudeStartupHintFrames(t)
	original := frames[0]
	r, err := ParseRecipe([]byte("version: 1\nscreens: {claude: claude}\nsteps: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	screens, _, err := r.ScreensFor("claude")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		change func(*Frame)
		want   string
	}{
		{"pending wrap", func(f *Frame) { f.CursorSuffixStyle.PendingWrap = true }, "prompt_draft"},
		{"edge", func(f *Frame) { f.Cols = f.CursorSuffixStyle.End }, "prompt_draft"},
		{"hidden", func(f *Frame) { f.CursorVisible = false }, "prompt_draft"},
		{"held", func(f *Frame) { f.Holding = true }, "prompt_draft"},
		{"delta", func(f *Frame) { f.Full = false }, "prompt_draft"},
		{"wrong end", func(f *Frame) { f.CursorSuffixStyle.End-- }, "prompt_draft"},
		{"mixed color", func(f *Frame) { f.CursorSuffixStyle.Style.Foreground = "#999999" }, "prompt_draft"},
		{"missing border", func(f *Frame) { f.Lines[f.CursorRow+1] = "continuation" }, "prompt_draft"},
		{"editable prefix", func(f *Frame) { f.CursorCol++; f.CursorSuffixStyle.Start++ }, "prompt_draft"},
		{"editable blank", func(f *Frame) {
			f.Lines[f.CursorRow] = "❯\u00a0 " + strings.TrimPrefix(f.Lines[f.CursorRow], "❯\u00a0")
			f.CursorCol++
			f.CursorSuffixStyle.Start++
			f.CursorSuffixStyle.End++
		}, ""},
		{"blank glyph at cursor", func(f *Frame) {
			f.Lines[f.CursorRow] = "❯\u00a0 " + strings.TrimPrefix(f.Lines[f.CursorRow], "❯\u00a0")
			f.CursorSuffixStyle.End++
		}, ""},
		{"independent question", func(f *Frame) { f.Lines[f.CursorRow+2] = "Do you want to proceed?" }, "question"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := original
			f.Lines = slices.Clone(f.Lines)
			c.change(&f)
			if got, _, err := screens.Showing(f, nil); err != nil || got != c.want {
				t.Fatalf("showing = %q, want %q, error = %v", got, c.want, err)
			}
		})
	}
}

func TestCursorHintCustomSetAndValidation(t *testing.T) {
	const rest = `
screens:
  ready: {cursor_row: '^@$', kind: free}
  editing: {cursor_row: '^@ .+', kind: person}
`
	const hint = `cursor_hint:
  prefix: ['@ ', '# ']
  style: {foreground: 'index:245'}
`
	lookup := func(raw string) func(string) (Item, error) {
		return func(string) (Item, error) { return Item{Raw: []byte("version: 1\n" + raw + rest)}, nil }
	}
	r, err := ParseRecipe([]byte("version: 1\nscreens: {other: custom}\nsteps: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	f := Frame{Full: true, Rows: 2, Cols: 20, Lines: []string{"@ try it", ""}, CursorCol: 2, CursorVisible: true,
		CursorSuffixStyle: boxuse.CursorSuffixStyle{Start: 2, End: 8, Style: boxuse.CellStyle{Foreground: "index:245"}}}
	for raw, want := range map[string]string{hint: "ready", "": "editing"} {
		r.lookupScreen = lookup(raw)
		screens, _, err := r.ScreensFor("other")
		if err != nil {
			t.Fatal(err)
		}
		if got, _, err := screens.Showing(f, nil); err != nil || got != want {
			t.Fatalf("screen = %q, want %q, error = %v", got, want, err)
		}
	}
	for _, bad := range []string{
		"cursor_hint: {style: {faint: true}}\n",
		"cursor_hint: {prefix: '@ ', style: {}}\n",
		"cursor_hint: {prefix: '@ ', style: {foreground: 'index:256'}}\n",
		"cursor_hint: {prefix: '@ ', cursor_border: '[', style: {faint: true}}\n",
		"cursor_hint: {prefix: '@ ', style: {unknown: true}}\n",
	} {
		r.lookupScreen = lookup(bad)
		if _, _, err := r.ScreensFor("other"); err == nil {
			t.Errorf("invalid declaration accepted: %s", bad)
		}
	}
}

func TestPromptUsesQualifiedCursorHintAndChecksActualEcho(t *testing.T) {
	frames := claudeStartupHintFrames(t)
	for _, c := range []struct {
		name   string
		start  Frame
		want   string
		events []string
	}{
		{"hint", frames[0], OutcomeOK, []string{"text check this", "key enter"}},
		{"identical draft", frames[1], OutcomeNeedsHuman, nil},
		{"plain capture", frames[3], OutcomeNeedsHuman, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			term := newFakeAgent(t, c.start)
			term.onText = func(f *fakeAgent, text string) []Frame {
				echo := typedOn(f.frame, text)
				echo.CursorSuffixStyle = boxuse.CursorSuffixStyle{}
				return []Frame{echo}
			}
			res := runPrompt(t, term, "check this")
			if res.Outcome != c.want || !slices.Equal(term.events, c.events) {
				t.Fatalf("result = %+v, sent = %v", res, term.events)
			}
		})
	}
}

func TestPromptReplaysRecordedEchoOverStartupHint(t *testing.T) {
	// This second Claude 2.1.347 capture used a different startup suggestion.
	// The recorded echo and result came from typing and one Enter via box use.
	frames := recorded(t, "claude-startup-echo.jsonl")
	if len(frames) != 3 {
		t.Fatalf("expected the hint, echo and result, got %d frames", len(frames))
	}
	const prompt = "Reply with the single word OK and nothing else. Use no tools."
	fake := newFakeAgent(t, frames[0])
	fake.onText = func(_ *fakeAgent, _ string) []Frame { return frames[1:2] }
	term := &scripted{fakeAgent: fake, after: map[string]Frame{"enter": frames[2]}}
	res := runPrompt(t, term, prompt)
	if res.Outcome != OutcomeOK || res.Outputs["observed"] != "submitted" ||
		!slices.Equal(term.events, []string{"text " + prompt, "key enter"}) {
		t.Fatalf("result = %+v, sent = %v", res, term.events)
	}
}
