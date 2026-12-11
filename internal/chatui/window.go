package chatui

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// WindowPageMsg completes one window page request: the whole page, as its
// history batch closed, or Err. It reuses HistoryRequest.ID.
type WindowPageMsg struct {
	ID, Channel string
	Messages    []Message
	Err         error
}

// A window is a page of older history a channel shows in place of its live
// list, because a jump's target is not in that list and loading back to it
// is bounded by the display limits. The live list is set aside and keeps
// receiving messages (see onLive); the window pages at its own edges.
type window struct {
	// live is the list not shown: the live list, except while onLive runs
	// on it (swapped), when it holds the window's own list.
	live    messageList
	swapped bool
	// edge is the one pending edge request; a reply with another ID, or for
	// a window shown since, is ignored.
	edge *windowEdge
	// start: no older history. end: an AFTER page reached nothing and no
	// live row; a later live message re-arms it.
	start, end bool
}

type windowEdge struct {
	id, cursor, liveTail string
	after                bool
	wait                 uint64
}

// onLive runs f on the live list, also when a window shows in its place.
func (m *Model) onLive(f func()) {
	w := m.win
	if w == nil || w.swapped {
		f()
		return
	}
	m.messageList, w.live, w.swapped = w.live, m.messageList, true
	defer func() { m.messageList, w.live, w.swapped = w.live, m.messageList, false }()
	f()
}

// liveList is the live list, shown or set aside.
func (v *channelView) liveList() *messageList {
	if v.win != nil && !v.win.swapped {
		return &v.win.live
	}
	return &v.messageList
}

func (v *channelView) liveMessages() []Message {
	return v.liveList().messages
}

// edgeID is the ordered message nearest the list's bottom or top edge.
func (m *Model) edgeID(after bool) string {
	return historyEdgeID(m.messages, after)
}

func historyEdgeID(rows []Message, after bool) string {
	for i := range rows {
		if after {
			i = len(rows) - 1 - i
		}
		if row := rows[i]; orderedHistoryRow(row) {
			return row.ID
		}
	}
	return ""
}

// lists is the channel's lists: the one in the view, and the one beside it.
func (v *channelView) lists() [][]Message {
	if v.win == nil {
		return [][]Message{v.messages}
	}
	return [][]Message{v.messages, v.win.live.messages}
}

// holdsKey reports whether either list of the channel has a message with key.
func (v *channelView) holdsKey(key string) bool {
	for _, list := range v.lists() {
		if slices.ContainsFunc(list, func(msg Message) bool { return messageKey(msg) == key }) {
			return true
		}
	}
	return false
}

// holds reports whether either list of the channel has message id.
func (v *channelView) holds(id string) bool {
	for _, list := range v.lists() {
		if slices.ContainsFunc(list, func(msg Message) bool { return msg.ID == id }) {
			return true
		}
	}
	return false
}

// showWindow shows page in place of the live list. A window shown already is
// replaced; its live list stays set aside. The reading position is the
// caller's to set.
func (m *Model) showWindow(page []Message) {
	var replaced []Message
	if m.win == nil {
		m.captureAnchor()
		live := m.messageList
		// While set aside the live list is not at its tail: arrivals count
		// as unread (incoming) until the reader returns to it.
		live.follow = false
		m.win = &window{live: live}
	} else {
		replaced = m.messages
		m.cancelWindowEdge()
	}
	m.win.start, m.win.end = false, false
	m.messageList = messageList{messages: slices.Clone(page), selected: -1}
	for _, msg := range page {
		m.observeAnswer(msg)
	}
	m.carryRows(m.win.live.messages, m.messages)
	m.release(replaced)
	m.drag = dragState{}
	m.touch()
}

// carryRows gives the copies in to of the confirmed messages in from their
// opened table rows where the two keys differ: the reader's own message has
// its client key in the live list and its server key in a history page.
func (m *Model) carryRows(from, to []Message) {
	if len(m.tableRows) == 0 {
		return
	}
	keys := make(map[string]string, len(to))
	for _, msg := range to {
		if msg.ID != "" {
			keys[msg.ID] = messageKey(msg)
		}
	}
	for _, msg := range from {
		src := messageKey(msg)
		dst, ok := keys[msg.ID]
		rows, open := m.tableRows[src]
		if msg.ID == "" || !ok || dst == src || !open {
			continue
		}
		m.tableRows[dst] = maps.Clone(rows)
		if b, ok := m.bodyCache[dst]; ok {
			b.width = -1 // lay it out again with those rows open
			m.bodyCache[dst] = b
		}
	}
}

// release drops the rendered bodies and table-row state of messages that
// neither list holds any more, as eviction does for one message.
func (m *Model) release(gone []Message) {
	if len(gone) == 0 {
		return
	}
	held := map[string]bool{}
	for _, list := range m.lists() {
		for _, msg := range list {
			held[messageKey(msg)] = true
		}
	}
	for _, msg := range gone {
		if key := messageKey(msg); !held[key] {
			delete(m.channelView.pins.marks, msg.ID)
			delete(m.bodyCache, key)
			delete(m.tableRows, key)
			delete(m.choices, key)
			delete(m.pictureLinks, key)
			delete(m.postedPictures.failed, key)
		}
	}
}

// endWindow shows the live list again. Its reading position is the caller's
// to set; the layout it had is stale.
func (m *Model) endWindow() {
	gone := m.closeWindow()
	m.carryRows(gone, m.messages)
	m.release(gone)
}

// closeWindow shows the live list again and returns the window's messages,
// for the caller to release once what the live list holds is complete.
func (m *Model) closeWindow() []Message {
	if m.win == nil {
		return nil
	}
	m.cancelWindowEdge()
	gone := m.messages
	m.messageList, m.win = m.win.live, nil
	m.lastTranscript, m.lastRows = nil, 0
	m.drag = dragState{}
	m.touch()
	return gone
}

// heldBeside reports whether the list beside the one in use, if any, has a
// message with key: its rendered body and table rows are still needed.
func (m *Model) heldBeside(key string) bool {
	return m.win != nil && slices.ContainsFunc(m.win.live.messages, func(msg Message) bool { return messageKey(msg) == key })
}

// liveJoin finds where page meets live: page[s:] is the run of live
// messages from p on, by ID. Only a suffix of the page can meet the live
// list without a hole between them. After a gap, cached overlap cannot
// establish continuity until the current stream supplies ordered evidence.
func liveJoin(page []Message, live *messageList) (s, p int, ok bool) {
	if live.historyBreakPending {
		return 0, 0, false
	}
	at := make(map[string]int, len(live.messages))
	for i, msg := range live.messages {
		if msg.breakBefore {
			clear(at)
		}
		if msg.ID != "" && !msg.awaitingOrder {
			at[msg.ID] = i
		}
	}
	s = len(page)
	for s > 0 {
		j, in := at[page[s-1].ID]
		if !in || page[s-1].ID == "" || s < len(page) && at[page[s].ID] != j+1 {
			break
		}
		s--
	}
	if s == len(page) {
		return 0, 0, false
	}
	return s, at[page[s].ID], true
}

// listFits reports whether a and b together fit one view's display bounds.
func (m *Model) listFits(a, b []Message) bool {
	n, bytes, lines := 0, 0, 0
	for _, list := range [][]Message{a, b} {
		for _, msg := range list {
			if countsTowardHistoryLimit(msg) {
				n++
			}
			bytes += len(msg.Text)
			lines += logicalLines(msg.Text)
		}
	}
	return n <= m.historyCount() && bytes <= maxHistoryBytes && lines <= maxLogicalLines
}

func orderedHistoryRow(msg Message) bool {
	return msg.ID != "" && !msg.awaitingOrder
}

func countsTowardHistoryLimit(msg Message) bool {
	return orderedHistoryRow(msg) || msg.Delivery == Rejected
}

func (m *Model) historyCount() int {
	if m.opts.HistoryWindowMessages > 0 {
		return m.opts.HistoryWindowMessages
	}
	return maxMessages
}

// mergeable reports the rows of page to put in front of live: only when
// every live row is newer (page meets the live list at its first row) and
// all of them fit, so nothing the page shows is lost.
func (m *Model) mergeable(page []Message, live *messageList) ([]Message, bool) {
	s, p, ok := liveJoin(page, live)
	if !ok || p != 0 || !m.listFits(page[:s], live.messages) {
		return nil, false
	}
	return page[:s], true
}

// prependLive puts older rows in front of the shown live list.
func (m *Model) prependLive(rows []Message) {
	for i := range rows {
		rows[i].Delivery = Confirmed
		m.observeAnswer(rows[i])
	}
	m.messages = append(slices.Clone(rows), m.messages...)
	if m.selected >= 0 {
		m.selected += len(rows)
	}
	m.touch()
}

// position is a reading position and selection carried between lists by
// message ID, since a list's keys can differ (own messages carry a client key).
type position struct {
	anchorID          string
	line, offset      int
	follow            bool
	selectedID        string
	picked            bool
	anchorKey, selKey string
}

func (m *Model) idOf(key string) string {
	if i := m.indexOf(key); i >= 0 {
		return m.messages[i].ID
	}
	return ""
}

func (m *Model) indexOfID(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(m.messages, func(msg Message) bool { return msg.ID == id })
}

// here captures the shown list's position.
func (m *Model) here() position {
	m.captureAnchor()
	p := position{follow: m.follow, picked: m.picked}
	if a := m.anchor; a != nil && !m.follow {
		p.anchorKey, p.anchorID, p.line, p.offset = a.key, m.idOf(a.key), a.line, a.offset
	}
	if m.selected >= 0 && m.selected < len(m.messages) {
		p.selKey, p.selectedID = messageKey(m.messages[m.selected]), m.messages[m.selected].ID
	}
	return p
}

// placeAt restores p on the shown list. It reports whether the anchor was
// found; otherwise the view goes to the oldest message.
func (m *Model) placeAt(p position) bool {
	found := true
	switch {
	case p.follow:
		m.follow, m.anchor = true, nil
	default:
		m.follow = false
		i := m.indexOf(p.anchorKey)
		if i < 0 {
			i = m.indexOfID(p.anchorID)
		}
		if i >= 0 {
			m.anchor = &viewAnchor{key: messageKey(m.messages[i]), line: p.line, offset: p.offset}
		} else {
			m.anchor, m.scroll, found = nil, 0, false
		}
	}
	i := m.indexOf(p.selKey)
	if i < 0 {
		i = m.indexOfID(p.selectedID)
	}
	if i >= 0 {
		m.selected, m.picked = i, p.picked
	} else {
		m.selected, m.picked = max(len(m.messages)-1, -1), false
		if m.focus == focusMessages {
			m.focus = focusComposer
		}
	}
	m.touch()
	return found
}

// mergeWindow ends the window when its rows can go in front of the live
// list, keeping the reading position and selection.
func (m *Model) mergeWindow() bool {
	w := m.win
	if w == nil {
		return false
	}
	rows, ok := m.mergeable(m.messages, &w.live)
	if !ok {
		return false
	}
	at := m.here()
	start := w.start
	rows = slices.Clone(rows)
	gone := m.closeWindow()
	m.prependLive(rows)
	if start || len(rows) != 0 {
		m.historyEnd = start
	}
	m.carryRows(gone, m.messages)
	m.release(gone) // only what the merged list does not hold
	m.placeAt(at)
	m.trimAggregate()
	return true
}

// switchAtShared ends the window when the top row on screen is in the run
// the window shares with the live list: the live list shows from that row
// on, at the same place, so no row is skipped or shown twice.
func (m *Model) switchAtShared() bool {
	w := m.win
	if w == nil || m.scroll >= len(m.lastTranscript) {
		return false
	}
	s, _, ok := liveJoin(m.messages, &w.live)
	if !ok {
		return false
	}
	top := m.lastTranscript[m.scroll]
	if i := m.indexOf(top.key); i < s {
		return false
	}
	at := m.here()
	at.anchorKey, at.anchorID, at.line, at.offset = top.key, m.idOf(top.key), top.line, top.offset
	at.follow = false
	m.endWindow()
	m.placeAt(at)
	return true
}

func (m *Model) historyScrollTop() int {
	if m.follow {
		return max(m.lastRows-m.lastBodyHeight, 0)
	}
	return m.scroll
}

// crossedHistoryGap finds the first separator a gesture would cross.
func (m *Model) crossedHistoryGap(from int, after bool) int {
	lo, hi := min(from, m.scroll), min(max(from, m.scroll), len(m.lastTranscript)-1)
	if lo >= hi {
		return -1
	}
	for i := lo; i <= hi; i++ {
		j := i
		if !after {
			j = hi + lo - i
		}
		row := m.lastTranscript[j]
		if row.line == lineGap {
			return m.indexOf(row.key)
		}
	}
	return -1
}

// seedHistoryWindow leaves the live list in place for arrivals and starts
// paging from the continuous range on the reader's side of the edge.
func (m *Model) seedHistoryWindow(boundary int, after bool) tea.Cmd {
	if m.opts.LoadWindow == nil || !m.connected || m.deleted || m.membership != "joined" {
		return nil
	}
	rows := m.messages[boundary:]
	if after {
		rows = m.messages[:boundary]
		for i := len(rows) - 1; i > 0; i-- {
			if rows[i].breakBefore {
				rows = rows[i:]
				break
			}
		}
	} else {
		for i := 1; i < len(rows); i++ {
			if rows[i].breakBefore {
				rows = rows[:i]
				break
			}
		}
	}
	rows = slices.DeleteFunc(slices.Clone(rows), func(row Message) bool { return !orderedHistoryRow(row) })
	if len(rows) == 0 {
		return nil
	}
	at := m.here()
	at.follow = false
	m.showWindow(rows)
	if !m.placeAt(at) {
		anchor := rows[0]
		if after {
			anchor = rows[len(rows)-1]
		}
		m.anchor = &viewAnchor{key: messageKey(anchor)}
	}
	m.trimAggregate()
	return m.windowEdge(after)
}

// scrollDown moves toward newer messages. In a window, its bottom asks for
// the next page instead of returning to the live tail.
func (m *Model) scrollDown(rows int) tea.Cmd {
	from := m.historyScrollTop()
	unread, mentions := m.unread, m.unreadMentions
	m.moveScroll(rows)
	if m.win == nil {
		if gap := m.crossedHistoryGap(from, true); gap >= 0 {
			cmd := m.seedHistoryWindow(gap, true)
			if m.win != nil {
				m.unread, m.unreadMentions = unread, mentions
			}
			return cmd
		}
		return nil
	}
	if m.mergeWindow() || m.switchAtShared() {
		return nil
	}
	if m.scroll >= max(m.lastRows-m.lastBodyHeight, 0) {
		return m.windowEdge(true)
	}
	return nil
}

// windowEdge requests the page after or before the window, once at a time.
func (m *Model) windowEdge(after bool) tea.Cmd {
	w := m.win
	if w == nil || w.edge != nil || len(m.messages) == 0 {
		return nil
	}
	if !after && w.start {
		m.say(levelInfo, "Beginning of retained history")
		return nil
	}
	if after && w.end || m.opts.LoadWindow == nil || !m.connected || m.deleted || m.membership != "joined" {
		return nil
	}
	cursor := m.edgeID(after)
	if cursor == "" {
		return nil
	}
	label := "Loading older history…"
	if after {
		label = "Loading newer history…"
	}
	w.edge = &windowEdge{id: rand.Text(), cursor: cursor, after: after, wait: m.sayWait(label)}
	m.touch()
	r := HistoryRequest{ID: w.edge.id, Channel: m.name, Window: true}
	if after {
		r.After = cursor
		w.edge.liveTail = historyEdgeID(w.live.messages, true)
	} else {
		r.Before = cursor
	}
	return m.opts.LoadWindow(r)
}

func (m *Model) cancelWindowEdge() {
	if m.win != nil && m.win.edge != nil {
		m.endWait(m.win.edge.wait)
		m.win.edge = nil
		m.touch()
	}
}

func (m *Model) historyAtStart() bool {
	if m.win != nil && !m.win.swapped {
		return m.win.start
	}
	return m.historyEnd
}

// edgePage applies a correlated edge page. Its rows are what the server
// returned after or before the anchor, which they exclude; rows the window
// holds already are dropped.
func (m *Model) edgePage(msg WindowPageMsg) {
	w := m.win
	if w == nil || w.edge == nil || msg.ID != w.edge.id {
		return
	}
	edge := w.edge
	after := edge.after
	ownWait := m.noticeSeq == edge.wait
	m.cancelWindowEdge()
	if m.edgeID(after) != edge.cursor {
		return
	}
	if msg.Err != nil {
		text := "More history is unavailable: " + oneLine(msg.Err.Error())
		if errors.Is(msg.Err, chatstream.ErrHistoryCursorLost) {
			tail := historyEdgeID(w.live.messages, true)
			if tail != "" && tail != edge.cursor {
				text += ". Jump to latest."
			} else {
				text += ". Reopen Chat."
			}
		}
		m.say(levelWarn, text)
		return
	}
	var rows []Message
	for _, r := range msg.Messages {
		if r.ID != "" && m.indexOfID(r.ID) < 0 {
			r.Delivery = Confirmed
			r.Replay = true
			rows = append(rows, r)
		}
	}
	if len(msg.Messages) == 0 {
		if after {
			w.end = edge.liveTail == historyEdgeID(w.live.messages, true)
		} else {
			w.start = true
			m.say(levelInfo, "Beginning of retained history")
		}
		return
	}
	if len(rows) == 0 {
		return
	}
	at := m.here()
	rows = m.historyPageNearest(rows, after)
	for _, row := range rows {
		m.observeAnswer(row)
	}
	if after {
		m.messages = append(m.messages, rows...)
	} else {
		m.messages[0].breakBefore = false
		m.messages = append(rows, m.messages...)
	}
	// The page can bring in the history copy of a message the live list
	// holds with another key: the reader's own, with rows opened there.
	m.carryRows(w.live.messages, rows)
	m.touch()
	if after {
		for len(m.messages) > 1 && !m.listFits(m.messages, nil) {
			m.evict(0)
			w.start = false
		}
	} else {
		for len(m.messages) > 1 && !m.listFits(m.messages, nil) {
			m.evict(len(m.messages) - 1)
			w.end = false
		}
	}
	if !m.placeAt(at) && !after {
		m.anchor = &viewAnchor{key: messageKey(rows[len(rows)-1])}
	}
	if m.filter != nil && ownWait {
		visible, shown := m.shown(m.bindings()), 0
		for _, row := range rows {
			if i := m.indexOfID(row.ID); i >= 0 && visible[i] {
				shown++
			}
		}
		direction := "older"
		if after {
			direction = "newer"
		}
		m.say(levelInfo, fmt.Sprintf("Loaded %d %s messages; %d shown by the filter", len(rows), direction, shown))
	}
	if after {
		m.mergeWindow()
	}
	m.trimAggregate()
}

// historyPageNearest keeps the contiguous part of an oversized page that
// touches the requested cursor.
func (m *Model) historyPageNearest(rows []Message, after bool) []Message {
	for len(rows) > 1 && !m.listFits(rows, nil) {
		if after {
			rows = rows[:len(rows)-1]
		} else {
			rows = rows[1:]
		}
	}
	return rows
}

// visibleKeys are the messages the last frame showed.
func (m *Model) visibleKeys() map[string]bool {
	keys := map[string]bool{}
	for i := m.scroll; i >= 0 && i < len(m.lastTranscript) && i < m.scroll+m.lastBodyHeight; i++ {
		keys[m.lastTranscript[i].key] = true
	}
	return keys
}

// windowEvictOne drops one row of the shown window through the list's own
// eviction: from the edge farther from the reading position, never a row
// on screen or the anchored one (an offscreen pick is released). Dropping
// an edge row re-arms paging at that edge. It reports false when no row may
// go.
func (m *Model) windowEvictOne(keep map[string]bool) bool {
	n := len(m.messages)
	if m.win == nil || m.win.swapped || n <= 1 {
		return false
	}
	m.captureAnchor()
	at := n / 2
	if m.anchor != nil {
		if i := m.indexOf(m.anchor.key); i >= 0 {
			at = i
		}
	}
	edges := []int{0, n - 1}
	if at < n-1-at {
		edges = []int{n - 1, 0}
	}
	for _, i := range edges {
		key := messageKey(m.messages[i])
		if keep[key] || m.anchor != nil && key == m.anchor.key {
			continue
		}
		m.evict(i)
		if i == 0 {
			m.win.start = false
		} else {
			m.win.end = false
		}
		if e := m.win.edge; e != nil && e.after == (i != 0) {
			// Its page would continue from the row just dropped and leave a
			// hole: the read is void, and the next continues from the new edge.
			m.cancelWindowEdge()
		}
		return true
	}
	return false
}
