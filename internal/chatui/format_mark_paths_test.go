package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
)

func TestFormatAwayReasonThroughParticipantCard(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := presenceModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 35})
			m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "opus", Account: "mopus", Away: true, AwayReason: "tea\u200bbreak"}}})
			m.openCard("opus", "mopus")
			frame := view(m)
			if strings.Contains(frame, "tea\u200bbreak") {
				t.Fatalf("U+200B still in rendered participant card")
			}
			x, y := screenCell(t, m, "tea⟐break")
			assertFormatHover(t, m, x+3, y, "U+200B")
		})
	}
}

func TestFormatPartialQuoteOfPictureCaption(t *testing.T) {
	m, _ := previewModel(t)
	t.Cleanup(m.CloseLinks)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	msg := Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5c", Channel: "#space", Account: "mother", Nick: "mother", Text: "here ![A\u2066B](x.png) ends"}
	m.Update(IncomingMsg{Message: msg})
	m.receiveFileLinks(linkAdmissionMsg{key: linkCacheKey{m.name, messageKey(msg), msg.Text}, view: m.channelView, epoch: m.linkEpoch, destinations: []string{"x.png"}, admissions: filelink.Admissions{"x.png": filelink.Target{Mode: "vm", Space: "trial", Root: "/p", Path: "/p/x.png"}}})
	x, y := screenCell(t, m, "▣ A⟐B")
	end, _ := screenCell(t, m, " ends")
	m.opts.Clipboard = "auto"
	m.copyOnSelect = true
	var copied string
	m.opts.Copy = func(s string) tea.Cmd { copied = s; return nil }
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseMotionMsg{X: end - 1, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: end - 1, Y: y, Button: tea.MouseLeft})
	if copied != "▣ AB [Show]" {
		t.Errorf("copied %q", copied)
	}
	press(m, 'q', tea.ModAlt)
	if m.Draft() != "> ![AB](x.png)\n\n" {
		t.Errorf("partial Quote %q notice %q", m.Draft(), m.notice)
	}
}

func TestFormatYourCallContextWrapsAfterMarking(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			for n := 15; n <= 70; n++ {
				m, _ := yourCallModel(t)
				m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
				msg := "@human " + strings.Repeat("a", n) + "\u2066X\u2069Ω\n```choices\nProceed?\n- Yes\n- No\n```"
				arriveIn(m, "#space", "q", "sol", "sol", msg, t0)
				m.openYourCall()
				if !m.yourCallDetailShown() {
					press(m, tea.KeyEnter, 0)
				}
				frame := view(m)
				if !strings.Contains(frame, "Ω") {
					t.Fatalf("context last letter vanished, width=%d, prefix=%d:\n%s", width, n, frame)
				}
			}
		})
	}
}

func TestFormatChannelPickerTopic(t *testing.T) {
	for _, w := range []int{40, 120} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m, _, _ := channelModel(t)
			m.Update(tea.WindowSizeMsg{Width: w, Height: 24})
			m.Update(TopicMsg{Channel: "#build", Text: "A⟐\u200bB"})
			press(m, 'g', tea.ModCtrl)
			out := view(m)
			if strings.Contains(out, "\u200b") {
				t.Fatalf("Ctrl+G printed the raw U+200B:\n%s", out)
			}
			x, y := screenCell(t, m, "A⟐⟐B")
			x++
			move(m, x, y)
			if strings.Contains(view(m), "Hidden format character") {
				t.Fatal("literal diamond got a format hint")
			}
			x += m.widthMethod.StringWidth("⟐")
			assertFormatHover(t, m, x, y, "U+200B")
			click(m, x, y)
			if m.name != "#space" || m.overlay == nil {
				t.Fatal("clicking the format mark switched channels")
			}
		})
	}
}

func TestFormatGeneratedOnlyQuote(t *testing.T) {
	for _, body := range []string{"⟐⟐", "\u2066\u2069"} {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			m := quoteModel(t, body)
			m.opts.Clipboard, m.copyOnSelect = "auto", true
			var copied string
			m.opts.Copy = func(text string) tea.Cmd { copied = text; return nil }
			x, y := screenCell(t, m, "⟐⟐")
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			end := x + m.widthMethod.StringWidth("⟐")
			m.Update(tea.MouseMotionMsg{X: end, Y: y, Button: tea.MouseLeft})
			m.Update(tea.MouseReleaseMsg{X: end, Y: y, Button: tea.MouseLeft})
			if m.sel == nil {
				t.Fatal("no mouse selection")
			}
			_, first, lo, _, last, hi, ok := m.ordered(*m.sel)
			if !ok || first != 0 || lo != 0 || last != 0 || hi != len("⟐⟐") {
				t.Fatalf("selection is %d:%d..%d:%d", first, lo, last, hi)
			}
			wantCopy := ""
			if body == "⟐⟐" {
				wantCopy = body
			}
			if copied != wantCopy {
				t.Fatalf("drag copied %q, want %q", copied, wantCopy)
			}
			press(m, 'q', tea.ModAlt)
			if want := "> " + body + "\n\n"; m.Draft() != want {
				t.Fatalf("whole message draft=%q, want %q; notice=%q", m.Draft(), want, m.notice)
			}
		})
	}
}
