package followview

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

type browserPrompt struct {
	url    string
	scroll int
}

// activateChipAt activates a, a chip or link on display line: a ⚠ Confirm
// chip is remembered there, so the TUI's popup is withdrawn when that card
// changes.
func (m *Model) activateChipAt(a markdownview.Action, line int) tea.Cmd {
	if a.Kind == markdownview.IntentRun && m.opts.Run != nil {
		if _, confirm := markdownview.RunConfirm(a.Extra); confirm {
			m.confirmCount++
			if c := m.confirmChipAt(a, line); c != nil {
				c.n = m.confirmCount
				m.confirmChips = append(m.confirmChips, *c)
			}
		}
	}
	return m.activateLink(a)
}

// fileIdentity names the file shown, not its content: its path and inode,
// so an edit elsewhere in it keeps a clicked card's identity (Snapshot.Key
// also hashes the content).
func (m *Model) fileIdentity() string {
	return fmt.Sprintf("%s\x00%d:%d", m.opts.Path, m.snapshot.Device, m.snapshot.Inode)
}

// followChip is the ⚠ Confirm chip activated here: the file shown, its
// raw bytes then, the chip's display line and its action. Any change to the
// file's content withdraws the popup (the person clicks again if they still
// want it); a reflow, the same bytes, keeps it.
type followChip struct {
	n    int // its count among this view's Confirm activations
	key  string
	snap string // the snapshot key: the raw bytes' hash and read window
	line int
	act  markdownview.Action
}

// confirmChipAt is the identity of chip a on display line.
func (m *Model) confirmChipAt(a markdownview.Action, line int) *followChip {
	if m.view == nil {
		return nil
	}
	return &followChip{key: m.fileIdentity(), snap: m.snapshot.Key, line: m.view.sourceLine(line), act: a}
}

// chipLine is the display line of chip a's first row (-1 for none): the
// one a focused chip's Enter activates.
func (m *Model) chipLine(a markdownview.Action) int {
	if m.view != nil {
		for _, row := range m.view.rows {
			for _, run := range row.Runs {
				if run.Act == a {
					return row.Line
				}
			}
		}
	}
	return -1
}

// syncConfirm withdraws the TUI's popup of each clicked ⚠ Confirm card that
// is not the same any more: another file, any change to its content, or its
// target read again differently. A reflow keeps it.
func (m *Model) syncConfirm() tea.Cmd {
	var cmds []tea.Cmd
	kept := m.confirmChips[:0]
	for _, c := range m.confirmChips {
		if m.sameChip(c) {
			kept = append(kept, c)
			continue
		}
		if m.opts.Withdraw != nil {
			cmds = append(cmds, m.opts.Withdraw(c.n))
		}
	}
	m.confirmChips = kept
	return tea.Batch(cmds...)
}

// sameChip reports whether c's card is unchanged: the same file with the
// same content, and the same chip (its target read the same way) on its
// line.
func (m *Model) sameChip(c followChip) bool {
	if m.fileIdentity() != c.key || m.view == nil || m.snapshot.Key != c.snap {
		return false
	}
	for _, row := range m.view.rows {
		if m.view.sourceLine(row.Line) != c.line {
			continue
		}
		for _, run := range row.Runs {
			if run.Act == c.act {
				return true
			}
		}
	}
	return false
}

func (m *Model) activateLink(a markdownview.Action) tea.Cmd {
	if a.Kind == markdownview.IntentRun {
		if m.opts.Run == nil {
			return nil
		}
		return m.opts.Run(a)
	}
	if a.Kind == markdownview.IntentURL {
		if m.opts.OpenLink == nil {
			m.notice = "Opening links is off (seams.browser)"
			return nil
		}
		if m.opts.ConfirmLinks {
			m.linkPrompt = &browserPrompt{url: a.Value}
			return nil
		}
		return m.opts.OpenLink(a.Value)
	}
	if m.opening {
		return nil
	}
	t, ok := m.admissions[a.Value]
	if !ok {
		return nil
	}
	m.opening = true
	gen, key := m.gen, m.snapshot.Key
	return func() tea.Msg {
		return m.jobs.run(func(ctx context.Context) tea.Msg {
			return localCheckMsg{gen: gen, key: key, target: t, err: m.opts.Navigation.Check(ctx, t)}
		})
	}
}
func (m *Model) browserKey(k tea.KeyPressMsg) tea.Cmd {
	if m.pasting || k.IsRepeat || k.Text != "" {
		return nil
	}
	switch strings.ToLower(k.Keystroke()) {
	case "esc", "ctrl+c":
		m.linkPrompt = nil
		m.notice = "Browser opening canceled"
	case "ctrl+o":
		if m.width >= 20 && m.height >= 7 {
			u := m.linkPrompt.url
			m.linkPrompt = nil
			return m.opts.OpenLink(u)
		}
	case "up", "pgup":
		m.linkPrompt.scroll = max(0, m.linkPrompt.scroll-1)
	case "down", "pgdown":
		m.linkPrompt.scroll++
	}
	return nil
}
func (m *Model) browserView() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.KeyboardEnhancements.ReportEventTypes = true
	v.MouseMode = tea.MouseModeAllMotion
	v.WindowTitle = m.opts.Path
	if m.width < 20 || m.height < 7 {
		v.SetContent(markdownview.Truncate(m.method, "Resize to show browser destination · Esc cancels", m.width, "…"))
		return v
	}
	w, h := m.width, m.height
	urlRows := strings.Split(m.method.Hardwrap(m.linkPrompt.url, w-4, true), "\n")
	count := h - 4
	m.linkPrompt.scroll = min(m.linkPrompt.scroll, max(0, len(urlRows)-count))
	rows := []string{"Open host browser?"}
	for i := range count {
		line := ""
		if n := m.linkPrompt.scroll + i; n < len(urlRows) {
			line = urlRows[n]
		}
		rows = append(rows, line)
	}
	rows = append(rows, "Ctrl+O Open · Esc Cancel · ↑/↓ scroll")
	v.SetContent(strings.Join(rows, "\n"))
	return v
}
