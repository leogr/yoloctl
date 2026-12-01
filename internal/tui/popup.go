package tui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// headerPopupOrigin places header dropdowns directly below the top-right chips.
func (m *model) headerPopupOrigin(width int) (x, y int) {
	return max(m.width-width, 0), 1
}

// popup renders plain text in a rounded, palette-colored frame. Callers own
// placement and input handling. Footer choices keep their space when body text
// overflows; clipping is marked inside the closing border.
type popup struct {
	Title  string
	Lines  []string
	Footer string
	// FooterStyle optionally styles each visible footer row after wrapping and
	// clipping. It must preserve the text and display width.
	FooterStyle func(line string, row int) string
	// Buttons contains the padded labels painted as pills in the footer.
	Buttons  []string
	Selected string
	// Highlight is the 1-based body line drawn in reverse video, such as a
	// picker's current row; 0 for none.
	Highlight int
	// Dimmed marks body lines drawn grey, such as a picker's disabled rows.
	Dimmed []bool
	// BodyStyle optionally styles a body row that is neither highlighted nor
	// dimmed, after clipping. It must preserve the text and display width.
	BodyStyle func(line string, row int) string
	// Disabled lists the button labels drawn in the disabled face.
	Disabled []string
	// ButtonsLead is a word drawn before the buttons on their row, such as
	// the switch popup's "View"; that row is still a button row.
	ButtonsLead string
}

// layout is where render puts the body for width×rows: its wrap width, the
// row of its first line, and how many body lines fit beside the footer as
// wrapped. Scrolling and hit-testing use it, so they match the screen.
func (p popup) layout(width, rows int) (inner, top, capacity int) {
	if width <= 0 || rows <= 0 {
		return 0, 0, 0
	}
	inner, capacity = width, rows
	if width >= 5 && rows >= 3 { // framed, as render decides
		inner, top, capacity = width-4, 1, rows-2
	}
	if p.Footer != "" {
		capacity -= min(len(strings.Split(ansi.Hardwrap(ansi.Strip(p.Footer), inner, true), "\n")), capacity)
	}
	return inner, top, capacity
}

// rowsFor is how many rows the popup needs at width to show body display
// rows beside its whole wrapped footer: the frame, the footer, the body and
// the blank row that separates them.
func (p popup) rowsFor(width, body int) int {
	framed := width >= 5
	inner := width
	if framed {
		inner -= 4
	}
	rows := body
	if p.Footer != "" {
		rows += len(strings.Split(ansi.Hardwrap(ansi.Strip(p.Footer), max(inner, 1), true), "\n"))
		if body > 0 {
			rows++ // the blank row above the footer
		}
	}
	if framed {
		rows += 2
	}
	return rows
}

func (m *model) dialogTheme() spaceview.Theme {
	return spaceview.NewTheme(!m.bgDetected || m.bgIsDark, m.background, nil)
}

func (m *model) renderPopup(p popup, width, rows int) []string {
	return p.render(width, rows, m.surfaceBg(), m.dialogTheme())
}

func (p popup) render(width, rows int, bg string, theme spaceview.Theme) []string {
	if width <= 0 || rows <= 0 {
		return nil
	}
	// On a tiny terminal, retain content without spending the entire area on
	// decoration. All other sizes reserve the complete frame before wrapping.
	framed := width >= 5 && rows >= 3
	inner, bodyRows := width, rows
	if framed {
		inner -= 4 // side borders and one space of inset on each side
		bodyRows -= 2
	}
	var body []string
	var dim []bool
	for i, line := range p.Lines {
		wrapped := strings.Split(ansi.Hardwrap(ansi.Strip(line), inner, true), "\n")
		body = append(body, wrapped...)
		for range wrapped {
			dim = append(dim, i < len(p.Dimmed) && p.Dimmed[i])
		}
	}
	var footer []string
	if p.Footer != "" {
		footer = strings.Split(ansi.Hardwrap(ansi.Strip(p.Footer), inner, true), "\n")
		if len(footer) > bodyRows {
			footer = footer[:bodyRows]
			footer[bodyRows-1] = ansi.Truncate(footer[bodyRows-1]+"…", inner, "…")
		}
	}
	bodyRows -= len(footer)
	if len(body) > bodyRows {
		body = body[:bodyRows]
		if bodyRows > 0 {
			body[bodyRows-1] = ansi.Truncate(body[bodyRows-1]+"…", inner, "…")
		}
	}
	if len(footer) > 0 && len(body) > 0 && len(body) < bodyRows {
		body = append(body, "") // separate actions when there is room
	}
	var lines []string
	frameStyle := spaceview.Style{FG: theme.Frame}
	bodyTheme := theme
	bodyTheme.Popup = 0
	frame := spaceview.DialogFrame{Theme: bodyTheme, Method: ansi.GraphemeWidth, Width: width}
	if framed {
		title := strings.Join(strings.Fields(ansi.Strip(p.Title)), " ")
		lines = append(lines, paintRow(frame.Header(title), bg))
	}
	for i, line := range append(body, footer...) {
		line = ansi.Truncate(line, inner, "…")
		padding := strings.Repeat(" ", max(inner-ansi.StringWidth(line), 0))
		highlighted := p.Highlight > 0 && i == p.Highlight-1 && i < len(body)
		dimmed := i < len(body) && i < len(dim) && dim[i]
		if p.BodyStyle != nil && i < len(body) && !highlighted && !dimmed {
			line = p.BodyStyle(line, i)
		}
		if highlighted {
			line = "\x1b[7m" + line + padding + "\x1b[27m"
			padding = ""
		}
		if dimmed {
			line = cDim + line + cReset
		}
		if i >= len(body) {
			if len(p.Buttons) != 0 && p.buttonRow(line) {
				for _, label := range p.Buttons {
					focused := label == p.Selected
					button := spaceview.DialogButton(theme, strings.TrimSpace(label), spaceview.ButtonAppearance{Primary: focused, Focused: focused, Disabled: slices.Contains(p.Disabled, label)})
					line = strings.Replace(line, label, button, 1)
				}
				if lead := p.ButtonsLead; lead != "" && strings.HasPrefix(line, lead+" ") {
					line = spaceview.StyleText(lead, spaceview.Style{FG: theme.Label, Bold: true}) + line[len(lead):]
				}
			} else if p.FooterStyle != nil {
				line = p.FooterStyle(line, i-len(body))
			} else {
				line = cOrange + cBold + line + cReset
			}
		}
		line += padding
		if framed {
			line = spaceview.StyleText("│ ", frameStyle) + line + spaceview.StyleText(" │", frameStyle)
		}
		lines = append(lines, paintRow(line, bg))
	}
	if framed {
		lines = append(lines, paintRow(frame.Footer(""), bg))
	}
	return lines
}

func (p popup) buttonRow(line string) bool {
	if p.ButtonsLead != "" {
		line = strings.TrimPrefix(line, p.ButtonsLead+" ")
	}
	for _, label := range p.Buttons {
		if strings.HasPrefix(line, label) {
			return true
		}
	}
	return false
}
