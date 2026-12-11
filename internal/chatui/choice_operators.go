package chatui

import (
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"
)

// ChoiceOperatorsRequest uses the latest accepted catalog's native identities.
type ChoiceOperatorsRequest struct {
	Read           CatalogRead
	DiskID, RoomID string
	ChannelIDs     []string
}

type ChoiceOperatorsMsg struct {
	Read           CatalogRead
	DiskID, RoomID string
	Accounts       map[string][]string
	Err            error
}

type choiceOperatorState struct {
	next, active   uint64
	latest         ChoiceOperatorsRequest
	roomID, diskID string
	accounts       map[string]map[string]bool // immutable channel ID -> authenticated accounts
}

// The permanent default view is bound by the accepted room catalog. Other
// views keep the first channel ID they showed, including after deletion.
func (m *Model) choiceChannelID(v *channelView) string {
	if v.channelID == "" && v.name == m.opts.Channel {
		return m.catalogInfo[v.name].ID
	}
	return v.channelID
}

func (m *Model) choiceOperatorCatalog(msg CatalogMsg) tea.Cmd {
	c := &m.choiceOperators
	if msg.DiskID != "" && msg.RoomID != "" && (c.diskID != msg.DiskID || c.roomID != msg.RoomID) {
		c.diskID, c.roomID, c.accounts = msg.DiskID, msg.RoomID, nil
		m.eachView(m.touch)
	}
	for id := range c.accounts {
		if !slices.ContainsFunc(msg.Channels, func(info ChannelInfo) bool { return info.ID == id }) {
			delete(c.accounts, id)
		}
	}
	if m.opts.LoadChoiceOperators == nil || msg.Read.Link == 0 || msg.DiskID == "" || msg.RoomID == "" {
		return nil
	}
	var ids []string
	for _, ch := range msg.Channels {
		ids = append(ids, ch.ID)
	}
	c.next++
	c.latest = ChoiceOperatorsRequest{
		Read:   CatalogRead{Link: msg.Read.Link, Sequence: c.next},
		DiskID: msg.DiskID, RoomID: msg.RoomID, ChannelIDs: ids,
	}
	return m.readChoiceOperators()
}

func (m *Model) readChoiceOperators() tea.Cmd {
	c := &m.choiceOperators
	if c.active != 0 || c.latest.Read.Link != m.refresh.link || len(c.latest.ChannelIDs) == 0 {
		return nil
	}
	c.active = c.latest.Read.Sequence
	return m.opts.LoadChoiceOperators(c.latest)
}

func (m *Model) choiceOperatorResult(msg ChoiceOperatorsMsg) tea.Cmd {
	c := &m.choiceOperators
	if msg.Read.Link != m.refresh.link || msg.Read.Sequence == 0 || msg.Read.Sequence != c.active {
		return nil
	}
	c.active = 0
	if msg.Read != c.latest.Read {
		return m.readChoiceOperators()
	}
	if msg.Err != nil || msg.DiskID != c.diskID || msg.RoomID != c.roomID || msg.RoomID != m.opts.RoomID {
		return nil // keep the last verified result for this scope
	}
	if c.accounts == nil {
		c.accounts = map[string]map[string]bool{}
	}
	for name, channel := range m.catalogInfo {
		accounts, ok := msg.Accounts[channel.ID]
		if !ok || !slices.Contains(c.latest.ChannelIDs, channel.ID) {
			continue
		}
		set := make(map[string]bool, len(accounts))
		for _, account := range accounts {
			if account != "" {
				set[account] = true
			}
		}
		previous := c.accounts[channel.ID]
		c.accounts[channel.ID] = set
		if !maps.Equal(previous, set) {
			m.within(name, func() {
				if !m.deleted && m.choiceChannelID(m.channelView) == channel.ID {
					m.touch()
					for account := range set {
						if !previous[account] {
							m.reopenChoiceScans(name)
							break
						}
					}
				}
			})
		}
	}
	return nil
}

// An existing scan could have read the close before the closer was verified.
// The person can explicitly read those pages again. Keep confirmed evidence
// and remembered answers while reopening the part that was uncertain.
func (m *Model) reopenChoiceScans(channel string) {
	for key, scan := range m.yourCallScans {
		if key.channel != channel {
			continue
		}
		if scan.request != "" {
			m.yourCallScanQueue = nil
			m.endWait(m.yourCallScanWait)
		}
		m.endWait(scan.wait)
		*scan = evidenceScan{after: key.id, answerAt: scan.answerAt}
	}
}
