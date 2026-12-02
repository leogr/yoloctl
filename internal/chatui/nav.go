package chatui

import (
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// Back and forward chips sit where the reader looks: "‹ back to where you
// were" on the message a jump landed on, "› again" after the link that led on
// once the reader is back. Each appears only while its list has an entry and
// its message is drawn; clicks, Esc / Ctrl+[ (back) and the mouse's side
// buttons do the same. There is no forward key: Ctrl+] means back in Your call.
const (
	navBackLong  = " ‹ back to where you were "
	navBackShort = " ‹ back "
	navFwdLong   = " › again "
	navFwdShort  = " › "
)

// navChip is one chip planned for a transcript row: its id ("back" or
// "forward") and its label.
type navChip struct{ id, label string }

// navRow is what a transcript row carries: chips after its text (inline) or
// right-aligned (on a message's header row, back first).
type navRow struct {
	chips []navChip
	right bool
}

// navPlan decides, once per frame, which transcript rows carry chips. The
// forward chip goes after the clicked link when that row has room, else on
// its message's header row; a header that also carries the back chip shows
// both, shortened to fit.
func (m *Model) navPlan(rows []transcriptRow, tw int) map[int]navRow {
	plan := map[int]navRow{}
	width := func(chips []navChip) int { return m.chipsWidth(chips) }
	// One free cell before the chips and, right-aligned, one after them.
	// A header under the pointer also carries the operator's blue mark,
	// appended before the chips (hoverRow).
	fits := func(r transcriptRow, chips []navChip) bool {
		return runsWidth(m.widthMethod, r.runs)+m.hoverMarkWidth(r)+2+width(chips) <= tw
	}
	header := func(key string) int {
		for i, r := range rows {
			if r.key == key && r.kind == rowHeader {
				return i
			}
		}
		return -1
	}
	backAt, fwdAt := -1, -1
	if len(m.back) > 0 {
		backAt = header(m.back[len(m.back)-1].target)
	}
	if n := len(m.fwd); n > 0 && m.fwd[n-1].via != nil {
		via := m.fwd[n-1].via
		// The chip goes on the row where the clicked link ends.
		if i := m.linkEnd(rows, via.key, via.to, via.token); i >= 0 {
			for _, label := range []string{navFwdLong, navFwdShort} {
				if fits(rows[i], []navChip{{"forward", label}}) {
					plan[i] = navRow{chips: []navChip{{"forward", label}}}
					break
				}
			}
			if _, ok := plan[i]; !ok {
				fwdAt = header(via.key) // the link's row is full
			}
		}
	}
	var tries [][]navChip
	switch {
	case backAt >= 0 && backAt == fwdAt:
		tries = [][]navChip{
			{{"back", navBackLong}, {"forward", navFwdShort}},
			{{"back", navBackShort}, {"forward", navFwdShort}},
			{{"back", navBackShort}},
		}
	case backAt >= 0:
		tries = [][]navChip{{{"back", navBackLong}}, {{"back", navBackShort}}}
	}
	for _, chips := range tries {
		if fits(rows[backAt], chips) {
			plan[backAt] = navRow{chips: chips, right: true}
			break
		}
	}
	if fwdAt >= 0 && fwdAt != backAt && fits(rows[fwdAt], []navChip{{"forward", navFwdShort}}) {
		plan[fwdAt] = navRow{chips: []navChip{{"forward", navFwdShort}}, right: true}
	}
	return plan
}

// chipsWidth is the cells chips take side by side, one apart.
func (m *Model) chipsWidth(chips []navChip) int {
	n := max(len(chips)-1, 0)
	for _, c := range chips {
		n += m.widthMethod.StringWidth(c.label)
	}
	return n
}

// rowLinksTo reports whether the row draws a link to message id.
func rowLinksTo(r transcriptRow, id string) bool {
	for _, run := range r.runs {
		if isLinkTo(run, id) {
			return true
		}
	}
	return false
}

func isLinkTo(r run, id string) bool {
	return (r.Act.Kind == actRef || r.Act.Kind == actReply) && r.Act.Value == id
}

// linkToken identifies one link token in a message: which of the
// message's references to the same message it is, counted in its logical
// lines (adjacent pieces with the same action are one token, as previews
// group them). Wrapping, a reference above turning into a preview and a
// drawing finishing above leave that count unchanged, so the click and the
// chip agree. A reply line, outside the body, is one token.
func (m *Model) linkToken(r transcriptRow, rn run) string {
	b, ok := m.bodyCache[r.key]
	if !ok || r.line < 0 || r.line >= len(b.lines) || rn.Act.Kind != actRef {
		return "reply"
	}
	n := 0
	for l, dl := range b.lines {
		pieces := dl.Pieces
		for k := 0; k < len(pieces); k++ {
			p := pieces[k]
			end := k
			for end+1 < len(pieces) && pieces[end+1].Act == p.Act && pieces[end+1].Start == pieces[end].End {
				end++
			}
			if p.Act == rn.Act {
				if l == r.line && rn.Start >= p.Start && rn.Start < pieces[end].End {
					return strconv.Itoa(n)
				}
				n++
			}
			k = end
		}
	}
	return "?"
}

// linkTokenAt is the token of the link drawn at cell x of row r.
func (m *Model) linkTokenAt(r transcriptRow, x int) string {
	cells := 0
	for _, rn := range r.runs {
		w := m.widthMethod.StringWidth(rn.Text)
		if x >= cells && x < cells+w {
			return m.linkToken(r, rn)
		}
		cells += w
	}
	return ""
}

// linkEnd is the row on which the given token of message key's links to id
// ends, or -1.
func (m *Model) linkEnd(rows []transcriptRow, key, id, token string) int {
	end := -1
	for i, r := range rows {
		if r.key != key {
			continue
		}
		for _, run := range r.runs {
			if isLinkTo(run, id) && m.linkToken(r, run) == token {
				end = i
			}
		}
	}
	return end
}

// navRuns adds row j's planned chips to its runs, drawn on screen row y,
// and records each chip's click target in screen columns (the transcript
// starts at transcriptX, after the panel on the left).
func (m *Model) navRuns(plan map[int]navRow, j, y, tw int, runs []run) []run {
	p, ok := plan[j]
	if !ok {
		return runs
	}
	t := m.theme
	w := runsWidth(m.widthMethod, runs)
	total := m.chipsWidth(p.chips)
	x := w + 1
	if p.right {
		x = max(tw-total-1, w+1) // the plan made room; never pad by less
	}
	out := append(append([]run(nil), runs...), deco(strings.Repeat(" ", x-w), spaceview.Style{}))
	for i, c := range p.chips {
		if i > 0 {
			out = append(out, deco(" ", spaceview.Style{})) // two buttons, not one
			x++
		}
		cw := m.widthMethod.StringWidth(c.label)
		out = append(out, hoverRuns([]run{deco(c.label, spaceview.Style{FG: t.Text, BG: t.Surface, Bold: true})}, m.hovered(hitNav, 0, c.id))...)
		tx := m.layout.transcriptX
		m.hits = append(m.hits, hit{x0: tx + x, x1: tx + x + cw, y: y, area: hitNav, id: c.id})
		x += cw
	}
	return out
}

// navBackChip is the "‹" drawn before Jump to latest while back is possible,
// so going back stays one click away after any scrolling.
func (m *Model) navBackChip() []run {
	t := m.theme
	return hoverRuns([]run{deco(" ‹ ", spaceview.Style{FG: t.Text, BG: t.Surface, Bold: true})}, m.hovered(hitNav, 0, "back"))
}
