package chatui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// sortedMembers orders participants as IRC clients do: channel operators,
// then voiced members, then everyone else, alphabetically (case-folded)
// within each group. Ties keep a stable account order.
func sortedMembers(members []Member) []Member {
	out := slices.Clone(members)
	rank := func(m Member) int {
		switch {
		case m.Op:
			return 0
		case m.Voice:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(out, func(a, b Member) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		if c := strings.Compare(strings.ToLower(a.Nick), strings.ToLower(b.Nick)); c != 0 {
			return c
		}
		return strings.Compare(a.Account, b.Account)
	})
	return out
}

// panelWidth is the side panel width at a terminal width, or 0 when the
// transcript would keep fewer than 48 columns: the panel then overlays.
func panelWidth(width int) int {
	switch {
	case width >= 100:
		return 28
	case width >= 80:
		return 22
	}
	return 0
}

// panelRow is one side panel row; member indexes sortedMembers, a
// positive channel is 1 + the index of a channel in m.order, and head names
// the list whose heading the row is ("channels" or "participants").
type panelRow struct {
	runs    []run
	member  int
	channel int
	head    string
	// view names the view the row opens: panelYourCall, panelPinned or
	// panelManage.
	view string
}

// The panel's view rows, under the channels.
const (
	panelYourCall = "yourcall"
	panelPinned   = "pinned"
	panelManage   = "manage"
)

// panelTop is the panel's upper part: the channel rail (with more than one
// channel), then the Your call and Pinned rows and a blank row.
func (m *Model) panelTop(width int) []panelRow {
	rows := m.channelRail(width)
	// What the channel menu said about the server's catalog.
	note := func(text string, fg spaceview.Color) {
		for _, line := range wrapPlain(m.widthMethod, text, max(width-1, 1)) {
			rows = append(rows, panelRow{member: -1, runs: []run{deco(" "+line, spaceview.Style{FG: fg})}})
		}
		rows = append(rows, panelRow{member: -1})
	}
	switch {
	case m.catalogUnobserved:
		note("Server application not checked; use chat status.", m.theme.Dim)
	case !m.catalogApplied && m.catalogGeneration > 0:
		note("The server has not loaded the latest channel catalog yet.", m.theme.Capability)
	}
	return append(rows, m.viewRows(width)...)
}

// viewRows are the panel's Your call and Pinned rows. Your call counts the
// requests open for this person and those only not known, marked "?"
// (never 0 while some are not known); Pinned counts the shown channel's
// pinned messages once the room has listed them all, and shows only where
// the room has pins. The open view's row carries the selection bar.
func (m *Model) viewRows(width int) []panelRow {
	t := m.theme
	row := func(id, icon string, iconStyle spaceview.Style, label string, labelStyle spaceview.Style, count string, countStyle spaceview.Style, selected bool) panelRow {
		bg := spaceview.Color(0)
		mark := deco(" ", spaceview.Style{})
		if selected {
			bg = t.Raised
			mark = deco("▌", spaceview.Style{FG: t.Brand, BG: bg})
		}
		if m.panelCursorOn(panelItem{view: id}) {
			mark = deco("›", spaceview.Style{FG: t.Brand, BG: bg, Bold: true})
		}
		iconStyle.BG, labelStyle.BG, countStyle.BG = bg, bg, bg
		runs := []run{mark, deco(iconSlot(m.widthMethod, icon), iconStyle), m.hoverRun(deco(label, labelStyle), m.hovered(hitPanelView, 0, id))}
		if count != "" {
			count += " "
		}
		pad := width - runsWidth(m.widthMethod, runs) - m.widthMethod.StringWidth(count)
		if pad < 1 {
			runs[2].Text = truncate(m.widthMethod, runs[2].Text, max(m.widthMethod.StringWidth(runs[2].Text)+pad-1, 1), "…")
			pad = 1
		}
		runs = append(runs, deco(strings.Repeat(" ", pad), spaceview.Style{BG: bg}), deco(count, countStyle))
		return panelRow{member: -1, view: id, runs: runs}
	}
	open, _, unknown := m.yourCallCounts()
	count := ""
	switch {
	case unknown > 0:
		count = fmt.Sprintf("%d?", open+unknown)
	case open > 0:
		count = fmt.Sprint(open)
	}
	rows := []panelRow{row(panelYourCall, "⏳", spaceview.Style{FG: t.Warn}, yourCallTitle, spaceview.Style{FG: t.Brand, Bold: true}, count, spaceview.Style{FG: t.Brand, Bold: true}, m.yourCall != nil)}
	if m.pinListAvailable() {
		pinned := ""
		if n, ok := m.pinListCount(); ok {
			pinned = fmt.Sprint(n)
		}
		shown := m.overlay != nil && m.overlay.kind == overlayPinned
		rows = append(rows, row(panelPinned, "⊡", spaceview.Style{FG: t.Brand}, "Pinned", spaceview.Style{FG: t.Text, Bold: true}, pinned, spaceview.Style{FG: t.Dim}, shown))
	}
	if m.manageAvailable() {
		// Channel management (add, archive, restore; teams and boxes).
		shown := m.overlay != nil && m.overlay.kind == overlayManage
		rows = append(rows, row(panelManage, "", spaceview.Style{}, "Manage…", spaceview.Style{FG: t.Brand, Bold: true}, "", spaceview.Style{}, shown))
	}
	return append(rows, panelRow{member: -1})
}

// panelHeading is a side panel list's heading: a disclosure mark, the
// title and the list's count. A click on it collapses the list to this row
// or expands it again.
func (m *Model) panelHeading(id, title, count string, collapsed bool, width int, bg spaceview.Color) panelRow {
	t := m.theme
	mark := "▾"
	if collapsed {
		mark = "▸"
	}
	label := " " + mark + " " + title
	return panelRow{member: -1, head: id, runs: []run{
		m.hoverRun(deco(label, spaceview.Style{FG: t.Dim, BG: bg, Bold: true}), m.hovered(hitPanelHead, 0, id)),
		deco(strings.Repeat(" ", max(width-m.widthMethod.StringWidth(label)-len(count)-1, 1)), spaceview.Style{BG: bg}),
		deco(count, spaceview.Style{FG: t.Dim, BG: bg}),
	}}
}

// toggleList collapses a side panel list to its heading, or expands it.
func (m *Model) toggleList(id string) {
	switch id {
	case "channels":
		m.channelsCollapsed = !m.channelsCollapsed
	case "participants":
		m.participantsCollapsed = !m.participantsCollapsed
		m.rosterScroll = 0
	}
	m.hover = hoverKey{} // rows moved under the pointer
}

// channelRail lists the open channels at the top of a side panel,
// with unread counts and a marker on the visible one. One channel needs no
// rail; the top band still names it. Collapsed, the rail is its heading.
func (m *Model) channelRail(width int) []panelRow {
	t := m.theme
	offered := m.offeredChannels()
	if len(offered) < 2 {
		return nil
	}
	rows := []panelRow{m.panelHeading("channels", "CHANNELS", fmt.Sprint(len(offered)), m.channelsCollapsed, width, 0)}
	if m.channelsCollapsed {
		return append(rows, panelRow{member: -1})
	}
	for _, name := range offered {
		i := slices.Index(m.order, name)
		v := m.views[name]
		bg := spaceview.Color(0)
		mark := deco("  ", spaceview.Style{})
		nameStyle := m.channelNameStyle(v)
		if v == m.cur {
			bg = t.Raised
			mark = deco(" ▌", spaceview.Style{FG: t.Brand, BG: bg})
			nameStyle.BG, nameStyle.Bold = bg, true
		}
		if m.panelCursorOn(panelItem{channel: name}) {
			mark = deco(" ›", spaceview.Style{FG: t.Brand, BG: bg, Bold: true})
		}
		runs := []run{mark, m.hoverRun(deco(name, nameStyle), m.hovered(hitChannel, i, name))}
		var badge []run
		switch {
		case v.unreadMentions > 0:
			badge = []run{deco(fmt.Sprintf(" @%d ", v.unreadMentions), spaceview.Style{FG: t.Bright, BG: t.OperatorBG, Bold: true})}
		case v.unread > 0:
			badge = []run{deco(fmt.Sprintf(" %d ", v.unread), spaceview.Style{FG: t.Bright, BG: t.Frame, Bold: true})}
		case v.deleted:
			badge = []run{deco(" deleted", spaceview.Style{FG: t.Faint, BG: bg})}
		case v.membership == "left" || v.membership == "kicked" || v.membership == "joining" || v.membership == "unknown":
			badge = []run{deco(" "+v.membership, spaceview.Style{FG: t.Faint, BG: bg})}
		}
		pad := width - runsWidth(m.widthMethod, runs) - runsWidth(m.widthMethod, badge)
		if pad < 1 {
			runs[1].Text = truncate(m.widthMethod, runs[1].Text, max(m.widthMethod.StringWidth(runs[1].Text)+pad-1, 1), "…")
			pad = 1
		}
		runs = append(runs, deco(strings.Repeat(" ", pad), spaceview.Style{BG: bg}))
		rows = append(rows, panelRow{member: -1, channel: i + 1, runs: append(runs, badge...)})
	}
	return append(rows, panelRow{member: -1})
}

// participantRows renders the participants panel: a quiet heading with the
// count, then operators, voiced members and everyone else, each as a
// two-row card (a glyph tile, the name, and a role line), and a closing
// note. Cards keep their height however many participants there are: when
// they do not fit, the list scrolls by whole cards (m.rosterScroll, clamped
// here), with a dim row naming how many are above or below. The heading
// never scrolls. In the side panel (collapsible) a click on the heading
// collapses the list to it; the overlay, opened on purpose, always lists.
func (m *Model) participantRows(members []Member, width, height int, bg spaceview.Color, collapsible bool) []panelRow {
	t := m.theme
	m.layout.rosterPage = 0
	if height <= 0 {
		return nil
	}
	count := fmt.Sprint(len(members))
	away := 0
	for _, mem := range members {
		if mem.Away {
			away++
		}
	}
	// The online and away counts are on the heading where they fit (28
	// cells), else on a dim row under it.
	var summary []panelRow
	if collapsible && m.members != nil {
		long := fmt.Sprintf("%d online", len(members))
		if away > 0 {
			long += fmt.Sprintf(" · %d away", away)
		}
		switch {
		case width >= 28 && away > 0:
			count += fmt.Sprintf(" · %d away", away)
		case width < 28:
			summary = []panelRow{{member: -1, runs: []run{deco(" "+truncate(m.widthMethod, long, max(width-1, 1), "…"), spaceview.Style{FG: t.Dim, BG: bg})}}}
		}
	}
	var heading panelRow
	if collapsible {
		heading = m.panelHeading("participants", "PARTICIPANTS", count, m.participantsCollapsed, width, bg)
		if m.participantsCollapsed {
			return []panelRow{heading}
		}
	} else {
		head := " PARTICIPANTS"
		heading = panelRow{member: -1, runs: []run{
			deco(head, spaceview.Style{FG: t.Dim, BG: bg, Bold: true}),
			deco(strings.Repeat(" ", max(width-len(head)-len(count)-1, 1)), spaceview.Style{BG: bg}),
			deco(count, spaceview.Style{FG: t.Dim, BG: bg}),
		}}
	}
	rows := append(append([]panelRow{heading}, summary...), panelRow{member: -1})
	if m.members == nil {
		return append(rows, panelRow{member: -1, runs: []run{deco(" waiting for the room…", spaceview.Style{FG: t.Dim, BG: bg})}})
	}
	m.layout.cardWidth = width
	var cards []panelRow
	for i, mem := range members {
		name, role := m.memberCard(mem, width, bg)
		cards = append(cards, panelRow{member: i, runs: name}, panelRow{member: i, runs: role})
	}
	avail := height - len(rows)
	if avail <= 0 {
		// Only the heading fits (the channel rail took the rest): no card
		// shows and nothing scrolls until the panel grows again.
		return rows[:min(height, len(rows))]
	}
	if len(cards) <= avail {
		m.rosterScroll = 0
		rows = append(rows, cards...)
		// The closing note shows only with room for all of it.
		note := []string{" Everyone in " + m.name, " sees its messages.", " Click a box to attach."}
		if len(cards)+1+len(note) <= avail {
			rows = append(rows, panelRow{member: -1})
			for _, line := range note {
				rows = append(rows, panelRow{member: -1, runs: []run{deco(line, spaceview.Style{FG: t.Faint, BG: bg})}})
			}
		}
		return rows
	}
	// Scrolled: the first k cards are hidden, the second heading row names
	// them, and the last row names the cards below. The last position shows
	// the last card.
	more := func(text string) panelRow {
		return panelRow{member: -1, runs: []run{deco(text, spaceview.Style{FG: t.Dim, BG: bg})}}
	}
	// A page is the cards one screen shows while more are below (one row
	// names them), so paging never skips a card.
	m.layout.rosterPage = max((avail-1)/2, 1)
	// The last position still shows the last card's name row.
	k := min(max(m.rosterScroll, 0), max((len(cards)-avail+1)/2, 0), len(members)-1)
	m.rosterScroll = k
	if k > 0 {
		rows[len(rows)-1] = more(fmt.Sprintf(" ▲ %d above", k))
	}
	rest := cards[2*k:]
	if len(rest) <= avail {
		return append(rows, rest...)
	}
	// One row names what is below; a card is not split across that edge
	// unless no whole card fits, when its name row still shows.
	n := max(avail-1, 0)
	if n > 1 && rest[n].member == rest[n-1].member {
		n--
	}
	if n == 0 {
		n = min(avail, 1)
	}
	seen := map[int]bool{}
	for _, r := range rest[:n] {
		seen[r.member] = true
	}
	rows = append(rows, rest[:n]...)
	if n < avail {
		rows = append(rows, more(fmt.Sprintf(" ▼ %d more", len(members)-k-len(seen))))
	}
	return rows
}

// scrollRoster moves the participants panel by n cards (negative: up)
// when the last frame showed it scrolled; the next frame clamps it.
func (m *Model) scrollRoster(n int) {
	if !m.rosterShown() || m.layout.rosterPage == 0 {
		return
	}
	m.rosterScroll = max(m.rosterScroll+n, 0)
	m.hover = hoverKey{} // the cards moved under the pointer
}

// rosterShown reports whether the participants panel is on screen: the side
// panel on a wide screen, or the overlay on a narrow one.
func (m *Model) rosterShown() bool {
	if panelWidth(m.width) > 0 {
		return m.rosterOpen
	}
	return m.rosterOverlay
}

// roleMark is the cell right before a participant's name: @ for a channel
// operator, + for voice, otherwise a space so names stay aligned. It comes
// only from the observed channel roles, never from the identity map.
func (m *Model) roleMark(mem Member, bg spaceview.Color) run {
	switch {
	case mem.Op:
		return deco("@", spaceview.Style{FG: m.theme.OperatorFG, BG: bg, Bold: true})
	case mem.Voice:
		return deco("+", spaceview.Style{FG: m.theme.OK, BG: bg, Bold: true})
	}
	return deco(" ", spaceview.Style{BG: bg})
}

// memberIndent is where a participant's name starts in the panel: one
// cell, the glyph's slot (two cells and a space) and the role mark. The
// second row starts there too, so it reads under the name.
const memberIndent = 5

// memberCard is a participant's two panel rows: the glyph in its own color
// in a two-cell slot (no tile behind it: restyle part 7), the role mark and
// name with presence, then a dim line with a box's observed model or a
// human's "human", and any away reason; it stays blank when nothing is
// known.
func (m *Model) memberCard(mem Member, width int, bg spaceview.Color) ([]run, []run) {
	name, text, failure := m.memberCardContent(mem, width, bg)
	style := spaceview.Style{FG: m.theme.Dim, BG: bg}
	if failure {
		style.FG, style.Bold = m.theme.Bad, true
	}
	role := []run{deco(strings.Repeat(" ", memberIndent)+m.roleText(mem, text, roleCells(width)), style)}
	return name, role
}

// memberCardContent is shared with the marquee. Budget the presence mark,
// away cue, live wait and both comparison marks before shortening the name.
func (m *Model) memberCardContent(mem Member, width int, bg spaceview.Color) ([]run, string, bool) {
	t := m.theme
	w := m.identify(mem.Nick, mem.Account)
	presence, active := m.memberPresence(mem)
	nameStyle := spaceview.Style{FG: w.color, BG: bg, Bold: true}
	if mem.Away {
		nameStyle.FG = t.Dim
	}
	name := []run{
		deco(" ", spaceview.Style{BG: bg}),
		deco(iconSlot(m.widthMethod, w.glyph), spaceview.Style{FG: w.color, BG: bg, Bold: true}),
		m.roleMark(mem, bg),
		m.hoverRun(run{Text: w.name, Style: nameStyle, Act: action{Kind: actAuthor, Value: mem.Account, Extra: mem.Nick}}, m.panelHovered(mem)),
	}
	now := m.now()
	box := w.trusted && w.box && !w.human
	dot := m.presenceDot(presence, active, bg)
	if box {
		dot = m.listenerDot(mem, active, bg)
	}
	dot.Text += " "
	presenceRuns := []run{dot}
	failure := m.rosterFailure(w, width, now)
	if (box || failure != "") && presence.Availability == spacetelemetry.AvailabilityAway {
		presenceRuns = append(presenceRuns, deco("away ", spaceview.Style{FG: t.Warn, BG: bg}))
	}
	presenceWidth := runsWidth(m.widthMethod, presenceRuns)
	warn, drift := false, false
	for _, reason := range m.comparisonReasons(w, now) {
		switch reason.Code {
		case agentsession.ReasonModelDiffers:
			warn = true
		case agentsession.ReasonModelDrift:
			drift = true
		}
	}
	warnText, driftText := "", ""
	if warn {
		warnText = " !"
	}
	if drift {
		driftText = " ≠"
	}
	markWidth := m.widthMethod.StringWidth(warnText + driftText)
	wait, waiting := m.stateTag(w, now)
	waitText, waitOnSecond := "", ""
	if waiting {
		waitText = " " + wait
		if runsWidth(m.widthMethod, name)+presenceWidth+markWidth+m.widthMethod.StringWidth(waitText) > width {
			waitText = " ⏳"
			waitOnSecond = strings.TrimPrefix(wait, "⏳ ")
		}
	}
	if warn && runsWidth(m.widthMethod, name)+presenceWidth+m.widthMethod.StringWidth(waitText+" ! model/effort differs"+driftText) <= width {
		warnText = " ! model/effort differs"
	}
	essentialWidth := presenceWidth + m.widthMethod.StringWidth(waitText+warnText+driftText)
	if w.me && runsWidth(m.widthMethod, name)+essentialWidth+m.widthMethod.StringWidth(" · you") <= width {
		name = append(name, deco(" · you", spaceview.Style{FG: t.Dim, BG: bg}))
	}
	if room := width - runsWidth(m.widthMethod, name) - essentialWidth; room < 0 {
		name[3].Text = truncate(m.widthMethod, name[3].Text, max(m.widthMethod.StringWidth(name[3].Text)+room, 1), "…")
	}
	if waitText != "" {
		name = append(name, deco(waitText, spaceview.Style{FG: t.Capability, BG: bg, Bold: true}))
	}
	if warnText != "" {
		name = append(name, deco(warnText, spaceview.Style{FG: t.Warn, BG: bg, Bold: true}))
	}
	if driftText != "" {
		name = append(name, deco(driftText, spaceview.Style{FG: t.Dim, BG: bg}))
	}
	name = append(name, deco(strings.Repeat(" ", max(width-runsWidth(m.widthMethod, name)-presenceWidth, 0)), spaceview.Style{BG: bg}))
	name = append(name, presenceRuns...)
	if failure != "" {
		return name, failure, true
	}
	if waitOnSecond != "" {
		return name, waitOnSecond, false
	}
	text := m.roleLine(w, mem, presence)
	if rt, ok := m.runtimeOf(w); ok && rt.Historical && !runtimeStale(rt, now) && m.widthMethod.StringWidth(text) > roleCells(width) {
		text = rt.historicalSummary(now)
	}
	return name, text, false
}

// listenerPresence combines currently visible connections of one enrolled
// account. Only a complete capable view can interpret the reports.
func (m *Model) listenerPresence(account string) (string, string, spaceview.Color) {
	t := m.theme
	if !m.connected {
		return "●", "disconnected", t.Dim
	}
	if !m.listenerComplete {
		return "?", "listener unavailable", t.Warn
	}
	allOff, seen := true, false
	for _, peer := range m.members {
		if peer.Account != account {
			continue
		}
		if peer.Listener == "on" {
			return "●", "listening", t.OK
		}
		seen = true
		allOff = allOff && peer.Listener == "off"
	}
	if !seen {
		return "●", "disconnected", t.Dim
	}
	if allOff {
		return "○", "not listening", t.Label
	}
	return "○", "connected · no listener reported", t.Label
}

func (m *Model) listenerDot(mem Member, active bool, bg spaceview.Color) run {
	mark, _, color := m.listenerPresence(mem.Account)
	if active {
		color = m.theme.ActiveTone(color, !m.opts.NoMotion, m.tele.frame)
	}
	return deco(mark, spaceview.Style{FG: color, BG: bg})
}

// presenceDot is a participant's own IRC availability, always a solid ●:
// green connected, yellow away, gray not connected. Box activity (output
// or sustained load) makes whichever dot is shown breathe with space view's
// shared tone; activity never changes the glyph, hue or state.
func (m *Model) presenceDot(p spacetelemetry.Presence, active bool, bg spaceview.Color) run {
	t := m.theme
	c := t.OK
	switch p.Availability {
	case spacetelemetry.AvailabilityAway:
		c = t.Warn
	case spacetelemetry.AvailabilityUnknown:
		c = t.Dim
	}
	if active {
		c = t.ActiveTone(c, !m.opts.NoMotion, m.tele.frame)
	}
	return deco("●", spaceview.Style{FG: c, BG: bg})
}

// presenceLabel gives away a word even when the member supplied no reason.
func presenceLabel(p spacetelemetry.Presence) string {
	switch {
	case p.Availability == spacetelemetry.AvailabilityAway:
		if reason := oneLine(p.Detail); reason != "" {
			return reason
		}
		return "away"
	case p.Label != "" && p.Detail != "":
		return p.Label + ": " + oneLine(p.Detail)
	case p.Label != "":
		return p.Label
	}
	return p.Detail
}

// rosterFailure returns the complete short label only when it fits the row.
func (m *Model) rosterFailure(w who, width int, now time.Time) string {
	if state, ok := m.stateOf(w, now); ok && state.Kind == StateFailed {
		label := state.failureLabels().Short
		if m.widthMethod.StringWidth(label) <= roleCells(width) {
			return label
		}
	}
	return ""
}
