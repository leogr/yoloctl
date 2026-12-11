package followview

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFollowWrapsChoicesSource(t *testing.T) {
	question := strings.Repeat("Consider the existing plan. ", 8) + "Make the decision today?"
	answer := "- " + strings.Repeat("Wait for the next update. ", 8) + "Then try again."
	text := "```choices\n" + question + "\n" + answer + "\n- No\n```"
	for _, width := range []int{42, 180} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _ := fileModel(t, text, Markdown)
			_, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 32})
			applyWork(t, m, cmd)
			for index, want := range []string{question, answer, "- No"} {
				var copied strings.Builder
				rows := 0
				for _, row := range m.view.rows {
					if row.Line != index+1 {
						continue
					}
					rows++
					for _, run := range row.Runs {
						if run.Copy {
							copied.WriteString(run.Text)
						}
					}
				}
				if got := copied.String(); got != want {
					t.Fatalf("source line %d: got %q, want %q", index+1, got, want)
				}
				if len(want) > width && rows < 2 {
					t.Fatalf("source line %d did not wrap at %d cells", index+1, width)
				}
			}
		})
	}
}
