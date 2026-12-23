package chatui

import "slices"

// LatestHistoryMsg brackets the initial history batch for the current channel
// join. The closing message is the only one that can prove the batch's order.
type LatestHistoryMsg struct {
	Channel, ID string
	Started     bool
	Messages    []Message
	Err         error
}

func (m *Model) latestHistory(msg LatestHistoryMsg) {
	if m.deletedView(msg.Channel) {
		return
	}
	applied := false
	m.within(msg.Channel, func() {
		if m.membership != "joined" || !m.connected || msg.ID == "" {
			return
		}
		if msg.Started {
			m.latestHistoryID = msg.ID
			m.onLive(func() {
				for i := range m.messages {
					m.messages[i].latestHistoryID = ""
				}
			})
			return
		}
		if msg.ID != m.latestHistoryID {
			return
		}
		m.latestHistoryID = ""
		if msg.Err != nil {
			return
		}
		after := m.missedAfter
		m.missedAfter, m.historyLoaded = nil, true
		if len(msg.Messages) == 0 {
			return
		}
		m.onLive(func() { m.applyLatestHistory(msg, after) })
		m.trimAggregate()
		applied = true
	})
	if applied {
		m.reconcile()
	}
}

// applyLatestHistory merges the batch and counts what it adds after the row
// named by after; nil counts nothing.
func (m *Model) applyLatestHistory(batch LatestHistoryMsg, after *string) {
	old := m.messages
	byID := make(map[string]Message, len(old))
	for _, row := range old {
		if row.ID != "" {
			byID[row.ID] = row
		}
	}
	replay := make([]Message, 0, len(batch.Messages))
	replayed := make(map[string]bool, len(batch.Messages))
	gap := m.yourCallGaps[m.name]
	overlappedOld := false
	for _, row := range batch.Messages {
		if row.ID == "" || replayed[row.ID] {
			continue
		}
		replayed[row.ID] = true
		if held, ok := byID[row.ID]; ok {
			overlappedOld = overlappedOld || gap != nil && !gap.fresh[row.ID] && !held.awaitingOrder
			if held.Text != row.Text {
				m.say(levelWarn, "Conflicting text for an existing message ID; original retained")
				row = held
			}
			if held.ClientID != "" {
				row.ClientID = held.ClientID
			}
			if row.Artifact == nil && len(row.Attachments) == 0 {
				row.RoomID, row.ChannelID = held.RoomID, held.ChannelID
				row.Artifact, row.Attachments = held.Artifact, held.Attachments
			}
		}
		row.Delivery, row.awaitingOrder = Confirmed, false
		row.breakBefore, row.latestHistoryID = false, ""
		replay = append(replay, row)
	}
	if len(replay) == 0 {
		return
	}

	at := m.here()
	if !m.showsList() {
		focus := m.focus
		defer func() { m.focus = focus }()
	}
	prefix := make([]Message, 0, len(old)+len(replay))
	var arrivals, unordered []Message
	var last, predecessor string // ordered rows only
	for _, row := range old {
		if orderedHistoryRow(row) {
			if row.ID == replay[0].ID && !row.breakBefore {
				predecessor = last
			}
			last = row.ID
		}
		if replayed[row.ID] {
			continue
		}
		switch {
		case !orderedHistoryRow(row):
			if row.Delivery != Rejected {
				unordered = append(unordered, row)
			}
		case row.latestHistoryID == batch.ID:
			arrivals = append(arrivals, row)
		default:
			prefix = append(prefix, row)
		}
	}
	joins := len(prefix) > 0 && prefix[len(prefix)-1].ID == predecessor
	replay[0].breakBefore = len(prefix) > 0 && !joins
	m.messages = append(prefix, replay...)
	for _, row := range arrivals {
		row.breakBefore = false
		m.messages = append(m.messages, row)
	}
	m.messages = append(placeRefused(m.messages, old), unordered...)
	m.historyBreakPending = false
	m.placeAt(at)
	m.release(old)
	missed := 0
	if after != nil {
		missed = 1 + slices.IndexFunc(replay, func(row Message) bool { return row.ID == *after })
	}
	shown := m.shown(m.bindings()) // threads need the whole merged list
	for i, row := range replay {
		m.observeAnswer(row)
		m.pinHistory(row)
		if _, held := byID[row.ID]; after != nil && i >= missed && !held {
			m.countArrival(row, shown[m.indexOfID(row.ID)])
		}
	}
	m.boundLive()
	if gap != nil {
		m.yourCallCompletedLatest(gap, overlappedOld)
	}
}

// placeRefused puts the refused sends of old back into rows, which holds every
// ordered row of old: each after the ordered row it followed, or before the
// first one. A refused send never gets an ID, so no replay can place it.
func placeRefused(rows, old []Message) []Message {
	index := func(id string) int {
		return slices.IndexFunc(rows, func(row Message) bool { return row.ID == id })
	}
	at := len(rows)
	if first := slices.IndexFunc(old, orderedHistoryRow); first >= 0 {
		at = index(old[first].ID)
	}
	var after string // the ordered row passed since the last insertion
	for _, row := range old {
		switch {
		case orderedHistoryRow(row):
			after = row.ID
		case row.Delivery == Rejected:
			if after != "" {
				at, after = index(after)+1, ""
			}
			rows = slices.Insert(rows, at, row)
			at++
		}
	}
	return rows
}

// breakHistory leaves the held rows available and invalidates the batch that
// was in flight at the lost continuity boundary.
func (m *Model) breakHistory() {
	m.latestHistoryID = ""
	m.yourCallHistoryGap(m.name)
	m.onLive(func() {
		m.historyBreakPending = len(m.messages) != 0
		if last := m.edgeID(true); m.missedAfter == nil && (last != "" || m.historyLoaded) {
			m.missedAfter = &last
		}
		m.historyEnd = false
	})
	if m.win != nil {
		m.cancelWindowEdge()
		m.win.start, m.win.end = false, false
	}
}

func (m *Model) markLiveOrder(row *Message) {
	row.latestHistoryID = m.latestHistoryID
	row.breakBefore = m.historyBreakPending
	m.historyBreakPending = false
}

// orderLiveRow moves a confirmed optimistic row to the point where its
// authenticated echo arrived, retaining the optimistic row's client key.
func (m *Model) orderLiveRow(i int, row Message) {
	at := m.here()
	m.markLiveOrder(&row)
	copy(m.messages[i:], m.messages[i+1:])
	m.messages[len(m.messages)-1] = row
	m.placeAt(at)
	m.boundLive()
}
