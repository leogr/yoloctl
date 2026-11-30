package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestWrappedAnswerKeepsInertFormatMarker(t *testing.T) {
	const label = "Production deployment \u202e confirmed"
	const src = "@human\n" + "\x60\x60\x60choices\nProceed?\n- " + label + "\n- Wait\n\x60\x60\x60"
	for _, yourCall := range []bool{false, true} {
		name := "transcript"
		if yourCall {
			name = "Your_call"
		}
		t.Run(name, func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.Update(tea.WindowSizeMsg{Width: 24, Height: 24})
			arriveIn(m, "#space", "q", "sol", "sol", src, t0)
			if yourCall {
				m.openYourCall()
				press(m, tea.KeyEnter, 0)
			}
			x, y := screenCell(t, m, markdownview.FormatMark)
			if strings.Contains(view(m), "\u202e") {
				t.Fatal("the raw control reached the screen")
			}
			runCmd(click(m, x, y))
			if len(*sends) != 0 {
				t.Fatalf("the format marker sent a reply: %+v", *sends)
			}
			x, y = screenCell(t, m, "confirmed")
			runCmd(click(m, x, y))
			if len(*sends) != 1 || (*sends)[0].Text != label || (*sends)[0].ReplyTo != "q" {
				t.Fatalf("the wrapped label lost its exact reply: %+v", *sends)
			}
		})
	}
}
