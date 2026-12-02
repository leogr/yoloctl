package chatui

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestQuickReplyDoubleClickCannotSendAgainAfterEcho(t *testing.T) {
	for _, surface := range []string{"transcript", "Your call"} {
		t.Run(surface, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, sends := yourCallModel(t)
				channel := "#space"
				if surface == "Your call" {
					channel = "#build"
				}
				arriveIn(m, channel, "q1", "sol", "sol", question("human", "First?"), t0)
				if surface == "Your call" {
					arriveIn(m, "#space", "q2", "sol", "sol", question("human", "Other?"), t0.Add(time.Second))
					m.openYourCall()
				}
				x, y := screenCell(t, m, " Yes ")
				runCmd(click(m, x+1, y))
				if len(*sends) != 1 || (*sends)[0].ReplyTo != "q1" || (*sends)[0].Channel != channel {
					t.Fatal(*sends)
				}
				out := (*sends)[0]
				m.Update(IncomingMsg{Message: Message{ID: "echo", ClientID: out.ID, Channel: out.Channel, Account: "mh", Nick: "human", ReplyTo: out.ReplyTo, Text: out.Text}})
				view(m)
				runCmd(click(m, x+1, y))
				if len(*sends) != 1 {
					t.Fatalf("two immediate clicks at (%d,%d), sends %+v", x+1, y, *sends)
				}
				m.answerClick.at = time.Now().Add(-answerDoubleClick)
				runCmd(click(m, x+1, y))
				if len(*sends) != 1 {
					t.Fatalf("a later deliberate click sent again: %+v", *sends)
				}
				if surface == "Your call" {
					press(m, tea.KeyUp, 0) // the answered q1 moved down, to In resolution
					x, y := screenCell(t, m, " Yes ")
					runCmd(click(m, x+1, y))
					if len(*sends) != 2 || (*sends)[1].ReplyTo != "q2" {
						t.Fatalf("the next request could not be answered: %+v", *sends)
					}
				}
			})
		})
	}
}

func TestQuickReplyKeepsHistoryWindowUntilDelivery(t *testing.T) {
	for _, state := range []Delivery{Pending, Uncertain, Rejected, Confirmed} {
		t.Run(string(state), func(t *testing.T) {
			m, sends := yourCallModel(t)
			const channel = "#build"
			arriveIn(m, channel, "current", "sol", "sol", "Latest", t0.Add(time.Hour))
			msg := Message{ID: "old", Channel: channel, Account: "sol", Nick: "sol", Text: question("human", "Old question?"), Time: t0, Delivery: Confirmed}
			m.within(channel, func() {
				m.edit(m.editor.insert("keep this draft"))
				m.showWindow([]Message{msg})
			})
			m.openYourCall()
			if !slices.Contains(rowIDs(m), channel+"/old") {
				t.Fatal("missing before click", rowIDs(m))
			}
			// Its newer messages are not loaded: read them first, as the
			// person does with Load newer messages, so it can be answered.
			var pages []HistoryRequest
			load := m.opts.LoadWindow
			m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { pages = append(pages, r); return nil }
			m.connected = true
			runCmd(m.loadNewer(questionKey{channel, "old"}))
			m.Update(WindowPageMsg{ID: pages[0].ID, Channel: channel, Messages: []Message{m.views[channel].liveMessages()[0]}})
			m.opts.LoadWindow = load
			x, y := screenCell(t, m, " Yes ")
			runCmd(click(m, x+1, y))
			if len(*sends) != 1 || (*sends)[0].Channel != channel || (*sends)[0].ReplyTo != "old" {
				t.Fatal(*sends)
			}
			if !slices.Contains(rowIDs(m), channel+"/old") {
				t.Fatal("question disappeared before delivery", rowIDs(m))
			}
			out := (*sends)[0]
			if state == Confirmed {
				m.Update(IncomingMsg{Message: Message{ID: "echo", ClientID: out.ID, Channel: channel, Account: "mh", Nick: "human", ReplyTo: out.ReplyTo, Text: out.Text}})
			} else {
				m.Update(DeliveryMsg{Channel: channel, ID: out.ID, State: state})
			}
			// Delivery moves it to In resolution; it stays listed either way.
			kept := slices.Contains(openRowIDs(m), channel+"/old") && slices.Contains(rowIDs(m), channel+"/old")
			draft := m.views[channel].editor.text
			if kept != (state != Confirmed) || !slices.Contains(rowIDs(m), channel+"/old") || draft != "keep this draft" {
				t.Fatalf("%s: rows %v; draft %q", state, rowIDs(m), draft)
			}
		})
	}
}

func TestQuickReplyLongButtonsShowTheDistinguishingText(t *testing.T) {
	const prefix = "Approve the release for "
	const src = "@human\n```choices\nWhich?\n- " + prefix + "staging\n- " + prefix + "production\n```"
	for _, surface := range []string{"transcript", "Your call"} {
		t.Run(surface, func(t *testing.T) {
			m, sends := yourCallModel(t)
			m.Update(tea.WindowSizeMsg{Width: 22, Height: 24})
			arriveIn(m, "#space", "q", "sol", "sol", src, t0)
			if surface == "Your call" {
				m.openYourCall()
				press(m, tea.KeyEnter, 0)
			}
			screenCell(t, m, "staging")
			x, y := screenCell(t, m, "production")
			runCmd(click(m, x, y))
			if len(*sends) != 1 || (*sends)[0].Text != prefix+"production" || (*sends)[0].ReplyTo != "q" {
				t.Fatalf("click the second button's wrapped line: %+v", *sends)
			}
		})
	}
}

func TestQuickReplyKeyboardFocusStaysOnTheTranscriptButtons(t *testing.T) {
	for _, label := range []string{"Release", writeReplyLabel} {
		t.Run(label, func(t *testing.T) {
			m, sends := readyModel()
			m.Update(tea.WindowSizeMsg{Width: 24, Height: 16})
			src := "Anyone?\n" + strings.Repeat("Context for the choice.\n", 12) + "```choices\nPick a build\n- Debug\n- Release\n```"
			m.Update(IncomingMsg{Message: Message{ID: "q", Account: "sol", Nick: "sol", Text: src}})
			view(m)
			press(m, tea.KeyUp, tea.ModAlt)
			for range len(m.messageFocusActions()) {
				view(m)
				focused := m.focusedChoice()
				if focused.Kind == actChoice && (focused.Value == label || label == writeReplyLabel && focused.Value == "") {
					screenCell(t, m, label)
					lines := strings.Split(view(m), "\n")
					if strings.Contains(lines[len(lines)-1], label) {
						t.Fatal("choice also appears in the footer")
					}
					runCmd(press(m, tea.KeyEnter, 0))
					if label == writeReplyLabel {
						if len(*sends) != 0 || m.View().Cursor == nil || m.replyTo != "q" {
							t.Fatal("Write a reply did not focus the composer")
						}
					} else if len(*sends) != 1 || (*sends)[0].Text != label || (*sends)[0].ReplyTo != "q" {
						t.Fatal(*sends)
					}
					return
				}
				press(m, tea.KeyTab, 0)
			}
			t.Fatalf("Tab never reached %q", label)
		})
	}
}
