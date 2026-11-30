package chatui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// actChoice prepares a reply to a quick-reply question (value: the chosen
// label, "" for Write a reply; extra: the message key).
const actChoice actionKind = 17

// writeReplyLabel is the choice that prepares an empty reply.
const writeReplyLabel = "Write a reply"

// lineChoices numbers the question's rows after its body lines.
const lineChoices = 1 << 12

// choiceResult is one cached recognition, absence included, for the text
// it was made from.
type choiceResult struct {
	text string
	c    markdownview.Choices
	ok   bool
}

// messageChoices is msg's quick-reply question in the shown channel.
func (m *Model) messageChoices(msg *Message) (markdownview.Choices, bool) {
	return m.channelView.messageChoices(msg)
}

// messageChoices is msg's quick-reply question. A message with images or a
// file shows those instead: its text is not the question's context. A text
// is parsed once and the result, absence included, kept by message; text
// without the word "choices" is never parsed. Results for messages the
// channel no longer holds are dropped with the message (evict, release) and
// as new ones arrive, so the cache never outgrows the retained messages.
func (v *channelView) messageChoices(msg *Message) (markdownview.Choices, bool) {
	if msg.Artifact != nil || len(msg.Attachments) > 0 || !strings.Contains(msg.Text, markdownview.ChoicesInfo) {
		return markdownview.Choices{}, false
	}
	key := messageKey(*msg)
	if r, ok := v.choices[key]; ok && r.text == msg.Text {
		return r.c, r.ok
	}
	c, ok := markdownview.ParseChoices(msg.Text)
	if v.choices == nil {
		v.choices = map[string]choiceResult{}
	}
	v.choices[key] = choiceResult{msg.Text, c, ok}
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
	rows := []transcriptRow{{key: key, line: line, kind: rowDecor, runs: append(slicesCloneRuns(indent),
		m.clipMarked(m.markedRuns(deco(c.Prompt, spaceview.Style{FG: t.Text, Bold: true}), false), width)...)}}
	confirmed := msg.ID != ""
	var cur []run
	used := 0
	flush := func() {
		if len(cur) > 0 {
			line++
			rows = append(rows, transcriptRow{key: key, line: line, kind: rowDecor, runs: append(slicesCloneRuns(indent), cur...)})
			cur, used = nil, 0
		}
	}
	labels := append(slices.Clone(c.Labels), "")
	for _, label := range labels {
		shown := label
		if label == "" {
			shown = writeReplyLabel
		}
		style := spaceview.Style{FG: t.Text, BG: t.Surface, Bold: label != ""}
		act := action{Kind: actChoice, Value: label, Extra: key}
		if !confirmed {
			style, act = spaceview.Style{FG: t.Faint, BG: t.Surface}, action{}
		}
		labelRuns := m.clipMarked(m.markedRuns(run{Text: shown, Style: style, Act: act}, false), max(width-2, 1))
		labelRuns = buttonRuns(labelRuns, style, act)
		w := runsWidth(m.widthMethod, labelRuns)
		if used > 0 && used+1+w > width {
			flush()
		}
		if used > 0 {
			cur = append(cur, deco(" ", spaceview.Style{}))
			used++
		}
		cur = append(cur, labelRuns...)
		used += w
	}
	flush()
	return rows
}

// choiceActions are the footer actions of a selected question: one per
// label, then Write a reply.
func (m *Model) choiceActions(msg *Message) []messageAction {
	c, ok := m.messageChoices(msg)
	if !ok || msg.ID == "" {
		return nil
	}
	out := make([]messageAction, 0, len(c.Labels)+1)
	for i, label := range c.Labels {
		out = append(out, messageAction{"choice:" + strconv.Itoa(i), "› " + label, ""})
	}
	return append(out, messageAction{"choice:-1", "› " + writeReplyLabel, ""})
}

// runChoice prepares the reply a footer choice names.
func (m *Model) runChoice(msg *Message, id string) {
	c, ok := m.messageChoices(msg)
	n, err := strconv.Atoi(strings.TrimPrefix(id, "choice:"))
	if !ok || err != nil || n >= len(c.Labels) || n < -1 {
		m.say(levelWarn, "That choice is no longer offered")
		return
	}
	label := ""
	if n >= 0 {
		label = c.Labels[n]
	}
	m.prepareReply(msg, label)
}

// activateChoice prepares the reply a clicked chip names, after checking
// the message still offers it.
func (m *Model) activateChoice(act action) {
	for i := range m.messages {
		msg := &m.messages[i]
		if messageKey(*msg) != act.Extra {
			continue
		}
		c, ok := m.messageChoices(msg)
		if !ok || act.Value != "" && !slices.Contains(c.Labels, act.Value) {
			break
		}
		m.prepareReply(msg, act.Value)
		return
	}
	m.say(levelWarn, "That choice is no longer offered")
}

// prepareReply puts text in this channel's composer as a reply to msg,
// without sending it. Focus stays on the prepared draft: Enter does nothing
// until Tab, a click in the editor or typed text enters editing, so a
// repeated or doubled Enter cannot publish an answer nobody looked at. The
// draft is literal: an answer such as "/part" is a message, never a
// command. An existing draft, image or other reply target is kept as it is,
// and so is focus: a second Enter repeats the choice, never sends the draft.
// It reports whether the reply was prepared.
func (m *Model) prepareReply(msg *Message, text string) bool {
	if msg.ID == "" {
		m.say(levelWarn, "Not confirmed yet; you can reply once the room echoes it")
		return false
	}
	e := &m.editor
	if e.text != "" || len(e.folds) > 0 || m.replyTo != "" && m.replyTo != msg.ID {
		// Enter waits until the person returns to that draft deliberately.
		m.held = true
		// Info, so the next key leaves the footer saying what works.
		m.say(levelInfo, m.name+" already has a draft or reply; it was kept")
		return false
	}
	if text != "" {
		if err := e.replace(0, 0, text); err != nil {
			m.say(levelError, err.Error())
			return false
		}
	}
	// The draft was empty: nothing to undo back to.
	e.undo, e.redo = nil, nil
	e.cursor = len(e.text)
	m.replyTo, m.literalFor = msg.ID, msg.ID
	m.replyRevision++
	m.prepared = true
	m.focus, m.picked = focusComposer, false
	m.suggest = nil
	m.touch()
	m.say(levelInfo, "Reply prepared: Tab or type to edit it, then Enter sends · Esc discards")
	return true
}

// literalDraft reports whether the draft is a reply prepared from a choice:
// literal for as long as it still replies to that question, however it is
// edited. Cancelling the reply in any way ends it.
func (m *Model) literalDraft() bool {
	return m.literalFor != "" && m.replyTo == m.literalFor
}

// enterEditing ends the prepared or held state: the person chose to edit the
// draft.
func (m *Model) enterEditing() {
	m.prepared, m.held = false, false
}

// discardPrepared drops a prepared draft nobody edited: the composer was
// empty before it, so nothing else is lost.
func (m *Model) discardPrepared() {
	e := &m.editor
	m.edit(e.replace(0, len(e.text), ""))
	e.undo, e.redo = nil, nil
	m.prepared = false
	m.replyTo, m.literalFor = "", ""
	m.replyRevision++
	m.say(levelInfo, "Prepared reply discarded")
}

// preparedKey routes a physical key while a prepared draft has focus:
// Tab, Backspace and Delete enter editing; Esc discards; everything else,
// Enter included, does nothing.
func (m *Model) preparedKey(key string) (handled bool) {
	switch key {
	case "tab":
		m.enterEditing()
		m.say(levelInfo, "Editing the reply · Enter sends")
		return true
	case "backspace", "delete", "ctrl+h":
		m.enterEditing()
		return false
	case "esc":
		switch {
		case m.held:
			// A refused choice: release the hold first; a kept prepared
			// reply stays prepared and inert.
			m.held = false
			if m.prepared {
				m.say(levelInfo, "Kept the prepared reply · Tab or type to edit it · Esc discards")
			} else {
				m.say(levelInfo, "Back to the draft · Enter sends it")
			}
		default:
			m.discardPrepared()
		}
		return true
	}
	return true
}
