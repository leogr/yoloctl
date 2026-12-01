package chatui

import (
	"crypto/rand"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// backEntry is a place a jump left (back) or a return left (forward),
// identified by messages, not rows. A window source keeps only its anchor's
// ID; going to a window replaced since fetches the page around it again.
type backEntry struct {
	channel string
	filter  *messageFilter
	focus   focusMode
	at      position
	window  bool
	seq     uint64 // identifies the entry while a move to it is fetched
	// target is the key of the message the move landed on: the back chip
	// is drawn on it. via is the link in this place that led on, where the
	// forward chip is drawn once the reader is back here.
	target string
	via    *linkVia
}

// linkVia is a clicked link to a message: the message holding it, the
// message it opens, and the link token itself (which of the message's
// references to that message it is, see linkToken), so the chip follows the
// clicked one through wrapping, previews and drawings.
type linkVia struct{ key, to, token string }

// snapshot is the visible view as a back entry.
func (m *Model) snapshot() backEntry {
	return backEntry{channel: m.name, filter: m.filter, focus: m.focus, at: m.here(), window: m.win != nil}
}

// pushBack records where a jump started, once the jump shows its target. A
// new jump starts a new path: the places ahead are dropped.
func (m *Model) pushBack(e backEntry) {
	m.fwd = nil
	m.appendBack(e)
}

func (m *Model) appendBack(e backEntry) {
	m.backSeq++
	e.seq = m.backSeq
	e.target = m.selectedKey()
	m.back = append(m.back, e)
}

func (m *Model) appendForward(e backEntry) {
	m.backSeq++
	e.seq = m.backSeq
	m.fwd = append(m.fwd, e)
}

// dropBack forgets where jumps started, and a return to one being fetched.
// It keeps the places ahead: being at the latest messages, the one case
// that calls it alone, is where going back usually lands.
func (m *Model) dropBack() {
	m.back = nil
	if r := m.reference; r != nil && r.back != nil {
		m.clearReference()
	}
}

// dropHistory forgets both directions: a channel chosen by hand, Jump to
// latest, a reconnect or a new session.
func (m *Model) dropHistory() {
	m.dropBack()
	m.fwd = nil
	if r := m.reference; r != nil && r.forward != nil {
		m.clearReference()
	}
}

// goBack returns to the last back entry. It reports false with nothing to
// go back to. An entry stays until the return applies: a return that must
// fetch its page leaves the view as it is until that page arrives. The place
// it leaves becomes the forward entry, then.
func (m *Model) goBack() (tea.Cmd, bool) {
	if len(m.back) == 0 {
		return nil, false
	}
	e := m.back[len(m.back)-1]
	m.cancelJump()
	leave := m.snapshot()
	leave.via = e.via
	cmd, ok := m.move(e, func() { m.back = m.back[:len(m.back)-1] }, func() { m.appendForward(leave) }, false)
	if ok {
		return cmd, true
	}
	r := &referenceLookup{id: rand.Text(), target: e.lookupID(), back: &e, origin: leave}
	m.reference = r
	m.say(levelWait, "Going back…")
	return m.requestPage(r, m.views[strings.ToLower(e.channel)].name), true
}

// goForward goes to the last forward entry, the mirror of goBack: the place
// it leaves becomes a back entry, and a page that must be fetched first is
// fetched by the saved message ID.
func (m *Model) goForward() (tea.Cmd, bool) {
	if len(m.fwd) == 0 {
		return nil, false
	}
	e := m.fwd[len(m.fwd)-1]
	m.cancelJump()
	leave := m.snapshot()
	leave.via = e.via
	cmd, ok := m.move(e, func() { m.fwd = m.fwd[:len(m.fwd)-1] }, func() { m.appendBack(leave) }, true)
	if ok {
		return cmd, true
	}
	r := &referenceLookup{id: rand.Text(), target: e.lookupID(), forward: &e, origin: leave}
	m.reference = r
	m.say(levelWait, "Going forward…")
	return m.requestPage(r, m.views[strings.ToLower(e.channel)].name), true
}

// cancelJump stops a jump to a message still being fetched, or waiting for
// its channel's join: moving back or forward supersedes it, so its late page
// or join confirmation cannot take the reader away. The join itself, and
// the membership it brings, go on.
func (m *Model) cancelJump() {
	if r := m.reference; r != nil {
		m.clearReference()
	}
	if m.joinSwitch.ref != "" {
		m.joinSwitch = joinSwitch{}
	}
}

// lookupID is the message a fetch for the entry asks for.
func (e backEntry) lookupID() string {
	if e.at.anchorID != "" {
		return e.at.anchorID
	}
	return e.at.selectedID
}

// move goes to e when the chat holds its place: pop removes it from its
// list, done records the place left. It reports false when the page must be
// fetched first; then nothing has changed.
func (m *Model) move(e backEntry, pop, done func(), forward bool) (tea.Cmd, bool) {
	v := m.views[strings.ToLower(e.channel)]
	id := e.lookupID()
	switch {
	case v == nil:
		pop()
		return nil, true
	case !e.window || e.at.follow || v.holds(id) || v.holdsKey(e.at.anchorKey):
		// Forward to a live-list place that is gone fetches it by ID
		// rather than landing on the oldest message.
		if forward && !e.window && !e.at.follow && id != "" && !v.holds(id) && !v.holdsKey(e.at.anchorKey) && m.opts.LoadWindow != nil && m.connected {
			return nil, false
		}
		pop()
		if v != m.cur {
			m.switchTo(v.name)
			m.clearInfo()
		}
		if !e.window || e.at.follow || m.indexOf(e.at.anchorKey) < 0 && m.indexOfID(id) < 0 {
			m.endWindow() // the place is in the live list
		}
		m.restore(e)
		done()
		return nil, true
	case id == "" || m.opts.LoadWindow == nil:
		// Nothing to fetch it with: its earlier place is gone.
		pop()
		return nil, true
	case !m.connected || v.deleted || v.membership != "joined":
		where := "back"
		if forward {
			where = "forward"
		}
		m.say(levelNotice, "Can't go "+where+" to that message until "+v.name+" is joined and connected")
		return nil, true
	}
	return nil, false
}

// restore puts the shown list back at e: its filter first, then the
// reading position, selection and focus.
func (m *Model) restore(e backEntry) {
	if m.filter != e.filter {
		m.applyFilter(e.filter)
	}
	m.focus = e.focus
	if !m.placeAt(e.at) && e.at.follow {
		m.follow = true
	}
	if m.follow {
		m.unread, m.unreadMentions = 0, 0
	}
	if m.focus == focusMessages && !m.picked {
		m.focus = focusComposer
	}
}
