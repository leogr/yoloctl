package chatui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatQuotedFenceWithAdjacentCommand(t *testing.T) {
	m, _ := readyModel()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	const code = "box start yolo-dev --space yolospace --no-attach"
	const pinned = "yoloctl " + code
	text := "> ```yoloctl\n> " + code + "\n> ```\n\n```yoloctl\n" + code + "\n```"
	wantOpener := strings.LastIndex(text, "```yoloctl")
	var admissions, chips int
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		admissions++
		if f.At != wantOpener {
			t.Errorf("command came from source offset %d, want %d", f.At, wantOpener)
		}
		return markdownview.CommandCard{
			Line: pinned, Label: "Run box",
			Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: pinned},
		}, true
	}
	var copies []string
	m.opts.Copy = func(text string) tea.Cmd { copies = append(copies, text); return nil }
	m.Update(IncomingMsg{Message: Message{ID: "quoted-fence", Text: text}})
	frame := view(m)
	if strings.Contains(frame, "```") || !strings.Contains(frame, code) {
		t.Errorf("quoted fence did not render as code:\n%s", frame)
	}
	for _, row := range m.lastTranscript {
		if row.key != "server:quoted-fence" {
			continue
		}
		for _, r := range row.runs {
			switch r.Act.Kind {
			case actCopyCode:
				runCmd(m.copyCode(r.Act.Value))
			case markdownview.IntentRun:
				chips++
			}
		}
	}
	if admissions == 0 || chips != 1 || !slices.Equal(copies, []string{code + "\n", pinned}) {
		t.Errorf("command admissions %d, chips %d, copied %q", admissions, chips, copies)
	}
	m.pick("server:quoted-fence")
	runCmd(press(m, 'c', tea.ModAlt))
	if !slices.Equal(copies, []string{code + "\n", pinned, code + "\n"}) {
		t.Fatalf("Copy Code menu did not pick the quoted block: %q", copies)
	}
}

func TestChatQuotedChoicesExampleBeforeRealQuestion(t *testing.T) {
	m, _ := readyModel()
	const example = "> ```choices\n> Example question?\n> - Example answer\n> ```"
	text := example + "\n\n```choices\nReal question?\n- Real answer\n```"
	m.Update(IncomingMsg{Message: Message{ID: "quoted-choices", Text: text}})
	frame := view(m)
	if strings.Contains(frame, "```") || !strings.Contains(frame, "Example question?") {
		t.Errorf("quoted example did not render as code:\n%s", frame)
	}
	var choices []string
	for _, row := range m.lastTranscript {
		for _, r := range row.runs {
			if r.Act.Kind == actChoice && r.Act.Value != "" {
				choices = append(choices, r.Act.Value)
			}
		}
	}
	if !slices.Equal(choices, []string{"Real answer"}) {
		t.Fatalf("choice buttons = %q", choices)
	}
}

func TestChatQuotedOutcomeBeforeRealOutcome(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "example", "sol", "sol", question("human", "Example?"), t0)
	arriveIn(m, "#space", "real", "sol", "sol", question("human", "Real?"), t0)
	text := "> ```choices:done\n> " + refFor("example") + "\n> Example closure\n> ```\n\n" +
		closeMarkText("done", refFor("real"))
	arriveIn(m, "#space", "outcome", "sol", "sol", text, t0)
	frame := view(m)
	if !strings.Contains(frame, "Example closure") || !strings.Contains(frame, "✓ Done · Real?") ||
		!slices.Equal(rowIDs(m), []string{"#space/example"}) {
		t.Fatalf("quoted outcome affected the wrong question:\n%s\nrows %v", frame, rowIDs(m))
	}
}

func TestChatQuoteOfRenderedQuotedTableUsesCells(t *testing.T) {
	m := quoteModel(t, "> | First | Second |\n> | --- | --- |\n> | one | `two` |")
	i := m.indexOf("server:q")
	line := m.body(&m.messages[i], 80).lines[2]
	highlight(m, "q", 2, 0, 2, len(line.Text))
	runCmd(m.quoteSelection())
	if m.Draft() != "> one\ttwo\n\n" || m.replyTo != "q" {
		t.Fatalf("quoted table draft %q, reply %q", m.Draft(), m.replyTo)
	}
}

func TestChatDrawsVisibleMermaidAfterQuotedExample(t *testing.T) {
	m := diagramChat(t, &fakeDiagrams{}, 80, 24)
	quoted := "> " + strings.ReplaceAll(chatFence(1), "\n", "\n> ")
	arriveText(m, "both", quoted+"\n"+strings.Repeat("ordinary line\n", 50)+chatFence(2))
	body := m.body(&m.messages[m.indexOf("server:both")], 70)
	settle(t, m, nil)
	drawings, _ := shownDiagrams(m)
	if !slices.Equal(drawings, []string{"drawn n2"}) {
		t.Errorf("visible drawings = %q", drawings)
	}
	for i, line := range body.lines {
		if line.Quote && body.fenceAt[i] >= 0 {
			t.Errorf("quoted line %q maps to live diagram %d", line.Text, body.fenceAt[i])
		}
	}
}

func TestChatCopyQuotedCodeInBothViews(t *testing.T) {
	m, _ := readyModel()
	const first = "first\n"
	text := closeMarkText("ack", refFor("question")) +
		"\n\n> ~~~go\n> " + first + "> ~~~\n\n~~~go\nsecond\n~~~"
	arriveText(m, "copy", text)
	var copied string
	m.opts.Copy = func(text string) tea.Cmd { copied = text; return nil }
	m.pick("server:copy")
	for _, mode := range []string{"rendered", "source"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "source" {
				m.toggleSource()
			}
			copied = ""
			runCmd(press(m, 'c', tea.ModAlt))
			if copied != first {
				t.Fatalf("Alt+C copied %q, want %q", copied, first)
			}
		})
	}
}
