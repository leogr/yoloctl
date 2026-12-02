package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const nightlyQuestion = "@human The arm64 nightly failed twice. Both logs are in the release thread.\n```choices\nWhich build should I test?\n- Signed build\n- Nightly\n- /part\n```"

// chipAt finds the transcript position of the chip showing label.
func chipAt(t *testing.T, m *Model, label string) (x, y int) {
	t.Helper()
	view(m)
	for i, row := range m.lastTranscript {
		col := 0
		for _, r := range row.runs {
			if r.Act.Kind == actChoice && strings.TrimSpace(r.Text) == label {
				return m.layout.transcriptX + col + 1, m.layout.bodyTop + i - m.scroll
			}
			col += m.widthMethod.StringWidth(r.Text)
		}
	}
	t.Fatalf("no chip %q in:\n%s", label, view(m))
	return 0, 0
}

// clickChip clicks the chip showing label.
func clickChip(t *testing.T, m *Model, label string) {
	t.Helper()
	x, y := chipAt(t, m, label)
	runCmd(click(m, x, y))
}

func questionModel(t *testing.T) (*Model, *[]Outgoing) {
	t.Helper()
	m, sends := readyModel()
	m.Update(IncomingMsg{Message: Message{ID: "q1", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	return m, sends
}

func TestChoicesRenderTheContextThenPromptAndChips(t *testing.T) {
	m, _ := questionModel(t)
	out := view(m)
	for _, want := range []string{"The arm64 nightly failed twice", "Which build should I test?", " Signed build ", " Nightly ", " Write a reply "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "```") || strings.Contains(out, "- Nightly") || strings.Contains(out, "choices") {
		t.Fatalf("the fence shows as Markdown instead of choices:\n%s", out)
	}
	var copied []string
	m.opts.Copy = func(text string) tea.Cmd { copied = append(copied, text); return nil }
	press(m, tea.KeyUp, tea.ModAlt)
	press(m, 'y', tea.ModAlt)
	if len(copied) != 1 || copied[0] != nightlyQuestion {
		t.Fatalf("copy keeps the original Markdown: %q", copied)
	}
	// Source view shows the Markdown itself.
	press(m, 's', tea.ModCtrl)
	if out := view(m); !strings.Contains(out, "```choices") {
		t.Fatalf("source view:\n%s", out)
	}
	for _, row := range m.lastTranscript {
		for _, r := range row.runs {
			if r.Act.Kind == actChoice {
				t.Fatal("source view shows no chips")
			}
		}
	}
}

func TestChoiceAnswersRenderWithPrimaryDialogStyle(t *testing.T) {
	m, _ := questionModel(t)
	frame := m.View().Content
	style := spaceview.DialogButtonStyle(m.theme, true, false)
	for _, label := range []string{"Signed build", "Nightly", "/part"} {
		if !strings.Contains(frame, spaceview.StyleText(" "+label+" ", style)) {
			t.Fatalf("answer %q did not render with the primary dialog style", label)
		}
	}
}

func TestWriteReplyRendersWithNeutralSurface(t *testing.T) {
	m, _ := questionModel(t)
	style := spaceview.Style{FG: m.theme.Text, BG: m.theme.Surface}
	if !strings.Contains(m.View().Content, spaceview.StyleText(" Write a reply ", style)) {
		t.Fatal("Write a reply did not render with the neutral surface")
	}
}

func TestChoiceClickSendsAThreadedReplyImmediately(t *testing.T) {
	m, sends := questionModel(t)
	m.opts.Send = func(out Outgoing) tea.Cmd {
		return func() tea.Msg {
			*sends = append(*sends, out)
			return nil
		}
	}
	clickChip(t, m, "Nightly")
	if len(*sends) != 1 || (*sends)[0].Text != "Nightly" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("one threaded send on click: %+v", *sends)
	}
	if strings.Contains(view(m), "Tab or type to edit") {
		t.Fatal("the strip still asks to edit a prepared reply")
	}
	clickChip(t, m, "Nightly")
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	runCmd(cmd)
	if len(*sends) != 1 {
		t.Fatalf("an unresolved send was duplicated: %+v", *sends)
	}
	m.Update(DeliveryMsg{ID: (*sends)[0].ID, MessageID: "a1", State: Confirmed})
	if m.Draft() != "" || m.literalDraft() || m.replyTo != "" {
		t.Fatalf("a confirmed send clears the reply: %q literal=%v", m.Draft(), m.literalDraft())
	}
}

func TestQuestionMessageActionsOmitTheReplyChips(t *testing.T) {
	m, _ := readyModel()
	m.Update(IncomingMsg{Message: Message{
		ID: "e021742b-2cc3-4dde-bba8-abaa5a1df1dd", Account: "sol", Nick: "sol", Text: nightlyQuestion,
	}})
	press(m, tea.KeyUp, tea.ModAlt)
	var labels []string
	for _, a := range m.messageActions() {
		labels = append(labels, a.label)
	}
	if got := strings.Join(labels, "|"); !strings.HasPrefix(got, "↩ Reply|Copy|Copy reference|Thread") ||
		strings.Contains(got, "Write a reply") || strings.Contains(got, "Signed build") ||
		strings.Contains(got, "Nightly") || strings.Contains(got, "/part") {
		t.Fatalf("message actions: %s", got)
	}
	out := view(m)
	lines := strings.Split(out, "\n")
	if footer := lines[len(lines)-1]; strings.Contains(footer, "Write a reply") || strings.Contains(footer, "Nightly") {
		t.Fatalf("rendered message actions still duplicate the choices: %s", footer)
	}
}

func TestWriteReplyOpensAnEmptyLiteralComposer(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Write a reply")
	if m.Draft() != "" || m.replyTo != "q1" || !m.literalDraft() ||
		m.View().Cursor == nil || len(*sends) != 0 {
		t.Fatal("Write a reply did not open an empty reply with the cursor")
	}
	typeText(m, "/part")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("a literal reply is a message: %+v", *sends)
	}
}

// A freeform reply stays literal through channel switches and edits that empty it.
func TestLiteralChoiceSurvivesEditsAndSwitches(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "q1", Channel: "#space", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "Write a reply")
	typeText(m, "first")
	alt(m, '2')
	alt(m, '1')
	if m.Draft() != "first" || len(*sends)+len(*actions) != 0 {
		t.Fatalf("switching channels changed the reply or sent it: %q", m.Draft())
	}
	for range "first" {
		press(m, tea.KeyBackspace, 0)
	}
	if m.Draft() != "" || !m.literalDraft() {
		t.Fatalf("emptying keeps the reply literal: %q %v", m.Draft(), m.literalDraft())
	}
	typeText(m, "/pa")
	if m.suggest != nil {
		t.Fatal("a literal reply offers no command suggestions")
	}
	typeText(m, "rt")
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 0 || len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("literal /part is a reply: sends %+v actions %+v", *sends, *actions)
	}
}

func TestChoiceKeepsAnExistingDraftAndReply(t *testing.T) {
	for _, state := range []Delivery{Pending, Confirmed, Rejected, Uncertain} {
		t.Run(string(state), func(t *testing.T) {
			m, sends := questionModel(t)
			m.Update(IncomingMsg{Message: Message{ID: "other", Account: "agy", Nick: "agy", Text: "FYI"}})
			paste(m, "half written")
			m.replyTo = "other"
			m.editor.cursor = 4
			revision := m.editor.revision
			clickChip(t, m, "Nightly")
			if len(*sends) != 1 || (*sends)[0].Text != "Nightly" || (*sends)[0].ReplyTo != "q1" {
				t.Fatalf("the choice is sent directly: %+v", *sends)
			}
			checkDraft := func() {
				t.Helper()
				if m.Draft() != "half written" || m.replyTo != "other" || m.editor.cursor != 4 || m.editor.revision != revision {
					t.Fatalf("choice touched draft: text=%q reply=%q cursor=%d revision=%d", m.Draft(), m.replyTo, m.editor.cursor, m.editor.revision)
				}
			}
			checkDraft()
			m.Update(DeliveryMsg{ID: (*sends)[0].ID, State: state, MessageID: "choice"})
			checkDraft()
		})
	}
}

func TestUnconfirmedOrEditedQuestionOffersNothing(t *testing.T) {
	m, sends := readyModel()
	paste(m, nightlyQuestion)
	press(m, tea.KeyEnter, 0) // my own question, pending until the room echoes it
	if len(*sends) != 1 {
		t.Fatalf("the question was sent: %v", *sends)
	}
	chips := func() (active, inert int) {
		view(m)
		for _, row := range m.lastTranscript {
			for _, r := range row.runs {
				switch {
				case r.Act.Kind == actChoice:
					active++
				case strings.TrimSpace(r.Text) == "Nightly":
					inert++
				}
			}
		}
		return active, inert
	}
	if active, inert := chips(); active != 0 || inert != 1 {
		t.Fatalf("a pending question shows inert chips: active %d inert %d\n%s", active, inert, view(m))
	}
	m.Update(DeliveryMsg{ID: (*sends)[0].ID, MessageID: "q-own", State: Confirmed})
	if active, _ := chips(); active != 4 {
		t.Fatalf("a confirmed question's chips are active: %d", active)
	}
	m.activate(action{Kind: actChoice, Value: "Nightly", Extra: "server:gone"})
	if m.Draft() != "" || !strings.Contains(m.notice, "no longer offered") {
		t.Fatalf("a stale chip prepares nothing: %q %q", m.Draft(), m.notice)
	}
}

// An edited reply that is then cancelled is an ordinary draft again: the
// literal state belongs to the reply it was prepared for.
func TestCancelledReplyEndsTheLiteralDraft(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Write a reply")
	press(m, tea.KeyEscape, 0) // cancels the reply
	if m.replyTo != "" || m.literalDraft() {
		t.Fatalf("Esc cancelled the reply: %q literal=%v", m.replyTo, m.literalDraft())
	}
	paste(m, "/help")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || m.overlay == nil || m.overlay.kind != overlayHelp {
		t.Fatalf("/help is a command again: sends %v overlay %v", *sends, m.overlay)
	}
}

func TestPasteWritesIntoTheReplyComposer(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Write a reply")
	paste(m, "on Linux")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "on Linux" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("send after paste: %+v", *sends)
	}
}

func TestOversizedChoiceKeepsTheComposer(t *testing.T) {
	m, _ := readyModel()
	m.editor.limit = 4
	m.Update(IncomingMsg{Message: Message{ID: "q1", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "Nightly")
	if m.Draft() != "" || m.replyTo != "" || m.literalDraft() || !strings.Contains(m.notice, "limit") {
		t.Fatalf("oversized: %q reply %q notice %q", m.Draft(), m.replyTo, m.notice)
	}
}

// Quote acts on the question's shown context; copy keeps the whole message.
func TestQuoteWorksInTheQuestionContext(t *testing.T) {
	m := quoteModel(t, nightlyQuestion)
	m.opts.Clipboard, m.copyOnSelect = "off", false
	highlightText(t, m, "q", 0, "nightly")
	m.focus = focusMessages
	press(m, 'q', tea.ModAlt)
	if m.Draft() != "> nightly\n\n" || m.replyTo != "q" {
		t.Fatalf("quote in context: %q reply %q (%q)", m.Draft(), m.replyTo, m.notice)
	}
}

func TestChoicesAreParsedOncePerText(t *testing.T) {
	m, _ := questionModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "plain", Account: "sol", Nick: "sol", Text: "no question here"}})
	view(m)
	if len(m.choices) != 1 {
		t.Fatalf("only texts naming choices are parsed and kept: %d", len(m.choices))
	}
	m.choices["server:q1"] = choiceResult{text: nightlyQuestion}
	if _, ok := m.messageChoices(&m.messages[0]); ok {
		t.Fatal("a cached result is reused")
	}
}

// The cache keeps nothing for messages the channel no longer holds.
func TestChoicesCacheFollowsRetainedMessages(t *testing.T) {
	m, _ := readyModel()
	for i := range maxMessages + 100 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("q%d", i), Account: "sol", Nick: "sol", Text: fmt.Sprintf("%s\n<!-- %d -->", nightlyQuestion, i)}})
		view(m)
	}
	held := len(m.messages)
	if len(m.choices) > held+1 {
		t.Fatalf("cache %d entries for %d retained messages", len(m.choices), held)
	}
	for k := range m.choices {
		if !m.holdsKey(k) {
			t.Fatalf("cache keeps evicted %s", k)
		}
	}
}

// Evicting a question frees its recognition, also with no later question.
func TestChoicesCacheIsFreedOnEviction(t *testing.T) {
	m, _ := readyModel()
	for i := range 32 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("q%d", i), Account: "sol", Nick: "sol", Text: fmt.Sprintf("%s\n<!-- %d -->", nightlyQuestion, i)}})
	}
	view(m)
	for i := range maxMessages + 1 {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("p%d", i), Account: "sol", Nick: "sol", Text: "plain"}})
	}
	view(m)
	if len(m.choices) != 0 {
		t.Fatalf("evicted questions keep %d cached recognitions", len(m.choices))
	}
}

// Reply on the question a literal reply answers keeps it literal.
func TestReplyToTheSameQuestionKeepsTheReplyLiteral(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "q1", Channel: "#space", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "Write a reply")
	typeText(m, "/part")
	press(m, tea.KeyUp, tea.ModAlt)
	press(m, 'r', tea.ModCtrl)
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 0 || len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("still a reply: sends %+v actions %+v", *sends, *actions)
	}
}

// Write a reply with an unfinished draft holds Enter until the
// person returns to the draft; Esc releases without discarding it.
func TestClickedConflictHoldsEnter(t *testing.T) {
	m, sends := questionModel(t)
	paste(m, "my unfinished draft")
	clickChip(t, m, "Write a reply")
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || m.Draft() != "my unfinished draft" || !m.held {
		t.Fatalf("held: sends %v draft %q held %v", *sends, m.Draft(), m.held)
	}
	press(m, tea.KeyEscape, 0)
	if m.held || m.Draft() != "my unfinished draft" {
		t.Fatalf("Esc releases the hold and keeps the draft: %q", m.Draft())
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "my unfinished draft" || (*sends)[0].ReplyTo != "" {
		t.Fatalf("the person's own Enter sends their draft: %+v", *sends)
	}
	// Typing returns to it as well.
	m2, sends2 := questionModel(t)
	paste(m2, "draft")
	clickChip(t, m2, "Write a reply")
	m2.Update(tea.KeyPressMsg(tea.Key{Code: '!', Text: "!"}))
	if m2.held || m2.Draft() != "draft!" || len(*sends2) != 0 {
		t.Fatalf("typing returns to the draft: %q", m2.Draft())
	}
}

// Quote can add to a typed reply opened by Write a reply.
func TestQuoteIntoAFreeformReply(t *testing.T) {
	m := quoteModel(t, nightlyQuestion)
	m.opts.Clipboard, m.copyOnSelect = "off", false
	clickChip(t, m, "Write a reply")
	typeText(m, "Nightly")
	highlightText(t, m, "q", 0, "nightly")
	press(m, 'q', tea.ModAlt)
	if !strings.Contains(m.Draft(), "> nightly") {
		t.Fatalf("quote edits the reply: %q", m.Draft())
	}
	press(m, tea.KeyEscape, 0)
	if !strings.Contains(m.Draft(), "Nightly") || !strings.Contains(m.Draft(), "> nightly") {
		t.Fatalf("Esc keeps the edited reply: %q", m.Draft())
	}
}

func TestChoicesAtNarrowWidthWrapAndStillWork(t *testing.T) {
	m, sends := questionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	clickChip(t, m, "Signed build")
	if len(*sends) != 1 || (*sends)[0].Text != "Signed build" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("narrow: %+v", *sends)
	}
}

// While Enter is held, the footer says what works instead of "Enter send".
func TestHeldEnterFooterSaysWhatWorks(t *testing.T) {
	m2, _ := questionModel(t)
	m2.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	paste(m2, "draft")
	clickChip(t, m2, "Write a reply")
	press(m2, tea.KeyEnter, 0)
	if out := view(m2); strings.Contains(out, "Enter send") || !strings.Contains(out, "Tab edits, then Enter · Esc keeps it") {
		t.Fatalf("held footer:\n%s", out)
	}
}
