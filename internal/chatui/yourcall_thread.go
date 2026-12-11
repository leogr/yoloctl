package chatui

import (
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// questionThread is a question's thread in its channel: q, then every loaded
// message whose reply chain reaches q, oldest first, each once. It reads both
// of the channel's lists (a paged-back window and the live list), the older
// first, as the question scan does.
//
// A loaded message whose chain stops at a message that is not loaded is left
// out: nothing shows that it belongs. hole reports that replies may be
// missing: q is only in a window that neither joins the live list nor reached
// the newest history, so the messages between the two are not loaded.
func questionThread(v *channelView, q Message) (msgs []Message, hole bool) {
	lists := v.lists()
	byID := make(map[string]*Message)
	for _, list := range lists {
		for i := range list {
			if id := list[i].ID; id != "" {
				if _, dup := byID[id]; !dup {
					byID[id] = &list[i]
				}
			}
		}
	}
	// reach memoizes, per message ID, whether its chain reaches q.
	reach := map[string]bool{q.ID: true}
	reaches := func(parent string) bool {
		var path []string
		result := false
		for parent != "" {
			if r, known := reach[parent]; known {
				result = r
				break
			}
			p, loaded := byID[parent]
			if !loaded || slices.Contains(path, parent) {
				break // not loaded, or a cycle: not shown to belong
			}
			path = append(path, parent)
			parent = p.ReplyTo
		}
		for _, id := range path {
			reach[id] = result
		}
		return result
	}
	// A message is the same in both lists by its server ID; an own message
	// in the live list is keyed by its client ID, so the key alone would
	// show it twice. One not yet echoed has only its key.
	identity := func(msg Message) string {
		if msg.ID != "" {
			return "id:" + msg.ID
		}
		return "key:" + messageKey(msg)
	}
	qIdentity := identity(q)
	seen := map[string]bool{}
	for _, list := range lists {
		for _, msg := range list {
			k := identity(msg)
			if seen[k] {
				continue
			}
			if k == qIdentity || msg.ReplyTo != "" && reaches(msg.ReplyTo) {
				seen[k] = true
				msgs = append(msgs, msg)
			}
		}
	}
	if v.win != nil && !v.win.end && !slices.ContainsFunc(v.liveMessages(), func(m Message) bool { return m.ID == q.ID }) {
		window := v.messages
		if v.win.swapped {
			window = v.win.live.messages
		}
		if _, _, joined := liveJoin(window, v.liveMessages()); !joined {
			hole = true
		}
	}
	return msgs, hole
}

// threadReplyIndent is how far a reply's body sits under its header.
const threadReplyIndent = "  "

// appendYourCallThread draws a question's replies under it: each message of
// its thread after the question, oldest first, with the transcript's header
// and body, so a message shows here as the transcript shows it. A reply to
// another reply names that message. Where the channel's loaded history has a
// hole that could hold replies, one line says so.
func (m *Model) appendYourCallThread(out []transcriptRow, r yourCallRow, self string, width int, lead run) []transcriptRow {
	v := m.view(r.key.channel)
	if v == nil {
		return out
	}
	msgs, hole := questionThread(v, r.msg)
	if len(msgs) < 2 && !hole {
		return out
	}
	t := m.theme
	key := r.key.extra()
	live := map[string]bool{}
	for _, msg := range v.liveMessages() {
		if msg.ID != "" {
			live[msg.ID] = true
		}
	}
	// A reply's parent may be in either list.
	parents := map[string]*Message{}
	for i := range msgs {
		if msgs[i].ID != "" {
			parents[msgs[i].ID] = &msgs[i]
		}
	}
	gap := func() {
		out = append(out, transcriptRow{key: key, kind: rowSpacer})
		for _, l := range wrapPlain(m.widthMethod, "Earlier replies are not loaded in "+r.key.channel, max(width-1, 1)) {
			out = append(out, transcriptRow{key: key, kind: rowDecor, runs: []run{lead, deco(l, spaceview.Style{FG: t.Faint})}})
		}
	}
	bodyWidth := max(width-len(threadReplyIndent), 1)
	start := len(out)
	m.within(r.key.channel, func() {
		previousSelf := m.self
		m.self = self
		defer func() { m.self = previousSelf }()
		for i := 1; i < len(msgs); i++ {
			msg := msgs[i]
			if hole && (msg.ID == "" || live[msg.ID]) {
				gap()
				hole = false
			}
			out = append(out, transcriptRow{key: key, kind: rowSpacer})
			header := m.header(&msg, key, m.author(&msg), lead, width+1, false)
			header.key = key
			out = append(out, header)
			indent := []run{lead, deco(threadReplyIndent, spaceview.Style{})}
			if msg.ReplyTo != r.msg.ID {
				dim := spaceview.Style{FG: t.Dim}
				var label []run
				if parent, ok := parents[msg.ReplyTo]; ok {
					label = m.replyLabel(parent, "↳ ", dim, action{})
				} else {
					label = m.replyRuns(msg.ReplyTo, nil, "↳ ", dim, action{})
				}
				out = append(out, transcriptRow{key: key, kind: rowDecor, runs: append(slicesCloneRuns(indent), m.clipMarked(label, bodyWidth)...)})
			}
			body := m.messageBody(&msg, bodyWidth, nil)
			assembled := make([]transcriptRow, 0, len(body.rows))
			for _, line := range body.rows {
				assembled = append(assembled, transcriptRow{kind: rowDecor, runs: append(slicesCloneRuns(indent), line.Runs...)})
			}
			images := slices.DeleteFunc(m.shownPreviews(messageKey(msg)), func(image *imagePreview) bool {
				return image.cols+frameCols > bodyWidth
			})
			first := len(out)
			out = m.appendBodyRows(out, &msg, body, assembled, indent, images)
			if c, ok := m.messageChoices(&msg); ok && !m.source {
				out = append(out, m.threadChoiceRows(c, indent, bodyWidth)...)
			}
			if msg.Error != "" {
				out = append(out, transcriptRow{kind: rowDecor, runs: append(slicesCloneRuns(indent), m.clipMarked(m.messageErrorRuns(&msg), bodyWidth)...)})
			}
			for j := first; j < len(out); j++ {
				out[j].key = key
			}
		}
	})
	if hole {
		gap()
	}
	// The thread is for reading: a reply's links, author and command cards
	// do nothing here, as in the question's context; Open message goes to
	// the channel, where they work. The runs are copies, so the channel's
	// cached bodies keep their actions.
	for j := start; j < len(out); j++ {
		out[j].runs = inertRuns(out[j].runs)
	}
	return out
}

// threadChoiceRows shows a reply's own question as text: its prompt, then
// its answers in one dim line. They are not buttons: only the selected
// question's answers are offered, below the thread.
func (m *Model) threadChoiceRows(c markdownview.Choices, indent []run, width int) []transcriptRow {
	t := m.theme
	var rows []transcriptRow
	for _, prompt := range m.markedMessageRows(c.Prompt, spaceview.Style{FG: t.Text, Bold: true}, width) {
		rows = append(rows, transcriptRow{kind: rowDecor, runs: append(slicesCloneRuns(indent), prompt...)})
	}
	if len(c.Labels) == 0 {
		return rows
	}
	for _, line := range wrapPlain(m.widthMethod, strings.Join(c.Labels, " · "), width) {
		rows = append(rows, transcriptRow{kind: rowDecor, runs: append(slicesCloneRuns(indent), deco(line, spaceview.Style{FG: t.Dim}))})
	}
	return rows
}

// inertRuns is runs with every action but Your call's own removed.
func inertRuns(runs []run) []run {
	out := slices.Clone(runs)
	for i := range out {
		if out[i].Act.Kind != actYourCall {
			out[i].Act = action{}
		}
	}
	return out
}
