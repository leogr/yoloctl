package chatui

import (
	"crypto/sha256"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// actChoice answers a quick-reply question (value: the chosen
// label, "" for Write a reply; extra: the message key).
const actChoice actionKind = 17
const choiceActionPrefix = "choice:"

// writeReplyLabel is the chip that opens an empty reply.
const writeReplyLabel = "Write a reply"

// lineChoices numbers the question's rows after its body lines.
const lineChoices = 1 << 12

type choiceAnswerKey struct {
	room, account string
	question      questionKey
}

type choiceAnswer struct {
	textHash [sha256.Size]byte
	at       time.Time
}

func (a choiceAnswer) matches(label string) bool {
	return a.textHash == sha256.Sum256([]byte(label))
}

func (m *Model) choiceAnswer(question questionKey) (choiceAnswer, bool) {
	answer, ok := m.choiceAnswers[choiceAnswerKey{m.opts.RoomID, m.opts.Account, question}]
	return answer, ok
}

// observeAnswer records a confirmed reply from the authenticated account.
// The same record also closes the question in Your call.
func (m *Model) observeAnswer(msg Message) {
	if m.opts.Account == "" || msg.Account != m.opts.Account || !confirmedMessage(msg) {
		return
	}
	if msg.RoomID != "" && m.opts.RoomID != "" && msg.RoomID != m.opts.RoomID {
		return
	}
	m.recordAnswer(msg, m.opts.Account, m.opts.RoomID)
}

// recordAnswer also accepts a confirmed receipt for this client's own send.
// It retains a fingerprint of the answer after the display evicts its rows.
func (m *Model) recordAnswer(msg Message, account, room string) {
	if msg.ID == "" || !confirmedMessage(msg) {
		return
	}
	sameScope := account != "" && account == m.opts.Account && room == m.opts.RoomID
	v := m.channelView
	if marks := v.messageOutcomes(&msg); len(marks) > 0 {
		if sameScope && (msg.Account == "" || msg.Account == account) {
			for _, mark := range marks {
				if q, loaded := v.namedMessage(mark.Ref); loaded && m.canCloseQuestion(v, m.name, q, &msg, account) {
					m.noteClose(questionKey{m.name, q.ID}, witnessedClose(&msg, mark), v.messages)
				}
			}
		}
		return // a close mark answers nothing, whatever it replies to
	}
	if msg.ReplyTo == "" {
		return
	}
	if sameScope {
		m.noteOwnReply(questionKey{m.name, msg.ReplyTo}, msg)
	}
	key := choiceAnswerKey{room, account, questionKey{m.name, msg.ReplyTo}}
	if old, exists := m.choiceAnswers[key]; exists && !msg.Time.Before(old.at) {
		return
	}
	if m.choiceAnswers == nil {
		m.choiceAnswers = map[choiceAnswerKey]choiceAnswer{}
	}
	m.choiceAnswers[key] = choiceAnswer{sha256.Sum256([]byte(msg.Text)), msg.Time}
}

// choiceResult is one cached recognition, absence included, for the text
// it was made from.
type choiceResult struct {
	text, admission string
	c               markdownview.Choices
	ok              bool
}

// messageChoices is msg's quick-reply question in the shown channel.
func (m *Model) messageChoices(msg *Message) (markdownview.Choices, bool) {
	return m.messageChoicesFor(m.channelView, msg)
}

// messageChoices is msg's quick-reply question. A message with images or a
// file shows those instead: its text is not the question's context. A text
// is parsed once per reference admission and the result kept by message; text
// without the word "choices" is never parsed. Results for messages the
// channel no longer holds are dropped with the message (evict, release) and
// as new ones arrive, so the cache never outgrows the retained messages.
func (m *Model) messageChoicesFor(v *channelView, msg *Message) (markdownview.Choices, bool) {
	if msg.Artifact != nil || len(msg.Attachments) > 0 || !strings.Contains(msg.Text, markdownview.ChoicesInfo) {
		return markdownview.Choices{}, false
	}
	key := messageKey(*msg)
	references := strings.Contains(msg.Text, "]:")
	linkKey := linkCacheKey{v.name, key, msg.Text}
	var admission string
	pictures := false
	if references {
		pictures = msg.ID != "" && (m.canShowPicturesIn(v) || m.previewShown(msg))
		admission = m.referenceAdmission(linkKey, pictures)
	}
	if r, ok := v.choices[key]; ok && r.text == msg.Text && r.admission == admission {
		return r.c, r.ok
	}
	var links markdownview.LinkPolicy
	var images markdownview.ImagePolicy
	if references {
		links = m.linkPolicyFor(linkKey)
		images = m.imagePolicyWithLinks(msg, msg.Text, pictures, links)
	}
	c, ok := markdownview.ParseChoicesWithPolicy(msg.Text, links, images)
	if v.choices == nil {
		v.choices = map[string]choiceResult{}
	}
	v.choices[key] = choiceResult{text: msg.Text, admission: admission, c: c, ok: ok}
	held := 0
	for _, list := range v.lists() {
		held += len(list)
	}
	if len(v.choices) > held+1 {
		for k := range v.choices {
			if k != key && !v.holdsKey(k) {
				delete(v.choices, k)
			}
		}
	}
	return c, ok
}

// choiceRows draws a question below its context: the prompt, then one chip
// per label and Write a reply, wrapped to width. The rows are decorations:
// they are never selected or copied; Alt+Y copies the original Markdown.
func (m *Model) choiceRows(msg *Message, key string, c markdownview.Choices, indent []run, width int) []transcriptRow {
	t := m.theme
	line := len(m.bodyCache[key].lines) + lineChoices
	var rows []transcriptRow
	for _, prompt := range m.markedMessageRows(c.Prompt, spaceview.Style{FG: t.Text, Bold: true}, width) {
		rows = append(rows, transcriptRow{key: key, line: line + len(rows), kind: rowDecor, runs: append(slicesCloneRuns(indent), prompt...)})
	}
	confirmed := msg.ID != ""
	// A closed question no longer offers its answers: it says how it was
	// closed, where they were.
	if close := m.questionClose(m.channelView, m.name, *msg); close.id != "" && confirmed {
		runs := append(slicesCloneRuns(indent), deco("closed", spaceview.Style{FG: t.Dim}))
		if close.account != "" {
			tail := m.markedRuns(deco(" · "+oneLine(m.identify(close.nick, close.account).name), spaceview.Style{FG: t.Dim}), true)
			label := m.markedRuns(m.outcomeLabel(close.mark), true)
			runs = append(runs, deco(" · ", spaceview.Style{FG: t.Dim}))
			remaining := width - runsWidth(m.widthMethod, runs[len(indent):])
			labelRoom := remaining - runsWidth(m.widthMethod, tail)
			if labelRoom < 1 {
				tail = m.clipMarked(tail, max(remaining-1, 0))
				labelRoom = remaining - runsWidth(m.widthMethod, tail)
			}
			if labelRoom > 0 {
				runs = append(runs, m.clipMarked(label, labelRoom)...)
			}
			runs = append(runs, tail...)
		}
		return append(rows, transcriptRow{key: key, line: line + len(rows), kind: rowDecor, runs: runs})
	}
	answer, answered := m.choiceAnswer(questionKey{m.name, msg.ID})
	var buttons []run
	for _, label := range append(slices.Clone(c.Labels), "") {
		shown := label
		style := spaceview.Style{FG: t.Text, BG: t.Surface}
		if label == "" {
			shown = writeReplyLabel
		} else {
			style = spaceview.DialogButtonStyle(t, true, false)
		}
		act := action{Kind: actChoice, Value: label, Extra: key}
		if !confirmed {
			// A send not yet echoed has no reference to reply to.
			style, act = spaceview.Style{FG: t.Faint, BG: t.Surface}, action{}
		} else if answered && label != "" {
			chosen := answer.matches(label)
			style, act = spaceview.DialogButtonStyle(t, chosen, !chosen), action{}
		}
		buttons = append(buttons, run{Text: shown, Style: style, Act: act})
	}
	for _, row := range m.wrapButtons(buttons, width) {
		rows = append(rows, transcriptRow{key: key, line: line + len(rows), kind: rowDecor, runs: append(slicesCloneRuns(indent), row...)})
	}
	return rows
}

// paintButtonFocus replaces the leading padding cell so selection is visible
// without changing either the wrapping or the action's hit cells.
func (m *Model) paintButtonFocus(runs []run, focused action) {
	st := spaceview.DialogButtonStyle(m.theme, true, false)
	st.BG = m.theme.Brand
	start := true
	for i := range runs {
		if runs[i].Act != focused {
			continue
		}
		if start && strings.HasPrefix(runs[i].Text, " ") {
			runs[i].Text = spaceview.DialogFocus + runs[i].Text[1:]
		}
		start = false
		runs[i].Style = st
	}
}

// wrapButtons keeps each button whole where it fits. A wrapped button fills
// its own rows, with every row retaining the original action.
func (m *Model) wrapButtons(buttons []run, width int) [][]run {
	var rows [][]run
	var row []run
	var used int
	pad := " "
	if width <= 2 {
		pad = ""
	}
	content := width - 2*len(pad)
	for _, button := range buttons {
		parts := m.markedRuns(button, button.Act.Kind == actYourCall && !strings.HasPrefix(button.Act.Value, choiceActionPrefix))
		cells := runsWidth(m.widthMethod, parts)
		if cells > content {
			if len(row) > 0 {
				rows = append(rows, row)
				row, used = nil, 0
			}
			var wrapped [][]run
			if len(parts) == 1 && parts[0].Act == button.Act {
				for _, text := range wrapPlain(m.widthMethod, button.Text, content) {
					part := button
					part.Text = text
					wrapped = append(wrapped, []run{part})
				}
			} else {
				wrapped = flowParts(m.widthMethod, parts, content, false)
			}
			for _, line := range wrapped {
				line = padChoiceButton(line, button, pad)
				if fill := width - runsWidth(m.widthMethod, line); fill > 0 {
					filler := button
					filler.Text = strings.Repeat(" ", fill)
					line = append(line, filler)
				}
				rows = append(rows, line)
			}
			continue
		}
		cells += 2 * len(pad)
		if used > 0 && used+1+cells > width {
			rows = append(rows, row)
			row, used = nil, 0
		}
		if used > 0 {
			row = append(row, deco(" ", spaceview.Style{}))
			used++
		}
		row = append(row, padChoiceButton(parts, button, pad)...)
		used += cells
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

func padChoiceButton(parts []run, button run, pad string) []run {
	if pad == "" {
		return parts
	}
	return buttonRuns(parts, button.Style, button.Act)
}

// messageFocusActions extends the footer's actions with the on-message
// buttons. The footer still shows only its ordinary message actions.
func (m *Model) messageFocusActions() []messageAction {
	actions := m.messageActions()
	msg := m.selectedMessage()
	if msg == nil || msg.ID == "" || m.source {
		return actions
	}
	if c, ok := m.messageChoices(msg); ok {
		if _, answered := m.choiceAnswer(questionKey{m.name, msg.ID}); !answered {
			for _, label := range c.Labels {
				actions = append(actions, messageAction{id: choiceActionPrefix + label, label: label})
			}
		}
		actions = append(actions, messageAction{id: choiceActionPrefix, label: writeReplyLabel})
	}
	return actions
}

func (m *Model) moveMessageAction(step int) {
	actions := m.messageFocusActions()
	if len(actions) == 0 {
		return
	}
	i := m.actionIndex
	if focused := m.focusedChoice(); focused.Kind == actChoice {
		wanted := choiceActionPrefix + focused.Value
		i = slices.IndexFunc(actions, func(a messageAction) bool { return a.id == wanted })
	}
	next := (i + len(actions) + step) % len(actions)
	m.choiceFocus = action{}
	if label, ok := strings.CutPrefix(actions[next].id, choiceActionPrefix); ok {
		m.choiceFocus = action{Kind: actChoice, Value: label, Extra: messageKey(*m.selectedMessage())}
		m.actionIndex, m.actionID = 0, ""
		m.revealFocusedChoice()
	} else {
		m.actionIndex, m.actionID = next, actions[next].id
	}
}

func (m *Model) focusedChoice() action {
	focused := m.choiceFocus
	if focused.Kind != actChoice || m.yourCall != nil || m.focus != focusMessages || !m.picked || m.source {
		return action{}
	}
	msg := m.selectedMessage()
	if msg == nil || messageKey(*msg) != focused.Extra {
		return action{}
	}
	_, answered := m.choiceAnswer(questionKey{m.name, msg.ID})
	if c, ok := m.messageChoices(msg); ok && (focused.Value == "" || !answered && slices.Contains(c.Labels, focused.Value)) {
		return focused
	}
	return action{}
}

func (m *Model) revealFocusedChoice() {
	act := m.focusedChoice()
	if act.Kind != actChoice || m.lastBodyHeight < 1 {
		return
	}
	head, tail := -1, -1
	for i, row := range m.lastTranscript {
		if row.key == act.Extra && slices.ContainsFunc(row.runs, func(r run) bool { return r.Act == act }) {
			if head == -1 {
				head = i
			}
			tail = i
		}
	}
	if head == -1 || head >= m.scroll && tail < m.scroll+m.lastBodyHeight {
		return
	}
	row := m.lastTranscript[head]
	m.follow = false
	m.anchor = &viewAnchor{key: row.key, line: row.line, offset: row.offset}
}

type paintedActionSpan struct {
	act       action
	y, x0, x1 int
	covered   bool
}

func isYourCallSend(id string) bool {
	return id == closeAction || id == dismissAction || strings.HasPrefix(id, choiceActionPrefix)
}

func isReplyButton(act action) bool {
	return act.Kind == actChoice ||
		act.Kind == actYourCall && (act.Value == "write" || isYourCallSend(act.Value))
}

// recordPaintedActions follows the cells in a row as paint draws them.
// Later layers cover any fragments they overwrite.
// The row starts at screen column x0; spans hold screen columns.
func (m *Model) recordPaintedActions(spans []paintedActionSpan, runs []run, x0, y, width int, match func(action) bool) []paintedActionSpan {
	first := slices.IndexFunc(runs, func(r run) bool { return match(r.Act) })
	if first < 0 {
		return spans
	}
	x := runsWidth(m.widthMethod, runs[:first])
	for _, r := range runs[first:] {
		if x >= width {
			break
		}
		end := x + m.widthMethod.StringWidth(r.Text)
		if end > x && match(r.Act) {
			spans = append(spans, paintedActionSpan{
				act: r.Act, y: y, x0: x0 + x, x1: x0 + min(end, width), covered: end > width,
			})
		}
		x = end
	}
	return spans
}

func coverPaintedActions(spans []paintedActionSpan, y, x0, x1 int) {
	for i := range spans {
		span := &spans[i]
		if span.y == y && span.x0 < x1 && x0 < span.x1 {
			span.covered = true
		}
	}
}

func (m *Model) coverTranscriptActions(y, x0, x1 int) {
	coverPaintedActions(m.replyButtons, y, x0, x1)
	if frame := m.referencePreviews.frame; frame != nil {
		coverPaintedActions(*frame, y, x0, x1)
	}
}

func (m *Model) replyButtonDrawn(act action) bool {
	shown := false
	for _, span := range m.replyButtons {
		if span.act == act {
			// The remainder of an obscured label may not identify the choice.
			if span.covered {
				return false
			}
			shown = true
		}
	}
	return shown
}

func (m *Model) visibleReplyActionAt(act action, x, y int) action {
	if !isReplyButton(act) {
		return act
	}
	for _, span := range m.replyButtons {
		if span.act == act && span.y == y && span.x0 <= x && x < span.x1 && !span.covered {
			return act
		}
	}
	return action{}
}

// activateChoice rechecks the clicked question, then sends its answer or
// opens the composer for Write a reply.
func (m *Model) activateChoice(act action) tea.Cmd {
	for i := range m.messages {
		msg := &m.messages[i]
		if messageKey(*msg) != act.Extra {
			continue
		}
		c, ok := m.messageChoices(msg)
		if !ok || act.Value != "" && !slices.Contains(c.Labels, act.Value) {
			break
		}
		if !m.replyButtonDrawn(act) {
			return nil
		}
		if act.Value != "" {
			if _, answered := m.choiceAnswer(questionKey{m.name, msg.ID}); answered {
				return nil
			}
			return m.sendChoiceReply(msg, act.Value)
		}
		if !m.prepareReply(msg) {
			return nil
		}
		m.say(levelInfo, "Editing the reply · Enter sends")
		return nil
	}
	m.say(levelWarn, "That choice is no longer offered")
	return nil
}

func (v *channelView) hasChoiceDraft(id string) bool {
	return v.editor.text != "" || len(v.editor.folds) > 0 || v.replyTo != "" && v.replyTo != id
}

// prepareReply sets up a literal reply to the confirmed question. If the
// channel already holds a draft, retain it and hold Enter on that draft.
func (m *Model) prepareReply(msg *Message) bool {
	if msg.ID == "" {
		m.say(levelWarn, "Not confirmed yet; you can reply once the room echoes it")
		return false
	}
	e := &m.editor
	if m.hasChoiceDraft(msg.ID) {
		// Enter waits until the person returns to that draft deliberately.
		m.held = true
		// Info, so the next key leaves the footer saying what works.
		m.say(levelInfo, m.name+" already has a draft or reply; it was kept")
		return false
	}

	// The draft was empty: nothing to undo back to.
	e.undo, e.redo = nil, nil
	e.cursor = len(e.text)
	m.replyTo, m.literalFor = msg.ID, msg.ID
	m.replyRevision++
	m.enterEditing()
	m.focus, m.picked = focusComposer, false
	m.suggest = nil
	m.touch()
	return true
}

// literalDraft reports whether the draft is a reply started from a choice:
// literal for as long as it still replies to that question, however it is
// edited. Cancelling the reply in any way ends it.
func (m *Model) literalDraft() bool {
	return m.literalFor != "" && m.replyTo == m.literalFor
}

// enterEditing ends the hold on a draft when the person chooses to edit it.
func (m *Model) enterEditing() { m.held = false }

// heldDraftKey keeps Enter inert while a draft protected by a conflict has focus.
func (m *Model) heldDraftKey(key string) (handled bool) {
	switch key {
	case "tab":
		m.enterEditing()
		m.say(levelInfo, "Editing the draft · Enter sends")
	case "backspace", "delete", "ctrl+h":
		m.enterEditing()
		return false
	case "esc":
		m.enterEditing()
		m.say(levelInfo, "Back to the draft · Enter sends it")
	}
	return true
}
