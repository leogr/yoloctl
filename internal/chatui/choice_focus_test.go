package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func focusTranscriptChoice(t *testing.T, m *Model, label string) {
	t.Helper()
	m.View()
	press(m, tea.KeyUp, tea.ModAlt)
	for range len(m.messageFocusActions()) + 1 {
		m.View()
		if act := m.focusedChoice(); act.Kind == actChoice && act.Value == label {
			screenCell(t, m, label)
			return
		}
		press(m, tea.KeyTab, 0)
	}
	t.Fatalf("could not focus %s", label)
}

func TestQuickReplyFocusSurvivesCatalogRefresh(t *testing.T) {
	for _, box := range []bool{false, true} {
		t.Run(fmt.Sprint(box), func(t *testing.T) {
			m, sends := yourCallModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
			focusTranscriptChoice(t, m, "No")
			m.Update(CatalogMsg{Generation: m.catalogGeneration + 1, Default: "#space", Applied: true, Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}}, Identities: map[string]Identity{"sol": {Name: "sol", Nick: "sol", Box: box}}})
			m.View()
			if got := m.focusedChoice().Value; got != "No" {
				t.Fatalf("selected answer changed to %q", got)
			}
			runCmd(press(m, tea.KeyEnter, 0))
			if len(*sends) != 1 || (*sends)[0].Text != "No" {
				t.Fatal("the answer changed without a new user selection")
			}
		})
	}
}

func TestQuickReplyHeldEnterRequiresFreshPressAfterRejection(t *testing.T) {
	for _, d := range []Delivery{Pending, Uncertain, Rejected, Confirmed} {
		t.Run(string(d), func(t *testing.T) {
			m, sends := yourCallModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
			focusTranscriptChoice(t, m, "Yes")
			runCmd(press(m, tea.KeyEnter, 0))
			if len(*sends) != 1 {
				t.Fatal(*sends)
			}
			out := (*sends)[0]
			if d == Confirmed {
				m.Update(IncomingMsg{Message: Message{ID: "ack", ClientID: out.ID, Channel: out.Channel, Account: "mh", Nick: "human", ReplyTo: out.ReplyTo, Text: out.Text}})
			} else {
				m.Update(DeliveryMsg{ID: out.ID, Channel: out.Channel, State: d})
			}
			view(m)
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, IsRepeat: true})
			runCmd(cmd)
			if len(*sends) != 1 {
				t.Fatal("repeated Enter published the answer again")
			}
			if d == Rejected {
				runCmd(press(m, tea.KeyEnter, 0))
				if len(*sends) != 2 || (*sends)[1].Text != "Yes" || (*sends)[1].ReplyTo != out.ReplyTo || (*sends)[1].ID == out.ID {
					t.Fatalf("fresh Enter did not retry the rejected choice: %+v", *sends)
				}
			}
		})
	}
}

func TestQuickReplyHiddenAnswerAfterResize(t *testing.T) {
	m, sends := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
	focusTranscriptChoice(t, m, "Yes")
	m.Update(tea.WindowSizeMsg{Width: 19, Height: 12})
	runCmd(press(m, tea.KeyEnter, 0))
	if len(*sends) != 0 {
		t.Fatalf("sent %+v before the first compact frame", *sends)
	}
	frame := view(m)
	if !strings.Contains(frame, "Resize") || strings.Contains(frame, " Yes ") {
		t.Fatalf("not the compact frame: %s", frame)
	}
	runCmd(press(m, tea.KeyEnter, 0))
	if len(*sends) != 0 {
		t.Fatalf("sent %+v while only compact channel list was visible", *sends)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	screenCell(t, m, " Yes ")
	runCmd(press(m, tea.KeyEnter, 0))
	if len(*sends) != 1 || (*sends)[0].ReplyTo != "q" {
		t.Fatalf("the visible answer no longer works after resizing back: %+v", *sends)
	}
}

func TestQuickReplyYourCallRequiresAVisibleButton(t *testing.T) {
	for _, dims := range [][2]int{{19, 12}, {40, 6}, {120, 6}} {
		for _, drawCompact := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dx%d/draw-%t", dims[0], dims[1], drawCompact), func(t *testing.T) {
				m, sends := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
				arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
				m.openYourCall()
				press(m, tea.KeyEnter, 0)
				press(m, tea.KeyTab, 0)
				screenCell(t, m, " No ")

				m.Update(tea.WindowSizeMsg{Width: dims[0], Height: dims[1]})
				if drawCompact {
					frame := view(m)
					if !strings.Contains(frame, "Resize") || strings.Contains(frame, " No ") {
						t.Fatalf("choice still visible in the compact frame:\n%s", frame)
					}
				}
				runCmd(press(m, tea.KeyEnter, 0))
				if len(*sends) != 0 {
					t.Fatalf("hidden Your call button sent %+v", *sends)
				}

				m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
				screenCell(t, m, " No ")
				runCmd(press(m, tea.KeyEnter, 0))
				if len(*sends) != 1 || (*sends)[0].Text != "No" || (*sends)[0].ReplyTo != "q" {
					t.Fatalf("visible Your call button did not send: %+v", *sends)
				}
			})
		}
	}
}

func TestQuickReplyParticipantsPanelUsesVisibleButtons(t *testing.T) {
	for _, width := range []int{24, 30, 40, 55} {
		for _, mode := range []string{"enter", "click", "reopened"} {
			t.Run(fmt.Sprintf("%d/%s", width, mode), func(t *testing.T) {
				m, sends := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship?"), t0)
				focusTranscriptChoice(t, m, "No")
				x, y := screenCell(t, m, " No ")
				press(m, 'p', tea.ModCtrl)
				frame := view(m)
				// The panel opens over the left of the messages, where the
				// buttons are: at every width here it covers them.
				visible := false
				if !m.rosterOverlay || strings.Contains(frame, "▸No ") != visible {
					t.Fatalf("unexpected Participants frame:\n%s", frame)
				}
				if mode == "reopened" {
					press(m, 'p', tea.ModCtrl)
					x, y = screenCell(t, m, " No ")
					visible = true
				}
				if mode == "click" {
					runCmd(click(m, x+1, y))
				} else {
					runCmd(press(m, tea.KeyEnter, 0))
				}
				if !visible && len(*sends) != 0 {
					t.Fatalf("covered answer sent: %+v", *sends)
				}
				if visible && (len(*sends) != 1 || (*sends)[0].Text != "No" || (*sends)[0].ReplyTo != "q") {
					t.Fatalf("visible answer did not send exactly once: %+v", *sends)
				}
			})
		}
	}
}

func TestQuickReplySameSizeNotificationKeepsButtons(t *testing.T) {
	for _, yourCall := range []bool{false, true} {
		t.Run(fmt.Sprint(yourCall), func(t *testing.T) {
			m, sends := yourCallModel(t)
			size := tea.WindowSizeMsg{Width: 40, Height: 18}
			m.Update(size)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Proceed?"), t0)
			if yourCall {
				m.openYourCall()
				press(m, tea.KeyEnter, 0)
				press(m, tea.KeyTab, 0)
				screenCell(t, m, " No ")
			} else {
				focusTranscriptChoice(t, m, "No")
			}
			m.Update(size)
			runCmd(press(m, tea.KeyEnter, 0))
			if len(*sends) != 1 || (*sends)[0].Text != "No" || (*sends)[0].ReplyTo != "q" {
				t.Fatalf("same dimensions hid the visible answer: %+v", *sends)
			}
		})
	}
}

func TestWrappedChoiceFillsItsRowsAndKeepsItsAction(t *testing.T) {
	const label = "Leave the build running until the next space restart, then move the work to another box"
	for _, yourCall := range []bool{false, true} {
		t.Run(fmt.Sprint(yourCall), func(t *testing.T) {
			m, sends := yourCallModel(t)
			const width = 48
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
			arriveIn(m, "#space", "q", "sol", "sol",
				"@human Build decision\n```choices\nWhat now?\n- "+label+"\n- Restart now\n```", t0)
			wantAction, nextAction := label, "Restart now"
			if yourCall {
				m.openYourCall()
				m.View()
				press(m, tea.KeyEnter, 0)
				wantAction = choiceActionPrefix + label
				nextAction = choiceActionPrefix + nextAction
			}
			frame := strings.Split(m.View().Content, "\n")
			wantEnd := width - 1
			if yourCall {
				wantEnd = width
			}
			rows := make(map[int][2]int)
			nextX, nextY := -1, -1
			for _, span := range m.replyButtons {
				switch span.act.Value {
				case wantAction:
					x, ok := rows[span.y]
					if !ok {
						x[0] = span.x0
					}
					x[1] = max(x[1], span.x1)
					rows[span.y] = x
				case nextAction:
					if nextY < 0 {
						nextX, nextY = span.x0, span.y
					}
				}
			}
			if len(rows) < 2 {
				t.Fatalf("wanted a wrapped choice, got %v", rows)
			}
			lastY := -1
			valid := true
			for y, span := range rows {
				lastY = max(lastY, y)
				cells := renderedCells(frame[y])
				if span[1] != wantEnd || cells[span[0]].bg == "" || cells[span[0]].bg != cells[wantEnd-1].bg {
					t.Errorf("row %d does not paint and hit the full button width: %v", y, span)
					valid = false
				}
			}
			if nextY != lastY+1 || nextX != rows[lastY][0] {
				t.Errorf("the next choice should start on its own row: got (%d,%d), previous ends at y=%d", nextX, nextY, lastY)
			}
			if !valid {
				return
			}
			runCmd(click(m, wantEnd-1, lastY))
			if len(*sends) != 1 || (*sends)[0].Text != label || (*sends)[0].ReplyTo != "q" {
				t.Fatalf("the block's trailing cell should send one complete answer: %+v", *sends)
			}
		})
	}
}
