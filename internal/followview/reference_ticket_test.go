package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestTicketFollowSingleReference(t *testing.T) {
	const ref = "m:GMImYHqGQeG3tFgyArx1UA"
	raw := "[" + ref + "](" + ref + ")"
	for _, width := range []int{20, 80, 120} {
		m, _ := fileModel(t, raw, Markdown)
		_, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
		if cmd != nil {
			applyWork(t, m, cmd)
		}
		line := m.view.doc.Lines[0]
		if line.Text != ref {
			t.Errorf("width %d: rendered %q, want %q", width, line.Text, ref)
		}
		for _, p := range line.Pieces {
			if p.Act != (markdownview.Action{}) {
				t.Errorf("width %d: reference must be inert: %+v", width, p.Act)
			}
		}
		if width >= 80 {
			if n := strings.Count(ansi.Strip(m.View().Content), ref); n != 1 {
				t.Errorf("width %d: %d copies on screen", width, n)
			}
		}
	}
	// Even when a file with the same spelling has been admitted, a message
	// URI in Markdown does not acquire a file intent. Literal Show operands
	// continue to use their separate resolver and policy.
	admitted := filelink.Admissions{ref: {Mode: "vm", Space: "trial", Root: "/p", Path: "/p/" + ref}}
	view := renderFileTables([]byte(raw), false, false, Markdown, 80, ansi.WcWidth, spaceview.NewTheme(true, nil, nil), drawing{}, nil, nil, picturesView{}, linkview.Policy(admitted, raw))
	for _, p := range view.doc.Lines[0].Pieces {
		if p.Act != (markdownview.Action{}) {
			t.Errorf("admitted path for message URI: %+v", p.Act)
		}
	}
}
