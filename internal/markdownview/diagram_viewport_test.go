package markdownview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestDiagramViewportClampsBothAxesAndKeepsWholeClusters(t *testing.T) {
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = "L界e\u0301R"
	}
	position := DiagramPosition{Row: 100, Column: 100}
	got, clamped := position.Crop("fence", lines, 0, 3, 4, ansi.GraphemeWidth, true)
	if got.Controls.Range != "Rows 9–10/10  Cols 3–5/5" || got.Lines[1] != " e\u0301R" || clamped != (DiagramPosition{Row: 8, Column: 2}) {
		t.Fatalf("crop = %+v, offsets %+v", got, clamped)
	}
	if got := diagramCells(ansi.GraphemeWidth, lines[0], 0, 2); got != "L " {
		t.Fatalf("right edge splits a wide glyph: %q", got)
	}
	fit, position := clamped.Crop("fence", lines, 5, 6, 14, ansi.GraphemeWidth, false)
	if fit.Clipped || fit.Controls.ID != "" || len(fit.Lines) != len(lines) || position != (DiagramPosition{}) {
		t.Fatalf("resized fit = %+v, offsets %+v", fit, position)
	}
}

func TestCroppedDiagramQuoteRequiresFenceBoundaries(t *testing.T) {
	const source = "```mermaid\nflowchart LR\n  A --> B\n```"
	options := ParseOptions{Method: ansi.GraphemeWidth, MapSource: true, Diagrams: func(string) (Diagram, bool) {
		return Diagram{Lines: []string{"A →"}, Clipped: true, Controls: DiagramControls{ID: "fence", Range: "Cols 1–3/8"}}, true
	}}
	doc := Parse(source, options)
	if doc.Lines[0].Block != "flowchart LR\n  A --> B\n" {
		t.Fatalf("Copy code lost original source: %q", doc.Lines[0].Block)
	}
	q := SourceSelection{Lines: doc.Lines, Sources: doc.Sources, Text: source, Render: func(s string) string {
		var lines []string
		for _, row := range Parse(s, options).Lines {
			if !row.Decor {
				lines = append(lines, row.Text)
			}
		}
		return strings.Join(lines, "\n")
	}}
	if got, ok := q.Exact(1, 0, 1, len(doc.Lines[1].Text), true, true); ok {
		t.Fatalf("clipped drawing quoted unseen content: %q", got)
	}
	if got, ok := q.Exact(0, 0, len(doc.Lines)-1, 0, false, false); !ok || got != source {
		t.Fatalf("whole-fence quote = %q, %t", got, ok)
	}
}

func TestDiagramPanOwnsShiftWheelAndDragAcrossBoundary(t *testing.T) {
	pan := DiagramPan{ID: "card"}
	if x, y, handled := pan.Mouse(tea.MouseWheelMsg{Button: tea.MouseWheelDown, Mod: tea.ModShift}, "card", true); !handled || x != 1 || y != 0 {
		t.Fatalf("shift wheel = %d, %d, %t", x, y, handled)
	}
	if _, _, handled := pan.Mouse(tea.MouseClickMsg{X: 7, Y: 7, Button: tea.MouseLeft}, "card", true); !handled {
		t.Fatal("canvas press did not start a pan gesture")
	}
	if x, y, handled := pan.Mouse(tea.MouseReleaseMsg{X: 2, Y: 2, Button: tea.MouseLeft}, "", false); !handled || x != 5 || y != 5 || pan.Dragging {
		t.Fatalf("outside release = %d, %d, %t, dragging %t", x, y, handled, pan.Dragging)
	}
	if _, _, handled := pan.Mouse(tea.MouseClickMsg{Button: tea.MouseLeft}, "", false); handled || pan.ID != "" {
		t.Fatal("outside click did not leave focus for the containing view")
	}
}
