package boxuse

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/displaywidth"
)

// CursorSuffixStyle describes the cell rendition from the cursor through the
// last retained glyph. A zero value means the screen supplied no evidence.
type CursorSuffixStyle struct {
	Row         int       `json:"row"`
	Start       int       `json:"start"`
	End         int       `json:"end"`
	PendingWrap bool      `json:"pending_wrap"`
	Style       CellStyle `json:"style"`
}

// UnmarshalJSON discards incomplete or unknown evidence, so a saved frame
// from a newer producer cannot qualify on a subset of its style attributes.
func (s *CursorSuffixStyle) UnmarshalJSON(data []byte) error {
	*s = CursorSuffixStyle{}
	var wire struct {
		Row         *int       `json:"row"`
		Start       *int       `json:"start"`
		End         *int       `json:"end"`
		PendingWrap *bool      `json:"pending_wrap"`
		Style       *CellStyle `json:"style"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil || wire.Row == nil || wire.Start == nil || wire.End == nil || wire.PendingWrap == nil || wire.Style == nil || !wire.Style.Valid() {
		return nil
	}
	*s = CursorSuffixStyle{Row: *wire.Row, Start: *wire.Start, End: *wire.End, PendingWrap: *wire.PendingWrap, Style: *wire.Style}
	return nil
}

// CellStyle is the exact supported rendition of a cell. Empty colors and
// false attributes are the terminal defaults.
type CellStyle struct {
	Foreground string `json:"foreground,omitempty" yaml:"foreground,omitempty"`
	Background string `json:"background,omitempty" yaml:"background,omitempty"`
	Bold       bool   `json:"bold,omitempty" yaml:"bold,omitempty"`
	Faint      bool   `json:"faint,omitempty" yaml:"faint,omitempty"`
	Inverse    bool   `json:"inverse,omitempty" yaml:"inverse,omitempty"`
	Italic     bool   `json:"italic,omitempty" yaml:"italic,omitempty"`
	Strike     bool   `json:"strike,omitempty" yaml:"strike,omitempty"`
}

var cellColor = regexp.MustCompile(`^(|#[0-9a-f]{6}|index:(0|[1-9][0-9]?|1[0-9]{2}|2[0-4][0-9]|25[0-5]))$`)

// Valid reports whether the foreground and background are in canonical form.
func (s CellStyle) Valid() bool {
	return cellColor.MatchString(s.Foreground) && cellColor.MatchString(s.Background)
}

// Prefix checks that this suffix's cell boundaries agree with the plain row.
// A qualifying suffix starts at a nonblank glyph. The returned prefix retains
// every cell before it, including editable blanks.
func (s CursorSuffixStyle) Prefix(line string) (string, bool) {
	if s.Start < 0 || s.End <= s.Start || !utf8.ValidString(line) {
		return "", false
	}
	cells := (displaywidth.Options{}).StringGraphemes(line)
	offset, col, start := 0, 0, -1
	for cells.Next() {
		glyph := cells.Value()
		width := cells.Width()
		if width <= 0 || strings.ContainsFunc(glyph, uncertainCellRune) || col < s.Start && s.Start < col+width {
			return "", false
		}
		if col == s.Start {
			if strings.TrimSpace(glyph) == "" {
				return "", false
			}
			start = offset
		}
		col += width
		offset += len(glyph)
	}
	if start < 0 || col != s.End {
		return "", false
	}
	return line[:start], true
}

// readCursorSuffix compares the pinned formatter's styled row to the plain
// row. Only native cell text, SGR and OSC 8 belong in a styled row. Keep link
// state long enough to reject a linked suffix without saving a URI.
func readCursorSuffix(styled, plain string, c cursor, cols int, pendingWrap bool) CursorSuffixStyle {
	if c.Col < 0 || !utf8.ValidString(plain) {
		return CursorSuffixStyle{}
	}
	var suffix, style CellStyle
	found, linked := false, false
	col := 0
	// Use a fixed-width policy independent of the host's ambiguous-width
	// setting. Segment the whole plain row so an escape cannot split a glyph.
	cells := (displaywidth.Options{}).StringGraphemes(plain)
	for len(styled) > 0 {
		switch {
		case strings.HasPrefix(styled, "\x1b["):
			params, rest, ok := strings.Cut(styled[2:], "m")
			if !ok || !style.applySGR(params) {
				return CursorSuffixStyle{}
			}
			styled = rest
		case strings.HasPrefix(styled, "\x1b]8;"):
			link, rest, terminated := strings.Cut(styled[4:], "\x1b\\")
			_, uri, separated := strings.Cut(link, ";")
			if !terminated || !separated || strings.ContainsFunc(link, unicode.IsControl) {
				return CursorSuffixStyle{}
			}
			linked, styled = uri != "", rest
		case styled[0] == '\x1b':
			return CursorSuffixStyle{}
		default:
			text, _, _ := strings.Cut(styled, "\x1b")
			styled = styled[len(text):]
			retained := text[:min(len(text), len(plain))]
			if !strings.HasPrefix(plain, retained) || strings.TrimRight(text[len(retained):], " ") != "" {
				return CursorSuffixStyle{}
			}
			plain = plain[len(retained):]
			for len(retained) > 0 && cells.Next() {
				glyph := cells.Value()
				width := cells.Width()
				if len(glyph) > len(retained) || width <= 0 || col+width > cols ||
					strings.ContainsFunc(glyph, uncertainCellRune) || col < c.Col && c.Col < col+width {
					return CursorSuffixStyle{}
				}
				if col >= c.Col {
					if linked || found && suffix != style {
						return CursorSuffixStyle{}
					}
					suffix, found = style, true
				}
				retained = retained[len(glyph):]
				col += width
			}
			if len(retained) != 0 {
				return CursorSuffixStyle{}
			}
		}
	}
	if plain != "" || linked || !found {
		return CursorSuffixStyle{}
	}
	return CursorSuffixStyle{Row: c.Row, Start: c.Col, End: col, PendingWrap: pendingWrap, Style: suffix}
}

func uncertainCellRune(r rune) bool {
	// The native core can widen clusters that contain spacing marks. The Go
	// width calculation above uses the leading rune for those clusters.
	return unicode.IsControl(r) || unicode.Is(unicode.Mc, r)
}

// applySGR accepts the canonical parameters the row formatter emits for
// supported attributes. Unknown rendition leaves the entire row uncertain.
func (s *CellStyle) applySGR(params string) bool {
	if params == "" {
		params = "0"
	}
	for params != "" {
		param, rest, sep := strings.Cut(params, ";")
		code, err := strconv.ParseUint(param, 10, 8)
		if err != nil || sep && rest == "" {
			return false
		}
		params = rest
		switch {
		case code == 0:
			*s = CellStyle{}
		case code == 1:
			s.Bold = true
		case code == 2:
			s.Faint = true
		case code == 22:
			s.Bold, s.Faint = false, false
		case code == 3 || code == 23:
			s.Italic = code == 3
		case code == 7 || code == 27:
			s.Inverse = code == 7
		case code == 9 || code == 29:
			s.Strike = code == 9
		case code >= 30 && code <= 37:
			s.Foreground = fmt.Sprintf("index:%d", code-30)
		case code >= 90 && code <= 97:
			s.Foreground = fmt.Sprintf("index:%d", code-90+8)
		case code == 39:
			s.Foreground = ""
		case code >= 40 && code <= 47:
			s.Background = fmt.Sprintf("index:%d", code-40)
		case code >= 100 && code <= 107:
			s.Background = fmt.Sprintf("index:%d", code-100+8)
		case code == 49:
			s.Background = ""
		case code == 38 || code == 48:
			var color string
			var ok bool
			color, params, ok = parseRenditionColor(params)
			if !ok {
				return false
			}
			if code == 38 {
				s.Foreground = color
			} else {
				s.Background = color
			}
		default:
			return false
		}
	}
	return true
}

func parseRenditionColor(params string) (string, string, bool) {
	mode, rest, _ := strings.Cut(params, ";")
	var channels int
	switch mode {
	case "5":
		channels = 1
	case "2":
		channels = 3
	default:
		return "", "", false
	}
	var color uint64
	for range channels {
		channel, tail, sep := strings.Cut(rest, ";")
		value, err := strconv.ParseUint(channel, 10, 8)
		if err != nil || sep && tail == "" {
			return "", "", false
		}
		color = color<<8 | value
		rest = tail
	}
	if channels == 1 {
		return fmt.Sprintf("index:%d", color), rest, true
	}
	return fmt.Sprintf("#%06x", color), rest, true
}
