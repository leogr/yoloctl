package chatui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// linkPrompt snapshots the validated destination; selection and incoming
// history cannot change the host action being confirmed.
type linkPrompt struct {
	url        string
	scroll     int
	closeWidth int
}

func (m *Model) linkPromptKey(k tea.KeyPressMsg) tea.Cmd {
	// Bracketed paste, committed text and key auto-repeat cannot approve or
	// dismiss the modal. All other input is kept away from the hidden draft.
	if m.pasting || k.Text != "" || k.IsRepeat {
		return nil
	}
	switch strings.ToLower(k.Keystroke()) {
	case "esc", "ctrl+c":
		m.linkPrompt = nil
	case "ctrl+o":
		if m.width < 20 || m.height < 7 {
			return nil // the destination is hidden behind the resize notice
		}
		url := m.linkPrompt.url
		m.linkPrompt = nil
		return m.opts.OpenLink(url)
	case "up", "pgup":
		m.linkPrompt.scroll = max(m.linkPrompt.scroll-1, 0)
	case "down", "pgdown":
		m.linkPrompt.scroll++
	}
	return nil
}

func (m *Model) linkPromptView() string {
	d := spaceview.DialogFrame{Theme: m.theme, Method: m.widthMethod, Width: m.width}
	content, scroll := d.BrowserConfirmation("Open host browser?", m.linkPrompt.url, m.height, m.linkPrompt.scroll)
	m.linkPrompt.scroll = scroll
	return content
}

// askLink asks before opening link. A destination that opening would refuse
// is refused here, not after the question.
func (m *Model) askLink(link string) {
	if err := hostintegration.ValidateURL(link); err != nil {
		m.say(levelError, err.Error())
		return
	}
	m.linkPrompt = &linkPrompt{url: link}
}
