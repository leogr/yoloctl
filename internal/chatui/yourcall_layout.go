package chatui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// The Your call view draws a list of requests and the selected request's
// detail in the message area. From yourCallSplitWidth columns of screen, and
// yourCallSplitArea of that area (a 54-column detail beside the list), they
// sit side by side; otherwise the list is shown alone, and Enter or a click
// opens the selected request at the area's full width. Opening or selecting
// a request never moves the list.
const (
	yourCallSplitWidth = 100
	yourCallSplitArea  = 91
	yourCallListWidth  = 36
	// yourCallNameWidth caps a name's column in the list, as the view did
	// before the list and detail; a longer name is cut in its middle.
	yourCallNameWidth = 12
)

// yourCallSplit reports whether the list and the detail sit side by side.
func (m *Model) yourCallSplit() bool {
	return m.width >= yourCallSplitWidth && m.transcriptWidth() >= yourCallSplitArea
}

// yourCallDetailShown reports whether the selected request's detail is drawn:
// side by side, or opened below the split.
func (m *Model) yourCallDetailShown() bool {
	return m.yourCall != nil && (m.yourCallSplit() || m.yourCall.open)
}

// yourCallSettle keeps a request open when the pane narrows below the split
// during Act here, a draft conflict or an answered detail. It acts only when the width changed
// since it last ran, so going back to the list stays a person's own choice.
func (m *Model) yourCallSettle() {
	o := m.yourCall
	if o == nil || o.seenWidth == m.width {
		return
	}
	o.seenWidth = m.width
	if !m.yourCallSplit() && (m.acting || o.conflict != nil || o.answerOpen) {
		o.open = true
	}
}

// requestAge is how long ago at was, in the list's short form.
func requestAge(now, at time.Time) string {
	d := now.Sub(at)
	switch {
	case at.IsZero():
		return ""
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + "d"
}

// waitText is what a waiting box needs, in the list and the detail.
func waitText(kind string) string {
	switch kind {
	case StateWaitingPermission:
		return "needs permission"
	case StateWaitingInput:
		return "needs input"
	}
	return "shows a dialog"
}

// shownContext is a question's text before its choices, as the detail shows
// it: the text the parser cleaned of controls, without a leading @mention of
// this person, which the view itself already says.
func shownContext(context, self string) string {
	trimmed := strings.TrimLeft(context, " \t\n")
	if !strings.HasPrefix(trimmed, "@") {
		return context
	}
	end := 1
	for end < len(trimmed) && nickByte(trimmed[end]) {
		end++
	}
	if end == 1 || !selfMention(self, trimmed[1:end]) {
		return context
	}
	return strings.TrimLeft(trimmed[end:], " \t,:;")
}

// yourCallRequest is one row drawn: who, where or what, and since when.
type yourCallRequest struct {
	row         yourCallRow
	who         who
	where, what string
	age         string
}

func (m *Model) yourCallRequests(rows []yourCallRow, now time.Time) []yourCallRequest {
	out := make([]yourCallRequest, 0, len(rows))
	for _, r := range rows {
		q := yourCallRequest{row: r, age: requestAge(now, r.msg.Time)}
		if r.wait != nil {
			q.who = m.identify(m.opts.Identities[r.wait.account].Nick, r.wait.account)
			if r.wait.outside() {
				q.who = who{name: r.wait.name, color: m.theme.Text, box: true}
			}
			q.where = waitText(r.wait.state.Kind)
			if r.wait.unavailable {
				q.where = "unavailable"
			}
		} else {
			q.who = m.author(&r.msg)
			q.where, q.what = r.key.channel, r.choices.Prompt
		}
		out = append(out, q)
	}
	return out
}

// yourCallBody lays the view out in the body's width and height: the hold line,
// then the list and the detail side by side, the list alone, or the opened
// request. It records what it drew for clicks and the wheel.
func (m *Model) yourCallBody(width, height int) []transcriptRow {
	t := m.theme
	o := m.yourCall
	rows, gaps := m.yourCallDisplayRows()
	sel, ok := m.yourCallSelected(rows)
	reqs := m.yourCallRequests(rows, m.now())
	o.width, o.height, o.listW = width, height, 0
	o.listRows, o.detailRows = nil, nil
	o.focusRow = -1
	var out []transcriptRow
	if m.actHold != "" {
		// Held after Act here ended by itself: Ctrl+] first, so a narrow
		// pane still shows the way back.
		st := spaceview.Style{FG: t.Label}
		if m.actHoldWarn {
			st = spaceview.Style{FG: t.Warn, Bold: true}
		}
		out = append(out, yourCallPlain(m.widthMethod, "Ctrl+] back · "+m.actHold, width, st))
	}
	o.lead = len(out)
	room := max(height-len(out), 0)
	if !ok {
		o.detailRows = []transcriptRow{yourCallPlain(m.widthMethod, "No requests in loaded chat or current agent reports.", width, spaceview.Style{FG: t.Dim})}
		o.detailRows = append(o.detailRows, m.yourCallNotes(gaps, width)...)
		return append(out, o.place(o.detailRows, &o.detailScroll, o.detailPinned, -1, -1, room)...)
	}
	if o.detailFor != o.sel {
		o.detailFor, o.detailScroll, o.detailPinned = o.sel, 0, false
	}
	request := reqs[sel]
	switch {
	case m.yourCallSplit():
		o.listW = yourCallListWidth
		o.listRows = m.yourCallList(reqs, gaps, sel, o.listW)
		o.detailRows = m.yourCallDetail(request, width-o.listW-1, room)
	case o.open:
		// The arrow and the words are one link.
		toList := action{Kind: actYourCall, Value: "list", Extra: o.sel.extra()}
		back := []run{{Text: " ‹ ", Style: spaceview.Style{FG: t.Brand, Bold: true}, Act: toList},
			{Text: "All requests (" + strconv.Itoa(len(reqs)) + ")", Style: spaceview.Style{FG: t.Label}, Act: toList}}
		backRows := []transcriptRow{{key: o.sel.extra(), kind: rowDecor, runs: back}, {kind: rowSpacer}}
		o.detailRows = append(backRows, m.yourCallDetail(request, width, room-len(backRows))...)
		for i := range o.detailRows {
			o.detailRows[i].key = o.sel.extra()
		}
		if o.focusRow >= 0 {
			o.focusRow += len(backRows)
		}
	default:
		o.listRows = m.yourCallList(reqs, gaps, sel, width)
	}
	head, tail := m.yourCallSelectedSpan(o.listRows)
	list := o.place(o.listRows, &o.listScroll, o.listPinned, head, tail, room)
	detail := o.place(o.detailRows, &o.detailScroll, o.detailPinned, o.focusRow, o.focusRow, room)
	switch {
	case o.listW > 0:
		for i := range room {
			var runs []run
			if i < len(list) {
				runs = list[i].runs
			}
			runs = padRuns(m.widthMethod, fitRuns(m.widthMethod, runs, o.listW), o.listW)
			runs = append(runs, deco("│", spaceview.Style{FG: t.Faint}))
			if i < len(detail) {
				runs = append(runs, detail[i].runs...)
			}
			out = append(out, transcriptRow{kind: rowDecor, runs: runs})
		}
		return out
	case o.listRows != nil:
		return append(out, list...)
	}
	return append(out, detail...)
}

// yourCallSelectedSpan is the first and last list row of the selected request.
func (m *Model) yourCallSelectedSpan(rows []transcriptRow) (int, int) {
	key := m.yourCall.sel.extra()
	head := slices.IndexFunc(rows, func(r transcriptRow) bool { return r.key == key })
	if head < 0 {
		return -1, -1
	}
	tail := head
	for tail+1 < len(rows) && rows[tail+1].key == key {
		tail++
	}
	return head, tail
}

// place returns the rows a pane shows in height rows from its scroll: while
// the wheel has not moved it, rows head through tail stay in view (tail
// first, then as much from head as fits). The scroll is clamped to the rows.
func (o *yourCallState) place(rows []transcriptRow, scroll *int, pinned bool, head, tail, height int) []transcriptRow {
	if !pinned && head >= 0 {
		if tail >= *scroll+height {
			*scroll = tail - height + 1
		}
		if head < *scroll && tail-head < height {
			*scroll = head
		}
	}
	*scroll = max(min(*scroll, len(rows)-height), 0)
	end := min(*scroll+height, len(rows))
	if *scroll >= end {
		return nil
	}
	return rows[*scroll:end]
}

func yourCallPlain(wm ansi.Method, text string, width int, st spaceview.Style) transcriptRow {
	return transcriptRow{kind: rowDecor, runs: []run{deco(" ", spaceview.Style{}), deco(truncate(wm, text, max(width-2, 1), "…"), st)}}
}

func padRuns(wm ansi.Method, runs []run, width int) []run {
	if n := width - runsWidth(wm, runs); n > 0 {
		runs = append(runs, deco(strings.Repeat(" ", n), spaceview.Style{}))
	}
	return runs
}

// wrapPlain wraps plain text to width cells, keeping its line breaks.
func wrapPlain(wm ansi.Method, text string, width int) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			continue
		}
		for _, r := range wrapRanges(wm, line, max(width, 1), true) {
			out = append(out, strings.TrimRight(line[r[0]:r[1]], " "))
		}
	}
	return out
}

// yourCallList draws the list: a box on one row, a question on two (who and
// where, then its question), each with its age; then the notes.
func (m *Model) yourCallList(reqs []yourCallRequest, gaps []string, sel, width int) []transcriptRow {
	t, wm := m.theme, m.widthMethod
	nameW := 4
	for _, q := range reqs {
		nameW = max(nameW, wm.StringWidth(q.who.name))
	}
	nameW = min(nameW, yourCallNameWidth)
	boxes, resolving, unknown := 0, 0, 0
	for _, q := range reqs {
		switch {
		case q.row.wait != nil:
			boxes++
		case q.row.stage == stageResolving:
			resolving++
		case q.row.stage == stageUnknown:
			unknown++
		}
	}
	// sortYourCall puts these groups last, in this order.
	firstResolving := len(reqs) - resolving - unknown
	firstUnknown := len(reqs) - unknown
	// A heading for each group that has rows; it cannot be selected.
	heading := func(name string, n int) transcriptRow {
		count := " " + strconv.Itoa(n)
		return transcriptRow{kind: rowDecor, runs: padRuns(wm, []run{deco(" "+name, spaceview.Style{FG: t.Label, Bold: true}), deco(count, spaceview.Style{FG: t.Dim})}, width)}
	}
	var out []transcriptRow
	for i, q := range reqs {
		switch {
		case i == 0 && boxes > 0:
			out = append(out, heading("BOXES", boxes))
		case i == boxes && i < firstResolving:
			if boxes > 0 {
				out = append(out, transcriptRow{kind: rowSpacer})
			}
			out = append(out, heading("QUESTIONS", firstResolving-boxes))
		}
		if i == firstResolving && resolving > 0 {
			if i > 0 {
				out = append(out, transcriptRow{kind: rowSpacer})
			}
			out = append(out, heading("IN RESOLUTION", resolving))
		}
		if i == firstUnknown && unknown > 0 {
			if i > 0 {
				out = append(out, transcriptRow{kind: rowSpacer})
			}
			// One Load newer messages on the heading settles the group.
			h := heading("STATUS NOT KNOWN", unknown)
			for _, label := range []string{" · Load newer messages", " · Load newer"} {
				load := deco(label, spaceview.Style{FG: t.Label})
				if hw := runsWidth(wm, h.runs[:2]); hw+runsWidth(wm, []run{load}) <= width {
					h.runs = padRuns(wm, append(slicesCloneRuns(h.runs[:2]), load), width)
					h.key = yourCallLoadAllKey
					break
				}
			}
			out = append(out, h)
		}
		dim := q.row.wait == nil && q.row.stage != stageOpen
		key := q.row.key.extra()
		bg := spaceview.Color(0)
		mark := deco("  ", spaceview.Style{})
		if i == sel {
			bg = t.Surface
			mark = deco("▌ ", spaceview.Style{FG: t.Brand, BG: bg})
		}
		icon, iconStyle := iconSlot(wm, "?"), spaceview.Style{FG: t.Label, Bold: true, BG: bg}
		nameStyle := spaceview.Style{FG: q.who.color, Bold: true, BG: bg}
		whereStyle := spaceview.Style{FG: t.Room, BG: bg}
		if dim {
			icon = iconSlot(wm, "◌")
			iconStyle.FG, nameStyle.FG, whereStyle.FG = t.Dim, t.Dim, t.Dim
		}
		if q.row.wait != nil {
			icon, iconStyle = iconSlot(wm, "⏳"), spaceview.Style{FG: t.Warn, BG: bg}
			whereStyle.FG = t.Warn
			if q.row.wait.unavailable {
				iconStyle.FG, nameStyle.FG, whereStyle.FG = t.Faint, t.Faint, t.Faint
			}
		}
		name := middleCut(wm, q.who.name, nameW)
		age := deco(" "+q.age, spaceview.Style{FG: t.Dim, BG: bg})
		head := []run{mark, deco(icon, iconStyle), deco(name+strings.Repeat(" ", nameW-wm.StringWidth(name)), nameStyle), deco(" ", spaceview.Style{BG: bg}),
			deco(q.where, whereStyle)}
		room := max(width-runsWidth(wm, []run{age}), 1)
		head = fitRuns(wm, m.markLabels(head), room)
		if n := room - runsWidth(wm, head); n > 0 {
			head = append(head, deco(strings.Repeat(" ", n), spaceview.Style{BG: bg}))
		}
		out = append(out, transcriptRow{key: key, kind: rowDecor, runs: append(head, age)})
		lead := strings.Repeat(" ", 2+wm.StringWidth(icon))
		if q.row.wait != nil {
			if q.row.wait.outside() {
				// A box outside the room says so on a second row, whole.
				note := []run{deco(lead, spaceview.Style{BG: bg}), deco("not in chat", spaceview.Style{FG: t.Dim, BG: bg})}
				out = append(out, transcriptRow{key: key, kind: rowDecor, runs: padRunsBG(wm, note, width, bg)})
			}
			continue // a box in the room: one row
		}
		sub := []run{deco(lead, spaceview.Style{BG: bg})}
		what, whatFG := q.what, t.Text
		if q.row.wait == nil && q.row.stage == stageUnknown {
			// Each row keeps its question; the group's heading says the state.
			whatFG = t.Dim
		} else if dim {
			// In resolution: what this person replied, and when.
			what, whatFG = "you replied", t.Dim
			if a := q.row.reply; a != nil {
				what = "you: " + oneLine(a.Text)
				if !a.Time.IsZero() {
					what += " · " + requestAge(m.now(), a.Time)
				}
			}
		}
		prompt := m.markedRuns(deco(what, spaceview.Style{FG: whatFG, BG: bg}), false)
		sub = append(sub, m.clipMarked(prompt, max(width-len(lead), 1))...)
		out = append(out, transcriptRow{key: key, kind: rowDecor, runs: padRunsBG(wm, sub, width, bg)})
	}
	return append(out, m.yourCallNotes(gaps, width)...)
}

func padRunsBG(wm ansi.Method, runs []run, width int, bg spaceview.Color) []run {
	if n := width - runsWidth(wm, runs); n > 0 {
		runs = append(runs, deco(strings.Repeat(" ", n), spaceview.Style{BG: bg}))
	}
	return runs
}

// yourCallNotes are the list's last lines: a failed read of the agent reports,
// and the channels whose older history is not loaded.
func (m *Model) yourCallNotes(gaps []string, width int) []transcriptRow {
	t, wm := m.theme, m.widthMethod
	var out []transcriptRow
	note := func(text string) {
		out = append(out, transcriptRow{kind: rowSpacer})
		for _, l := range wrapPlain(wm, text, width-2) {
			out = append(out, transcriptRow{kind: rowDecor, runs: []run{deco(" ", spaceview.Style{}), deco(l, spaceview.Style{FG: t.Faint})}})
		}
	}
	if m.runtimeErr != "" {
		note("Agent reports unavailable: " + m.runtimeErr)
	}
	if len(gaps) > 0 {
		note("Older history not loaded in " + strings.Join(gaps, ", "))
	}
	return out
}

// yourCallDetail draws the selected request in width cells: a question's whole
// Markdown context, its question and its actions; a box's wait, its
// screen and its actions. It records the row of the focused action.
func (m *Model) yourCallDetail(q yourCallRequest, width, height int) []transcriptRow {
	t, wm := m.theme, m.widthMethod
	o := m.yourCall
	r := q.row
	key := r.key.extra()
	lead := deco(" ", spaceview.Style{})
	row := func(runs ...run) transcriptRow {
		return transcriptRow{key: key, kind: rowDecor, runs: append([]run{lead}, runs...)}
	}
	spacer := transcriptRow{key: key, kind: rowSpacer}
	var out []transcriptRow
	// The header: who, then where or what, then when, each part whole. A
	// part that does not fit the row starts the next one, and a part wider
	// than a row wraps, so nothing of it is cut.
	dim := spaceview.Style{FG: t.Dim}
	var parts []run
	if r.wait != nil {
		parts = []run{deco(iconSlot(wm, "⏳")+q.who.name, spaceview.Style{FG: q.who.color, Bold: true})}
		if r.wait.unavailable {
			parts = append(parts, deco(" · status unavailable", dim))
		} else {
			parts = append(parts, deco(" "+waitText(r.wait.state.Kind), spaceview.Style{FG: t.Warn}))
		}
		if r.wait.outside() {
			parts = append(parts, deco(" · not in chat", dim))
		}
		if !r.wait.unavailable {
			if !r.wait.state.At.IsZero() {
				parts = append(parts, deco(" · reported at "+m.clock(r.wait.state.At, "15:04")+" ("+q.age+")", dim))
			}
		}
	} else {
		parts = []run{deco(q.who.name, spaceview.Style{FG: q.who.color, Bold: true}), deco(" · "+r.key.channel, spaceview.Style{FG: t.Room})}
		switch q.age {
		case "":
		case "now":
			parts = append(parts, deco(" · just now", dim))
		default:
			parts = append(parts, deco(" · "+q.age+" ago", dim))
		}
	}
	inner := max(width-1, 1)
	for _, line := range flowParts(wm, m.markLabels(parts), inner, true) {
		out = append(out, row(line...))
	}
	out = append(out, spacer)
	actions := o.actions(r)
	if r.wait != nil {
		buttons := m.yourCallButtons(nil, row, nil, actions, inner)
		if !r.wait.unavailable {
			for _, pr := range m.peekView(width, height-len(out)-len(buttons), " ") {
				pr.key = key
				out = append(out, pr)
			}
		}
		if o.focusRow >= 0 {
			o.focusRow += len(out)
		}
		return append(out, buttons...)
	}
	var self string
	if frame := m.yourCallFrame; frame != nil && frame.done {
		self = frame.self
	} else {
		self = m.selfNames()
	}
	if context := shownContext(r.choices.Context, self); strings.TrimSpace(context) != "" {
		out = m.appendYourCallMarkdown(out, r, context, self, inner, lead)
		out = append(out, spacer)
	}
	for _, l := range m.markedMessageRows(r.choices.Prompt, spaceview.Style{FG: t.Bright, Bold: true}, inner) {
		out = append(out, row(l...))
	}
	// The detail is the question's thread: its replies follow it, and the
	// actions come after the whole thread.
	threadStart := len(out)
	if out = m.appendYourCallThread(out, r, self, inner, lead); len(out) > threadStart {
		out = append(out, spacer)
	}
	// Buttons end at Write a reply; the actions after it (Open message,
	// Dismiss) are links below them. A conflict offers its two actions as
	// buttons.
	split := len(actions)
	var completed []run
	if o.conflict == nil || *o.conflict != r.key {
		if i := slices.IndexFunc(actions, func(a yourCallAction) bool { return a.id == "write" }); i >= 0 {
			split = i + 1
		}
		if r.answer != nil {
			// Answered: the labels show the answer, and only Write a reply
			// is actionable (actions holds no answers).
			for _, label := range r.choices.Labels {
				chosen := r.answer.matches(label)
				completed = append(completed, deco(label, spaceview.DialogButtonStyle(t, chosen, !chosen)))
			}
		}
	}
	out = m.yourCallButtons(out, row, completed, actions[:split], inner)
	if split < len(actions) {
		out = append(out, spacer)
		out = m.yourCallLinks(out, row, actions[split:], inner, split)
	}
	return out
}

// appendYourCallMarkdown uses the source channel's transcript renderer, which
// holds the message's link admissions and table layout state.
func (m *Model) appendYourCallMarkdown(out []transcriptRow, r yourCallRow, context, self string, width int, lead run) []transcriptRow {
	m.within(r.key.channel, func() {
		previousSelf := m.self
		m.self = self
		body := m.messageBody(&r.msg, width, &context)
		m.self = previousSelf
		indent := []run{lead}
		assembled := make([]transcriptRow, 0, len(body.rows))
		for _, line := range body.rows {
			assembled = append(assembled, transcriptRow{kind: rowDecor, runs: append(slicesCloneRuns(indent), line.Runs...)})
		}
		images := slices.DeleteFunc(m.shownPreviews(messageKey(r.msg)), func(image *imagePreview) bool {
			return image.cols+frameCols > width
		})
		first := len(out)
		out = m.appendBodyRows(out, &r.msg, body, assembled, indent, images)
		for i := first; i < len(out); i++ {
			out[i].key = r.key.extra()
		}
	})
	return out
}

// yourCallButtons flows the inert choices and the active buttons together.
func (m *Model) yourCallButtons(out []transcriptRow, row func(...run) transcriptRow, items []run, actions []yourCallAction, width int) []transcriptRow {
	t := m.theme
	o := m.yourCall
	var focused action
	for n, a := range actions {
		st := spaceview.Style{FG: t.Bright, BG: t.Raised}
		if strings.HasPrefix(a.id, choiceActionPrefix) {
			st = spaceview.DialogButtonStyle(t, true, false)
		}
		act := action{Kind: actYourCall, Value: a.id, Extra: o.sel.extra()}
		if n == o.action {
			focused = act
		}
		items = append(items, run{Text: a.label, Style: st, Act: act})
	}
	for _, runs := range m.wrapButtons(items, width) {
		for _, r := range runs {
			if o.focusRow < 0 && focused.Kind != 0 && r.Act == focused {
				o.focusRow = len(out)
			}
		}
		if focused.Kind != 0 {
			m.paintButtonFocus(runs, focused)
		}
		out = append(out, row(runs...))
	}
	return out
}

// yourCallLinks flows actions as links separated by dots.
func (m *Model) yourCallLinks(out []transcriptRow, row func(...run) transcriptRow, actions []yourCallAction, width, first int) []transcriptRow {
	t := m.theme
	o := m.yourCall
	var items [][]run
	for n, a := range actions {
		st := spaceview.Style{FG: t.Label}
		text := a.label
		if first+n == o.action {
			st = spaceview.Style{FG: t.Bright, BG: t.Brand, Bold: true}
			text = " " + text + " "
		}
		items = append(items, m.clipMarked(m.markedRuns(run{Text: text, Style: st, Act: action{Kind: actYourCall, Value: a.id, Extra: o.sel.extra()}}, true), max(width, 1)))
	}
	return m.yourCallFlow(out, row, items, " · ", width, first)
}

// yourCallFlow lays items out with sep between them, starting a new row when
// the next one does not fit, and records the focused action's row.
func (m *Model) yourCallFlow(out []transcriptRow, row func(...run) transcriptRow, items [][]run, sep string, width, first int) []transcriptRow {
	wm := m.widthMethod
	o := m.yourCall
	var cur []run
	used := 0
	flush := func() {
		if len(cur) > 0 {
			out = append(out, row(cur...))
			cur, used = nil, 0
		}
	}
	for n, it := range items {
		w := runsWidth(wm, it)
		if used > 0 && used+wm.StringWidth(sep)+w > width {
			flush()
		}
		if used > 0 {
			cur = append(cur, deco(sep, spaceview.Style{FG: m.theme.Faint}))
			used += wm.StringWidth(sep)
		}
		if first+n == o.action {
			o.focusRow = len(out)
		}
		cur = append(cur, it...)
		used += w
	}
	flush()
	return out
}

// yourCallAt is the request and action under a body cell: on the list, the
// row's own selection (a click there selects, or opens below the split);
// on the detail, the action under the pointer.
func (m *Model) yourCallAt(x, y int) (questionKey, action, bool) {
	o := m.yourCall
	col := x // reply buttons are recorded in screen columns
	x -= o.left
	i := y - o.top - o.lead
	if y < o.top || i >= o.height-o.lead || x < 0 || x >= o.width {
		return questionKey{}, action{}, false
	}
	if i < 0 {
		return questionKey{}, action{}, false // the hold line
	}
	list := o.listRows != nil && (o.listW == 0 || x < o.listW)
	if list {
		j := o.listScroll + i
		if j >= len(o.listRows) || o.listRows[j].key == "" {
			return questionKey{}, action{}, false
		}
		if o.listRows[j].key == yourCallLoadAllKey {
			return questionKey{}, action{Kind: actYourCall, Value: loadNewerAction, Extra: yourCallLoadAllKey}, true
		}
		k := o.listRows[j].key
		return parseQuestionKey(k), action{Kind: actYourCall, Value: "row", Extra: k}, true
	}
	if o.listW > 0 {
		if x == o.listW {
			return questionKey{}, action{}, false // the separator
		}
		x -= o.listW + 1
	}
	j := o.detailScroll + i
	if j >= len(o.detailRows) || o.detailRows[j].key == "" {
		return questionKey{}, action{}, false
	}
	act := markdownview.ActionAt(m.widthMethod, o.detailRows[j].runs, x)
	return parseQuestionKey(o.detailRows[j].key), m.visibleReplyActionAt(act, col, y), true
}

// inYourCall reports whether a cell lies on the view's body as last drawn.
func (m *Model) inYourCall(x, y int) bool {
	o := m.yourCall
	return o != nil && y >= o.top && y < o.top+o.height && x >= o.left && x < o.left+o.width
}

// yourCallWheel scrolls the terminal frame, list or detail under the pointer.
// A wheel over the frame only pans the displayed screen, even in LIVE mode.
func (m *Model) yourCallWheel(x, y int, up bool) {
	o := m.yourCall
	if !m.inYourCall(x, y) {
		return
	}
	delta := 1
	if up {
		delta = -1
	}
	scroll, pinned := &o.detailScroll, &o.detailPinned
	if o.listRows != nil && (o.listW == 0 || x-o.left < o.listW) {
		scroll, pinned = &o.listScroll, &o.listPinned
	} else if m.yourCallPeekAt(x, y) {
		m.peekPanY += delta
		return
	}
	*scroll = max(*scroll+delta, 0)
	*pinned = true
}

func (m *Model) yourCallPeekAt(x, y int) bool {
	o := m.yourCall
	x -= o.left
	if o.listW > 0 {
		x -= o.listW + 1
	}
	i := y - o.top - o.lead
	j := o.detailScroll + i
	if i < 0 || j >= len(o.detailRows) {
		return false
	}
	row := o.detailRows[j]
	return row.kind == rowPeek && x >= m.widthMethod.StringWidth(row.runs[0].Text) &&
		x < runsWidth(m.widthMethod, row.runs)
}

// flowParts lays parts out on rows of width cells: a part that does not fit
// after the others starts a new row, and a part wider than a row wraps.
// Header parts can drop their leading separators when they start a new row.
func flowParts(wm ansi.Method, parts []run, width int, trimSeparators bool) [][]run {
	var rows [][]run
	var cur []run
	used := 0
	for i, p := range parts {
		w := wm.StringWidth(p.Text)
		if i > 0 && used+w > width {
			rows, cur, used = append(rows, cur), nil, 0
		}
		if trimSeparators && used == 0 && i > 0 {
			p.Text = strings.TrimLeft(p.Text, " ·")
			w = wm.StringWidth(p.Text)
		}
		if w <= width-used {
			cur, used = append(cur, p), used+w
			continue
		}
		for n, l := range wrapPlain(wm, p.Text, width) {
			if n > 0 {
				rows, cur = append(rows, cur), nil
			}
			piece := p
			piece.Text = l
			cur, used = append(cur, piece), wm.StringWidth(l)
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows
}
