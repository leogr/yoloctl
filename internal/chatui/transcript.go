package chatui

import (
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Anchor lines of the rows around one message's body, in display order.
// Separators belong to the message they precede; errors, presence notices
// and the spacers to the message they follow, offset by its line count.
// Notices are anchored there but are not part of the message: a spacer
// (lineEvents) sets them apart. lineTop anchors whatever row comes first for
// a message.
const (
	lineTop      = -9
	lineFilter   = -8 // and -7: a filtered transcript's scope rows, keyed ""
	lineGap      = -6
	lineBegin    = -5
	lineDay      = -4
	lineJoined   = -3
	lineHeader   = -2
	lineReply    = -1
	lineError    = 1
	lineEvents   = 2
	linePresence = 3
	linePreview  = 1 << 16 // and the preview's next rows
	lineSpacer   = 1 << 20
)

// isPreviewRow reports whether row is one of an image preview's placeholder
// rows.
func isPreviewRow(row transcriptRow) bool {
	return row.line >= linePreview && row.line < lineSpacer
}

// bodyIndent puts message text under its author's name: a selection or
// mention marker, then the author's glyph hanging in a three-cell margin.
// One trailing column keeps text off the panel divider.
const bodyIndent = 4

// humanGlyph marks people: the bust-in-silhouette emoji the user chose. Unlike
// the agent_icons defaults it is an emoji, two cells wide (it fills the icon
// slot) and drawn in the font's own colors, so only the name carries the
// human accent.
const humanGlyph = "\U0001F464"

// who is how the view presents an author or participant. Nicknames, roles and
// attachability come only from the trusted identity map, keyed by the
// authenticated account; a nick alone is never trusted.
type who struct {
	name, nick, account string
	trusted, human, me  bool
	box                 bool
	agent               string
	color               spaceview.Color
	glyph               string
}

func (m *Model) identify(nick, account string) who {
	w := who{name: oneLine(nick), nick: oneLine(nick), account: account}
	if id, ok := m.opts.Identities[account]; ok && account != "" {
		w.trusted, w.human, w.box, w.agent = true, id.Human, id.Box, id.Agent
		if id.Nick != "" {
			w.name = oneLine(id.Nick)
		}
	}
	w.me = account != "" && account == m.opts.Account
	switch {
	case !w.trusted:
		// Nothing is known: a dim plain nick, with no glyph or mark.
		w.color = m.theme.Dim
	case w.human:
		w.color, w.glyph = m.theme.Brand, humanGlyph
	default:
		w.color, w.glyph = accent(m.theme, account), "●"
		if icon, ok := m.opts.Icons[w.agent]; ok && icon.Icon != "" && m.widthMethod.StringWidth(icon.Icon) <= 2 {
			w.glyph = oneLine(icon.Icon)
			if c, ok := m.theme.Agents[w.agent]; ok {
				w.color = c
			}
		}
	}
	return w
}

// accent gives each account a stable color from the theme accents.
func accent(t spaceview.Theme, account string) spaceview.Color {
	if len(t.Accents) == 0 {
		return t.Label
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(account))
	return t.Accents[int(h.Sum32()%uint32(len(t.Accents)))]
}

// author identifies a message author; a send not yet echoed is mine.
func (m *Model) author(msg *Message) who {
	if msg.Account == "" && msg.ClientID != "" {
		w := m.identify(m.opts.Nick, m.opts.Account)
		w.me = true
		return w
	}
	return m.identify(msg.Nick, msg.Account)
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}

func dayLabel(t, now time.Time) string {
	now = now.Local()
	switch {
	case sameDay(t, now):
		return "Today"
	case sameDay(t, now.AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Local().Year() == now.Year():
		return t.Local().Format("Mon 2 Jan")
	}
	return t.Local().Format("Mon 2 Jan 2006")
}

// body returns the message's display lines and rows for width, cached.
func (m *Model) body(msg *Message, width int) cachedBody {
	return m.messageBody(msg, width, nil)
}

// messageBody lays out a transcript message or the context shown in a
// question's detail. The detail always uses rendered Markdown.
func (m *Model) messageBody(msg *Message, width int, questionContext *string) cachedBody {
	key := messageKey(*msg)
	sourceMode := m.source && questionContext == nil
	// A server artifact shows as a file chip; its announcement URL is never
	// a link. Images published with a message show as chips where their
	// markers are; a typed look-alike marker stays text. Source view and
	// Alt+Y keep the original text.
	text, tokens, chips := msg.Text, []rune(nil), []string(nil)
	if !sourceMode {
		text, tokens, chips = chipText(msg)
	}
	// Command fences are decided on the original bytes after the attachment
	// chips' substitution, before the image characters become spaces and
	// before any cleaning; their places are found through the same steps.
	commandSource := text
	commandDisplay := chatimage.NeutralizeText
	var references *markdownview.ReferenceContext
	var contextOrigin int
	question := false
	if questionContext != nil {
		text = *questionContext
		if c, ok := m.messageChoices(msg); ok {
			question = true
			references = c.References
			contextOrigin = len(c.Context) - len(text)
		}
		self := m.self
		commandDisplay = func(prefix string) string {
			// Map the fence through the same prefix removal that produced
			// the detail text. Admission still sees the original fence.
			return chatimage.NeutralizeText(shownContext(plain(prefix), self))
		}
	} else if !sourceMode {
		// A quick-reply question shows its context here and its prompt and
		// choices as rows after it (choiceRows); copies keep the Markdown.
		if c, ok := m.messageChoices(msg); ok && len(tokens) == 0 {
			text = c.Context
			question = true
			references = c.References
		}
	}
	// Literal image placeholder characters in message text are display only
	// spaces: only this pane's own preview rows draw image cells. Copy,
	// Quote and the source copy keep the original text.
	originalContext := text
	text = chatimage.NeutralizeText(text)
	references = references.ForExcerpt(contextOrigin, originalContext, text)
	// The chip's button names the message's server ID, which an own message
	// gains only when the room echoes it: the body is parsed again then.
	previewID := ""
	if len(tokens) > 0 && len(previewArtifacts(msg)) > 0 {
		previewID = msg.ID
	}
	show := m.canPreview(msg) || m.previewShown(msg)
	save := m.canSave(msg)
	// A linked chip needs a server ID. Confirmation changes the picture cache key.
	pictures := msg.ID != "" && (m.canShowPictures() || m.previewShown(msg))
	refs := chipRefs(msg)
	states := make([]chipState, len(refs))
	var marks strings.Builder
	key0 := messageKey(*msg)
	for k, a := range refs {
		states[k] = chipState{refused: m.isNotImage(a), shown: m.previewOf(key0, k) != nil && m.previewOf(key0, k).token != "",
			failed: m.autoFailed[notImageKey(a)]}
		marks.WriteString(states[k].mark() + "\x01")
	}
	// A chip wider than the line is shortened for it: the width then
	// belongs to the key.
	chipW := ""
	for k, a := range refs {
		if chipWidth(m.widthMethod, chipParts(m.theme, m.widthMethod, a, previewID, k, show, states[k], 0, save)) > width {
			chipW = strconv.Itoa(width)
		}
	}
	// The key is the text and the rest of what it is drawn with, compared
	// part by part: the text is the same string as at the last call for an
	// unchanged message, so no copy of it is built.
	// A body that can hold a command card is drawn again whenever the cards'
	// targets are read again; any other keeps its cache.
	gen := ""
	if strings.Contains(commandSource, "yoloctl") {
		gen = strconv.FormatUint(m.commandGen, 10)
	}
	cacheRest := gen + "\x00" + strings.Join(chips, "\x00") + "\x00" + previewID + "\x00" + strconv.FormatBool(show) + strconv.FormatBool(save) + strconv.FormatBool(pictures) + m.shownPictureMarks(msg) + "\x00" + marks.String() + "\x00" + chipW
	if strings.Contains(text, markdownview.ArtifactPrefix) {
		cacheRest += "\x00" + strconv.FormatUint(m.postedPictures.revision, 10)
	}
	if strings.IndexByte(text, '#') >= 0 {
		cacheRest += "\x00#" + strconv.FormatUint(m.channelLinksGen, 10)
	}
	var choiceOutcomes []outcomePresentation
	if !sourceMode && strings.Contains(text, markdownview.ChoiceOutcomePrefix) {
		choiceOutcomes = m.outcomePresentations(msg)
		if len(choiceOutcomes) > 0 {
			cacheRest += "\x00" + strconv.Itoa(width)
		}
	}
	body, ok := m.bodyCache[key]
	changed := false
	if !ok || body.stale || body.text != text || question && body.commandSource != commandSource || body.rest != cacheRest || body.source != sourceMode || body.me != m.self || !slices.Equal(body.choiceOutcomes, choiceOutcomes) || len(body.fences) > 0 && (body.drawWidth != width || body.drawHeight != m.lastBodyHeight) {
		changed = true
		next := cachedBody{links: m.linkPolicy(key, msg.Text), images: m.imagePolicy(msg, msg.Text, pictures), text: text, rest: cacheRest, source: sourceMode, me: m.self, choiceOutcomes: choiceOutcomes, width: -1, commandSource: commandSource}
		// parse is every parse of this body: with drawings (and the fence
		// map for exactly the lines it returns) when chat draws diagrams.
		// source is the text command fences are decided on for this parse:
		// the parsed text before its image characters became spaces.
		parse := func(text, source string) []displayLine {
			next.commandSource = source
			if m.opts.Mermaid != nil && !sourceMode {
				return m.parseDiagrams(key, text, width, &next, commandDisplay, references)
			}
			return displayLinesWith(m.widthMethod, text, sourceMode, m.theme, m.decorator(), nil, nil, m.opts.Commands, source, commandDisplay, next.images, references, next.links, m.showLinkPolicy(key, msg.Text))
		}
		base := parse(text, commandSource)
		if len(tokens) > 0 {
			placed, placedOK := placeChips(base, tokens, refs, chips, previewID, show, save, states, m.theme, m.widthMethod, width)
			switch {
			case placedOK && len(placed) == len(base):
				base = placed
			case placedOK:
				// Other lines than the parse: no fence outcomes apply.
				next.fences, next.outcomes, next.class, next.pending, next.transient, next.fenceAt = nil, nil, nil, nil, nil, nil
				base = placed
			default:
				// The literal re-parse keeps its line count (labels are swapped
				// within lines), so its own fence map stays exact.
				if literal, ok := literalChipLines(msg, tokens, chips, parse, m.widthMethod); ok {
					base = literal
				} else {
					// The chips as plain text: reached when a chip's token is not
					// drawn once (an attachment inside an HTML comment, say).
					plain := attachmentText(msg)
					if msg.Artifact != nil {
						plain = artifactLabel(msg.Artifact)
					}
					base = parse(chatimage.NeutralizeText(plain), plain)
				}
			}
		}
		if !sourceMode && strings.Contains(text, markdownview.ChoiceOutcomePrefix) {
			m.outcomeLines(base, choiceOutcomes, width)
		}
		base = m.linkedPictureChips(base, msg, key)
		lines, keys, proposed := base, body.keys, body.proposed
		if len(keys) > 0 && len(keys) == refTokenCount(base) {
			lines = substitute(base, keys, m.theme) // the same previews, restyled
		} else {
			keys, proposed = nil, nil
		}
		next.base, next.keys, next.lines, next.proposed = base, keys, lines, proposed
		next.refs = hasRefs(base)
		if questionContext == nil && ok && m.anchor != nil && m.anchor.key == key && body.fenceAt != nil && next.fenceAt != nil {
			m.anchor.line, m.anchor.offset = carryLine(body, next, m.anchor.line, m.anchor.offset)
		}
		body = next
		if !sourceMode && questionContext == nil && len(m.tableRows[key]) > 0 {
			valid := map[markdownview.TableRowID]bool{}
			for _, record := range markdownview.TableRecords(markdownview.Document{Lines: lines}) {
				valid[record.ID] = true
			}
			for id := range m.tableRows[key] {
				if !valid[id] {
					delete(m.tableRows[key], id)
				}
			}
			if len(m.tableRows[key]) == 0 {
				delete(m.tableRows, key)
			}
		}
	}
	if body.width != width {
		changed = true
		body.width = width
		layout := m.chipLayout(msg, body.lines, width, key, states)
		body.rows = layout.Rows
		if len(layout.RefusedTableRows) > 0 {
			m.say(levelWarn, "Table row exceeds display limits; kept closed")
		}
		body.closed = map[int]bool{}
		for i := range body.rows {
			if body.rows[i].Closed {
				body.closed[body.rows[i].Line] = true
			}
			for j := range body.rows[i].Runs {
				if body.rows[i].Runs[j].Act.Kind == markdownview.IntentToggleTableRow {
					body.rows[i].Runs[j].Act.Extra = key
				}
			}
		}
	}
	if changed && questionContext == nil {
		m.bodyCache[key] = body // an unchanged entry is not written again
	}
	return body
}

// transcript builds the visible view's rows. A filter leaves out the rows of
// the messages it hides, keeping their transport notices in place, and heads
// the rows with its scope.
func (m *Model) transcript(width int) []transcriptRow {
	t := m.theme
	var rows []transcriptRow
	textWidth := max(width-bodyIndent-1, 1)
	selected := m.selectedKey()
	m.self = m.selfNames()
	b := nameBindings{}
	if m.filter != nil {
		b = m.bindings()
	}
	shown, count := m.shown(b), 0
	for _, keep := range shown {
		if keep {
			count++
		}
	}
	if m.filter != nil {
		rows = append(rows, m.filterScopeRows(count, width)...)
	}
	rows = append(rows, m.presenceRows("", 0, []run{deco("    ", spaceview.Style{})}, width)...)
	if m.historyAtStart() && len(m.messages) > 0 {
		rows = append(rows, separator(m.widthMethod, messageKey(m.messages[0]), lineBegin, "beginning of retained history", width, spaceview.Style{FG: t.Faint}, t))
	}
	loaded := make(map[string]int, len(m.messages)) // a reference's target
	for i := range m.messages {
		if id := m.messages[i].ID; id != "" {
			if _, dup := loaded[id]; !dup {
				loaded[id] = i
			}
		}
	}
	elsewhere := m.loadedElsewhere(loaded)
	for i := range m.messages {
		m.refreshPreviews(i, textWidth, loaded, elsewhere)
	}
	// Rows are kept only for the messages this build assembles.
	// A build at another width lays every body out again, so nothing it
	// assembles would be reused: it keeps no rows, and the next build at
	// its width starts the cache.
	var rowCache map[string]assembledBody
	if width == m.rowCacheWidth {
		rowCache = make(map[string]assembledBody, len(m.messages))
	}
	var scratch []transcriptRow
	defer func() { m.rowCache, m.rowCacheWidth = rowCache, width }()
	var prev *Message
	for i := range m.messages {
		msg := &m.messages[i]
		key := messageKey(*msg)
		if msg.breakBefore && i > 0 {
			rows = append(rows, separator(m.widthMethod, key, lineGap, "history gap", width, spaceview.Style{FG: t.Faint}, t))
		}
		if !shown[i] {
			rows = append(rows, m.presenceRows(key, len(m.body(msg, textWidth).lines), []run{deco("    ", spaceview.Style{})}, width)...)
			continue
		}
		// Event lines in a row stand together, with no blank row between.
		if prev != nil && (!prev.eventLine() || !msg.eventLine()) {
			prevKey := messageKey(*prev)
			rows = append(rows, transcriptRow{key: prevKey, line: len(m.bodyCache[prevKey].lines) + lineSpacer, kind: rowSpacer})
		}
		if (prev == nil || !sameDay(prev.Time, msg.Time)) && !msg.Time.IsZero() {
			rows = append(rows, separator(m.widthMethod, key, lineDay, dayLabel(msg.Time, m.now()), width, spaceview.Style{FG: t.Dim}, t))
		}
		if prev != nil && prev.Replay && !msg.Replay && !m.joinedAt.IsZero() {
			rows = append(rows, separator(m.widthMethod, key, lineJoined, "joined "+m.clock(m.joinedAt, "15:04"), width, spaceview.Style{FG: t.Label}, t))
		}
		if msg.eventLine() {
			// One dim line, no header (restyle part 9); its body is laid
			// out only for the line counts anchors and spacers read.
			lines := len(m.body(msg, textWidth).lines)
			rows = append(rows, m.activityRow(msg, key, width))
			rows = append(rows, m.presenceRows(key, lines, []run{deco("    ", spaceview.Style{})}, width)...)
			prev = msg
			continue
		}
		w := m.author(msg)
		mark := deco(" ", spaceview.Style{})
		switch {
		case key == selected:
			mark = deco("▌", spaceview.Style{FG: t.Brand})
		case !w.me && mentions(msg.Text, m.self):
			mark = deco("▌", spaceview.Style{FG: t.Capability})
		}
		rows = append(rows, m.header(msg, key, w, mark, width, key == selected))
		indent := []run{mark, deco("   ", spaceview.Style{})}
		if msg.ReplyTo != "" {
			label := m.replyRuns(msg.ReplyTo, loaded, "↳ ", spaceview.Style{FG: t.Dim}, action{Kind: actReply, Value: msg.ReplyTo})
			rows = append(rows, transcriptRow{key: key, line: lineReply, kind: rowDecor,
				runs: append(slicesCloneRuns(indent), m.clipMarked(label, textWidth)...)})
		}
		body := m.body(msg, textWidth)
		inert, artifact := !m.canPreview(msg) && !m.previewShown(msg), msg.Artifact != nil
		var assembled []transcriptRow
		if a, ok := m.rowCache[key]; ok && rowCache != nil && assembleRowCache && a.reuses(body.rows, mark, inert, artifact) {
			assembled, rowCache[key] = a.rows, a
		} else if rowCache != nil {
			assembled = assembleRows(make([]transcriptRow, 0, len(body.rows)), key, body.rows, mark, inert, artifact)
			rowCache[key] = assembledBody{from: unsafe.SliceData(body.rows), n: len(body.rows), mark: mark, inert: inert, artifact: artifact, rows: assembled}
		} else {
			scratch = assembleRows(scratch[:0], key, body.rows, mark, inert, artifact)
			assembled = scratch
		}
		rows = m.appendBodyRows(rows, msg, body, assembled, indent, m.shownPreviews(key))
		if c, ok := m.messageChoices(msg); ok && !m.source {
			rows = append(rows, m.choiceRows(msg, key, c, indent, textWidth)...)
		}

		if msg.Error != "" {
			rows = append(rows, transcriptRow{key: key, line: len(body.lines) + lineError, kind: rowDecor,
				runs: append(slicesCloneRuns(indent), m.messageErrorRuns(msg)...)})
		}
		// Room events after a message stand apart from it: no selection or
		// mention mark, and selecting it does not reach them.
		rows = append(rows, m.presenceRows(key, len(body.lines), []run{deco("    ", spaceview.Style{})}, width)...)
		prev = msg
	}
	return rows
}

// messageErrorRuns is the line under a message that says why it was not
// sent or why its delivery is uncertain.
func (m *Model) messageErrorRuns(msg *Message) []run {
	return m.markedRuns(deco(prettylog.DefaultGlyphs.Error+" "+oneLine(msg.Error), spaceview.Style{FG: m.theme.Bad}), true)
}

// appendBodyRows puts each shown image below the row holding its chip.
func (m *Model) appendBodyRows(dst []transcriptRow, msg *Message, body cachedBody, rows []transcriptRow, indent []run, images []*imagePreview) []transcriptRow {
	if len(images) == 0 {
		return append(dst, rows...)
	}
	key := messageKey(*msg)
	at := make(map[int][]*imagePreview)
	for _, image := range images {
		n := m.previewRow(msg, body.lines, body.rows, image.chip)
		at[n] = append(at[n], image)
	}
	for n, row := range rows {
		dst = append(dst, row)
		for _, p := range at[n] {
			dst = append(dst, m.previewRows(msg, key, len(body.lines), indent, p)...)
		}
	}
	for _, p := range at[-1] { // no displayed row: after the text
		dst = append(dst, m.previewRows(msg, key, len(body.lines), indent, p)...)
	}
	return dst
}

// assembledBody is one message's body rows as a transcript build assembled
// them, with what they were assembled from: the body's wrapped rows (a new
// slice whenever the body is laid out again, never changed after), the
// selection or mention mark, and whether file chips and links are inert.
type assembledBody struct {
	from            *bodyRow
	n               int
	mark            run
	inert, artifact bool
	rows            []transcriptRow
}

// reuses reports whether a, assembled at the last build, is what this build
// would assemble: the same wrapped body rows (a new slice whenever the body
// is laid out again, never changed after), mark and inert actions. Rows are
// never changed after a build (hover copies before it restyles).
func (a assembledBody) reuses(brs []bodyRow, mark run, inert, artifact bool) bool {
	return a.from == unsafe.SliceData(brs) && a.n == len(brs) && a.mark == mark && a.inert == inert && a.artifact == artifact
}

// assembleRows appends to dst the transcript rows of one message's body
// rows brs: the mark and indent, then each row's runs, with file actions
// stamped with the message, the preview toggle inert where no preview
// applies (inert) and an artifact's links inert.
func assembleRows(dst []transcriptRow, key string, brs []bodyRow, mark run, inert, artifact bool) []transcriptRow {
	// One backing array holds every row's runs, each row a full slice of
	// its own part, so a later append to one never reaches the next.
	total := 0
	for _, br := range brs {
		total += 2 + len(br.Runs)
	}
	runs := make([]run, 0, total)
	for _, br := range brs {
		row := transcriptRow{key: key, line: br.Line, offset: br.Start, end: br.End, kind: rowBody, frags: br.Frags}
		if br.Decor {
			row.kind = rowDecor
		}
		start := len(runs)
		runs = append(append(runs, mark, deco("   ", spaceview.Style{})), br.Runs...)
		row.runs = runs[start:len(runs):len(runs)]
		for i := range row.runs {
			if row.runs[i].Act.Kind == markdownview.IntentLocalFile {
				row.runs[i].Act.Extra = stampFileAction(key, row.runs[i].Act.Extra)
			}
		}
		if inert {
			// The file chip toggles a preview only where one applies now.
			for i := range row.runs {
				if row.runs[i].Act.Kind == actPreview {
					row.runs[i].Act = action{}
				}
			}
		}
		if artifact {
			// Even in source view an artifact's announcement URL is inert.
			for i := range row.runs {
				if row.runs[i].Act.Kind == actLink {
					row.runs[i].Act = action{}
				}
			}
		}
		dst = append(dst, row)
	}
	return dst
}

// assembleRowCache lets a test assemble every row afresh, as before.
var assembleRowCache = true

func separator(wm ansi.Method, key string, line int, label string, width int, st spaceview.Style, t spaceview.Theme) transcriptRow {
	label = " " + label + " "
	side := max(width-wm.StringWidth(label), 0)
	left := side / 2
	return transcriptRow{key: key, line: line, kind: rowDecor, runs: []run{
		deco(strings.Repeat("─", left), spaceview.Style{FG: t.Faint}),
		deco(label, st),
		deco(strings.Repeat("─", side-left), spaceview.Style{FG: t.Faint}),
	}}
}

// header names a message: the author's glyph hangs in the margin, the
// name (a click target resolved by account) lines up with the text, and
// quiet labels follow: you or human, the local time, and any delivery
// state. An account outside the identity map has only its dim plain nick:
// nothing uncertain is labelled.
func (m *Model) header(msg *Message, key string, w who, mark run, width int, selected bool) transcriptRow {
	t := m.theme
	var bg spaceview.Color
	if selected {
		bg = t.Raised
	}
	name := w.name
	if m.source {
		name = w.nick
		if msg.Account != "" {
			name += "(" + msg.Account + ")"
		}
	}
	glyph := iconSlot(m.widthMethod, w.glyph)
	runs := []run{mark,
		deco(glyph, spaceview.Style{FG: w.color, BG: bg, Bold: true}),
		{Text: name, Style: spaceview.Style{FG: w.color, BG: bg, Bold: true}, Act: action{Kind: actAuthor, Value: msg.Account, Extra: msg.Nick}},
	}
	label := func(text string, st spaceview.Style) {
		st.BG = bg
		runs = append(runs, deco("  "+text, st))
	}
	switch {
	case !w.trusted:
	case w.me:
		label("you", spaceview.Style{FG: t.Dim})
	case w.human:
		label("human", spaceview.Style{FG: t.Dim})
	}
	label(m.clock(msg.Time, "15:04"), spaceview.Style{FG: t.Dim})
	switch msg.Delivery {
	case Pending:
		label("◌ sending", spaceview.Style{FG: t.Label})
	case Rejected:
		label(prettylog.DefaultGlyphs.Error+" not sent", spaceview.Style{FG: t.Bad, Bold: true})
	case Uncertain:
		label(prettylog.DefaultGlyphs.Unknown+" uncertain, check history", spaceview.Style{FG: t.Warn, Bold: true})
	}
	if m.source && msg.Replay {
		label("history", spaceview.Style{FG: t.Dim})
	}
	if m.pinnedMark(msg) {
		// A pinned message's mark, always and for everyone, at the end of
		// its header: a click target of its own.
		runs = append(runs, pinMarkRuns(spaceview.Style{FG: t.Brand, BG: bg}, msg.ID)...)
	}
	return transcriptRow{key: key, line: lineHeader, kind: rowHeader, runs: fitRuns(m.widthMethod, m.markLabels(runs), width), fill: bg}
}

// fitRuns truncates runs to width cells.
func fitRuns(wm ansi.Method, runs []run, width int) []run {
	used := 0
	for i, r := range runs {
		w := wm.StringWidth(r.Text)
		if used+w > width {
			r.Text = truncate(wm, r.Text, max(width-used, 0), "…")
			return append(runs[:i:i], r)
		}
		used += w
	}
	return runs
}

// replyRuns shows the replied-to author and a short snippet when displayed.
// A transcript rebuild passes loaded, its index of each loaded ID's first
// message; with nil the messages are searched.
func (m *Model) replyRuns(id string, loaded map[string]int, prefix string, st spaceview.Style, act action) []run {
	if m.source {
		return m.markedRuns(run{Text: "reply " + id, Style: st, Act: act}, true)
	}
	i, ok := loaded[id]
	if loaded == nil {
		for j := range m.messages {
			if m.messages[j].ID == id {
				i, ok = j, true
				break
			}
		}
	}
	if !ok {
		return []run{{Text: prefix + "earlier message", Style: st, Act: act}}
	}
	return m.replyLabel(&m.messages[i], prefix, st, act)
}

// replyLabel names a replied-to message that is loaded: its author and a
// short snippet of its text.
func (m *Model) replyLabel(msg *Message, prefix string, st spaceview.Style, act action) []run {
	snippet := clipRunes(m.widthMethod, m.messageSummary(msg), 60)
	runs := m.markedRuns(run{Text: prefix + m.author(msg).name + ": ", Style: st, Act: act}, true)
	return append(runs, m.markedRuns(run{Text: snippet, Style: st, Act: act}, false)...)
}

// selectedKey is the message the view marks as selected: only an explicit
// choice (message focus or a click), never the implicit latest message.
func (m *Model) selectedKey() string {
	if !m.picked || m.selected < 0 || m.selected >= len(m.messages) {
		return ""
	}
	return messageKey(m.messages[m.selected])
}

func (m *Model) indexOf(key string) int {
	for i := range m.messages {
		if messageKey(m.messages[i]) == key {
			return i
		}
	}
	return -1
}

// chipLayout lays out a message's display lines, giving each shown chip a
// row of its own (at its frame's left edge): the chip's line is laid out in
// slices, before the chip, the chip and after it, and their rows map back to
// the same line. The display lines are unchanged, so copy, Quote and tables
// see the message as it is; a chip in a table keeps its cell.
func (m *Model) chipLayout(msg *Message, lines []displayLine, width int, key string, states []chipState) markdownview.LayoutResult {
	cuts := map[int][]int{} // line -> chip start and end offsets
	for k, st := range states {
		if !st.shown {
			continue
		}
		if n, lo, hi, ok := chipSpan(msg, lines, k); ok && lines[n].Table == nil {
			cuts[n] = append(cuts[n], lo, hi)
		}
	}
	for n := range cuts {
		c := cuts[n]
		pairs := make([][2]int, 0, len(c)/2)
		for i := 0; i+1 < len(c); i += 2 {
			pairs = append(pairs, [2]int{c[i], c[i+1]})
		}
		slices.SortFunc(pairs, func(a, b [2]int) int { return a[0] - b[0] })
		cuts[n] = cuts[n][:0]
		for _, pr := range pairs {
			cuts[n] = append(cuts[n], pr[0], pr[1])
		}
	}
	opts := m.layoutOptions(key)
	if len(cuts) == 0 {
		return markdownview.Layout(markdownview.Document{Lines: lines}, width, opts)
	}
	type origin struct{ line, offset int }
	var sliced []displayLine
	var from []origin
	for n, dl := range lines {
		c, ok := cuts[n]
		if !ok {
			sliced, from = append(sliced, dl), append(from, origin{n, 0})
			continue
		}
		// Segments: text, chip, text, ...; the spaces beside a chip belong to
		// no row (copy keeps them: it reads the line).
		var segs [][2]int
		at := 0
		for i := 0; i+1 < len(c); i += 2 {
			cs, ce := c[i], c[i+1]
			end := cs
			for end > at && dl.Text[end-1] == ' ' {
				end--
			}
			segs = append(segs, [2]int{at, end}, [2]int{cs, ce})
			at = ce
			for at < len(dl.Text) && dl.Text[at] == ' ' {
				at++
			}
		}
		segs = append(segs, [2]int{at, len(dl.Text)})
		for _, seg := range segs {
			lo, hi := seg[0], seg[1]
			if lo >= hi {
				continue
			}
			part := sliceLine(dl, lo, hi)
			if lo > 0 {
				part.List = markdownview.ListItem{} // its marker is in the first slice
			}
			sliced, from = append(sliced, part), append(from, origin{n, lo})
		}
	}
	result := markdownview.Layout(markdownview.Document{Lines: sliced}, width, opts)
	for i := range result.Rows {
		r := &result.Rows[i]
		if r.Line < 0 || r.Line >= len(from) {
			continue
		}
		o := from[r.Line]
		r.Line, r.Start, r.End = o.line, r.Start+o.offset, r.End+o.offset
		for j := range r.Runs {
			if r.Runs[j].Copy {
				r.Runs[j].Start += o.offset // copyable runs point into the line
			}
		}
	}
	return result
}

// chipSpan is where chip k of msg is in its display line: the line and the
// byte range of its whole chip (its one copy range).
func chipSpan(msg *Message, lines []displayLine, k int) (n, lo, hi int, ok bool) {
	want := chipAction(msg.ID, k)
	for n, dl := range lines {
		for _, piece := range dl.Pieces {
			if piece.Act != want {
				continue
			}
			for _, sub := range dl.Subs {
				if sub.Start <= piece.Start && piece.End <= sub.End {
					return n, sub.Start, sub.End, true
				}
			}
		}
	}
	return 0, 0, 0, false
}

// sliceLine is dl's text [lo, hi) with its pieces and copy ranges moved to it.
func sliceLine(dl displayLine, lo, hi int) displayLine {
	out := dl
	out.Text = dl.Text[lo:hi]
	out.Pieces, out.Subs = nil, nil
	for _, p := range dl.Pieces {
		if p.End <= lo || p.Start >= hi {
			continue
		}
		p.Start, p.End = max(p.Start, lo)-lo, min(p.End, hi)-lo
		out.Pieces = append(out.Pieces, p)
	}
	for _, sub := range dl.Subs {
		if sub.Start >= lo && sub.End <= hi {
			sub.Start, sub.End = sub.Start-lo, sub.End-lo
			out.Subs = append(out.Subs, sub)
		}
	}
	return out
}
