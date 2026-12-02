package chatui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// panelItem is one row of the side panel the keyboard can reach with
// Ctrl+G: a channel name or one of the view rows.
type panelItem struct {
	channel string // empty for a view row
	view    string // panelYourCall, panelPinned or panelManage
}

// panelItems are the panel's reachable rows, top to bottom: the channels
// when the panel lists them, then Your call, Pinned and Manage as shown.
func (m *Model) panelItems() []panelItem {
	var items []panelItem
	if order := m.offeredChannels(); len(order) > 1 && !m.channelsCollapsed {
		for _, name := range order {
			items = append(items, panelItem{channel: name})
		}
	}
	items = append(items, panelItem{view: panelYourCall})
	if m.pinsAvailable(m.cur) {
		items = append(items, panelItem{view: panelPinned})
	}
	if m.manageAvailable() {
		items = append(items, panelItem{view: panelManage})
	}
	return items
}

// panelCursorOn reports whether the keyboard is on this panel row.
func (m *Model) panelCursorOn(it panelItem) bool {
	if m.focus != focusPanel {
		return false
	}
	items := m.panelItems()
	return m.panelCursor >= 0 && m.panelCursor < len(items) && items[m.panelCursor] == it
}

// keepPanelCursor follows the focused item across a catalog or membership
// update. If it leaves the panel, keep the old position within the new list.
func (m *Model) keepPanelCursor() func() {
	if m.focus != focusPanel {
		return func() {}
	}
	items := m.panelItems()
	var selected panelItem
	if m.panelCursor >= 0 && m.panelCursor < len(items) {
		selected = items[m.panelCursor]
	}
	return func() {
		if m.focus != focusPanel {
			return
		}
		items := m.panelItems()
		if i := slices.Index(items, selected); i >= 0 {
			m.panelCursor = i
		} else {
			m.panelCursor = min(max(m.panelCursor, 0), len(items)-1)
		}
	}
}

// focusPanel moves the keyboard to the panel (Ctrl+G, /channels or a click
// on the top bar's channel), on the shown channel's row. A hidden panel
// opens: beside the messages from 80 columns, over them below.
func (m *Model) focusPanel() {
	if panelWidth(m.width) == 0 {
		m.panelOverlayFocus = !m.rosterOverlay
		m.rosterOverlay = true
	} else if !m.rosterOpen {
		m.captureAnchor()
		m.rosterOpen = true
	}
	m.focus = focusPanel
	items := m.panelItems()
	m.panelCursor = max(slices.IndexFunc(items, func(it panelItem) bool {
		return it.channel == m.name
	}), 0)
	m.say(levelInfo, "↑↓ choose · Enter opens · Esc returns")
}

// leavePanel returns the keyboard to the composer, closing a panel it
// opened over the messages.
func (m *Model) leavePanel() {
	m.focus = focusComposer
	if m.panelOverlayFocus {
		m.rosterOverlay = false
	}
	m.panelOverlayFocus = false
	m.clearNotice()
}

// closeNarrowPanel closes the panel drawn over the messages once one of
// its channels or views is chosen; beside the messages the panel stays.
func (m *Model) closeNarrowPanel() {
	if panelWidth(m.width) == 0 && m.rosterOverlay {
		m.rosterOverlay = false
	}
	if m.focus == focusPanel {
		m.leavePanel()
	}
}

// panelKey routes a key while the panel has the keyboard. Typing leaves it
// for the composer, so text is never a command; keys it does not use keep
// their usual meaning.
func (m *Model) panelKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && k.Code != tea.KeySpace {
		m.leavePanel()
		return nil, false
	}
	items := m.panelItems()
	m.panelCursor = min(max(m.panelCursor, 0), max(len(items)-1, 0))
	switch strings.ToLower(k.Keystroke()) {
	case "up":
		m.panelCursor = max(m.panelCursor-1, 0)
	case "down":
		m.panelCursor = min(m.panelCursor+1, max(len(items)-1, 0))
	case "home":
		m.panelCursor = 0
	case "end":
		m.panelCursor = max(len(items)-1, 0)
	case "pgup":
		m.panelCursor = max(m.panelCursor-max(m.layout.bodyHeight-4, 1), 0)
	case "pgdown":
		m.panelCursor = min(m.panelCursor+max(m.layout.bodyHeight-4, 1), max(len(items)-1, 0))
	case "esc", "ctrl+g", "tab":
		m.leavePanel()
	case "enter", "space":
		if k.IsRepeat || len(items) == 0 {
			return nil, true
		}
		it := items[m.panelCursor]
		m.leavePanel()
		return m.openPanelItem(it), true
	default:
		return nil, false
	}
	return nil, true
}

// panelFollow drops the panel's leading rows while the keyboard's row
// would fall below height, so the row it is on stays in view.
func (m *Model) panelFollow(rows []panelRow, height int) []panelRow {
	items := m.panelItems()
	if m.focus != focusPanel || m.panelCursor < 0 || m.panelCursor >= len(items) || height <= 0 {
		return rows
	}
	it := items[m.panelCursor]
	at := slices.IndexFunc(rows, func(r panelRow) bool {
		if it.channel != "" {
			return r.channel > 0 && m.order[r.channel-1] == it.channel
		}
		return r.view == it.view
	})
	if at >= height {
		return rows[at-height+1:]
	}
	return rows
}

// openPanelItem does what a click on the row does.
func (m *Model) openPanelItem(it panelItem) tea.Cmd {
	if it.channel != "" {
		if !m.offersChannel(it.channel) {
			return nil
		}
		if m.yourCall != nil {
			m.leaveYourCall()
		}
		return m.chooseChannel(it.channel)
	}
	switch it.view {
	case panelYourCall:
		m.openYourCall()
	case panelPinned:
		m.openPinned()
	case panelManage:
		return m.openManage()
	}
	return nil
}
