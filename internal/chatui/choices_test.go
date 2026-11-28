package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
				return col + 1, m.layout.bodyTop + i - m.scroll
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
	click(m, x, y)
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

func TestChoiceClickPreparesAnInertReplyUntilEditing(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Nightly")
	if m.Draft() != "Nightly" || m.replyTo != "q1" || !m.prepared || len(*sends) != 0 {
		t.Fatalf("prepared draft %q reply %q prepared %v sends %v", m.Draft(), m.replyTo, m.prepared, *sends)
	}
	if !strings.Contains(view(m), "prepared: Tab or type to edit") {
		t.Fatalf("the strip names the prepared state:\n%s", view(m))
	}
	// Two ordinary Enters and a repeat do nothing.
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	if len(*sends) != 0 || m.Draft() != "Nightly" {
		t.Fatalf("Enter on a prepared reply sent: %v %q", *sends, m.Draft())
	}
	press(m, tea.KeyTab, 0)
	if m.prepared || m.Draft() != "Nightly" {
		t.Fatalf("Tab enters editing without changing the draft: %q", m.Draft())
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "Nightly" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("one threaded send after editing: %+v", *sends)
	}
	m.Update(DeliveryMsg{ID: (*sends)[0].ID, MessageID: "a1", State: Confirmed})
	if m.Draft() != "" || m.literalDraft() || m.prepared || m.replyTo != "" {
		t.Fatalf("a confirmed send clears the prepared state: %q literal=%v", m.Draft(), m.literalDraft())
	}
}

func TestTypedTextEntersEditingAndIsKept(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Nightly")
	m.Update(tea.KeyPressMsg(tea.Key{Code: ',', Text: ","}))
	if m.prepared || m.Draft() != "Nightly," {
		t.Fatalf("typed text enters editing and is kept: %q", m.Draft())
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "Nightly," || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("send: %+v", *sends)
	}
}

func TestKeyboardChoicesAndWriteAReply(t *testing.T) {
	m, sends := questionModel(t)
	press(m, tea.KeyUp, tea.ModAlt)
	labels := []string{}
	for _, a := range m.messageActions() {
		labels = append(labels, a.label)
	}
	if got := strings.Join(labels, "|"); !strings.HasPrefix(got, "› Signed build|› Nightly|› /part|› Write a reply|↩ Reply") {
		t.Fatalf("footer actions: %s", got)
	}
	press(m, tea.KeyRight, 0)
	press(m, tea.KeyEnter, 0)
	if m.Draft() != "Nightly" || !m.prepared || m.replyTo != "q1" {
		t.Fatalf("keyboard choice: %q", m.Draft())
	}
	press(m, tea.KeyEscape, 0)
	if m.Draft() != "" || m.prepared || m.replyTo != "" || m.literalDraft() {
		t.Fatal("Esc discards the untouched prepared reply")
	}
	clickChip(t, m, "Write a reply")
	if m.Draft() != "" || !m.prepared || m.replyTo != "q1" || !m.literalDraft() {
		t.Fatalf("Write a reply starts an empty literal reply: %q", m.Draft())
	}
	for _, r := range "/part" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("a literal reply is a message, never a command: %+v", *sends)
	}
}

// An option such as /part stays text through edits that empty the draft,
// command suggestions and channel switches; Enter after switching back stays
// inert until the person edits again.
func TestLiteralChoiceSurvivesEditsAndSwitches(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "q1", Channel: "#space", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "/part")
	if m.Draft() != "/part" || m.suggest != nil {
		t.Fatalf("prepared /part: %q suggest=%v", m.Draft(), m.suggest)
	}
	// Leave and come back: still prepared, Enter (also the one that may have
	// selected the channel) sends nothing.
	alt(m, '2')
	alt(m, '1')
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends)+len(*actions) != 0 || !m.prepared {
		t.Fatalf("returning keeps Enter inert: sends %v actions %v", *sends, *actions)
	}
	// Delete the whole label and type the command again.
	press(m, tea.KeyTab, 0)
	for range "/part" {
		press(m, tea.KeyBackspace, 0)
	}
	if m.Draft() != "" || !m.literalDraft() {
		t.Fatalf("emptying keeps the reply literal: %q %v", m.Draft(), m.literalDraft())
	}
	for _, r := range "/pa" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	if m.suggest != nil {
		t.Fatal("a literal reply offers no command suggestions")
	}
	for _, r := range "rt" {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 0 || len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("literal /part is a reply: sends %+v actions %+v", *sends, *actions)
	}
}

func TestChoiceKeepsAnExistingDraftAndReply(t *testing.T) {
	m, sends := questionModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "other", Account: "agy", Nick: "agy", Text: "FYI"}})
	paste(m, "half written")
	clickChip(t, m, "Nightly")
	if m.Draft() != "half written" || m.replyTo != "" || m.prepared || !strings.Contains(m.notice, "already has a draft") {
		t.Fatalf("existing draft kept: %q reply %q notice %q", m.Draft(), m.replyTo, m.notice)
	}
	_ = m.SetDraft("")
	m.replyTo = "other" // replying to the FYI
	clickChip(t, m, "Nightly")
	if m.replyTo != "other" || m.Draft() != "" || m.prepared {
		t.Fatalf("a different reply target is kept: %q %q", m.replyTo, m.Draft())
	}
	if len(*sends) != 0 {
		t.Fatal("nothing is sent")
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
	clickChip(t, m, "Nightly")
	press(m, tea.KeyTab, 0)
	for range "Nightly" {
		press(m, tea.KeyBackspace, 0)
	}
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

// A choice that conflicts with an unfinished draft keeps the draft and the
// focus on the choice: Enter twice sends nothing.
func TestConflictingChoiceNeverSendsTheDraft(t *testing.T) {
	m, sends := questionModel(t)
	paste(m, "private unfinished text")
	press(m, tea.KeyUp, tea.ModAlt)
	press(m, tea.KeyRight, 0) // Nightly
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || m.Draft() != "private unfinished text" || m.replyTo != "" || m.prepared {
		t.Fatalf("conflict: sends %v draft %q reply %q", *sends, m.Draft(), m.replyTo)
	}
}

// A paste is a deliberate edit: Enter then sends, and Esc no longer erases.
func TestPasteEntersEditing(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Nightly")
	paste(m, ", on Linux")
	if m.prepared || m.Draft() != "Nightly, on Linux" {
		t.Fatalf("paste: prepared=%v %q", m.prepared, m.Draft())
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "Nightly, on Linux" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("send after paste: %+v", *sends)
	}
}

func TestOversizedChoiceKeepsTheComposer(t *testing.T) {
	m, _ := readyModel()
	m.editor.limit = 4
	m.Update(IncomingMsg{Message: Message{ID: "q1", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "Nightly")
	if m.Draft() != "" || m.replyTo != "" || m.prepared || m.literalDraft() || !strings.Contains(m.notice, "limit") {
		t.Fatalf("oversized: %q reply %q prepared %v notice %q", m.Draft(), m.replyTo, m.prepared, m.notice)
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

// Esc after a refused second choice releases the hold and keeps the first
// prepared reply, still inert; a second Esc discards it.
func TestEscAfterARefusedSecondChoiceKeepsTheFirst(t *testing.T) {
	m, sends := questionModel(t)
	clickChip(t, m, "Nightly")
	clickChip(t, m, "Signed build")
	if !m.held || m.Draft() != "Nightly" {
		t.Fatalf("second choice refused: held %v %q", m.held, m.Draft())
	}
	press(m, tea.KeyEscape, 0)
	if m.held || !m.prepared || m.Draft() != "Nightly" || m.replyTo != "q1" {
		t.Fatalf("Esc releases the hold only: held %v prepared %v %q %q", m.held, m.prepared, m.Draft(), m.replyTo)
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 {
		t.Fatal("the kept prepared reply is still inert")
	}
	press(m, tea.KeyEscape, 0)
	if m.prepared || m.Draft() != "" || m.replyTo != "" {
		t.Fatal("a second Esc discards it")
	}
}

// Reply on the question a literal reply answers keeps it literal.
func TestReplyToTheSameQuestionKeepsTheReplyLiteral(t *testing.T) {
	m, sends, actions := channelModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "q1", Channel: "#space", Account: "sol", Nick: "sol", Text: nightlyQuestion}})
	clickChip(t, m, "/part")
	press(m, tea.KeyTab, 0)
	press(m, tea.KeyUp, tea.ModAlt)
	press(m, 'r', tea.ModCtrl)
	press(m, tea.KeyEnter, 0)
	if len(*actions) != 0 || len(*sends) != 1 || (*sends)[0].Text != "/part" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("still a reply: sends %+v actions %+v", *sends, *actions)
	}
}

// A clicked choice refused by an unfinished draft holds Enter until the
// person returns to the draft; Esc releases without discarding it.
func TestClickedConflictHoldsEnter(t *testing.T) {
	m, sends := questionModel(t)
	paste(m, "my unfinished draft")
	clickChip(t, m, "Nightly")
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
	clickChip(t, m2, "Nightly")
	m2.Update(tea.KeyPressMsg(tea.Key{Code: '!', Text: "!"}))
	if m2.held || m2.Draft() != "draft!" || len(*sends2) != 0 {
		t.Fatalf("typing returns to the draft: %q", m2.Draft())
	}
}

// A successful Quote edits the prepared reply: Esc no longer discards it.
func TestQuoteIntoAPreparedReplyIsAnEdit(t *testing.T) {
	m := quoteModel(t, nightlyQuestion)
	m.opts.Clipboard, m.copyOnSelect = "off", false
	clickChip(t, m, "Nightly")
	highlightText(t, m, "q", 0, "nightly")
	press(m, 'q', tea.ModAlt)
	if m.prepared || !strings.Contains(m.Draft(), "> nightly") {
		t.Fatalf("quote edits the reply: prepared %v %q", m.prepared, m.Draft())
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
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyTab, 0)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Text != "Signed build" || (*sends)[0].ReplyTo != "q1" {
		t.Fatalf("narrow: %+v", *sends)
	}
}

// While Enter is held, the footer says what works instead of "Enter send".
func TestHeldEnterFooterSaysWhatWorks(t *testing.T) {
	m, _ := questionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	clickChip(t, m, "Nightly")
	press(m, tea.KeyEnter, 0) // clears the notice; Enter does nothing
	if out := view(m); strings.Contains(out, "Enter send") || !strings.Contains(out, "Tab edits, then Enter · Esc discards") {
		t.Fatalf("prepared footer:\n%s", out)
	}
	m2, _ := questionModel(t)
	m2.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	paste(m2, "draft")
	clickChip(t, m2, "Nightly")
	press(m2, tea.KeyEnter, 0)
	if out := view(m2); strings.Contains(out, "Enter send") || !strings.Contains(out, "Tab edits, then Enter · Esc keeps it") {
		t.Fatalf("held footer:\n%s", out)
	}
}

// A refused second choice over a prepared reply: Esc keeps it, and the
// footer says so.
func TestRefusedSecondChoiceFooterSaysEscKeeps(t *testing.T) {
	m, _ := questionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	clickChip(t, m, "Nightly")
	clickChip(t, m, "Signed build")
	press(m, tea.KeyEnter, 0)
	if out := view(m); !strings.Contains(out, "Esc keeps it") || strings.Contains(out, "Esc discards") {
		t.Fatalf("footer:\n%s", out)
	}
}

func TestHeldFooterFitsNarrowPanes(t *testing.T) {
	m, _ := questionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	clickChip(t, m, "Nightly")
	press(m, tea.KeyEnter, 0)
	if !strings.Contains(view(m), "Tab edits, then Enter · Esc discards") {
		t.Fatalf("40 columns:\n%s", view(m))
	}
}
