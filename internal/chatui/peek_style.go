package chatui

import (
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// sgrState is the rendition an SGR stream has set so far.
type sgrState struct {
	fg, bg                     spaceview.Color
	bold, italic, under, inver bool
}

// style is the state as a run style inside the screen's frame. The
// session's default background is the chat's own, the same on every cell;
// inverse video swaps foreground and background, with the theme's text and
// surface colours for the terminal defaults, so a selection shown only by
// inversion stays visible.
func (s sgrState) style(t spaceview.Theme) spaceview.Style {
	fg, bg := s.fg, s.bg
	if fg == 0 {
		fg = t.Text
	}
	if s.inver {
		if bg == 0 {
			bg = t.Surface
		}
		fg, bg = bg, fg
	}
	return spaceview.Style{FG: fg, BG: bg, Bold: s.bold, Italic: s.italic, Underline: s.under}
}

// styledRuns turns one styled screen line into runs: SGR sets the style,
// every other escape sequence is dropped, and the text is cleaned as screen
// text is (controls dropped, image placeholder cells as spaces).
func styledRuns(line string, t spaceview.Theme) []run {
	var out []run
	var st sgrState
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, deco(cleanScreenLine(text.String()), st.style(t)))
			text.Reset()
		}
	}
	for i := 0; i < len(line); {
		c := line[i]
		if c != 0x1b {
			text.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(line) {
			break
		}
		switch line[i+1] {
		case '[': // CSI: parameters, then a final byte
			j := i + 2
			for j < len(line) && (line[j] < 0x40 || line[j] > 0x7e) {
				j++
			}
			if j >= len(line) {
				i = len(line)
				continue
			}
			if line[j] == 'm' {
				flush()
				st = applyPeekSGR(st, line[i+2:j])
			}
			i = j + 1
		case ']', 'P', '_', '^': // strings end with BEL or ST
			j := i + 2
			for j < len(line) {
				if line[j] == 0x07 {
					j++
					break
				}
				if line[j] == 0x1b && j+1 < len(line) && line[j+1] == '\\' {
					j += 2
					break
				}
				j++
			}
			i = j
		default:
			i += 2
		}
	}
	flush()
	return out
}

// applyPeekSGR applies one SGR parameter list (';' or ':' separated).
func applyPeekSGR(st sgrState, params string) sgrState {
	if params == "" {
		return sgrState{}
	}
	fields := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	num := func(i int) int {
		if i >= len(fields) {
			return -1
		}
		n, err := strconv.Atoi(fields[i])
		if err != nil {
			return -1
		}
		return n
	}
	for i := 0; i < len(fields); i++ {
		switch n := num(i); {
		case n == 0:
			st = sgrState{}
		case n == 1:
			st.bold = true
		case n == 22:
			st.bold = false
		case n == 3:
			st.italic = true
		case n == 23:
			st.italic = false
		case n == 4:
			st.under = true
		case n == 24:
			st.under = false
		case n == 7:
			st.inver = true
		case n == 27:
			st.inver = false
		case n >= 30 && n <= 37:
			st.fg = spaceview.PaletteColor(n - 30)
		case n >= 90 && n <= 97:
			st.fg = spaceview.PaletteColor(n - 90 + 8)
		case n == 39:
			st.fg = 0
		case n >= 40 && n <= 47:
			st.bg = spaceview.PaletteColor(n - 40)
		case n >= 100 && n <= 107:
			st.bg = spaceview.PaletteColor(n - 100 + 8)
		case n == 49:
			st.bg = 0
		case n == 38 || n == 48:
			var c spaceview.Color
			switch num(i + 1) {
			case 5:
				if v := num(i + 2); v >= 0 && v <= 255 {
					c = spaceview.PaletteColor(v)
				}
				i += 2
			case 2:
				r, g, b := num(i+2), num(i+3), num(i+4)
				if r >= 0 && g >= 0 && b >= 0 {
					c = spaceview.RGB(uint8(r), uint8(g), uint8(b))
				}
				i += 4
			default:
				continue
			}
			if n == 38 {
				st.fg = c
			} else {
				st.bg = c
			}
		}
	}
	return st
}
