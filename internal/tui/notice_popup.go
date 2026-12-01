package tui

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/mattn/go-runewidth"
)

const noticeAutoTime = 8 * time.Second

type noticeExpireMsg uint64

type noticeChoice struct {
	action, label string
	disabled      bool
}

// Startup may emit a notice before Run assigns its program. Init supplies that
// one expiry; later arrivals schedule directly through the current program.
func (m *model) noticeExpiryCmd() tea.Cmd {
	if !m.noticeVisible || m.noticeFocused || m.noticeUntil.IsZero() || m.noticeTimer != nil {
		return nil
	}
	epoch, delay := m.noticeEpoch, max(m.noticeUntil.Sub(clock()), 0)
	return tea.Tick(delay, func(time.Time) tea.Msg { return noticeExpireMsg(epoch) })
}

func (m *model) allToastChoices() []noticeChoice {
	var choices []noticeChoice
	waiting := m.waitingReply(m.currentToast())
	if waiting {
		choices = append(choices, noticeChoice{action: "cancel-reply", label: "Cancel"})
	}
	if m.toastTab(m.currentToast()) != nil {
		choices = append(choices, noticeChoice{action: "visit", label: "Go to tab"})
	}
	if !waiting {
		// A waiting browser reply keeps its notice, and so its Cancel, until
		// it ends; Esc only hides it.
		choices = append(choices, noticeChoice{action: "dismiss", label: "Dismiss"})
	}
	return append(choices, noticeChoice{action: "prev", label: "‹ Previous", disabled: m.noticeIndex == 0}, noticeChoice{action: "next", label: "Next ›", disabled: m.noticeIndex == len(m.notices)-1})
}

// waitingReply is whether a notice belongs to a browser reply still waiting.
func (m *model) waitingReply(n *toastNotice) bool {
	return n != nil && n.reply != "" && m.browserReplies[n.reply] != nil
}
func (m *model) selectedToastButtonFor(choices []noticeChoice) int {
	if m.noticeSelected < 0 || m.noticeSelected >= len(choices) || choices[m.noticeSelected].disabled {
		m.noticeSelected = 0
	}
	return m.noticeSelected
}

// Keyboard actions are exactly the controls that paint and accept clicks.
// Compact geometry therefore exposes only its one visible control: Dismiss,
// or Cancel for a waiting browser reply.
func (m *model) toastChoices() []noticeChoice {
	all := m.allToastChoices()
	var visible []noticeChoice
	for _, button := range m.toastLayout().buttons {
		for _, choice := range all {
			if choice.action == button.action {
				visible = append(visible, choice)
				break
			}
		}
	}
	return visible
}
func (m *model) selectedToastButton() int { return m.selectedToastButtonFor(m.toastChoices()) }

func (m *model) selectToastButton(delta int) {
	choices := m.toastChoices()
	selected := m.selectedToastButton()
	for range len(choices) {
		selected = (selected + delta + len(choices)) % len(choices)
		if !choices[selected].disabled {
			m.noticeSelected = selected
			return
		}
	}
}
func (m *model) stopNoticeTimer() {
	m.noticeEpoch++
	m.noticeUntil = time.Time{}
	if m.noticeTimer != nil {
		m.noticeTimer.Stop()
		m.noticeTimer = nil
	}
}
func (m *model) focusToast() {
	if n := m.currentToast(); n != nil {
		if !m.noticeFocused {
			m.noticeReturnPalette = m.focusPalette
		}
		m.noticeVisible, m.noticeFocused = true, true
		m.stopNoticeTimer()
		n.unread = false
	}
}
func (m *model) openToast() {
	if m.currentToast() == nil {
		return
	}
	if _, ok := m.beginPopup(); !ok {
		return
	}
	m.noticeSelected = 0
	m.focusToast()
}
func (m *model) toggleToast() {
	if m.noticeVisible && m.noticeFocused && !m.toastSuppressed() {
		m.closeToast()
	} else {
		m.openToast()
	}
}
func (m *model) closeToast() {
	if m.noticeFocused {
		m.restorePopupFocus(m.noticeReturnPalette)
	}
	m.noticeVisible, m.noticeFocused = false, false
	m.noticeSelected = 0
	m.stopNoticeTimer()
	// A waiting browser reply keeps its Cancel on screen until it ends:
	// expiry, Esc and another notice's close return to it. A standalone
	// attachment has no other way back to it.
	for i := range m.notices {
		if m.waitingReply(&m.notices[i]) {
			m.noticeIndex, m.noticeVisible = i, true
			return
		}
	}
}
func (m *model) ownPopupPress(button tea.MouseButton) {
	if m.mouseOwners == nil {
		m.mouseOwners = make(map[tea.MouseButton]mouseOwner)
	}
	m.mouseOwners[button] = mouseOwner{}
}
func (m *model) attentionNoticeCount() int {
	count := 0
	for i := range m.notices {
		n := &m.notices[i]
		// A browser reply still needs attention while Cancel is live,
		// even after the person has read its notice.
		if m.waitingReply(n) {
			count++
			continue
		}
		if !n.unread {
			continue
		}
		switch n.kind {
		case prettylog.KindWarn, prettylog.KindError, prettylog.KindUnknown:
			count++
		}
	}
	return count
}

func (m *model) noticeChip() string {
	return m.noticeChipForCount(m.attentionNoticeCount())
}

// Notice counts use the same circled glyphs as tab numbers.
func (m *model) noticeChipForCount(count int) string {
	if m.standalone || len(m.notices) == 0 {
		return ""
	}
	width := max(m.width-len([]rune(brandPrefix()))-3, 0)
	if count == 0 {
		return runewidth.Truncate("Notices", width, "")
	}
	label := circledNumber(count)
	if count > 10 {
		bucket := 10
		for count/10 >= bucket {
			bucket *= 10
		}
		label = circledNumber(10)
		if bucket > 10 {
			label = ""
			for _, digit := range strconv.Itoa(bucket) {
				if digit == '0' {
					label += "⓿"
				} else {
					label += circledNumber(int(digit - '0'))
				}
			}
		}
		label += "+"
	}
	return runewidth.Truncate(label+"!", width, "")
}
func (m *model) headerChips() string {
	bell, space := m.noticeChip(), m.contextChip()
	if bell != "" && space != "" {
		return bell + " " + space
	}
	return bell + space
}
func (m *model) headerChipsStyled() string {
	count := m.attentionNoticeCount()
	bell, space := m.noticeChipForCount(count), m.contextChip()
	style := cDim
	if count > 0 {
		style = cOrange + cBold
	}
	result := style + bell + cReset
	if bell != "" && space != "" {
		result += " "
	}
	return result + cBlue + cBold + space + cReset
}
func (m *model) noticeBellHit(mo tea.Mouse) bool {
	bell := m.noticeChip()
	x := m.width - 1 - runewidth.StringWidth(m.headerChips())
	return bell != "" && mo.Y == 0 && mo.X >= x && mo.X < x+runewidth.StringWidth(bell)
}
