package chatui

import (
	"crypto/rand"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// PinRequest and PinResultMsg carry a local link identity. A capability or
// reply from another stream cannot grant an action or refresh this one.
type PinRequest struct {
	Link   uint64
	Action chatstream.Action
}

type PinResultMsg struct {
	Link  uint64
	Event chatstream.Event
}

type PinSnapshot struct {
	Link uint64
	Mark chatstream.PinMark
}

type knownPin struct {
	revision uint64
	state    string
}

type channelPins struct {
	marks                        map[string]knownPin
	floor, latest                uint64
	joined, roster, need, failed bool
	// count is how many pins the room listed in full at revision
	// countRev; the panel shows it while that revision is current.
	count    int
	countRev uint64
	counted  bool
}

// pinCount is the shown channel's number of pins, known once the room
// listed them all and while no later pin revision arrived.
func (v *channelView) pinCount() (int, bool) {
	return v.pins.count, v.pins.counted && v.pins.countRev == v.pins.latest
}

type pinList struct {
	channel string
	all     bool
	groups  []*pinGroup
}

type pinGroup struct {
	channel          string
	items            []chatstream.PinItem
	next, ask, retry string
	error            string
	generation       uint64
	revision         uint64
	loaded, denied   bool
}

func (l *pinList) group(channel string) *pinGroup {
	if l != nil {
		for _, g := range l.groups {
			if g.channel == channel {
				return g
			}
		}
	}
	return nil
}

type pendingPin struct {
	chatstream.Action
	floor      uint64 // revision floor when this request started
	group      *pinGroup
	generation uint64
}

func (a *pendingPin) matches(g *pinGroup) bool {
	return a != nil && g != nil && a.group == g && a.generation == g.generation
}

type pinView struct {
	link    uint64
	enabled bool
	readAll bool
	pending *pendingPin
	list    *pinList
}

const pinnedPageSize = 20

func (m *Model) clearPins() {
	m.resetPins()
	m.pins.enabled, m.pins.readAll = false, false
}

func (m *Model) resetPins() {
	m.pins.pending, m.pins.list = nil, nil
	m.closePinned()
	for _, v := range m.views {
		if len(v.pins.marks) > 0 {
			v.generation++
		}
		v.pins = channelPins{}
	}
}

func (m *Model) pinNewLink(link uint64) {
	if link > m.pins.link {
		m.clearPins()
		m.pins.link = link
	}
}

func (m *Model) pinConnection(msg ConnectionMsg) {
	if msg.PinLink != 0 && msg.PinLink < m.pins.link {
		return
	}
	m.pinNewLink(msg.PinLink)
	if !msg.Connected || !msg.ChannelPins {
		m.clearPins()
		return
	}
	m.pins.enabled = msg.PinLink != 0
	m.pins.readAll = m.pins.enabled && msg.ChannelPinReads
}

func (m *Model) pinsAvailable(v *channelView) bool {
	return m.pins.enabled && m.connected && m.opts.Pins != nil && v != nil && !v.deleted && v.membership == "joined" && v.pins.joined
}

func (m *Model) pinListAvailable() bool {
	return m.pinsAvailable(m.cur) || m.pins.readAll && m.connected && m.opts.Pins != nil
}

func (m *Model) pinMembership(msg MembershipMsg) {
	name := strings.ToLower(msg.Channel)
	v := m.views[name]
	if msg.State == "joined" && v != nil && !v.deleted {
		v.pins.joined, v.pins.need, v.pins.failed = true, true, false
		m.syncPinGroups()
		if g := m.pins.list.group(name); g != nil && g.denied {
			m.refreshPinGroup(g)
		}
		return
	}
	if v != nil {
		v.pins = channelPins{}
		v.generation++
	}
	if m.pins.readAll {
		if msg.State == "kicked" || msg.State == "archived" || msg.State == "deleted" || msg.State == "unknown" {
			m.dropPinGroup(name)
		}
		return
	}
	if m.pins.list != nil && m.pins.list.channel == name {
		m.pins.list = nil
		m.closePinned()
	}
	if a := m.pins.pending; a != nil && a.Channel == name {
		m.pins.pending = nil
	}
}

func (m *Model) pinChannelSelected() {
	if m.pins.list != nil && m.pins.list.channel != m.name {
		m.pins.list = nil
		m.closePinned()
	}
	if m.pinsAvailable(m.cur) {
		m.cur.pins.need, m.cur.pins.failed = true, false
	}
}

func (m *Model) pinHistory(msg Message) {
	v := m.channelView
	if !m.pinsAvailable(v) || msg.ID == "" || msg.Delivery != Confirmed || !v.holds(msg.ID) {
		return
	}
	if p := msg.Pin; p != nil && p.Link == m.pins.link && msg.Replay {
		state := "unpinned"
		if p.Mark.Pinned {
			state = "pinned"
		}
		m.setPin(v, msg.ID, p.Mark.Revision, state)
	}
	if _, known := v.pins.marks[msg.ID]; !known {
		v.pins.need = true
	}
}

func (m *Model) pinHistoryWindow(msg WindowPageMsg) {
	if msg.Err != nil {
		return
	}
	m.within(msg.Channel, func() {
		for _, row := range msg.Messages {
			m.pinHistory(row)
		}
	})
}

func (m *Model) setPin(v *channelView, id string, revision uint64, state string) {
	old, known := v.pins.marks[id]
	if revision < v.pins.floor || known && revision <= old.revision || !known && !v.holds(id) {
		return
	}
	if v.pins.marks == nil {
		v.pins.marks = make(map[string]knownPin)
	}
	v.pins.marks[id] = knownPin{revision, state}
	if !known || old.state != state {
		v.generation++
	}
}

func (m *Model) pinCall(kind, channel string, query chatstream.PinQuery) tea.Cmd {
	a := chatstream.Action{ID: rand.Text(), Kind: kind, Channel: channel, Pins: &query}
	pending := &pendingPin{Action: a}
	if v := m.views[channel]; v != nil {
		pending.floor = v.pins.floor
	}
	m.pins.pending = pending
	return m.opts.Pins(PinRequest{Link: m.pins.link, Action: a})
}

func (m *Model) settlePins() tea.Cmd {
	if m.pins.pending != nil {
		return nil
	}
	if list := m.pins.list; list != nil && list.channel == m.name && m.overlay != nil && m.overlay.kind == overlayPinned {
		if group := list.nextRequest(); group != nil {
			cursor := group.ask
			group.ask = ""
			kind := chatstream.PinsList
			if list.all {
				kind = chatstream.PinsRead
			}
			cmd := m.pinCall(kind, group.channel, chatstream.PinQuery{Cursor: cursor, Limit: pinnedPageSize})
			m.pins.pending.group, m.pins.pending.generation = group, group.generation
			return cmd
		}
	}
	if !m.pinsAvailable(m.cur) {
		return nil
	}
	v := m.cur
	if !v.pins.need || v.pins.failed {
		return nil
	}
	var ids []string
	add := func(rows []Message) {
		for _, msg := range rows {
			if msg.Delivery != Confirmed || slices.Contains(ids, msg.ID) {
				continue
			}
			if _, known := v.pins.marks[msg.ID]; known || !chatstream.PinStateRequestFits(v.name, []string{msg.ID}) {
				continue
			}
			if !chatstream.PinStateRequestFits(v.name, append(ids, msg.ID)) {
				return
			}
			ids = append(ids, msg.ID)
		}
	}
	for _, rows := range v.lists() {
		add(rows)
	}
	if len(ids) == 0 {
		v.pins.need = false
		return nil
	}
	return m.pinCall(chatstream.PinsState, v.name, chatstream.PinQuery{MsgIDs: ids})
}

func (m *Model) pinResult(msg PinResultMsg) {
	e := msg.Event
	if msg.Link != m.pins.link || e.Pins == nil {
		return
	}
	p := e.Pins
	if p.Kind == "gap" {
		m.resetPins()
		return
	}
	v := m.views[e.Channel]
	if p.Kind == "update" || p.Kind == "invalidate" {
		if !m.pinsAvailable(v) {
			return
		}
	} else {
		a := m.pins.pending
		if a == nil || e.ID != a.ID || e.Channel != a.Channel || e.Action != a.Kind {
			return
		}
		m.pins.pending = nil
		if a.Kind == chatstream.PinsList || a.Kind == chatstream.PinsRead {
			m.receivePinList(v, a, e)
			return
		}
		if !m.pinsAvailable(v) {
			return
		}
		if e.Err != nil {
			m.pinRequestFailed(v, a, e)
			return
		}
	}
	switch p.Kind {
	case "invalidate":
		if p.Revision <= v.pins.floor {
			return
		}
		v.pins.floor = p.Revision
		for id, mark := range v.pins.marks {
			if mark.revision < v.pins.floor {
				delete(v.pins.marks, id)
				v.generation++
			}
		}
		v.pins.need, v.pins.failed = true, false
		m.pinListChanged(v, p.Revision)
		return
	case "update":
		m.setPin(v, p.MsgID, p.Revision, p.Status)
		m.pinListChanged(v, p.Revision)
		return
	}
	switch p.Kind {
	case "state":
		for _, row := range p.States {
			m.setPin(v, row.MsgID, p.Revision, row.State)
		}
	case "ack":
		m.setPin(v, p.MsgID, p.Revision, p.Status)
		m.pinListChanged(v, p.Revision)
		if v == m.cur {
			text := "Message unpinned"
			if p.Status == "pinned" {
				text = "Message pinned"
			}
			m.say(levelOK, text)
		}
	}
}

func (m *Model) pinRequestFailed(v *channelView, a *pendingPin, e chatstream.Event) {
	switch a.Kind {
	case chatstream.PinsState:
		// Invalidation can schedule a fresh read while this one is pending.
		// Only a failure at the current revision floor can stop that refresh.
		if a.floor == v.pins.floor {
			v.pins.failed = true
		}
	case chatstream.PinsAdd, chatstream.PinsRemove:
		if e.State == "uncertain" {
			delete(v.pins.marks, a.Pins.MsgID)
			v.pins.need, v.pins.failed = true, false
			v.generation++
		}
		if v == m.cur {
			m.say(levelError, oneLine(e.Err.Error()))
		}
	}
}

func (m *Model) pinListChanged(v *channelView, revision uint64) {
	if revision <= v.pins.latest {
		return
	}
	v.pins.latest = revision
	if g := m.pins.list.group(v.name); g != nil && !g.denied {
		m.refreshPinGroup(g)
	}
}

func (l *pinList) nextRequest() *pinGroup {
	for _, g := range l.groups {
		if g.ask != "" && g.ask != "*" {
			return g
		}
	}
	for _, g := range l.groups {
		if g.ask == "*" {
			return g
		}
	}
	return nil
}

func (m *Model) refreshPinGroup(g *pinGroup) {
	restore := m.keepPinSelection()
	*g = pinGroup{channel: g.channel, ask: "*", generation: g.generation + 1}
	restore()
}

func (m *Model) dropPinGroup(channel string) {
	if g := m.pins.list.group(channel); g != nil {
		restore := m.keepPinSelection()
		*g = pinGroup{channel: channel, denied: true, generation: g.generation + 1}
		restore()
	}
	if r := m.reference; r != nil && r.pinned && r.pinChannel == channel {
		m.clearReference()
		m.say(levelWarn, "Couldn't open that message: "+channel+" is unavailable")
	}
}

func (m *Model) receivePinList(v *channelView, a *pendingPin, e chatstream.Event) {
	l := m.pins.list
	g := l.group(a.Channel)
	if !a.matches(g) {
		return
	}
	cursor := a.Pins.Cursor
	if e.Err != nil {
		switch {
		case e.Code == chatstream.PinAccessDenied && l.all:
			m.dropPinGroup(a.Channel)
		case e.Code == "STALE_CURSOR" && cursor != "*":
			m.refreshPinGroup(g)
		default:
			restore := m.keepPinSelection()
			g.error, g.retry = oneLine(e.Err.Error()), cursor
			restore()
		}
		return
	}
	p := e.Pins
	if p.Kind != "list" {
		return
	}
	if v != nil && (p.Revision < v.pins.latest || p.Revision < v.pins.floor) ||
		cursor != "*" && (cursor != g.next || p.Revision != g.revision) {
		m.refreshPinGroup(g)
		return
	}
	restore := m.keepPinSelection()
	if cursor == "*" {
		g.items = nil
	}
	g.items = append(g.items, p.Items...)
	g.next, g.loaded, g.error, g.retry, g.revision = p.Next, true, "", "", p.Revision
	if m.pinsAvailable(v) {
		v.pins.latest = max(v.pins.latest, p.Revision)
		if !l.all && g.next == "" {
			v.pins.count, v.pins.countRev, v.pins.counted = len(g.items), v.pins.latest, true
		}
	}
	restore()
}

func (m *Model) openPinned() {
	if !m.pinListAvailable() {
		return
	}
	m.yourCall = nil
	m.cur.pins.need, m.cur.pins.failed = true, false
	list := &pinList{channel: m.name, all: m.pins.readAll}
	if !list.all {
		list.groups = []*pinGroup{{channel: m.name, ask: "*"}}
	}
	m.openOverlay(overlayState{kind: overlayPinned})
	m.pins.list = list
	m.syncPinGroups()
}

func (m *Model) syncPinGroups() {
	list := m.pins.list
	if list == nil || !list.all {
		return
	}
	restore := m.keepPinSelection()
	previous := list.groups
	list.groups = nil
	appendGroup := func(name string) {
		if v := m.views[name]; v != nil && (v.deleted || v.membership == "kicked" || v.membership == "archived" || v.membership == "unknown") {
			return
		}
		for _, g := range previous {
			if g.channel == name {
				list.groups = append(list.groups, g)
				return
			}
		}
		list.groups = append(list.groups, &pinGroup{channel: name, ask: "*"})
	}
	if _, ok := m.catalogInfo[list.channel]; ok || len(m.catalogOrder) == 0 {
		appendGroup(list.channel)
	}
	for _, name := range m.catalogOrder {
		if name != list.channel {
			appendGroup(name)
		}
	}
	if r := m.reference; r != nil && r.pinned && list.group(r.pinChannel) == nil {
		m.clearReference()
	}
	restore()
}

func (m *Model) closePinned() {
	if m.overlay != nil && m.overlay.kind == overlayPinned {
		m.overlay = nil
	}
	if m.reference != nil && m.reference.pinned {
		m.clearReference()
	}
}

func (m *Model) pinnedMark(msg *Message) bool {
	return m.pinsAvailable(m.channelView) && m.channelView.pins.marks[msg.ID].state == "pinned"
}

func (m *Model) pinAction(msg *Message) (messageAction, bool) {
	if !m.pinsAvailable(m.cur) || !m.cur.pins.roster || msg.Delivery != Confirmed || msg.ID == "" ||
		!slices.ContainsFunc(m.members, func(r Member) bool {
			return r.Op && r.Account != "" && r.Account == m.opts.Account && strings.EqualFold(r.Nick, m.opts.Nick)
		}) {
		return messageAction{}, false
	}
	switch m.cur.pins.marks[msg.ID].state {
	case "pinned":
		return messageAction{"unpin:" + msg.ID, "Unpin", ""}, true
	case "unpinned":
		return messageAction{"pin:" + msg.ID, "Pin", ""}, true
	default:
		return messageAction{}, false
	}
}

// pinMark is a message's pin mark (leogr's pick, #ux m:GfrQqJINR52ltUAEq6-ppg).
const pinMark = "⊡"

// pinMarkRuns is the mark after a message's header labels.
func pinMarkRuns(st spaceview.Style, id string) []run {
	gap := st
	gap.FG = 0
	return []run{deco("  ", gap), {Text: pinMark, Style: st, Act: action{Kind: actPin, Value: id}}}
}

// hoverPinMark reports whether the pointer's message shows the blue pin
// mark: a message that is not pinned, under the pointer, for a channel
// operator of a room that has pins (pinAction offers Pin to nobody else).
func (m *Model) hoverPinMark(row transcriptRow) (*Message, bool) {
	if row.kind != rowHeader || row.key == "" || row.key != m.pointerMsg {
		return nil, false
	}
	i := m.indexOf(row.key)
	if i < 0 {
		return nil, false
	}
	msg := &m.messages[i]
	a, ok := m.pinAction(msg)
	return msg, ok && strings.HasPrefix(a.id, "pin:")
}

// hoverMarkWidth is the cells the blue mark adds to row (hoverRow), or 0.
func (m *Model) hoverMarkWidth(row transcriptRow) int {
	if _, ok := m.hoverPinMark(row); !ok || m.drag.active {
		return 0
	}
	return runsWidth(m.widthMethod, pinMarkRuns(spaceview.Style{}, ""))
}

// pinClick is the mark's action, from a click or Alt+T: pin or unpin for a
// channel operator, with the room's confirmation as today; for anyone else
// a pinned message's mark opens the Pinned list.
func (m *Model) pinClick(msg *Message) tea.Cmd {
	if msg == nil {
		return nil
	}
	if a, ok := m.pinAction(msg); ok {
		return m.changePin(msg, a.id)
	}
	if m.pinnedMark(msg) {
		m.openPinned()
	}
	return nil
}

func pinActionID(id string) bool {
	return strings.HasPrefix(id, "pin:") || strings.HasPrefix(id, "unpin:")
}

func (m *Model) changePin(msg *Message, id string) tea.Cmd {
	a, ok := m.pinAction(msg)
	if !ok || a.id != id || m.compact() {
		return nil
	}
	if m.pins.pending != nil {
		m.say(levelInfo, "Wait for the current pin request")
		return nil
	}
	kind := chatstream.PinsAdd
	if strings.HasPrefix(id, "unpin:") {
		kind = chatstream.PinsRemove
	}
	return m.pinCall(kind, m.name, chatstream.PinQuery{MsgID: msg.ID})
}

// pinGroupActions excludes headings and notices from keyboard and mouse actions.
func pinGroupActions(g *pinGroup) int {
	if g.denied {
		return 0
	}
	n := len(g.items)
	if g.next != "" || g.retry != "" {
		n++
	}
	return n
}

func (m *Model) pinListCount() (int, bool) {
	if !m.pins.readAll {
		return m.cur.pinCount()
	}
	list := m.pins.list
	if list == nil || m.overlay == nil || m.overlay.kind != overlayPinned {
		return 0, false
	}
	count := 0
	for _, g := range list.groups {
		if g.denied {
			continue
		}
		if !g.loaded || g.next != "" || g.error != "" || g.ask != "" || m.pins.pending.matches(g) {
			return 0, false
		}
		count += len(g.items)
	}
	return count, true
}

func (m *Model) pinRows() int {
	if list := m.pins.list; list != nil {
		n := 0
		for _, g := range list.groups {
			n += pinGroupActions(g)
		}
		return n
	}
	return 0
}

func (m *Model) pinRow(index int) (*pinGroup, int) {
	if list := m.pins.list; list != nil && index >= 0 {
		for _, g := range list.groups {
			n := pinGroupActions(g)
			if index < n {
				return g, index
			}
			index -= n
		}
	}
	return nil, 0
}

func (m *Model) pinRowID(index int) string {
	g, index := m.pinRow(index)
	if g == nil {
		return ""
	}
	key := g.channel + ":"
	if index < len(g.items) {
		return "pin:" + key + g.items[index].MsgID
	}
	if g.retry != "" {
		return "retry:" + key + g.retry
	}
	return "more:" + key + g.next
}

func (m *Model) keepPinSelection() func() {
	o := m.overlay
	if o == nil || o.kind != overlayPinned {
		return func() {}
	}
	old := m.pinRowID(o.index)
	return func() {
		if m.overlay != o {
			return
		}
		n := m.pinRows()
		for i := 0; old != "" && i < n; i++ {
			if m.pinRowID(i) == old {
				o.index = i
				return
			}
		}
		o.index = min(o.index, max(n-1, 0))
	}
}

func (m *Model) activatePinned(index int) tea.Cmd {
	l := m.pins.list
	g, index := m.pinRow(index)
	if l == nil || g == nil || !m.pinListAvailable() || l.channel != m.name || m.compact() {
		return nil
	}
	if index < len(g.items) {
		if !l.all {
			m.overlay = nil
			return m.lookupReferenceFor(g.items[index].MsgID, true, nil)
		}
		return m.openChannelPin(g.channel, g.items[index].MsgID)
	}
	if m.pins.pending.matches(g) {
		return nil
	}
	restore := m.keepPinSelection()
	g.ask = g.next
	if g.retry != "" {
		g.ask = g.retry
	}
	g.error, g.retry = "", ""
	restore()
	return nil
}
