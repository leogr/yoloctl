package spaceview

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// DialogFrame is shared by native participant and notice dialogs. Callers own
// placement, clipping, input and already-sanitized content; this owns theme and
// cell-exact border/background rendering only.
type DialogFrame struct {
	Theme  Theme
	Method ansi.Method
	Width  int
}

const (
	DialogClose = "✕"
	DialogFocus = "▸"
)

// DialogCloseColumn is the painted close glyph's column within a framed
// header, or -1 when the viewport is too narrow to draw it.
func DialogCloseColumn(width int) int {
	if width < 5 {
		return -1
	}
	return width - 4
}

func (d DialogFrame) Header(title string) string {
	t := d.Theme
	frame := Style{FG: t.Frame, BG: t.Popup}
	if d.Width < 5 {
		return StyleText(d.Method.Truncate("╭──╮", max(d.Width, 0), ""), frame)
	}
	close := StyleText(DialogClose, Style{FG: t.Brand, BG: t.Popup, Bold: true})
	if d.Width == 5 {
		return StyleText("╭", frame) + close + StyleText(" ─╮", frame)
	}
	prefix := "╭"
	if d.Width >= 9 {
		prefix = "╭─ "
	}
	room := d.Width - d.Method.StringWidth(prefix) - 5
	title = d.Method.Truncate(title, max(room-1, 0), "…")
	label := ""
	if title != "" {
		label = StyleText(title, Style{FG: t.Brand, BG: t.Popup, Bold: true}) + StyleText(" ", frame)
		room -= d.Method.StringWidth(title) + 1
	}
	return StyleText(prefix, frame) + label + StyleText(strings.Repeat("─", max(room, 0))+" ", frame) + close + StyleText(" ─╮", frame)
}

func (d DialogFrame) Row(text string) string {
	t := d.Theme
	frame, bg := Style{FG: t.Frame, BG: t.Popup}, Style{BG: t.Popup}
	panel := strings.TrimSuffix(StyleText("", bg), "\x1b[0m")
	text = panel + strings.ReplaceAll(text, "\x1b[0m", "\x1b[0m"+panel)
	return StyleText("│ ", frame) + text + StyleText(strings.Repeat(" ", max(d.Width-4-d.Method.StringWidth(text), 0)), bg) + StyleText(" │", frame)
}

func (d DialogFrame) Footer(hint string) string {
	t := d.Theme
	frame := Style{FG: t.Frame, BG: t.Popup}
	text := ""
	if hint != "" {
		text = d.Method.Truncate(" "+hint+" ", max(d.Width-2, 0), "")
	}
	return StyleText("╰", frame) + StyleText(text, Style{FG: t.Dim, BG: t.Popup}) + StyleText(strings.Repeat("─", max(d.Width-2-d.Method.StringWidth(text), 0))+"╯", frame)
}

// ButtonAppearance describes a dialog button's face and focus independently.
type ButtonAppearance struct {
	Primary, Hovered, Disabled, Focused bool
}

// DialogButton paints a label with two padding cells. A focused button uses
// its leading cell for a mark, keeping the hit region the same width.
func DialogButton(t Theme, label string, appearance ButtonAppearance) string {
	st := DialogButtonStyle(t, appearance.Primary, appearance.Disabled)
	face := st
	if appearance.Hovered && !appearance.Disabled {
		face.Underline, face.Bold = true, true
	}
	lead := " "
	if appearance.Focused && !appearance.Disabled {
		lead = DialogFocus
	}
	return StyleText(lead, st) + StyleText(label, face) + StyleText(" ", st)
}

// DialogButtonStyle is the same pill face for views that paint typed cells.
func DialogButtonStyle(t Theme, primary, disabled bool) Style {
	st := Style{FG: t.Text, BG: t.Raised}
	if primary {
		st = Style{FG: ix(232), BG: t.Frame, Bold: true}
	}
	if disabled {
		st = Style{FG: t.Dim, BG: t.Raised}
	}
	return st
}

// DialogCloseClick completes a left-button click on a full-view dialog's
// header. A resize or drag never turns a different cell into a close.
func DialogCloseClick(pressWidth *int, width int, msg tea.MouseMsg) bool {
	mouse := msg.Mouse()
	atClose := mouse.Y == 0 && mouse.X == DialogCloseColumn(width) && mouse.X >= 0
	switch msg.(type) {
	case tea.MouseClickMsg:
		*pressWidth = 0
		if atClose && mouse.Button == tea.MouseLeft {
			*pressWidth = width
		}
	case tea.MouseMotionMsg:
		if !atClose {
			*pressWidth = 0
		}
	case tea.MouseReleaseMsg:
		pressed := *pressWidth == width
		*pressWidth = 0
		return width > 0 && pressed && atClose && mouse.Button == tea.MouseLeft
	}
	return false
}

// BrowserConfirmation frames the scrollable destination. The caller owns
// the validated URL and still requires the explicit open action.
func (d DialogFrame) BrowserConfirmation(title, url string, height, scroll int) (string, int) {
	inner, count := max(d.Width-4, 1), max(height-3, 0)
	urlRows := strings.Split(d.Method.Hardwrap(url, inner, true), "\n")
	scroll = min(max(scroll, 0), max(len(urlRows)-count, 0))
	header := d
	header.Theme = header.Theme.FirstRow()
	header.Theme.Popup = FirstRowBG
	rows := []string{header.Header(title)}
	for i := range count {
		line := ""
		if n := scroll + i; n < len(urlRows) {
			line = urlRows[n]
		}
		rows = append(rows, d.Row(StyleText(line, Style{FG: d.Theme.Text})))
	}
	hint := "Ctrl+O open"
	if len(urlRows) > count && d.Method.StringWidth(hint+" · ↑↓ scroll") <= inner {
		hint += " · ↑↓ scroll"
	}
	rows = append(rows, d.Row(StyleText(hint, Style{FG: d.Theme.Brand, Bold: true})), d.Footer(""))
	return strings.Join(rows, "\n"), scroll
}
