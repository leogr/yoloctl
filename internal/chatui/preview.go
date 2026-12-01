package chatui

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A reference preview's budget, so several on one line stay short: the
// author's name in cells and the start of the message in runes.
const (
	previewName    = 16
	previewSnippet = 24
)

// previewLabel is how an inline preview shows a loaded message.
func (m *Model) previewLabel(msg *Message) string {
	snippet := strings.Join(strings.Fields(plain(msg.Text)), " ")
	if r := []rune(snippet); len(r) > previewSnippet {
		snippet = string(r[:previewSnippet]) + "…"
	}
	return "↗ " + truncate(m.widthMethod, oneLine(m.author(msg).name), previewName, "…") + ": " + snippet
}

// crossRef is a referenced message loaded in another open channel.
type crossRef struct {
	channel string
	msg     *Message
}

// previewLabelIn is a preview of a message in another channel: the same
// label, naming the channel first.
func (m *Model) previewLabelIn(t crossRef) string {
	return "↗ " + t.channel + " · " + strings.TrimPrefix(m.previewLabel(t.msg), "↗ ")
}

// otherPreviewLists includes the live list behind any open history window.
// The current displayed list is handled by the transcript's own index.
func (m *Model) otherPreviewLists(yield func(string, []Message) bool) {
	for _, name := range m.order {
		v := m.views[name]
		if v == nil {
			continue
		}
		lists := v.lists()
		if v == m.cur {
			name, lists = "", lists[1:]
		}
		for _, list := range lists {
			if len(list) > 0 && !yield(name, list) {
				return
			}
		}
	}
}

// loadedElsewhere maps the messages held outside the displayed list.
func (m *Model) loadedElsewhere(here map[string]int) map[string]crossRef {
	out := map[string]crossRef{}
	for channel, messages := range m.otherPreviewLists {
		for i := range messages {
			id := messages[i].ID
			if _, dup := out[id]; id == "" || dup {
				continue
			}
			if _, local := here[id]; !local {
				out[id] = crossRef{channel: channel, msg: &messages[i]}
			}
		}
	}
	return out
}

// otherLoaded fingerprints the other lists so a preview can change when
// they receive or drop its target. It reads only the counts and edge IDs.
func (m *Model) otherLoaded() uint64 {
	h := fnv.New64a()
	for channel, messages := range m.otherPreviewLists {
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s\x00%s\x00", channel, len(messages), messages[0].ID, messages[len(messages)-1].ID)
	}
	return h.Sum64()
}

// hasRefs reports whether base holds a message reference, the only piece
// previewKeys reads: without one a body has no previews.
func hasRefs(base []displayLine) bool {
	for _, dl := range base {
		for _, p := range dl.Pieces {
			if p.Act.Kind == actRef {
				return true
			}
		}
	}
	return false
}

// previewKeys lists, for message i's references in its target-independent
// lines, the preview each would show ("" stays the token): the cache key
// of its substituted lines. A reference to the message itself and one whose
// exact ID has neither a loaded nor a fetched preview stay tokens. One in a table cell shows
// a cell preview only where whole reports the token drawn in one piece on
// one row (whole nil: never), so the table keeps its layout.
func (m *Model) previewKeys(i int, base []displayLine, loaded map[string]int, whole func(line, lo, hi int) bool, elsewhere ...map[string]crossRef) []string {
	var out []string
	eachRefToken(base, func(n int, dl displayLine, p markdownview.Piece, lo, hi int) {
		var target *Message
		channel := ""
		if j, ok := loaded[p.Act.Value]; ok {
			if j != i {
				target = &m.messages[j]
			}
		} else if len(elsewhere) > 0 {
			if t, ok := elsewhere[0][p.Act.Value]; ok {
				target, channel = t.msg, t.channel
			}
		}
		if target == nil && p.Act.Value != m.messages[i].ID {
			if t := m.fetchedReference(p.Act.Value); t.msg != nil {
				target, channel = t.msg, t.channel
			}
		}
		label := ""
		switch {
		case target == nil:
		case dl.Table == nil && channel == "":
			label = m.previewLabel(target)
		case dl.Table == nil:
			label = m.previewLabelIn(crossRef{channel: channel, msg: target})
		case whole != nil && whole(n, lo, hi):
			name := m.author(target).name
			if channel != "" {
				name = channel
			}
			label = m.previewCell(name, target.Text, m.widthMethod.StringWidth(dl.Text[lo:hi]))
		}
		out = append(out, label)
	})
	return out
}

// eachRefToken calls fn for each reference token in base, in order: once
// per token, whatever pieces it spans, with its line number, its line, its
// first piece and its byte range.
func eachRefToken(base []displayLine, fn func(n int, dl displayLine, p markdownview.Piece, lo, hi int)) {
	for n, dl := range base {
		for k := 0; k < len(dl.Pieces); k++ {
			p := dl.Pieces[k]
			if p.Act.Kind != actRef {
				continue
			}
			end := k
			for end+1 < len(dl.Pieces) && dl.Pieces[end+1].Act == p.Act && dl.Pieces[end+1].Start == dl.Pieces[end].End {
				end++
			}
			k = end
			fn(n, dl, p, p.Start, dl.Pieces[end].End)
		}
	}
}

// refTokenCount is how many entries previewKeys lists for base. It looks
// up no message, so a body can be counted before its message's place in
// the list is known.
func refTokenCount(base []displayLine) int {
	n := 0
	eachRefToken(base, func(int, displayLine, markdownview.Piece, int, int) { n++ })
	return n
}

// previewCellMessage is the most a table cell preview keeps for the
// message before the name gives way.
const previewCellMessage = 10

// previewCell is a reference's preview in a table cell, exactly w cells: the
// reference's own width, so the table's alignment holds. The message keeps
// the cells it needs, up to previewCellMessage; the name (or another
// channel's name) gets the rest and is cut in the middle only when it does
// not fit; the message takes what remains.
func (m *Model) previewCell(name, text string, w int) string {
	wm := m.widthMethod
	snippet := strings.Join(strings.Fields(plain(text)), " ")
	need := min(previewCellMessage, wm.StringWidth(snippet))
	name = middleCut(wm, oneLine(name), w-wm.StringWidth("↗ ")-wm.StringWidth(": ")-need)
	label := truncate(wm, "↗ "+name+": "+snippet, w, "…")
	return label + strings.Repeat(" ", max(w-wm.StringWidth(label), 0))
}

// middleCut shortens s to at most w cells by cutting its middle, keeping
// its start and end, between whole characters.
func middleCut(wm ansi.Method, s string, w int) string {
	if wm.StringWidth(s) <= w {
		return s
	}
	if w < 3 {
		return truncate(wm, s, max(w, 0), "…")
	}
	var gs []string
	var ws []int
	for rest := s; rest != ""; {
		g, cw := ansi.FirstGraphemeCluster(rest, wm)
		gs, ws = append(gs, g), append(ws, cw)
		rest = rest[len(g):]
	}
	room := w - wm.StringWidth("…")
	headRoom := room / 2
	i, used := 0, 0
	for i < len(gs) && used+ws[i] <= headRoom {
		used += ws[i]
		i++
	}
	j, tail := len(gs), 0
	for j > i && used+tail+ws[j-1] <= room {
		tail += ws[j-1]
		j--
	}
	return strings.Join(gs[:i], "") + "…" + strings.Join(gs[j:], "")
}

// substitute shows each reference with a label in keys (in previewKeys
// order) as one dimmed span with the token's own click target.
func substitute(base []displayLine, keys []string, theme spaceview.Theme) []displayLine {
	replacements := make([][]markdownview.Replacement, len(base))
	next := 0
	for n, dl := range base {
		for k := 0; k < len(dl.Pieces); k++ {
			p := dl.Pieces[k]
			if p.Act.Kind != actRef {
				continue
			}
			end := k
			for end+1 < len(dl.Pieces) && dl.Pieces[end+1].Act == p.Act && dl.Pieces[end+1].Start == dl.Pieces[end].End {
				end++
			}
			label := keys[next]
			next++
			if label != "" {
				// A cell preview takes exactly the token's cells and leaves
				// its table's measures alone.
				replacements[n] = append(replacements[n], markdownview.Replacement{Start: p.Start, End: dl.Pieces[end].End, Text: label, Style: spaceview.Style{FG: theme.Dim}, Act: p.Act, Atomic: dl.Table != nil})
			}
			k = end
		}
	}
	lines := markdownview.ApplyReplacements(base, replacements)
	for n, r := range replacements {
		if len(r) > 0 {
			lines[n] = markdownview.MarkFormats(lines[n], theme.Warn)
		}
	}
	return lines
}

// refreshPreviews brings message i's previews up to date with what is
// loaded, before its rows are built. When they change, its lines change: a
// highlight with an end in it clears, since its offsets no longer name the
// same text, and a reading position on one of its lines moves to that
// line's start.
func (m *Model) refreshPreviews(i, width int, loaded map[string]int, elsewhere map[string]crossRef) {
	msg := &m.messages[i]
	key := messageKey(*msg)
	body := m.body(msg, width)
	var whole func(line, lo, hi int) bool
	at := "" // the layout a table's previews were checked against
	if tableRefs(body.base) {
		rows := m.baseRows(key, &body, width)
		whole = func(line, lo, hi int) bool { return markdownview.DrawnWhole(rows, line, lo, hi) }
		at = fmt.Sprint(width, "|", body.baseOpen)
	}
	var proposed []string
	if body.refs {
		proposed = m.previewKeys(i, body.base, loaded, whole, elsewhere)
	}
	same := slices.Equal(proposed, body.proposed) && (at == body.proposedAt || !slices.ContainsFunc(proposed, func(k string) bool { return k != "" }))
	if same || len(body.proposed) == 0 && !slices.ContainsFunc(proposed, func(k string) bool { return k != "" }) {
		if whole != nil {
			m.bodyCache[key] = body // keeps the rows before previews
		}
		return
	}
	keys, lines := proposed, substitute(body.base, proposed, m.theme)
	if whole != nil {
		keys, lines = m.keepTableShapes(key, &body, slices.Clone(proposed), lines, width)
	}
	body.proposed, body.proposedAt, body.keys, body.lines, body.width = proposed, at, keys, lines, -1
	m.bodyCache[key] = body
	m.body(msg, width)
	if m.sel != nil && (m.sel.anchor.key == key || m.sel.focus.key == key) {
		m.sel = nil
	}
	if m.anchor != nil && m.anchor.key == key && m.anchor.line >= 0 {
		m.anchor.offset = 0
	}
}

// tableRefs reports whether a table line holds a reference.
func tableRefs(lines []displayLine) bool {
	for _, dl := range lines {
		if dl.Table != nil && slices.ContainsFunc(dl.Pieces, func(p piece) bool { return p.Act.Kind == actRef }) {
			return true
		}
	}
	return false
}

// layoutOptions are the options the view lays message key's lines out with.
func (m *Model) layoutOptions(key string) markdownview.LayoutOptions {
	return markdownview.LayoutOptions{Method: m.widthMethod, Theme: m.theme, CompactTables: true, OpenTableRows: m.tableRows[key]}
}

// baseRows are message key's rows before previews at width, as the view
// would lay them out: cell previews show only where these draw the
// reference whole. They are kept for the width and opened table rows.
func (m *Model) baseRows(key string, body *cachedBody, width int) []bodyRow {
	open := openRows(m.tableRows[key])
	if body.baseRows == nil || body.baseWidth != width || body.baseOpen != open {
		body.baseRows = markdownview.Layout(markdownview.Document{Lines: body.base}, width, m.layoutOptions(key)).Rows
		body.baseWidth, body.baseOpen = width, open
	}
	return body.baseRows
}

// openRows names a message's opened table rows, in order.
func openRows(open map[markdownview.TableRowID]bool) string {
	var ids []string
	for id, on := range open {
		if on {
			ids = append(ids, id.String())
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

// keepTableShapes drops the cell previews of any table whose rows with
// them would differ from its rows with the references (a layout over its
// output budget, or anything else), or whose lines with them exceed the
// table's existing byte allowance, which a table that fits at its natural
// width is not measured against again. A table keeps its shape and budget
// whatever loads.
func (m *Model) keepTableShapes(key string, body *cachedBody, keys []string, lines []displayLine, width int) ([]string, []displayLine) {
	before := tableShapes(m.widthMethod, body.base, m.baseRows(key, body, width))
	after := tableShapes(m.widthMethod, lines, markdownview.Layout(markdownview.Document{Lines: lines}, width, m.layoutOptions(key)).Rows)
	bytes := map[int]int{}
	for n, dl := range lines {
		if t := tableStart(lines, n); t >= 0 {
			bytes[t] += len(dl.Text)
		}
	}
	dropped := false
	for k, n := range refLines(body.base) {
		t := tableStart(body.base, n)
		if t < 0 || keys[k] == "" {
			continue
		}
		if before[t] != after[t] || bytes[t] > 2*body.base[t].Table.Source+markdownview.TableSlack {
			keys[k], dropped = "", true
		}
	}
	if !dropped {
		return keys, lines
	}
	return keys, substitute(body.base, keys, m.theme)
}

// refLines is the display line of each reference, in previewKeys order.
func refLines(lines []displayLine) []int {
	var out []int
	for n, dl := range lines {
		for k, p := range dl.Pieces {
			if p.Act.Kind == actRef && (k == 0 || dl.Pieces[k-1].Act != p.Act || dl.Pieces[k-1].End != p.Start) {
				out = append(out, n)
			}
		}
	}
	return out
}

// tableStart is the first line of the table line n belongs to, or -1.
func tableStart(lines []displayLine, n int) int {
	if lines[n].Table == nil {
		return -1
	}
	for n > 0 && lines[n-1].Table == lines[n].Table {
		n--
	}
	return n
}

// tableShapes describes each table's rows by what is drawn where, the
// table's first line as key: frames, padding, controls and ellipses as
// shown, and the width of each stretch of message text between them.
func tableShapes(wm ansi.Method, lines []displayLine, rows []bodyRow) map[int]string {
	out := map[int]string{}
	for _, row := range rows {
		t := -1
		if row.Line >= 0 && row.Line < len(lines) {
			t = tableStart(lines, row.Line)
		}
		if t < 0 {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d %v %v|", row.Line, row.Closed, row.Decor)
		text := 0
		for _, r := range row.Runs {
			if r.Copy {
				text += wm.StringWidth(r.Text)
				continue
			}
			if text > 0 {
				fmt.Fprintf(&b, "\x00%d\x00", text)
				text = 0
			}
			b.WriteString(r.Text)
		}
		fmt.Fprintf(&b, "\x00%d\x00\n", text)
		out[t] += b.String()
	}
	return out
}

// refAuthor names the author of the loaded or fetched message and, for a
// cross-channel reference, its channel.
func (m *Model) refAuthor(id string) (author, channel string, ok bool) {
	if id == "" {
		return "", "", false
	}
	if i := m.indexOfID(id); i >= 0 {
		return oneLine(m.author(&m.messages[i]).name), "", true
	}
	for channel, messages := range m.otherPreviewLists {
		if i := slices.IndexFunc(messages, func(msg Message) bool { return msg.ID == id }); i >= 0 {
			return oneLine(m.author(&messages[i]).name), channel, true
		}
	}
	if t := m.fetchedReference(id); t.msg != nil {
		return oneLine(m.author(t.msg).name), t.channel, true
	}
	return "", "", false
}
