package followview

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestStyledGraphemeMessageInFollow(t *testing.T) {
	raw, err := os.ReadFile("../markdownview/testdata/styled-grapheme-message.md")
	if err != nil {
		t.Fatal(err)
	}
	m, _ := fileModel(t, string(raw), Markdown)
	const code = "│ \u0601١٢ │"
	var fittedRows int
	for _, width := range []int{150, 34} {
		_, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 34})
		applyWork(t, m, cmd)
		if fittedRows == 0 {
			fittedRows = len(m.view.rows)
		} else if len(m.view.rows) <= fittedRows {
			t.Fatalf("narrow layout has %d rows, fitted has %d", len(m.view.rows), fittedRows)
		}
		found := false
		for i, line := range m.view.doc.Lines {
			start := strings.Index(line.Text, code)
			if start < 0 {
				continue
			}
			found = true
			m.selection = &selection{anchor: point{i, start}, focus: point{i, start + len(code)}}
			if got := m.selectedText(); got != code {
				t.Fatalf("width %d: selected %q", width, got)
			}
		}
		if !found {
			t.Fatalf("width %d: missing the styled text", width)
		}
	}
	applyWork(t, m, key(m, 's', tea.ModCtrl))
	if m.view.text != string(raw) || len(m.view.records) != 0 {
		t.Fatal("source mode changed the document or retained table controls")
	}
}
