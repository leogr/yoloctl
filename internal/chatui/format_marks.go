package chatui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// markedRuns splits display-only text around hidden controls. An enclosing
// action still gets its original value, except at the marker's own cell.
func (m *Model) markedRuns(r run, label bool) []run {
	var out []run
	start := 0
	for at, ch := range r.Text {
		mark := markdownview.IsReorderingControl(ch) || label && unicode.Is(unicode.Cf, ch)
		if !mark {
			continue
		}
		if start < at {
			part := r
			part.Text = r.Text[start:at]
			out = append(out, part)
		}
		st := r.Style
		st.FG = m.theme.Warn
		out = append(out, run{
			Text: markdownview.FormatMark, Style: st,
			Act: action{Kind: markdownview.IntentFormatMark, Value: string(ch)},
		})
		start = at + utf8.RuneLen(ch)
	}
	if start == 0 {
		return []run{r}
	}
	if start < len(r.Text) {
		r.Text = r.Text[start:]
		out = append(out, r)
	}
	return out
}

// clipMarked keeps the original clipping rule after measuring visible marks.
func (m *Model) clipMarked(runs []run, width int) []run {
	if runsWidth(m.widthMethod, runs) <= width {
		return runs
	}
	budget := max(width-m.widthMethod.StringWidth("…"), 0)
	var out []run
	for _, r := range runs {
		if w := m.widthMethod.StringWidth(r.Text); w <= budget {
			out = append(out, r)
			budget -= w
		} else {
			if r.Act.Kind != markdownview.IntentFormatMark {
				r.Text = truncate(m.widthMethod, r.Text, budget, "")
				out = append(out, r)
			}
			break
		}
	}
	return append(out, deco("…", runs[0].Style))
}

// trackFormatMarks adds hover-only hits for the marks that actually fit.
func (m *Model) trackFormatMarks(runs []run, x, y, width int) {
	if !slices.ContainsFunc(runs, func(r run) bool { return r.Act.Kind == markdownview.IntentFormatMark }) {
		return
	}
	end := x + width
	for _, r := range runs {
		if x >= end {
			break
		}
		w := m.widthMethod.StringWidth(r.Text)
		if r.Act.Kind == markdownview.IntentFormatMark && w > 0 && x+w <= end {
			ch, _ := utf8.DecodeRuneInString(r.Act.Value)
			m.hits = append(m.hits, hit{x0: x, x1: x + w, y: y, area: hitFormatMark, item: int(ch)})
		}
		x += w
	}
}

func (m *Model) formatHint() []run {
	if m.overlay != nil {
		return nil
	}
	if code := m.hoveredFormat(); code != 0 {
		return []run{
			deco(" "+markdownview.FormatMark+" ", spaceview.Style{FG: m.theme.Warn}),
			deco(formatHintText(code), spaceview.Style{FG: m.theme.Text}),
		}
	}
	return nil
}

func (m *Model) hoveredFormat() rune {
	h := m.activeHover()
	if h.area != hitFormatMark {
		return 0
	}
	hit, ok := m.hitAt(h.x, h.y)
	if !ok || hit.area != hitFormatMark || hit.item != h.item {
		return 0
	}
	return rune(h.item)
}

func formatHintText(code rune) string {
	return fmt.Sprintf("Hidden format character U+%04X", code)
}

// markedMessageRows wraps direct prose after the marks have a visible width.
func (m *Model) markedMessageRows(text string, style spaceview.Style, width int) [][]run {
	var rows [][]run
	for _, line := range strings.Split(text, "\n") {
		if strings.ContainsFunc(line, markdownview.IsReorderingControl) {
			rows = append(rows, flowParts(m.widthMethod, m.markedRuns(deco(line, style), false), width, false)...)
			continue
		}
		for _, part := range wrapPlain(m.widthMethod, line, width) {
			rows = append(rows, []run{deco(part, style)})
		}
	}
	return rows
}

// markLabels masks one-line chrome that builds its runs before painting.
func (m *Model) markLabels(runs []run) []run {
	for i, r := range runs {
		if strings.ContainsFunc(r.Text, func(c rune) bool { return unicode.Is(unicode.Cf, c) }) {
			out := slicesCloneRuns(runs[:i])
			for _, r := range runs[i:] {
				out = append(out, m.markedRuns(r, true)...)
			}
			return out
		}
	}
	return runs
}

func buttonRuns(label []run, style spaceview.Style, act action) []run {
	if len(label) == 1 && label[0].Act.Kind != markdownview.IntentFormatMark {
		return []run{{Text: " " + label[0].Text + " ", Style: style, Act: act}}
	}
	pad := run{Text: " ", Style: style, Act: act}
	runs := append([]run{pad}, label...)
	return append(runs, pad)
}
