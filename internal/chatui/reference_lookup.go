package chatui

import (
	"crypto/rand"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ReferenceLookupMsg completes one request. Empty Message.ID and nil Err
// mean a definite miss in Channel.
type ReferenceLookupMsg struct {
	ID, Channel string
	Message     Message
	Err         error
}

// referenceLookup is the one jump being fetched: first the exact search of
// the joined channels, then the page around the target in the channel that
// has it. Nothing changes on screen until that page arrives complete.
type referenceLookup struct {
	id, target string
	channels   []string // current request first, then the rest of the snapshot
	// page and pageChannel name the page request once the search found it.
	page, pageChannel string
	// origin is the view the click (or the return) left, recorded when the
	// move completes; back or forward is set when the fetch goes to an
	// entry of that list.
	origin          backEntry
	back            *backEntry
	forward         *backEntry
	pinned          bool
	pinChannel      string
	joinID          string
	resumePinLookup bool
}

const (
	noticeOpening = "Opening that message…"
	noticeMissing = "Message not found in your joined channels."
)

// clearReference cancels the fetch in progress, if any, and its line.
func (m *Model) clearReference() {
	if m.reference != nil {
		if m.reference.pinned {
			m.pins.list = nil
		}
		m.clearInfo()
	}
	m.reference = nil
}

func (m *Model) lookupReference(target string, via *linkVia) tea.Cmd {
	return m.lookupReferenceFor(target, false, via)
}

func (m *Model) lookupReferenceFor(target string, pinned bool, via *linkVia) tea.Cmd {
	switch {
	case m.reference != nil:
		m.say(levelWait, "Still opening the previous message")
		return nil
	case m.opts.LookupReference == nil || m.opts.LoadWindow == nil:
		m.say(levelNotice, "That message isn't in this chat view")
		return nil
	case !m.connected:
		m.say(levelNotice, "Can't open that message while the chat is disconnected")
		return nil
	case m.deleted || m.membership != "joined":
		m.say(levelNotice, "Can't open that message until you join a channel")
		return nil
	}
	channels := []string{m.name}
	if !pinned {
		channels = m.joinedReferenceChannels()
	}
	r := &referenceLookup{id: rand.Text(), target: target, channels: channels, origin: m.snapshot(), pinned: pinned}
	if pinned {
		r.pinChannel = m.name
	}
	r.origin.via = via // the clicked link, for the forward chip once back
	m.reference = r
	m.say(levelWait, noticeOpening)
	return m.nextReference()
}

// openChannelPin visits an unjoined channel only after a pin is activated.
// The joined channel becomes visible only if the exact message opens.
func (m *Model) openChannelPin(channel, target string) tea.Cmd {
	if m.reference != nil || m.opts.LookupReference == nil || m.opts.LoadWindow == nil {
		m.say(levelWarn, "Can't open that pinned message in this view")
		return nil
	}
	v := m.view(channel)
	if v == nil || v.deleted || v.membership == "archived" || v.membership == "kicked" {
		m.dropPinGroup(channel)
		m.say(levelWarn, "Couldn't open that message: "+channel+" is unavailable")
		return nil
	}
	r := &referenceLookup{
		id: rand.Text(), target: target, channels: []string{channel}, origin: m.snapshot(),
		pinned: true, pinChannel: channel,
	}
	if v.membership == "joined" {
		m.overlay, m.reference = nil, r
		m.say(levelWait, noticeOpening)
		return m.nextReference()
	}
	cmd, started := m.control("join", channel, nil)
	if !started {
		return cmd
	}
	r.joinID = m.joinSwitch.id
	m.joinSwitch = joinSwitch{} // this visit waits for the exact target
	m.overlay, m.reference = nil, r
	m.say(levelWait, noticeOpening)
	return cmd
}

func (m *Model) pinReferenceMembership(msg MembershipMsg) {
	r := m.reference
	if r == nil || !r.pinned || r.pinChannel != msg.Channel {
		return
	}
	if msg.State == "joined" && r.joinID != "" && msg.ID == r.joinID {
		r.joinID, r.resumePinLookup = "", true
		return
	}
	if msg.State == "left" && r.joinID == "" {
		m.clearReference()
		m.say(levelWarn, "Couldn't open that message: "+msg.Channel+" is no longer joined")
	}
}

func (m *Model) settlePinReference() tea.Cmd {
	if r := m.reference; r != nil && r.resumePinLookup {
		r.resumePinLookup = false
		return m.nextReference()
	}
	return nil
}

func (m *Model) joinedReferenceChannels() []string {
	channels := []string{m.name}
	for _, name := range m.order {
		if v := m.views[name]; v != nil && v != m.cur && v.membership == "joined" && !v.deleted {
			channels = append(channels, name)
		}
	}
	return channels
}

func (m *Model) nextReference() tea.Cmd {
	r := m.reference
	if len(r.channels) == 0 {
		m.referenceMissing(r)
		return nil
	}
	channel := r.channels[0]
	if v := m.views[channel]; v == nil || v.deleted || v.membership != "joined" {
		m.reference = nil
		m.say(levelWarn, "Couldn't open that message: "+channel+" is no longer joined")
		return nil
	}
	return m.opts.LookupReference(HistoryRequest{ID: r.id, Channel: channel, Lookup: r.target})
}

func (m *Model) referenceResult(msg ReferenceLookupMsg) tea.Cmd {
	r := m.reference
	if r == nil || r.page != "" || msg.ID != r.id || len(r.channels) == 0 || msg.Channel != r.channels[0] {
		return nil
	}
	if msg.Err == nil && msg.Message.ID == "" {
		r.channels = r.channels[1:]
		return m.nextReference()
	}
	switch {
	case msg.Err != nil:
		m.clearReference()
		m.say(levelWarn, "Couldn't open that message in "+msg.Channel+": "+oneLine(msg.Err.Error()))
		return nil
	case msg.Message.ID != r.target || msg.Message.Channel != msg.Channel:
		m.clearReference()
		m.say(levelWarn, "Couldn't open that message: "+msg.Channel+" returned a different record")
		return nil
	}
	return m.requestPage(r, msg.Channel)
}

// requestPage asks for the page around r.target in channel.
func (m *Model) requestPage(r *referenceLookup, channel string) tea.Cmd {
	r.page, r.pageChannel = rand.Text(), channel
	return m.opts.LoadWindow(HistoryRequest{ID: r.page, Channel: channel, Around: r.target, Window: true})
}

// windowPage routes a completed page: the pending jump's, else a window's
// edge page.
func (m *Model) windowPage(msg WindowPageMsg) {
	if r := m.reference; r != nil && r.page != "" && msg.ID == r.page && strings.EqualFold(msg.Channel, r.pageChannel) {
		m.openPage(r, msg)
		m.pinHistoryWindow(msg)
		return
	}
	if v := m.views[strings.ToLower(msg.Channel)]; v != nil && v.win != nil && v.win.edge != nil && v.win.edge.id == msg.ID {
		m.within(v.name, func() { m.edgePage(msg) })
		m.pinHistoryWindow(msg)
	}
}

// openPage completes a jump with the page around its target: the channel
// that has it is shown with the target selected, and the view the click
// left becomes the back entry. A page without the exact target, a failure
// or a channel no longer joined changes nothing.
func (m *Model) openPage(r *referenceLookup, msg WindowPageMsg) {
	m.reference = nil
	m.clearInfo()
	if r.back != nil && (len(m.back) == 0 || m.back[len(m.back)-1].seq != r.back.seq) {
		return // the places to go back to changed meanwhile
	}
	if r.forward != nil && (len(m.fwd) == 0 || m.fwd[len(m.fwd)-1].seq != r.forward.seq) {
		return // the places ahead changed meanwhile
	}
	if msg.Err != nil {
		m.say(levelWarn, "Couldn't open that message: "+oneLine(msg.Err.Error()))
		return
	}
	anchor := slices.IndexFunc(msg.Messages, func(x Message) bool { return x.ID == r.target })
	if anchor < 0 {
		if r.forward != nil {
			m.fwd = m.fwd[:len(m.fwd)-1] // it is gone: forward stops offering it
		}
		m.referenceMissing(r)
		return
	}
	v := m.views[strings.ToLower(msg.Channel)]
	if v == nil || v.deleted || v.membership != "joined" {
		m.say(levelWarn, "Couldn't open that message: "+msg.Channel+" is no longer joined")
		return
	}
	if r.pinned {
		m.pins.list = nil
	}
	if v != m.cur {
		m.switchTo(v.name)
		m.clearInfo()
	}
	page := msg.Messages
	for len(page) > 1 && !m.listFits(page, nil) {
		if anchor > len(page)-1-anchor {
			page = page[1:]
			anchor--
		} else {
			page = page[:len(page)-1]
		}
	}
	page = slices.Clone(page)
	for i := range page {
		page[i].Channel, page[i].Delivery = v.name, Confirmed
	}
	if rows, ok := m.mergeable(page, v.liveList()); ok {
		gone := m.closeWindow()
		m.prependLive(rows)
		m.carryRows(gone, m.messages)
		m.release(gone)
	} else {
		m.showWindow(page)
	}
	switch {
	case r.back != nil:
		m.back = m.back[:len(m.back)-1] // the return applies only now
		m.restore(*r.back)
		m.appendForward(r.origin)
	case r.forward != nil:
		m.fwd = m.fwd[:len(m.fwd)-1]
		m.restore(*r.forward)
		m.appendBack(r.origin)
	default:
		m.selectLoaded(r.target)
		m.pushBack(r.origin)
	}
	m.trimAggregate()
}

func (m *Model) referenceMissing(r *referenceLookup) {
	m.reference = nil
	if r.pinned && m.pinListAvailable() {
		if g := m.pins.list.group(r.pinChannel); g != nil && !g.denied {
			m.refreshPinGroup(g)
			m.openOverlay(overlayState{kind: overlayPinned})
			m.say(levelInfo, "Message unavailable")
			return
		}
	}
	m.say(levelNotice, noticeMissing)
}
