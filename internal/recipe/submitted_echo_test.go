package recipe

import (
	"regexp"
	"strings"
	"testing"
)

func TestSubmittedEchoRetiresAtTheFirstFreshMismatch(t *testing.T) {
	screens, ok, err := builtinRecipe(t, "new-session").ScreensFor("codex")
	if err != nil || !ok {
		t.Fatalf("Codex screens = %v, %v", ok, err)
	}
	const row, col, cols, rows = 22, 9, 80, 24
	const text = "› /status"
	frame := Frame{Cols: cols, Rows: rows, CursorCol: col, CursorRow: row, Lines: make([]string, rows)}
	frame.Lines[row-1], frame.Lines[row], frame.Lines[row+1] = strings.Repeat("─", cols), text, strings.Repeat("─", cols)
	for _, tc := range []struct {
		name   string
		change func(*Frame, *draft)
	}{
		{"peer input", func(f *Frame, _ *draft) { f.PeerRevision++ }},
		{"changed text", func(f *Frame, _ *draft) { f.Lines[f.CursorRow] = "› /statsx" }},
		{"changed column", func(f *Frame, _ *draft) { f.CursorCol-- }},
		{"missing top border", func(f *Frame, _ *draft) { f.Lines[f.CursorRow-1] = "" }},
		{"missing bottom border", func(f *Frame, _ *draft) { f.Lines[f.CursorRow+1] = "" }},
		{"clipped cursor row", func(f *Frame, _ *draft) {
			f.Truncated = true
			f.Lines = f.Lines[:f.CursorRow+1]
		}},
		{"viewport resize", func(f *Frame, _ *draft) { f.Cols++ }},
		{"unbordered move", func(f *Frame, d *draft) {
			d.border = nil
			f.Lines[f.CursorRow-1], f.Lines[f.CursorRow+1] = "", ""
		}},
		{"echo disappears", func(f *Frame, _ *draft) { f.Lines[f.CursorRow], f.CursorCol = "›", 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &draft{row: row, col: col, line: text, beforeTyping: frame, border: regexp.MustCompile(`^─{3,}$`)}
			ss := &session{screens: screens, submitted: d}
			run := Run{Recipe: &Recipe{}, vars: map[string]string{}, term: ss}
			changed := moveBorderedEcho(frame, row-1)
			tc.change(&changed, d)
			if !run.classify(nil, changed, "wait") || ss.submitted != nil {
				t.Fatalf("the mismatched frame retained the submitted echo: %+v", changed)
			}
			if !run.classify(nil, frame, "wait") || ss.kind("prompt_draft") != "person" || ss.freshDraft() {
				t.Fatal("an identical prompt on a later frame inherited the retired proof")
			}
		})
	}
}
