package chatui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const longChoicePrompt = "Approve the Codex promise: every update must keep startup instructions + hooks, the default chat queue and saved-thread resume; daemon readings and optional chat modes are kept when verified, otherwise shown as unavailable?"

const longChoiceLabel = "Approve, keep the shared daemon"

const longChoiceQuestion = "@human Decision for the next update.\n```choices\n" + longChoicePrompt + "\n- " + longChoiceLabel + "\n- Discuss first\n```"

func requireChoicePrompt(t *testing.T, shown, prompt string) {
	t.Helper()
	clean := strings.Join(strings.Fields(strings.ReplaceAll(shown, "▌", " ")), " ")
	if !strings.Contains(clean, prompt) {
		t.Fatalf("the full question %q is missing from:\n%s", prompt, shown)
	}
}

func TestChoiceQuestionWrapsInTranscript(t *testing.T) {
	for _, width := range []int{30, 180} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.rosterOpen = false
			m.Update(tea.WindowSizeMsg{Width: width, Height: 32})
			arriveIn(m, "#space", "q", "sol", "sol", longChoiceQuestion, t0)
			requireChoicePrompt(t, view(m), longChoicePrompt)

			var copyText string
			m.opts.Copy = func(text string) tea.Cmd { copyText = text; return nil }
			press(m, tea.KeyUp, tea.ModAlt)
			press(m, 'y', tea.ModAlt)
			if copyText != longChoiceQuestion {
				t.Fatalf("copy returned %q", copyText)
			}

			if width == 30 {
				view(m)
				firstRow := -1
				clicked := false
				for _, button := range m.replyButtons {
					if button.act.Kind != actChoice || button.act.Value != longChoiceLabel {
						continue
					}
					if firstRow == -1 {
						firstRow = button.y
					} else if button.y > firstRow {
						runCmd(click(m, button.x0, button.y))
						clicked = true
						break
					}
				}
				if !clicked || len(*sends) != 1 || (*sends)[0].Text != longChoiceLabel || (*sends)[0].ReplyTo != "q" {
					t.Fatalf("the wrapped answer did not send its full label once: %+v", *sends)
				}
			}

			reply(m, "settled", "sol", "sol", "q", doneFor("q"), t0.Add(time.Minute))
			requireChoicePrompt(t, view(m), longChoicePrompt)
		})
	}
}

func TestChoiceQuestionWrapsInYourCallAndItsThread(t *testing.T) {
	for _, width := range []int{42, 180} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _ := yourCallModel(t)
			m.rosterOpen = false
			m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			arriveIn(m, "#space", "q", "sol", "sol", longChoiceQuestion, t0)
			nested := "Follow-up: " + longChoicePrompt
			reply(m, "nested", "qa", "qa", "q",
				"```choices\n"+nested+"\n- Agree\n- Discuss\n```", t0.Add(time.Minute))

			m.openYourCall()
			if !m.yourCallSplit() {
				press(m, tea.KeyEnter, 0)
			}
			view(m)
			detail := strings.Join(yourCallDetailLines(m), "\n")
			requireChoicePrompt(t, detail, longChoicePrompt)
			requireChoicePrompt(t, detail, nested)

			reply(m, "answer", m.opts.Account, m.opts.Nick, "q", "Discuss first", t0.Add(2*time.Minute))
			view(m)
			if got := stageOf(m); got != "in resolution" {
				t.Fatalf("answered question is %q", got)
			}
			detail = strings.Join(yourCallDetailLines(m), "\n")
			requireChoicePrompt(t, detail, longChoicePrompt)
			requireChoicePrompt(t, detail, nested)
		})
	}
}

func TestMarkedChoiceProseKeepsContinuationPunctuation(t *testing.T) {
	m, _ := readyModel()
	rows := m.markedMessageRows("AB\u202e·C", spaceview.Style{}, 3)
	var text strings.Builder
	for _, row := range rows {
		for _, part := range row {
			text.WriteString(part.Text)
		}
	}
	if want := "AB" + markdownview.FormatMark + "·C"; text.String() != want {
		t.Fatalf("wrapped prose %q, want %q", text.String(), want)
	}
}
