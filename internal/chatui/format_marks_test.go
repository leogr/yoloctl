package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

const override = "\u202e"
const wordJoiner = "\u200b"

func formatFrame(t *testing.T, m *Model, text string) string {
	t.Helper()
	out := view(m)
	if strings.ContainsFunc(out, markdownview.IsReorderingControl) || !strings.Contains(out, text) {
		t.Fatalf("wanted %q and no reordering control:\n%s", text, out)
	}
	return out
}

func assertFormatHover(t *testing.T, m *Model, x, y int, code string) {
	t.Helper()
	m.Update(tea.MouseMotionMsg{X: x, Y: y})
	out := view(m)
	if !strings.Contains(out, "Hidden format character "+code) {
		t.Fatalf("no hover hint for %s at %d,%d:\n%s", code, x, y, out)
	}
}

func TestFormatTopicSeparatesLiteralAndGeneratedMarks(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, _ := readyModel()
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			const topic = "deploy⟐" + wordJoiner + "now"
			m.Update(TopicMsg{Text: topic})
			x, y := screenCell(t, m, "⟐⟐now")
			m.Update(tea.MouseMotionMsg{X: x, Y: y})
			if out := view(m); strings.Contains(out, "Hidden format character") {
				t.Fatalf("literal diamond got a hint:\n%s", out)
			}
			x += m.widthMethod.StringWidth("⟐")
			assertFormatHover(t, m, x, y, "U+200B")
			assertFormatHover(t, m, x, y, "U+200B") // next frame retains provenance
			if m.topic != topic || strings.Contains(view(m), wordJoiner) {
				t.Fatalf("topic stored %q, drawn %q", m.topic, view(m))
			}
			m.Update(tea.MouseMotionMsg{X: 0, Y: 0})
			if out := view(m); strings.Contains(out, "Hidden format character") {
				t.Fatalf("hint stayed after leaving:\n%s", out)
			}
		})
	}
}

func TestFormatMessageCopyAndQuote(t *testing.T) {
	for _, tc := range []struct{ name, literal, display string }{
		{"bold", "", "A⟐B"},
		{"literal beside generated", "⟐", "A⟐⟐B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "head **A" + tc.literal + override + "B** tail"
			m := quoteModel(t, text)
			var copied string
			m.opts.Clipboard, m.copyOnSelect = "auto", true
			m.opts.Copy = func(s string) tea.Cmd { copied = s; return nil }
			formatFrame(t, m, tc.display)
			x, y := screenCell(t, m, tc.display)
			end := x + m.widthMethod.StringWidth(tc.display) - 1
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseMotionMsg{X: end, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: end, Y: y, Button: tea.MouseLeft})
			if copied != "A"+tc.literal+"B" {
				t.Fatalf("partial drag copied %q", copied)
			}
			press(m, 'q', tea.ModAlt)
			if want := "> **A" + tc.literal + "B**\n\n"; m.Draft() != want {
				t.Fatalf("partial Quote %q, want %q (notice %q)", m.Draft(), want, m.notice)
			}
			_ = m.SetDraft("")
			m.pick("server:q")
			press(m, 'y', tea.ModAlt)
			if copied != text {
				t.Fatalf("Alt+Y copied %q, want source %q", copied, text)
			}
			// Quote still takes a highlight when a person wants every byte.
			line := m.body(&m.messages[m.indexOf("server:q")], m.textWidth()).lines[0]
			highlight(m, "q", 0, 0, 0, len(line.Text))
			runCmd(m.copySelection())
			if copied != "head A"+tc.literal+"B tail" {
				t.Fatalf("full drag copied %q", copied)
			}
			press(m, 'q', tea.ModAlt)
			if want := "> " + text + "\n\n"; m.Draft() != want {
				t.Fatalf("whole Quote %q, want %q", m.Draft(), want)
			}
			m.editor.cursor = 0
			formatFrame(t, m, "> head **A")
		})
	}
}

func TestFormatRenderedTableQuoteKeepsTabFields(t *testing.T) {
	m := quoteModel(t, "| Key | Value |\n| --- | --- |\n| id | A"+override+"B |")
	formatFrame(t, m, "A⟐B")
	body := m.body(&m.messages[m.indexOf("server:q")], m.textWidth())
	last := len(body.lines) - 1
	highlight(m, "q", 0, 0, last, len(body.lines[last].Text))
	copy, ok := m.selectedText(*m.sel)
	if !ok || !strings.Contains(copy, "AB") || strings.ContainsAny(copy, "⟐"+override) {
		t.Fatalf("table selection %q", copy)
	}
	press(m, 'q', tea.ModAlt)
	if want := "> Key\tValue\n> id\tAB\n\n"; m.Draft() != want {
		t.Fatalf("rendered table Quote %q, want %q", m.Draft(), want)
	}
}

func TestFormatQuickReplyPreservesActionBytes(t *testing.T) {
	const answer = "ship" + override + "now"
	const question = "@human Decide\n```choices\nChoose" + override + "one\n- " + answer + "\n```"
	for _, width := range []int{40, 120} {
		for _, yourCall := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/your-call=%t", width, yourCall), func(t *testing.T) {
				m, sends := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: width, Height: 25})
				m.Update(IncomingMsg{Message: Message{ID: "q1", Account: "peer", Nick: "peer", Channel: "#space", Text: question}})
				if yourCall {
					m.openYourCall()
					if !m.yourCallDetailShown() {
						press(m, tea.KeyEnter, 0)
					}
				}
				formatFrame(t, m, "Choose⟐one")
				x, y := screenCell(t, m, "ship⟐now")
				mark := x + m.widthMethod.StringWidth("ship")
				assertFormatHover(t, m, mark, y, "U+202E")
				runCmd(click(m, mark, y))
				if m.Draft() != "" || len(*sends) != 0 {
					t.Fatalf("marker changed draft %q or sent %+v", m.Draft(), *sends)
				}
				runCmd(click(m, x, y))
				if len(*sends) != 1 || (*sends)[0].Text != answer || (*sends)[0].ReplyTo != "q1" {
					t.Fatalf("answer lost its bytes or reply target: %+v", *sends)
				}
				formatFrame(t, m, "ship⟐now")
			})
		}
	}
}

func TestFormatReplySnippetAndSourceKeepJoiners(t *testing.T) {
	m, _ := readyModel()
	const joined = "👩\u200d💻 می\u200cخواهم \u200fمرحبا"
	m.Update(IncomingMsg{Message: Message{ID: "p1", Account: "peer", Nick: "peer", Channel: "#space", Text: "parent" + override + " " + joined}})
	m.Update(IncomingMsg{Message: Message{ID: "r1", Account: "peer", Nick: "peer", Channel: "#space", Text: "reply", ReplyTo: "p1"}})
	formatFrame(t, m, "↳ peer: parent⟐ "+joined)
	press(m, 's', tea.ModCtrl)
	formatFrame(t, m, "parent⟐ "+joined)
}

func TestFormatCodeCopyKeepsOriginalBytes(t *testing.T) {
	const code = "left" + override + "\u2067right"
	m := quoteModel(t, "```te"+override+"xt\n"+code+"\n```")
	var copied string
	m.opts.Clipboard = "auto"
	m.opts.Copy = func(text string) tea.Cmd { copied = text; return nil }
	formatFrame(t, m, "left⟐⟐right")
	x, y := screenCell(t, m, "⟐xt")
	assertFormatHover(t, m, x, y, "U+202E")
	m.pick("server:q")
	press(m, 'c', tea.ModAlt)
	if want := code + "\n"; copied != want {
		t.Fatalf("code copy %q, want %q", copied, want)
	}
}

func TestFormatMarkerAlongsideAnAttachment(t *testing.T) {
	m, _ := previewModel(t)
	msg := attachmentMessage("7bd9c40f-cfbd-4b90-aec6-538014c4108d", "left"+override+"right [Image #1]", "flow.png")
	m.Update(IncomingMsg{Message: msg})
	formatFrame(t, m, "left⟐right")
	x, y := screenCell(t, m, "⟐right")
	assertFormatHover(t, m, x, y, "U+202E")
}
