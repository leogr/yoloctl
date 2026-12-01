package chatui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/tui/windowtitle"
)

// viewLayout records where the last frame drew each region, so mouse
// events map to the same rows and targets the user saw.
type viewLayout struct {
	bodyTop, bodyHeight int
	transcriptWidth     int
	panelMembers        []Member
	// cardWidth is the participants panel's width when it drew its two-row
	// cards, else 0.
	cardWidth int
	// panelX0 and panelX1 bound the participants panel's columns over the
	// body rows (both 0 when it is hidden), so the wheel there scrolls it;
	// rosterPage is the cards one page key moves, 0 when all fit.
	panelX0, panelX1 int
	rosterPage       int
	inputTop         int
	inputRows        int
	firstDraftRow    int
	draftRows        []draftRow
}

type hitArea int

const (
	hitTranscript hitArea = iota + 1
	hitTop
	hitPanel
	hitSuggest
	hitFooter
	hitReplyCancel
	hitComposer
	hitOverlay
	hitOverlayRow
	hitOverlayButton
	hitOverlayClose
	hitChannel
	hitFold       // a collapsed paste or image in the composer; id is its number
	hitFilter     // the divider's For me / filter toggle
	hitPanelHead  // a side panel list's heading; id is "channels" or "participants"
	hitDetail     // a Show chip's detail above the footer: no action
	hitFormatMark // a generated glyph with a hover hint
	hitStatus     // the status message’s ✕ in the separator line
)

// hit is one click target of the last frame, covering cells [x0, x1) of
// row y (or rows [y, y1) when y1 > y).
type hit struct {
	x0, x1, y, y1 int
	area          hitArea
	item          int
	id            string
}

func (m *Model) hitAt(x, y int) (hit, bool) {
	for i := len(m.hits) - 1; i >= 0; i-- {
		h := m.hits[i]
		rows := y == h.y || h.y1 > h.y && y >= h.y && y < h.y1
		if rows && x >= h.x0 && x < h.x1 {
			return h, true
		}
	}
	return hit{}, false
}

// selectionStyle highlights selected text in both themes.
func (m *Model) selectionStyle() spaceview.Style {
	if m.theme.Dark {
		return spaceview.Style{FG: m.theme.Bright, BG: spaceview.PaletteColor(25)}
	}
	return spaceview.Style{FG: m.theme.Bright, BG: spaceview.PaletteColor(153)}
}

// transcriptWidth is the transcript's width at the current size: the pane,
// less the participants panel and its divider when open.
func (m *Model) transcriptWidth() int {
	if m.rosterOpen {
		if panel := panelWidth(m.width); panel > 0 {
			return m.width - panel - 1
		}
	}
	return m.width
}

// steadyBodyHeight is the transcript's height at the current size with a
// one-line draft, no reply and no notice, as View lays it out: the room an
// image preview may fill. It reads only the pane's geometry, so Update can
// use it before the next View, and a draft or a notice never changes it.
func (m *Model) steadyBodyHeight() int {
	w, h := m.width, m.height
	if w < 20 || h < 7 {
		return 0
	}
	top, padRows := 1, 0
	if h >= 16 {
		top, padRows = top+1, 1
	}
	panel := 0
	if m.rosterOpen {
		panel = panelWidth(w)
	}
	if panel == 0 && len(m.order) > 1 {
		top++
	}
	const blankRows, inputRows = 1, 1
	return max(h-top-1-padRows-blankRows-inputRows-1, 0)
}

// textWidth is the width of message text at the current size.
func (m *Model) textWidth() int { return max(m.transcriptWidth()-bodyIndent-1, 1) }

func (m *Model) View() tea.View {
	m.replyButtons = m.replyButtons[:0]
	if m.yourCall != nil && yourCallShareScan {
		// The header, body and footer each list the requests; drawing
		// changes nothing the question scan reads, so they share one.
		// The last View's scan holds while only inert events came since.
		m.yourCallFrame = m.yourCallKept
		if m.yourCallFrame == nil {
			m.yourCallFrame = &yourCallFrame{}
		}
		defer func() {
			if f := m.yourCallFrame; f.done {
				m.yourCallKept = f
			}
			m.yourCallFrame = nil
		}()
	}
	w, h := m.width, m.height
	if w == 0 || h == 0 {
		return tea.NewView("")
	}
	if m.compact() {
		m.reportShown(nil, false) // no card is on screen
		m.hits = m.hits[:0]
		m.layout = viewLayout{}
		lines := m.compactChannels(w, h, 0)
		if len(lines) > 0 {
			lines[0] = spaceview.StyleText(fit(m.widthMethod, m.order[m.hits[0].item], w), spaceview.Style{FG: m.theme.FirstRow().Text, BG: spaceview.FirstRowBG})
		}
		if len(lines) < h {
			lines = append(lines, spaceview.StyleText(fit(m.widthMethod, "Resize to at least 20×7", w), spaceview.Style{FG: m.theme.FirstRow().Text, BG: spaceview.FirstRowBG}))
		}
		return tea.NewView(strings.Join(lines, "\n"))
	}

	t := m.theme
	m.hits = m.hits[:0]
	lines := []string{m.topBar(w)}
	if h >= 16 {
		lines = append(lines, spaceview.StyleText(strings.Repeat("─", w), spaceview.Style{FG: t.Faint}))
	}
	// Your call covers the channel with its own body: no side panel, channel
	// strip or composer is drawn, and the channel's layout is left as it
	// was for when the view closes.
	yourCall := m.yourCall != nil
	panel := 0
	if m.rosterOpen && !yourCall {
		panel = panelWidth(w)
	}
	if panel == 0 && len(m.order) > 1 && !yourCall {
		lines = append(lines, m.channelStrip(w, len(lines)))
	}
	top := len(lines)
	draft, cursorRow, cursorCol := m.layoutDraft()
	if yourCall {
		// The view takes every key: no draft is shown or edited under it.
		draft, cursorRow, cursorCol = nil, 0, 0
	}
	tw := m.transcriptWidth()
	var transcript []transcriptRow
	if !yourCall {
		m.lastTextWidth = m.textWidth()
		transcript = m.buildTranscript(tw)
		// The footer is drawn from the actions as built now (a new width can
		// rebuild a card): select the one the person selected, by its ID.
		m.syncAction()
	}
	// boxRows are the composer's rows besides the draft: with room, a blank
	// row above it; the reply being written; and usually a blank row below
	// its last visible line. The divider holds ordinary chat notices.
	// The stopped-space recovery keeps space for its reason and start command.
	padRows, blankRows, statusRows := 0, 1, 0
	if h >= 16 {
		padRows = 1
	}
	stopped := m.stoppedRecoveryShown()
	if stopped || yourCall && m.notice != "" && m.reopenOffered() {
		statusRows = 1
	}
	if stopped {
		blankRows = 0
	}
	boxRows := padRows + blankRows
	if m.replyTo != "" && m.yourCall == nil {
		boxRows++
	}
	dividerRows := 1
	var stoppedRows, commandRows []string
	if stopped {
		// Leave the draft, reason and Reopen visible at the minimum pane size.
		if h-top-boxRows-statusRows-3 < 1 {
			dividerRows = 0
		}
		available := h - top - boxRows - dividerRows - 2
		commandRows = m.stoppedSpace.StartCommandRows(w, available-1)
		stoppedRows = m.stoppedNoticeLines(w, max(1, available-len(commandRows)))
		statusRows = len(stoppedRows) + len(commandRows)
	}
	inputRows := min(max(len(draft), 1), 8, max(h-top-boxRows-statusRows-4, 1))
	if yourCall {
		dividerRows, boxRows, inputRows, padRows, blankRows = 0, 0, 0, 0, 0
	}
	bodyHeight := max(h-top-dividerRows-boxRows-statusRows-inputRows-1, 0)

	var scroll int
	if yourCall {
		// The whole width and every row above the notice and footer.
		m.yourCall.top = top
		transcript, tw = m.yourCallBody(w, bodyHeight), w
		m.layout = viewLayout{}
		m.reportShown(nil, false) // Your call covers the channel's cards
	} else {
		m.lastRows, m.lastBodyHeight = len(transcript), bodyHeight
		m.place(transcript, bodyHeight)
		m.keepOpenedChip(transcript, bodyHeight)
		m.lastTranscript = transcript
		m.reportShown(transcript[min(m.scroll, len(transcript)):min(m.scroll+bodyHeight, len(transcript))], true)
		m.layout = viewLayout{bodyTop: top, bodyHeight: bodyHeight, transcriptWidth: tw}
		scroll = m.scroll
	}

	var hl func(row transcriptRow) func(run) (int, int)
	if m.sel != nil && m.yourCall == nil {
		if ia, la, oa, ib, lb, ob, ok := m.ordered(*m.sel); ok {
			hl = func(row transcriptRow) func(run) (int, int) {
				lo, hi, ok := m.rowRange(row, ia, la, oa, ib, lb, ob)
				if !ok {
					return nil
				}
				return func(r run) (int, int) { return lo - r.Start, hi - r.Start }
			}
		}
	}
	members := sortedMembers(m.members)
	m.layout.panelMembers = members
	var side []panelRow
	if panel > 0 {
		// Side panels list channels before allocating rows to participants.
		rail := m.channelRail(panel)
		side = append(rail, m.participantRows(members, panel, bodyHeight-len(rail), 0, true)...)
	}
	selStyle := m.selectionStyle()
	focused := m.focusedChoice()
	for i := range bodyHeight {
		line := strings.Repeat(" ", tw)
		if j := scroll + i; j < len(transcript) {
			row := transcript[j]
			var f func(run) (int, int)
			if hl != nil {
				f = hl(row)
			}
			runs := m.hoverRow(row)
			m.trackFormatMarks(runs, 0, top+i, tw)
			if row.kind == rowDecor {
				m.replyButtons = m.recordPaintedActions(m.replyButtons, runs, top+i, tw, isReplyButton)
			}
			if frame := m.referencePreviews.frame; frame != nil && !yourCall && row.kind == rowBody {
				*frame = m.recordPaintedActions(*frame, runs, top+i, tw, isReference)
			}
			if focused.Kind == actChoice && row.key == focused.Extra && slices.ContainsFunc(runs, func(r run) bool { return r.Act == focused }) {
				runs = slices.Clone(runs)
				m.paintButtonFocus(runs, focused)
			}
			line = paint(m.widthMethod, runs, tw, row.fill, f, selStyle)
		}
		if panel > 0 {
			line += spaceview.StyleText("│", spaceview.Style{FG: t.Faint})
			var runs []run
			if i < len(side) {
				runs = side[i].runs
				switch {
				case side[i].head != "":
					m.hits = append(m.hits, hit{x0: tw + 1, x1: w, y: top + i, area: hitPanelHead, id: side[i].head})
				case side[i].channel > 0:
					m.hits = append(m.hits, hit{x0: tw + 1, x1: w, y: top + i, area: hitChannel, item: side[i].channel - 1})
				case side[i].member >= 0:
					m.hits = append(m.hits, hit{x0: tw + 1, x1: w, y: top + i, area: hitPanel, item: side[i].member, id: memberKey(members[side[i].member])})
				}
			}
			runs = m.markLabels(runs)
			m.trackFormatMarks(runs, tw+1, top+i, panel)
			line += paint(m.widthMethod, runs, panel, 0, nil, selStyle)
		}
		lines = append(lines, line)
	}
	if panel > 0 {
		m.layout.panelX0, m.layout.panelX1 = tw+1, w
	}
	if panel == 0 && m.rosterOverlay && !yourCall {
		m.participantOverlay(members, lines, w, top, bodyHeight)
	}

	composerTop := len(lines)
	if dividerRows > 0 {
		lines = append(lines, m.composerDivider(w, composerTop))
	}
	if padRows > 0 {
		// Visual padding only: it is not a line of the draft.
		if m.yourCall == nil {
			m.hits = append(m.hits, hit{x0: 0, x1: w, y: len(lines), area: hitComposer})
		}
		lines = append(lines, m.inputRow(nil, 0, false, w, len(lines)))
	}
	if m.replyTo != "" && m.yourCall == nil {
		lines = append(lines, m.replyRow(w, len(lines)))
	}
	first := max(cursorRow-inputRows+1, 0)
	m.layout.inputTop, m.layout.inputRows, m.layout.firstDraftRow, m.layout.draftRows = len(lines), inputRows, first, draft
	if m.yourCall == nil {
		m.hits = append(m.hits, hit{x0: 0, x1: w, y: len(lines), y1: len(lines) + inputRows, area: hitComposer})
	}
	for i := range inputRows {
		lines = append(lines, m.inputRow(draft, first+i, i == 0 && first == 0, w, len(lines)))
	}
	if blankRows > 0 {
		// Visual padding below the last visible line, like the row above.
		if m.yourCall == nil {
			m.hits = append(m.hits, hit{x0: 0, x1: w, y: len(lines), area: hitComposer})
		}
		lines = append(lines, m.inputRow(nil, 0, false, w, len(lines)))
	}
	if stopped {
		lines = append(lines, stoppedRows...)
	} else if statusRows > 0 {
		lines = append(lines, m.noticeLine(w, len(lines)))
	}
	for _, row := range commandRows {
		runs := []run{deco(row, spaceview.Style{FG: t.Bright})}
		lines = append(lines, paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{}))
	}
	lines = append(lines, m.footer(w, len(lines)))
	if m.notice == "" && m.hover.y == len(lines)-1 {
		if hint := m.formatHint(); hint != nil && composerTop < len(lines)-1 {
			lines[composerTop] = paint(m.widthMethod, hint, w, 0, nil, spaceview.Style{})
			m.hits = append(m.hits, hit{x0: 0, x1: w, y: composerTop, area: hitDetail})
		}
	}
	if detail, command := m.chipDetail(); detail != "" && m.overlay == nil && !yourCall {
		// A Show chip's whole command and file, wrapped over the rows just
		// above the input (the end of the transcript and the divider),
		// growing up over the top band when it needs them, never over the
		// input (the command alone when both do not fit). Its rows are their
		// own click target, which does nothing.
		room := min(m.layout.inputTop, len(lines)-1)
		ranges := wrapRanges(m.widthMethod, detail, w, true)
		if len(ranges) > room {
			detail = command
			ranges = wrapRanges(m.widthMethod, detail, w, true)
		}
		// Never over the row the pointer rests on, so the chip there stays
		// clickable.
		var trigger []int
		if h := m.activeHover(); h.area == hitTranscript {
			trigger = []int{m.hoverY}
		}
		at, n := markdownview.PlaceDetail(room, len(ranges), trigger)
		for i, r := range ranges[:n] {
			text := detail[r[0]:r[1]]
			if i == n-1 && n < len(ranges) {
				text = truncate(m.widthMethod, text+"…", w, "…") // longer than the room: visibly cut
			}
			m.coverTranscriptActions(at+i, 0, w)
			lines[at+i] = paint(m.widthMethod, []run{deco(text, spaceview.Style{FG: t.Bright, BG: t.Raised})}, w, t.Raised, nil, spaceview.Style{})
		}
		m.hits = append(m.hits, hit{x0: 0, x1: w, y: at, y1: at + n, area: hitDetail})
	}
	if m.suggest != nil && m.overlay == nil {
		m.suggestPopup(lines, w, composerTop)
	}
	if m.overlay != nil {
		lines = m.overlayLines(lines, w)
	}

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	// All motion, so a buttonless pointer can highlight click targets.
	v.MouseMode = tea.MouseModeAllMotion
	v.WindowTitle = windowtitle.Format(m.opts.Space, "chat")
	if m.focus == focusComposer && m.overlay == nil && !m.held && m.yourCall == nil {
		v.Cursor = tea.NewCursor(composerIndent+cursorCol, m.layout.inputTop+cursorRow-first)
	}
	// Request repeat metadata where supported so holding Ctrl+O cannot
	// confirm the browser prompt that the first press just opened.
	v.KeyboardEnhancements.ReportEventTypes = true
	if m.linkPrompt != nil {
		m.replyButtons = m.replyButtons[:0]
		if frame := m.referencePreviews.frame; frame != nil {
			*frame = nil
		}
		v.Content = m.linkPromptView()
		v.Cursor = nil
	}
	return v
}

// buildTranscript returns the transcript rows for width tw, rebuilt only
// when they changed (see touch) or another channel's loaded messages did.
func (m *Model) buildTranscript(tw int) []transcriptRow {
	if elsewhere := m.otherLoaded(); m.built.rows == nil || m.built.generation != m.generation || m.built.width != tw || m.built.elsewhere != elsewhere {
		m.built.rows, m.built.generation, m.built.width, m.built.elsewhere = m.transcript(tw), m.generation, tw, elsewhere
		m.built.references = transcriptReferences(m.built.rows, m.built.references[:0])
	}
	return m.built.rows
}

// layoutDraft wraps the composer draft, reusing the last layout while the
// text, cursor and width are unchanged (for example while scrolling).
func (m *Model) layoutDraft() ([]draftRow, int, int) {
	e, d, w := &m.editor, &m.draft, m.composerWidth()
	// Expanding a paste changes the folds but not the text or revision.
	if d.rows == nil || d.revision != e.revision || d.cursor != e.cursor || d.width != w || !slices.Equal(d.folds, e.folds) {
		d.rows, d.row, d.col = draftLayout(m.widthMethod, e.text, e.folds, e.cursor, w)
		d.revision, d.cursor, d.width, d.folds = e.revision, e.cursor, w, e.folds
	}
	return d.rows, d.row, d.col
}

// place resolves the scroll position: follow the latest messages, keep a
// logical anchor, or reveal an explicitly selected message. An anchor on a
// wrapped table goes to the row whose cell fragment holds its byte; one in
// the table's padding or separators, which no row shows, goes to the row
// showing the next cell text. Rows whose offset precedes it are only the
// fallback, as for prose.
func (m *Model) place(transcript []transcriptRow, bodyHeight int) {
	if m.anchor != nil && !m.follow {
		held, next, nextAt := -1, -1, 0
		for i, row := range transcript {
			if row.key != m.anchor.key {
				continue
			}
			if m.anchor.line == lineTop {
				m.scroll = i
				break
			}
			if row.line != m.anchor.line {
				continue
			}
			if row.offset <= m.anchor.offset {
				m.scroll = i
			}
			if held < 0 && row.holds(m.anchor.offset) {
				held = i
			}
			if at := row.nextFrag(m.anchor.offset); at >= 0 && (next < 0 || at < nextAt) {
				next, nextAt = i, at
			}
		}
		switch {
		case held >= 0:
			m.scroll = held
		case next >= 0:
			m.scroll = next
		}
		if m.anchor.line == lineTop {
			m.anchor = nil
			m.reveal(transcript, bodyHeight)
		}
	}
	if m.follow {
		m.scroll = max(len(transcript)-bodyHeight, 0)
	}
	m.scroll = min(max(m.scroll, 0), max(len(transcript)-bodyHeight, 0))
}

// scrolledBack reports whether the last frame left transcript rows below
// the view: the reading position is away from the live tail.
func (m *Model) scrolledBack() bool {
	return !m.follow && m.scroll < m.lastRows-m.lastBodyHeight
}

// reveal scrolls as little as possible to show the selected message.
func (m *Model) reveal(transcript []transcriptRow, bodyHeight int) {
	key := m.selectedKey()
	first, last := -1, -1
	for i, row := range transcript {
		if row.key == key && row.kind != rowSpacer && row.kind != rowEvent {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return
	}
	switch {
	case last-first+1 > bodyHeight || first < m.scroll:
		m.scroll = first
	case last >= m.scroll+bodyHeight:
		m.scroll = last - bodyHeight + 1
	}
}

// topBar follows the space dashboard: plain summary text on the first
// row's black, with connection state anchored on the right.
func (m *Model) topBar(w int) string {
	t := m.theme.FirstRow()
	bg := spaceview.FirstRowBG
	st := func(fg spaceview.Color, bold bool) spaceview.Style {
		return spaceview.Style{FG: fg, BG: bg, Bold: bold}
	}
	state, stateFG := "◉ Connected", t.OK
	switch {
	case m.reconnecting:
		state, stateFG = "◌ CONNECTING", t.Brand
	case !m.connected:
		state, stateFG = "◌ OFFLINE", t.Bad
	}
	type part struct {
		runs []run
		id   string
	}
	base := []run{deco(" "+spaceview.ChatIcon+" ", st(t.Room, true)), deco(oneLine(m.opts.Space), st(t.Bright, true)), deco(" ", st(0, false))}
	channel := part{[]run{deco(m.name, st(t.Room, true))}, "channels"}
	if m.yourCall != nil {
		channel.runs = []run{deco(m.yourCallHeading(), st(t.Brand, true))}
	}
	if len(m.order) > 1 {
		channel.runs = append(channel.runs, deco(" ▾", st(t.Dim, false)))
	}
	var extras []part
	if label := m.availabilitySummary(); label != "" {
		extras = append(extras, part{[]run{deco("  you: "+label, st(t.Dim, false))}, ""})
	}
	if m.members != nil {
		count := fmt.Sprintf("  %d online", len(m.members))
		away := 0
		for _, mem := range m.members {
			if mem.Away {
				away++
			}
		}
		if away > 0 {
			count += fmt.Sprintf(" · %d away", away)
		}
		extras = append(extras, part{[]run{deco(count, st(t.Dim, false))}, ""})
	}
	if unread, mentions := m.otherUnread(); unread > 0 {
		label := fmt.Sprintf("  %d elsewhere", unread)
		if mentions > 0 {
			label += fmt.Sprintf(" · %d for you", mentions)
		}
		extras = append(extras, part{[]run{deco(label, st(t.Brand, true))}, "channels"})
	}
	if m.unread > 0 {
		label := fmt.Sprintf("  ↓ %d new", m.unread)
		if m.unreadMentions > 0 {
			label += fmt.Sprintf(" · %d for you", m.unreadMentions)
		}
		extras = append(extras, part{[]run{deco(label, st(t.Brand, true))}, "live"})
	}
	if m.source {
		extras = append(extras, part{[]run{deco("  source view", st(t.Capability, true))}, ""})
	}
	topicIndex := len(extras)
	if m.topic != "" {
		topic := m.clipMarked(m.markedRuns(deco(m.topic, st(t.Text, false)), true), 48)
		extras = append(extras, part{append([]run{deco("  ", st(t.Text, false))}, topic...), ""})
	}
	right := []run{deco(state+" ", st(stateFG, true))}
	budget := max(w-runsWidth(m.widthMethod, right)-1, 0)
	parts := []part{{runs: base}, channel}
	used := runsWidth(m.widthMethod, base) + runsWidth(m.widthMethod, channel.runs)
	for i, p := range extras {
		need := used + runsWidth(m.widthMethod, p.runs)
		// The topic comes last. Its format hints stay reachable where
		// dropping the decorative connection symbol lets it fit.
		if i == topicIndex && need > budget && m.connected && !m.reconnecting {
			compact := []run{deco("Connected ", st(stateFG, true))}
			compactBudget := max(w-runsWidth(m.widthMethod, compact)-1, 0)
			if need <= compactBudget {
				right, budget = compact, compactBudget
			}
		}
		if need > budget {
			break
		}
		parts = append(parts, p)
		used = need
	}
	// Clip the summary before registering its visible targets. The status
	// keeps one separating column even with a long space or channel name.
	leftWidth := min(used, budget)
	var left []run
	x := 0
	for _, p := range parts {
		p.runs = m.markLabels(p.runs)
		pw := runsWidth(m.widthMethod, p.runs)
		if p.id != "" && x < leftWidth {
			m.hits = append(m.hits, hit{x0: x, x1: min(x+pw, leftWidth), y: 0, area: hitTop, id: p.id})
		}
		left = append(left, hoverRuns(p.runs, p.id != "" && m.hovered(hitTop, 0, p.id))...)
		x += pw
	}
	m.trackFormatMarks(left, 0, 0, leftWidth)
	gap := w - leftWidth - runsWidth(m.widthMethod, right)
	return paint(m.widthMethod, left, leftWidth, bg, nil, spaceview.Style{}) +
		spaceview.StyleText(strings.Repeat(" ", max(gap, 0)), spaceview.Style{BG: bg}) +
		paint(m.widthMethod, right, runsWidth(m.widthMethod, right), bg, nil, spaceview.Style{})
}

// composerDivider labels the composer: the channel and, right after it, the
// message filter control, a jump to the latest messages centered on the
// screen while the transcript is scrolled back, and the draft's byte count,
// coloured as it nears the limit.
func (m *Model) composerDivider(w, y int) string {
	t := m.theme
	frame := spaceview.Style{FG: t.Frame}
	room := func(name string) []run {
		return []run{deco("─ ", frame), deco(name+" ", spaceview.Style{FG: t.Room, Bold: true})}
	}
	runs := room(m.name)
	var count []run
	if n := len(m.editor.text); n > 0 {
		st := spaceview.Style{FG: t.Dim}
		switch {
		case n >= m.editor.limit:
			st = spaceview.Style{FG: t.Bad, Bold: true}
		case n*10 >= m.editor.limit*8:
			st = spaceview.Style{FG: t.Capability, Bold: true}
		}
		count = append(count, deco(" "+byteCount(n)+" ", st))
	}
	right := append(count, deco("─", frame))
	if m.notice != "" && !m.stoppedRecoveryShown() {
		// The status message has priority over the byte counter; on a narrow
		// line the channel name shortens so the message stays readable.
		name, _ := m.statusRoom(w)
		runs = room(name)
		right = m.statusRuns(w, y)
	}
	// withChip puts the filter control right after the channel name, in the
	// cells before limit the rest left, past one frame cell: it gives way
	// first, so the jump and the count behave as without it. Narrower, the
	// keys, /filter and a filtered transcript's scope rows remain.
	withChip := func(left []run, limit int) []run {
		chip, ids, ok := m.filterChip(limit - runsWidth(m.widthMethod, left) - 1)
		if !ok {
			return left
		}
		out, x := slicesCloneRuns(left), runsWidth(m.widthMethod, left)
		for i, c := range chip {
			cw := runsWidth(m.widthMethod, []run{c})
			m.hits = append(m.hits, hit{x0: x, x1: x + cw, y: y, area: hitFilter, id: ids[i]})
			out = append(out, hoverRuns([]run{c}, m.hovered(hitFilter, 0, ids[i]))...)
			x += cw
		}
		return out
	}
	// The jump is centered on the whole screen, at least one frame cell
	// from the room name and the count. It shrinks to a short label, then
	// the room name shortens, then the jump gives way before the count.
	var labels []string
	switch {
	case !m.behindLatest(): // at the live tail
	case m.unread > 0:
		labels = []string{fmt.Sprintf(" ↓ %d new · Jump to latest ", m.unread), fmt.Sprintf(" ↓ %d new ", m.unread)}
	default:
		labels = []string{" ↓ Jump to latest ", " ↓ Latest "}
	}
	type try struct {
		label string
		short bool
	}
	var tries []try
	for _, label := range labels {
		tries = append(tries, try{label, false})
	}
	if len(labels) > 0 {
		tries = append(tries, try{labels[len(labels)-1], true})
	}
	for _, c := range tries {
		pw := m.widthMethod.StringWidth(c.label)
		x := (w - pw) / 2
		left := runs
		if c.short {
			// "─ " and the space after the name, then at least one frame cell.
			name := x - 4
			if name < 2 || m.widthMethod.StringWidth(m.name) <= name {
				continue
			}
			left = room(truncate(m.widthMethod, m.name, name, "…"))
		}
		if runsWidth(m.widthMethod, left)+1 > x || x+pw+1+runsWidth(m.widthMethod, right) > w {
			continue
		}
		live := hoverRuns([]run{deco(c.label, spaceview.Style{FG: t.Bright, BG: t.Frame, Bold: true})}, m.hovered(hitTop, 0, "live"))
		m.hits = append(m.hits, hit{x0: x, x1: x + pw, y: y, area: hitTop, id: "live"})
		left = withChip(left, x)
		out := append(slicesCloneRuns(left), deco(strings.Repeat("─", x-runsWidth(m.widthMethod, left)), frame))
		out = append(append(out, live...), deco(strings.Repeat("─", w-x-pw-runsWidth(m.widthMethod, right)), frame))
		return paint(m.widthMethod, append(out, right...), w, 0, nil, spaceview.Style{})
	}
	fill := w - runsWidth(m.widthMethod, runs) - runsWidth(m.widthMethod, right)
	if fill < 1 {
		if m.notice != "" && len(m.hits) > 0 && m.hits[len(m.hits)-1].area == hitStatus {
			m.hits = m.hits[:len(m.hits)-1] // the message is not drawn: no ✕ to click
			right = []run{deco("─", frame)}
		}
		right = right[len(right)-1:]
		fill = w - runsWidth(m.widthMethod, runs) - 1
	} else {
		runs = withChip(runs, w-runsWidth(m.widthMethod, right))
		fill = w - runsWidth(m.widthMethod, runs) - runsWidth(m.widthMethod, right)
	}
	runs = append(runs, deco(strings.Repeat("─", max(fill, 0)), frame))
	return paint(m.widthMethod, append(runs, right...), w, 0, nil, spaceview.Style{})
}

func byteCount(n int) string {
	if n < 10<<10 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f KiB", float64(n)/1024)
}

func (m *Model) replyRow(w, y int) string {
	t := m.theme
	bg := spaceview.Style{BG: t.Raised}
	label := m.replyRuns(m.replyTo, nil, "", spaceview.Style{FG: t.Dim, BG: t.Raised}, action{})
	cancel := " ✕ "
	m.hits = append(m.hits, hit{x0: w - 4, x1: w - 1, y: y, area: hitReplyCancel})
	runs := []run{
		deco("▌", spaceview.Style{FG: t.Label, BG: t.Raised}),
		deco(" ↳ Replying to ", spaceview.Style{FG: t.Label, BG: t.Raised, Bold: true}),
	}
	runs = append(runs, m.clipMarked(label, max(w-24, 1))...)
	pad := w - runsWidth(m.widthMethod, runs) - m.widthMethod.StringWidth(cancel) - 1
	runs = append(runs, deco(strings.Repeat(" ", max(pad, 0)), bg))
	runs = append(runs, hoverRuns([]run{deco(cancel, spaceview.Style{FG: t.Text, BG: t.Surface, Bold: true})}, m.hovered(hitReplyCancel, 0, ""))...)
	m.trackFormatMarks(runs, 0, y, w)
	return paint(m.widthMethod, runs, w, t.Raised, nil, spaceview.Style{})
}

type composerStatus struct {
	ready       bool
	placeholder string
	hintKey     string
	hintAction  string
}

func (m *Model) composerStatus() composerStatus {
	switch {
	case m.deleted:
		return composerStatus{
			placeholder: m.name + " was deleted" + m.membershipNote(),
			hintKey:     "deleted",
			hintAction:  "read-only",
		}
	case m.reconnecting:
		return composerStatus{
			placeholder: "Connecting to " + m.name + "… drafts are preserved",
			hintKey:     "connecting…",
			hintAction:  "draft kept",
		}
	case !m.connected:
		return composerStatus{
			placeholder: "Offline · drafts are preserved",
			hintKey:     "offline",
			hintAction:  "draft kept",
		}
	case m.opts.Send == nil:
		return composerStatus{
			placeholder: "Sending unavailable · view is read-only",
			hintKey:     "sending unavailable",
			hintAction:  "draft kept",
		}
	case m.inflight != "" || m.pending != nil:
		return composerStatus{
			placeholder: "A send or channel action is unresolved · draft kept",
			hintKey:     "unresolved",
			hintAction:  "draft kept",
		}
	case m.imageUnresolved() != "":
		return composerStatus{
			placeholder: m.imageUnresolved() + " · draft kept",
			hintKey:     "image",
			hintAction:  "needs attention",
		}
	case m.membership == "joining":
		return composerStatus{
			placeholder: "Joining " + m.name + "… drafts are preserved",
			hintKey:     "joining…",
			hintAction:  "draft kept",
		}
	case !m.canSend():
		return composerStatus{
			placeholder: "You are not in " + m.name + m.membershipNote(),
			hintKey:     "/join " + m.name,
			hintAction:  "to send",
		}
	default:
		return composerStatus{
			ready:       true,
			placeholder: "Message " + m.name + " · @name notifies · /help",
			hintKey:     "Enter",
			hintAction:  "send",
		}
	}
}

func (m *Model) inputRow(draft []draftRow, n int, first bool, w, y int) string {
	t := m.theme
	bg := t.Raised
	accent := spaceview.Style{FG: t.Brand, BG: bg}
	if m.focus != focusComposer {
		accent.FG = t.Faint
	}
	prompt := "  "
	if first {
		prompt = composerPrompt
	}
	runs := []run{deco("▌ ", accent), deco(prompt, spaceview.Style{FG: accent.FG, BG: bg, Bold: true})}
	switch {
	case m.editor.text == "" && first:
		status := m.composerStatus()
		hint := status.placeholder
		if m.focus == focusMessages {
			hint = "Type to return to the composer"
		}
		runs = append(runs, deco(truncate(m.widthMethod, hint, max(w-composerIndent-1, 0), "…"), spaceview.Style{FG: t.Dim, BG: bg}))
	case n < len(draft):
		for _, p := range draft[n].parts {
			if p.fold < 0 {
				runs = append(runs, m.markedRuns(deco(p.text, spaceview.Style{FG: t.Bright, BG: bg}), false)...)
				continue
			}
			// A collapsed paste: click (or Alt+P beside it) shows its text.
			f := m.editor.folds[p.fold]
			id := strconv.Itoa(f.n)
			st := spaceview.Style{FG: t.Bright, BG: t.Frame, Bold: true}
			if f.img != nil {
				id, st = imageHitID+id, m.imageChipStyle(f.img)
			}
			x := composerIndent + p.col
			m.hits = append(m.hits, hit{x0: x, x1: x + m.widthMethod.StringWidth(p.text), y: y, area: hitFold, item: p.fold, id: id})
			runs = append(runs, m.hoverRun(deco(p.text, st), m.hovered(hitFold, p.fold, id)))
		}
	}
	m.trackFormatMarks(runs, 0, y, w)
	return paint(m.widthMethod, runs, w, bg, nil, spaceview.Style{})
}

// composerPrompt marks the draft's first line.
const composerPrompt = "❯ "

// actionsShown reports whether the footer holds the explicitly selected
// message's actions. Neither composer focus nor a notice hides them.
func (m *Model) actionsShown() bool { return m.picked && m.selectedMessage() != nil }

func (m *Model) stoppedRecoveryShown() bool {
	return m.reopenOffered() && m.noticeOwner == noticeStopped && m.stoppedSpace != ""
}

// noticeLine draws the current notice with its level's icon.
func (m *Model) noticeLine(w, y int) string {
	runs := m.markLabels(m.noticeRuns())
	m.trackFormatMarks(runs, 0, y, w)
	return paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{})
}

func (m *Model) stoppedNoticeLines(w, limit int) []string {
	runs := m.noticeRuns()
	lines := strings.Split(m.widthMethod.Wrap(runs[0].Text+runs[1].Text, w, ""), "\n")
	if len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] = truncate(m.widthMethod, strings.TrimRight(lines[limit-1], " "), w-1, "") + "…"
	}
	for i, line := range lines {
		lines[i] = paint(m.widthMethod, []run{deco(line, runs[0].Style)}, w, 0, nil, spaceview.Style{})
	}
	return lines
}

func (m *Model) noticeRuns() []run {
	icon, style := m.noticeLook()
	prefix, text := " "+icon+" ", oneLine(m.notice)
	if m.noticeOwner == noticeStopped {
		reason := "Space " + string(m.stoppedSpace) + " stopped."
		if m.widthMethod.StringWidth(prefix+reason) > m.width {
			text = "Space stopped. Draft kept."
		}
	}
	return []run{deco(prefix, style), deco(text, style)}
}

// quoteChip leads the footer while a highlight can be quoted, before the
// notice or hints, so a release's copy notice does not hide it.
func (m *Model) quoteChip(y int) []run {
	if m.sel == nil || !m.quotable() {
		return nil
	}
	t := m.theme
	chip := " " + quoteLabel + " "
	m.hits = append(m.hits, hit{x0: 1, x1: 1 + m.widthMethod.StringWidth(chip), y: y, area: hitFooter, id: "quote"})
	return append([]run{deco(" ", spaceview.Style{})}, hoverRuns([]run{deco(chip, spaceview.Style{FG: t.Text, BG: t.Raised})}, m.hovered(hitFooter, 0, "quote"))...)
}

// footer shows the selected message's actions, a notice, or key hints.
func (m *Model) footer(w, y int) string {
	t := m.theme
	dim := spaceview.Style{FG: t.Dim}
	key := spaceview.Style{FG: t.Label, Bold: true}
	if m.reopenOffered() {
		return m.reopenFooter(w, y)
	}
	if m.notice == "" || m.yourCall == nil {
		if hint := m.formatHint(); hint != nil && m.hover.y != y {
			return paint(m.widthMethod, hint, w, 0, nil, spaceview.Style{})
		}
	}
	if m.actionsShown() && m.yourCall == nil {
		msg := m.selectedMessage()
		who := m.author(msg)
		runs := []run{deco(" ", dim), deco(iconSlot(m.widthMethod, who.glyph), spaceview.Style{FG: who.color}), deco(who.name, spaceview.Style{FG: who.color, Bold: true}), deco(" "+msg.Time.Local().Format("15:04")+"  ", dim)}
		runs = m.markLabels(runs)
		x := runsWidth(m.widthMethod, runs)
		for i, a := range m.messageActions() {
			st := spaceview.Style{FG: t.Text, BG: t.Raised}
			lead := " "
			if i == m.actionIndex && m.focus == focusMessages && m.choiceFocus.Kind != actChoice {
				st = spaceview.DialogButtonStyle(t, true, false)
				lead = spaceview.DialogFocus
			}
			chip := m.markedRuns(deco(lead+a.label+" ", st), !strings.HasPrefix(a.id, "choice:"))
			cells := runsWidth(m.widthMethod, chip)
			if x+cells+1 > w {
				break
			}
			m.hits = append(m.hits, hit{x0: x, x1: x + cells, y: y, area: hitFooter, id: a.id})
			runs = append(runs, hoverRuns(chip, m.hovered(hitFooter, 0, a.id))...)
			runs = append(runs, deco(" ", dim))
			x += cells + 1
		}
		if m.focus == focusMessages {
			runs = append(runs, deco(" ←→ Enter · Esc", dim))
		}
		m.trackFormatMarks(runs, 0, y, w)
		return paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{})
	}
	chip := m.quoteChip(y)
	if m.yourCall != nil && m.notice != "" {
		runs := append(chip, m.markLabels(m.noticeRuns())...)
		m.trackFormatMarks(runs, 0, y, w)
		return paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{})
	}
	if m.suggest == nil && m.sel == nil {
		if hint := m.hoverHint(); hint != nil {
			hint = m.markLabels(hint)
			m.trackFormatMarks(hint, 0, y, w)
			return paint(m.widthMethod, hint, w, 0, nil, spaceview.Style{})
		}
	}
	type hint struct{ keys, what string }
	var hints []hint
	defaultHints := false
	switch {
	case m.yourCall != nil:
		for _, k := range m.yourCallHints() {
			hints = append(hints, hint{k[0], k[1]})
		}
	case m.held:
		// Enter is held: say what works instead of "Enter send". A refused
		// choice is checked first, as the keys are: its Esc keeps the draft.
		hints = []hint{{"Tab", "edits, then Enter"}, {"Esc", "keeps it"}}
	case m.suggest != nil:
		hints = []hint{{"↑↓", "choose"}, {"Tab/Enter", "insert"}, {"Esc", "close"}}
	case m.sel != nil && chip != nil:
		hints = []hint{{"Alt+Q", "quote"}, {"Esc", "clear highlight"}, {"/help", "keys"}}
	case m.sel != nil:
		hints = []hint{{"Esc", "clear highlight"}, {"drag", "select again"}, {"/help", "keys"}}
	default:
		defaultHints = true
		status := m.composerStatus()
		firstHint := hint{status.hintKey, status.hintAction}
		hints = []hint{firstHint, {"Alt+Enter", "newline"}, {"@", "mention"}, {"Alt+↑", "messages"}, {"Ctrl+P", "participants"}, {"/help", "keys"}}
	}
	build := func(hs []hint) []run {
		runs := append(slices.Clone(chip), deco(" ", dim))
		for i, h := range hs {
			if i > 0 {
				runs = append(runs, deco(" · ", spaceview.Style{FG: t.Faint}))
			}
			runs = append(runs, deco(h.keys, key), deco(" "+h.what, dim))
		}
		return runs
	}
	runs := build(hints)
	for runsWidth(m.widthMethod, runs) > w && len(hints) > 1 {
		if defaultHints && len(hints) == 2 {
			hints = hints[:1] // preserve availability reason, drop ancillary /help
			runs = build(hints)
			if runsWidth(m.widthMethod, runs) > w && w > 0 {
				avail := max(w-2-m.widthMethod.StringWidth(hints[0].keys), 0)
				hints[0].what = truncate(m.widthMethod, hints[0].what, avail, "…")
				runs = build(hints)
			}
			break
		}
		hints = append(hints[:len(hints)-2], hints[len(hints)-1])
		runs = build(hints)
	}
	if len(hints) > 0 && hints[len(hints)-1].keys == "/help" {
		last := hints[len(hints)-1]
		x := runsWidth(m.widthMethod, runs) - m.widthMethod.StringWidth(last.keys+" "+last.what)
		m.hits = append(m.hits, hit{x0: x, x1: runsWidth(m.widthMethod, runs), y: y, area: hitFooter, id: "help"})
	}
	return paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{})
}

// suggestPopup draws the suggestions above the composer, aligned with the
// word being completed.
func (m *Model) suggestPopup(lines []string, w, composerTop int) {
	t := m.theme
	s := m.suggest
	inner := 0
	for _, it := range s.items {
		inner = max(inner, m.widthMethod.StringWidth(it.label)+2+m.widthMethod.StringWidth(it.detail)+7)
	}
	title := "Mention"
	switch {
	case s.items[0].command != nil:
		title = "Commands"
	case strings.HasPrefix(s.word, "#"):
		title = "Channels"
	}
	head := []run{deco(" "+title, spaceview.Style{FG: t.Brand, BG: t.Popup, Bold: true}), deco("  Tab/Enter inserts · Esc closes", spaceview.Style{FG: t.Dim, BG: t.Popup})}
	boxW := min(max(inner, runsWidth(m.widthMethod, head)+1, 24), w)
	rows := len(s.items) + 1
	y := composerTop - rows
	if y < m.layout.bodyTop {
		return
	}
	col := 0
	if s.start <= len(m.editor.text) {
		_, _, col = draftLayout(m.widthMethod, m.editor.text, m.editor.folds, s.start, m.composerWidth())
	}
	x := min(max(composerIndent+col-2, 0), w-boxW)
	m.paintOverlayRow(lines, x, y, paint(m.widthMethod, head, boxW, t.Popup, nil, spaceview.Style{}), w)
	for i, it := range s.items {
		bg := t.Popup
		marker := deco("  ", spaceview.Style{BG: bg})
		if i == s.index {
			bg = t.Raised
			marker = deco("› ", spaceview.Style{FG: t.Brand, BG: bg, Bold: true})
		}
		labelStyle := spaceview.Style{FG: t.Text, BG: bg, Bold: true}
		if it.member != nil {
			labelStyle.FG = m.identify(it.member.Nick, it.member.Account).color
		}
		if it.group {
			labelStyle.FG = t.Capability
		}
		runs := []run{marker}
		if it.member != nil {
			who := m.identify(it.member.Nick, it.member.Account)
			runs = append(runs, deco(iconSlot(m.widthMethod, who.glyph), spaceview.Style{FG: who.color, BG: bg, Bold: true}))
		}
		runs = append(runs, m.hoverRun(deco(it.label, labelStyle), m.hovered(hitSuggest, i, "")), deco("  "+it.detail, spaceview.Style{FG: t.Dim, BG: bg}))
		row := y + 1 + i
		m.paintOverlayRow(lines, x, row, paint(m.widthMethod, runs, boxW, bg, nil, spaceview.Style{}), w)
		m.hits = append(m.hits, hit{x0: x, x1: x + boxW, y: row, area: hitSuggest, item: i})
	}
}

// participantOverlay opens the participants panel over the right side of
// the transcript on screens too narrow for a side panel.
func (m *Model) participantOverlay(members []Member, lines []string, w, top, height int) {
	pw := min(30, w)
	x := w - pw
	m.layout.panelX0, m.layout.panelX1 = x, w
	rows := m.participantRows(members, pw, height, m.theme.Popup, false)
	for i := range height {
		var runs []run
		if i < len(rows) {
			runs = rows[i].runs
			if rows[i].member >= 0 {
				m.hits = append(m.hits, hit{x0: x, x1: w, y: top + i, area: hitPanel, item: rows[i].member, id: memberKey(members[rows[i].member])})
			}
		}
		runs = m.markLabels(runs)
		m.trackFormatMarks(runs, x, top+i, pw)
		m.paintOverlayRow(lines, x, top+i, paint(m.widthMethod, runs, pw, m.theme.Popup, nil, spaceview.Style{}), w)
	}
}

// compactChannels keeps channel navigation available below the minimum chat
// size, where the transcript and participants no longer fit.
func (m *Model) compactChannels(width, height, top int) []string {
	if len(m.order) < 2 && m.width >= 20 && m.height >= 7 {
		return nil // the top band already names the only channel
	}
	var lines []string
	// Keep the current channel in the visible slice when height is limited;
	// Alt navigation and the channel picker still reach the rest.
	start := max(slices.Index(m.order, m.name)-height+1, 0)
	for i := start; i < len(m.order); i++ {
		name := m.order[i]
		if len(lines) >= height {
			break
		}
		style := spaceview.Style{FG: m.theme.Room, Bold: m.views[name].unread > 0}
		if m.views[name] == m.cur {
			style.BG, style.Bold = m.theme.Raised, true
		}
		label := truncate(m.widthMethod, name, width, "…")
		m.hits = append(m.hits, hit{x0: 0, x1: width, y: len(lines) + top, area: hitChannel, item: i})
		lines = append(lines, paint(m.widthMethod, []run{deco(label, style)}, width, style.BG, nil, spaceview.Style{}))
	}
	return lines
}
