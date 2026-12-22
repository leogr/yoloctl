package followview

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

type browserPrompt struct {
	url        string
	scroll     int
	closeWidth int
}

// activateChipAt activates a, a chip or link on display line: a ⚠ Confirm
// chip is remembered there, so the TUI's popup is withdrawn when that card
// changes.
func (m *Model) activateChipAt(a markdownview.Action, line int) tea.Cmd {
	if a.Kind == markdownview.IntentDiagram {
		return m.diagramAction(a)
	}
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
			if err := hostintegration.ValidateURL(a.Value); err != nil {
				m.notice = err.Error()
				return nil
			}
			m.linkPrompt = &browserPrompt{url: a.Value}
			return nil
		}
		return m.opts.OpenLink(a.Value)
	}
	if m.opening {
		return nil
	}
	if m.opts.FileSearch != nil {
		return m.findFile(a)
	}
	t, ok := m.admissions[a.Value]
	if !ok {
		return nil
	}
	m.opening = true
	gen := m.gen
	return func() tea.Msg {
		return m.jobs.run(func(ctx context.Context) tea.Msg {
			return localCheckMsg{gen: gen, target: t, err: m.opts.Navigation.Check(ctx, t)}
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
		v.SetContent(markdownview.Truncate(m.method, "Resize to show browser destination · Esc cancel", m.width, "…"))
		return v
	}
	d := spaceview.DialogFrame{Theme: m.theme, Method: m.method, Width: m.width}
	content, scroll := d.BrowserConfirmation("Open host browser?", m.linkPrompt.url, m.height, m.linkPrompt.scroll)
	m.linkPrompt.scroll = scroll
	v.SetContent(content)
	return v
}

// Literal command operands and Markdown destinations keep distinct cache keys.
func (m *Model) fileInputKey(a markdownview.Action) string {
	if m.opts.FileSearch != nil && markdownview.IsShowExtra(a.Extra) {
		return "\x00" + a.Value
	}
	return a.Value
}
func (m *Model) showPolicy(admissions filelink.Admissions, raw string) markdownview.LinkPolicy {
	if m.opts.FileSearch == nil {
		return linkview.Policy(admissions, raw)
	}
	literal := filelink.Admissions{}
	for key, target := range admissions {
		if strings.HasPrefix(key, "\x00") {
			literal[key[1:]] = target
		}
	}
	return linkview.LiteralPolicy(literal)
}
func (m *Model) admitFiles(ctx context.Context, batch []string) filelink.Admissions {
	if m.opts.FileSearch == nil {
		return m.opts.Navigation.AdmitDestinations(ctx, batch)
	}
	inputs := make([]filelink.Input, 0, len(batch))
	for _, key := range batch {
		inputs = append(inputs, filelink.Input{Value: strings.TrimPrefix(key, "\x00"), Literal: strings.HasPrefix(key, "\x00")})
	}
	out := filelink.Admissions{}
	for input, res := range m.opts.FileSearch.FindInputs(ctx, inputs) {
		if len(res.Matches) > 0 {
			key := input.Value
			if input.Literal {
				key = "\x00" + key
			}
			out[key] = res.Matches[0]
		}
	}
	return out
}

type fileSearchMsg struct {
	gen          uint64
	action       markdownview.Action
	pictureTotal int
	result       filelink.SearchResult
}

func (m *Model) findFile(a markdownview.Action) tea.Cmd {
	if m.opening {
		return nil
	}
	if _, ok := m.admissions[m.fileInputKey(a)]; !ok {
		return nil
	}
	m.opening = true
	input := filelink.Input{Value: a.Value, Literal: markdownview.IsShowExtra(a.Extra)}
	origin := fileSearchMsg{gen: m.gen, action: a}
	if a.Kind == markdownview.IntentImage {
		origin.pictureTotal = m.pictureGroupTotal(a.Extra)
	}
	m.fileChoice = origin
	return func() tea.Msg {
		return m.jobs.run(func(ctx context.Context) tea.Msg {
			result := origin
			result.result = m.opts.FileSearch.FindInputs(ctx, []filelink.Input{input})[input]
			return result
		})
	}
}

const refreshFileLinks = "File unavailable. Press r to refresh links."
const openFilesInTUI = "Open local files from the yoloctl TUI"

func (m *Model) finishFileSearch(msg fileSearchMsg) tea.Cmd {
	m.opening = false
	if msg.gen != m.gen || m.source || m.linkPrompt != nil {
		return nil
	}
	if msg.action.Kind == markdownview.IntentImage && !m.pictureChoiceCurrent(msg.action, msg.pictureTotal) {
		return nil
	}
	if filelink.IsSearchRootLost(msg.result.Err) {
		m.notice = refreshFileLinks
		return nil
	}
	if msg.result.Err != nil {
		m.notice = markdownview.Plain(msg.result.Err.Error())
		return nil
	}
	if len(msg.result.Matches) == 0 {
		m.notice = refreshFileLinks
		m.resetLinkAdmissions()
		return m.work(false, true)
	}
	if len(msg.result.Matches) > 1 {
		if m.opts.OpenFile == nil && msg.action.Kind != markdownview.IntentImage {
			m.notice = openFilesInTUI
			return nil
		}
		m.filePicker = linkview.NewPicker(msg.result.Matches)
		m.fileChoice = msg
		return nil
	}
	return m.checkSearchFile(msg, msg.result.Matches[0], false)
}
func (m *Model) checkSearchFile(msg fileSearchMsg, t filelink.Target, picked bool) tea.Cmd {
	if msg.gen != m.gen {
		return nil
	}
	if msg.action.Kind == markdownview.IntentImage && !m.pictureChoiceCurrent(msg.action, msg.pictureTotal) {
		return nil
	}
	m.opening = true
	return func() tea.Msg {
		return m.jobs.run(func(ctx context.Context) tea.Msg {
			unavailable, err := m.opts.FileSearch.Check(ctx, t)
			return localCheckMsg{gen: msg.gen, target: t, picture: msg.action,
				pictureTotal: msg.pictureTotal, picked: picked, unavailable: unavailable, err: err}
		})
	}
}
