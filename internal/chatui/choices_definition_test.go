package chatui

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
)

// A link definition written after the question's fence still belongs to the
// message: it opens the link above, or it stays visible as typed.
func TestDefinitionAfterAQuestionKeepsItsLink(t *testing.T) {
	const question = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n"
	const definition = "[docs]: https://example.org\n"
	for _, tc := range []struct{ name, text string }{
		{"definition before the question", definition + "\n" + question},
		{"definition after the question", question + "\n" + definition},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := readyModel()
			m.opts.LinkActions = true
			m.Update(IncomingMsg{Message: Message{ID: "question", Nick: "writer", Text: tc.text}})
			view(m)
			linked, shown := false, false
			var all []string
			for _, row := range m.lastTranscript {
				line := ""
				for _, r := range row.runs {
					line += r.Text
					linked = linked || strings.Contains(r.Text, "docs") && r.Act.Kind == actLink
				}
				shown = shown || strings.Contains(line, "https://example.org")
				all = append(all, line)
			}
			if !linked && !shown {
				t.Fatalf("the address is lost:\n%s", strings.Join(all, "\n"))
			}
		})
	}
}

func TestDefinitionAfterAQuestionOpensAndAnswers(t *testing.T) {
	m, sends := readyModel()
	m.opts.LinkActions = true
	var opened []string
	m.opts.OpenLink = func(url string) tea.Cmd { opened = append(opened, url); return nil }
	const text = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n[docs]: https://example.org"
	m.Update(IncomingMsg{Message: Message{ID: "question", Nick: "writer", Text: text}})
	body := view(m)
	if !strings.Contains(body, "See docs first.") || strings.Contains(body, "https://example.org") {
		t.Fatalf("admitted definition should be hidden and its link rendered:\n%s", body)
	}
	x, y := screenCell(t, m, "docs")
	runCmd(click(m, x, y))
	if !slices.Equal(opened, []string{"https://example.org"}) {
		t.Fatalf("clicked link opened %q", opened)
	}
	clickChip(t, m, "Yes")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].ReplyTo != "question" || (*sends)[0].Text != "Yes" {
		t.Fatalf("answer: %+v", *sends)
	}
}

func TestDefinitionAfterAQuestionRefusedRemainsVisible(t *testing.T) {
	m, _ := readyModel()
	m.opts.LinkActions = true
	const definition = "[docs]: javascript:alert(1)"
	const text = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n" + definition
	m.Update(IncomingMsg{Message: Message{ID: "question", Nick: "writer", Text: text}})
	body := view(m)
	if !strings.Contains(body, definition) {
		t.Fatalf("refused definition disappeared:\n%s", body)
	}
	if _, ok := m.messageChoices(&m.messages[0]); ok {
		t.Fatal("question followed by a visible definition was recognized")
	}
}

func TestDefinitionAfterAQuestionYourCallContext(t *testing.T) {
	m, _ := yourCallModel(t)
	m.opts.LinkActions = true
	m.opts.Mermaid = &fakeDiagrams{rows: 2}
	text := "@human See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n[docs]: https://example.org"
	arriveIn(m, "#space", "question", "writer", "writer", text, t0)
	m.openYourCall()
	body := view(m)
	if !strings.Contains(body, "See docs first.") || strings.Contains(body, "https://example.org") {
		t.Fatalf("question context lost its link or definition:\n%s", body)
	}
	screenCell(t, m, "Yes")
}

func TestDefinitionAfterAQuestionQuote(t *testing.T) {
	const text = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n[docs]: https://example.org"
	got, notice := quoteRows(t, text, "See", "first.")
	if got != "> See [docs] first.\n\n" {
		t.Fatalf("quote = %q, notice %q", got, notice)
	}
}

func TestDefinitionAfterAQuestionPartialQuote(t *testing.T) {
	m, _, _ := filterModel(t)
	m.opts.LinkActions = true
	const text = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n[docs]: https://example.org"
	arrive(m, "q", "mq", "qa", text)
	view(m)
	highlightText(t, m, "q", 0, "docs")
	m.quoteSelection()
	if m.Draft() != "> [docs]\n\n" {
		t.Fatalf("quote = %q, notice %q", m.Draft(), m.notice)
	}
}

func TestDefinitionAfterAQuestionLocalAdmission(t *testing.T) {
	m, _ := readyModel()
	t.Cleanup(m.CloseLinks)
	m.opts.Navigation = &filelink.Navigator{
		Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"},
		Probe: func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				out[target] = nil
			}
			return out
		},
	}
	const definition = "[docs]: docs.md"
	const text = "See [docs] first.\n\n```choices\nRetry?\n- Yes\n- No\n```\n\n" + definition
	m.Update(IncomingMsg{Message: Message{ID: "question", Nick: "writer", Text: text}})
	if rendered := view(m); !strings.Contains(rendered, definition) {
		t.Fatalf("unadmitted definition disappeared:\n%s", rendered)
	}
	if _, ok := m.messageChoices(&m.messages[0]); ok {
		t.Fatal("premature question recognition")
	}
	if cmd := m.settleFileLinks(); cmd != nil {
		m.receiveFileLinks(cmd().(linkAdmissionMsg))
	} else {
		t.Fatal("no file admission")
	}
	if rendered := view(m); !strings.Contains(rendered, "See docs first.") || strings.Contains(rendered, definition) {
		t.Fatalf("admitted definition did not become a question link:\n%s", rendered)
	}
	if _, ok := m.messageChoices(&m.messages[0]); !ok {
		t.Fatal("question was not recognized after admission")
	}
}

func TestDefinitionAfterAQuestionPictureInSourceChannel(t *testing.T) {
	m, _, _ := postedPictureModel(t)
	m.opts.Account = "mother"
	m.opts.LinkActions = true
	locator := pictureLocator
	locator.Channel = pictureHere
	pub := picturePublication()
	pub.Channel, pub.ChannelID = "#space", pictureHere
	m.Update(IncomingMsg{Message: pub})
	text := "@human See ![plan][drawing]\n\n```choices\nReady?\n- Yes\n- No\n```\n\n[drawing]: " + locator.String()
	arriveIn(m, "#space", pictureRef, "other", "writer", text, t0)
	want := []string{"#space/" + pictureRef}
	if ids := openRowIDs(m); !slices.Equal(ids, want) {
		t.Fatalf("source channel question: %v", ids)
	}
	m.switchTo(pictureChannel)
	m.Update(MembershipMsg{Channel: pictureChannel, State: "archived"})
	if ids := openRowIDs(m); !slices.Equal(ids, want) {
		t.Fatalf("question lost while visiting archived channel: %v", ids)
	}
	ref, _ := shareRefOf(pictureRef)
	q, ok := m.views["#space"].namedMessage(ref)
	if !ok || m.messageSummary(&q) != "Ready?" {
		t.Fatalf("question summary changed while visiting archived channel: %+v", q)
	}
	m.Update(MembershipMsg{Channel: "#space", State: "left"})
	if ids := openRowIDs(m); len(ids) != 0 {
		t.Fatalf("question survived source membership loss: %v", ids)
	}
}
