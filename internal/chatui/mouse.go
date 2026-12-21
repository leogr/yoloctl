package chatui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// The terminal reports presses and releases, without a click count. A
// second press at the same cell within this interval belongs to the first
// gesture, even if an echo moved a different question under the pointer.
const answerDoubleClick = 500 * time.Millisecond

type answerClick struct {
	at   time.Time
	x, y int
}

func (m *Model) sameAnswerClick(x, y int) bool {
	return !m.answerClick.at.IsZero() && m.answerClick.x == x && m.answerClick.y == y &&
		time.Since(m.answerClick.at) < answerDoubleClick
}

func (m *Model) recordAnswerClick(x, y int, before string) {
	if m.inflight != "" && m.inflight != before {
		m.answerClick = answerClick{at: time.Now(), x: x, y: y}
	}
}

// mouse routes one event of the last frame. A click is a press and release
// on the same target without moving; a drag in the transcript selects text
// and copies it on release. Nothing acts on press alone, and buttonless
// motion only highlights the target under the pointer.
func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	mo := msg.Mouse()
	if m.linkPrompt != nil {
		m.hover = hoverKey{}
		if m.width >= 20 && m.height >= 7 && spaceview.DialogCloseClick(&m.linkPrompt.closeWidth, m.width, msg) {
			return m.linkPromptKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
		}
		return nil
	}
	if m.overlay == nil && m.yourCall == nil && !m.source {
		if cmd, handled := m.diagramMouse(msg); handled {
			return cmd
		}
	}
	switch msg.(type) {
	case tea.MouseWheelMsg:
		m.answerClick = answerClick{}
		// One row per wheel event, like the TUI's own scrollback: hosts
		// already apply their scroll multiplier and send high-resolution
		// trackpad gestures as many events, so more rows would jump.
		if m.inRoster(mo.X, mo.Y) && (m.overlay == nil || m.overlay.kind == overlayPinned) {
			// One card per wheel event over the participants panel, also
			// beside Your call and Pinned.
			switch mo.Button {
			case tea.MouseWheelUp:
				m.scrollRoster(-1)
			case tea.MouseWheelDown:
				m.scrollRoster(1)
			}
			return nil
		}
		if m.overlay != nil {
			if m.overlay.kind == overlayFile {
				m.drag = dragState{}
				m.overlay.fileSelectionDrawn = -1
			}
			m.overlay.followSelection = false
			switch mo.Button {
			case tea.MouseWheelUp:
				if m.overlay.kind == overlayPinned {
					m.overlay.index = max(m.overlay.index-1, 0)
				}
				m.overlay.scroll = max(m.overlay.scroll-1, 0)
			case tea.MouseWheelDown:
				if m.overlay.kind == overlayPinned {
					m.overlay.index = min(m.overlay.index+1, max(m.pinRows()-1, 0))
				}
				m.overlay.scroll++
			}
			m.hover = hoverKey{} // the rows moved under the pointer
			return nil
		}
		if m.yourCall != nil {
			if mo.Button == tea.MouseWheelUp || mo.Button == tea.MouseWheelDown {
				m.yourCallWheel(mo.X, mo.Y, mo.Button == tea.MouseWheelUp)
			}
			return nil
		}
		var cmd tea.Cmd
		switch mo.Button {
		case tea.MouseWheelUp:
			cmd = m.scrollUp(1)
		case tea.MouseWheelDown:
			cmd = m.scrollDown(1)
		}
		// The transcript moved under a still pointer.
		m.hover = m.hoverAt(mo.X, mo.Y)
		m.pointTo(mo.X, mo.Y)
		return cmd
	case tea.MouseClickMsg:
		if mo.Button != tea.MouseLeft || m.answerClick.x != mo.X || m.answerClick.y != mo.Y {
			m.answerClick = answerClick{}
		}
		if h, ok := m.hitAt(mo.X, mo.Y); ok && h.area == hitFormatMark {
			row, body := m.rowAt(mo.Y)
			if m.yourCall != nil || m.overlay != nil || mo.Button != tea.MouseLeft || !m.inTranscript(mo.X, mo.Y) || !body || row.kind != rowBody {
				m.drag = dragState{}
				m.hover = m.hoverAt(mo.X, mo.Y)
				return nil
			}
		}
		// The narrow panel over Your call keeps its own cells.
		h, onHit := m.hitAt(mo.X, mo.Y)
		onPanel := onHit && (panelArea(h.area) || h.area == hitDetail)
		if m.yourCall != nil && m.overlay == nil && mo.Button == tea.MouseLeft && m.inYourCall(mo.X, mo.Y) && !onPanel {
			m.drag = dragState{}
			m.yourCallPress(mo.X, mo.Y)
			return nil
		}
		return m.mouseDown(mo)
	case tea.MouseMotionMsg:
		if m.answerClick.x != mo.X || m.answerClick.y != mo.Y {
			m.answerClick = answerClick{}
		}
		if m.yourCall != nil && m.inYourCall(mo.X, mo.Y) {
			m.hover = m.hoverAt(mo.X, mo.Y)
			if m.hover.area != hitFormatMark {
				m.hover = hoverKey{}
			}
			return nil
		}
		return m.mouseMove(mo)
	case tea.MouseReleaseMsg:
		if m.yourCall != nil && m.overlay == nil && m.yourCall.press.Kind != actNone {
			before, pressed := m.inflight, m.yourCall.press
			cmd := m.yourCallRelease(mo.X, mo.Y)
			if isYourCallSend(pressed.Value) {
				m.recordAnswerClick(mo.X, mo.Y, before)
			}
			return cmd
		}
		return m.mouseUp(mo)
	}
	return nil
}

// inRoster reports whether a cell lies on the participants panel's body
// rows as the last frame drew it.
func (m *Model) inRoster(x, y int) bool {
	l := m.layout
	return l.panelX1 > l.panelX0 && y >= l.bodyTop && y < l.bodyTop+l.bodyHeight && x >= l.panelX0 && x < l.panelX1
}

func (m *Model) inTranscript(x, y int) bool {
	l := m.layout
	return y >= l.bodyTop && y < l.bodyTop+l.bodyHeight && x >= l.transcriptX && x < l.transcriptX+l.transcriptWidth
}

// transcriptCol is screen column x as a column of the transcript's rows,
// which start at transcriptX (after the panel on the left).
func (m *Model) transcriptCol(x int) int { return x - m.layout.transcriptX }

// rowAt returns the transcript row drawn at screen row y.
func (m *Model) rowAt(y int) (transcriptRow, bool) {
	i := m.scroll + y - m.layout.bodyTop
	if y < m.layout.bodyTop || y >= m.layout.bodyTop+m.layout.bodyHeight || i < 0 || i >= len(m.lastTranscript) {
		return transcriptRow{}, false
	}
	return m.lastTranscript[i], true
}

func (m *Model) mouseDown(mo tea.Mouse) tea.Cmd {
	m.gesture++
	m.drag = dragState{}
	m.hover = hoverKey{}
	h, onTarget := m.hitAt(mo.X, mo.Y)
	if m.overlay != nil && m.overlay.kind == overlayPinned && onTarget && panelArea(h.area) {
		// Pinned is in the message area, beside the panel: the panel's
		// rows keep working, and leave Pinned.
		m.closeOverlay()
	}
	if m.overlay != nil {
		if !onTarget || h.area != hitOverlay && h.area != hitOverlayRow && h.area != hitOverlayButton && h.area != hitOverlayClose {
			if m.overlay.kind == overlayTakeOver {
				return nil // the choice is explicit: Take over or Cancel
			}
			return m.closeOverlay() // a click outside the panel only closes it
		}
		if mo.Button == tea.MouseLeft {
			m.drag = dragState{active: true, area: h.area, areaItem: h.item, id: h.id, x: mo.X, y: mo.Y, generation: m.generation}
		}
		return nil
	}
	if mo.Button == tea.MouseRight {
		return m.details(mo, h, onTarget)
	}
	// The mouse's side buttons go back and forward, as in a browser.
	switch mo.Button {
	case tea.MouseBackward:
		cmd, _ := m.goBack()
		return cmd
	case tea.MouseForward:
		cmd, _ := m.goForward()
		return cmd
	}
	if mo.Button != tea.MouseLeft {
		return nil
	}
	if onTarget && h.area != hitFormatMark {
		m.drag = dragState{active: true, area: h.area, areaItem: h.item, id: h.id}
		return nil
	}
	if !m.inTranscript(mo.X, mo.Y) {
		return nil
	}
	row, _ := m.rowAt(mo.Y)
	p, ok := m.pointAt(mo.X, mo.Y)
	act := m.visibleReplyActionAt(m.transcriptAction(row, m.transcriptCol(mo.X)), mo.X, mo.Y)
	if act.Kind == actChoice && m.sameAnswerClick(mo.X, mo.Y) {
		return nil
	}
	// An unloaded reference click keeps the previous highlight. A drag
	// or navigation to a loaded message still replaces or clears it.
	if act.Kind != actRef && act.Kind != actReply && act.Kind != markdownview.IntentFormatMark {
		m.sel = nil
	}
	m.drag = dragState{active: true, area: hitTranscript, x: mo.X, y: mo.Y, lastX: mo.X, lastY: mo.Y, press: p, pressOK: ok, generation: m.generation, act: act, key: row.key}
	if ok && row.kind != rowEvent {
		m.drag.pick = p.key // a room notice row selects no message
	}
	return nil
}

// panelArea reports a target of the side panel.
func panelArea(a hitArea) bool {
	return a == hitChannel || a == hitPanelView || a == hitPanelHead || a == hitPanel
}

// details opens the card for the participant or author under the pointer.
func (m *Model) details(mo tea.Mouse, h hit, onTarget bool) tea.Cmd {
	if onTarget && h.area == hitPanel && h.item < len(m.layout.panelMembers) {
		mem := m.layout.panelMembers[h.item]
		m.openCard(mem.Nick, mem.Account)
		return nil
	}
	if onTarget && (panelArea(h.area) || h.area == hitDetail) {
		return nil
	}
	if row, ok := m.rowAt(mo.Y); ok && m.inTranscript(mo.X, mo.Y) {
		switch act := actionAt(m.widthMethod, row.runs, m.transcriptCol(mo.X)); act.Kind {
		case actAuthor:
			m.openCard(act.Extra, act.Value)
		case actMention:
			m.mentionCard(act.Value)
		}
	}
	return nil
}

func (m *Model) mouseMove(mo tea.Mouse) tea.Cmd {
	d := &m.drag
	if !d.active {
		hover := m.hoverAt(mo.X, mo.Y)
		if hover != m.hover && hover.area == hitTranscript && hover.act.Kind == actNone && m.fileSearchHint(m.fileHoverResult(hover)) != "" {
			if key, ok := m.fileMessage(hover.msg); ok {
				m.refreshFile = &linkRefresh{key: key, input: fileInput(hover.act)}
			}
		}
		m.hover, m.hoverY = hover, mo.Y
		m.pointTo(mo.X, mo.Y)
		return nil
	}
	if m.overlay != nil && m.overlay.kind == overlayFile {
		d.moved = d.moved || mo.X != d.x || mo.Y != d.y
		return nil
	}
	if d.area != hitTranscript || !d.pressOK {
		return nil
	}
	if !d.moved && mo.X == d.x && mo.Y == d.y {
		return nil
	}
	if !d.moved {
		m.sel = nil
		// A selection that starts in a message selects that message, so
		// Enter quotes the highlight at once (Quote is first while the
		// highlight lies in it). pointAt snaps a press on its header, gutter
		// or separator to its text, so those start in it too.
		if d.pick != "" {
			m.pick(d.pick)
		}
	}
	d.moved = true
	d.lastX, d.lastY = mo.X, mo.Y
	if p, ok := m.pointAt(mo.X, mo.Y); ok {
		m.sel = &selection{anchor: d.press, focus: p}
	}
	d.edge = 0
	switch l := m.layout; {
	case mo.Y < l.bodyTop:
		d.edge = -1
	case mo.Y >= l.bodyTop+l.bodyHeight:
		d.edge = 1
	}
	if d.edge != 0 && !d.ticking {
		d.ticking = true
		return dragTick(m.gesture)
	}
	return nil
}

// dragStep scrolls one row while a drag is held past a transcript edge.
// It never requests older history; release stops it, and a tick from an
// earlier gesture neither moves nor schedules another.
func (m *Model) dragStep(tick dragTickMsg) tea.Cmd {
	d := &m.drag
	if tick.gesture != m.gesture {
		return nil
	}
	if !d.active || d.edge == 0 {
		d.ticking = false
		return nil
	}
	m.moveScroll(d.edge)
	if p, ok := m.pointAt(d.lastX, d.lastY); ok && m.sel != nil {
		m.sel.focus = p
	}
	return dragTick(m.gesture)
}

func (m *Model) mouseUp(mo tea.Mouse) tea.Cmd {
	d := m.drag
	m.drag = dragState{}
	if !d.active {
		return nil
	}
	if d.area == hitTranscript {
		if d.moved {
			if p, ok := m.pointAt(mo.X, mo.Y); ok && m.sel != nil && d.edge == 0 {
				m.sel.focus = p
			}
			// A new highlight returns Enter to the first action: Quote
			// when it lies in the picked message, whatever the copy does.
			m.actionIndex, m.actionID = 0, ""
			m.choiceFocus = action{}
			return m.copySelection()
		}
		row, _ := m.rowAt(mo.Y)
		if d.act.Kind == markdownview.IntentFormatMark {
			return nil
		}
		act := m.visibleReplyActionAt(m.transcriptAction(row, m.transcriptCol(mo.X)), mo.X, mo.Y)
		if act.Kind != actNone && act == d.act && d.generation == m.generation {
			if act.Kind == markdownview.IntentDiagram {
				if ref, ok := m.fenceOf(row); ok {
					return m.diagramAction(ref, act)
				}
				return nil
			}
			if act.Kind == markdownview.IntentRun {
				return m.runChipIn(act, row.key, row.line)
			}
			if act.Kind == actRef || act.Kind == actReply {
				// The forward chip returns to this link once the reader is back.
				m.pendingVia = &linkVia{key: row.key, to: act.Value, token: m.linkTokenAt(row, m.transcriptCol(mo.X))}
			}
			before := m.inflight
			cmd := m.activate(act)
			if act.Kind == actChoice && act.Value != "" {
				m.recordAnswerClick(mo.X, mo.Y, before)
			}
			return cmd
		}
		m.sel = nil
		if row.key != "" && row.key == d.key && row.kind != rowEvent {
			m.pick(row.key)
		}
		return nil
	}
	if m.overlay != nil && m.overlay.kind == overlayFile && (d.moved || mo.X != d.x || mo.Y != d.y || d.generation != m.generation) {
		return nil
	}
	h, ok := m.hitAt(mo.X, mo.Y)
	if !ok || h.area != d.area || h.item != d.areaItem || h.id != d.id {
		return nil
	}
	return m.clickHit(h, mo)
}

// A shown chip stays in the layout to locate its preview. Only the frame's
// close button is a mouse target for that preview.
// pointTo records where a buttonless pointer is and its message now.
func (m *Model) pointTo(x, y int) {
	m.pointer.x, m.pointer.y, m.pointer.on = x, y, true
	m.pointerMsg = m.pointerAt(x, y)
}

// pointerAt is the message under a buttonless pointer: any of its rows in
// the transcript, never a room event, an overlay or Your call.
func (m *Model) pointerAt(x, y int) string {
	if m.overlay != nil || m.yourCall != nil || m.linkPrompt != nil || !m.inTranscript(x, y) {
		return ""
	}
	row, ok := m.rowAt(y)
	if !ok || row.kind == rowEvent {
		return ""
	}
	return row.key
}

func (m *Model) transcriptAction(row transcriptRow, col int) action {
	act := actionAt(m.widthMethod, row.runs, col)
	if msg, ok := m.hoverPinMark(row); ok && act.Kind == actNone {
		// The blue mark is painted after the header (hoverRow), two cells
		// after its last label.
		if col == runsWidth(m.widthMethod, row.runs)+2 {
			return action{Kind: actPin, Value: msg.ID}
		}
	}
	if act.Kind == actPreview && !isPreviewRow(row) {
		chip, err := strconv.Atoi(act.Extra)
		if err == nil {
			if p := m.previewOf(row.key, chip); p != nil && p.token != "" {
				return action{}
			}
		}
	}
	return act
}

func (m *Model) clickHit(h hit, mo tea.Mouse) tea.Cmd {
	switch h.area {
	case hitTop:
		switch h.id {
		case "channels":
			// The panel says where you can go: under 80 columns it opens
			// over the messages; from 80 the keyboard moves to it.
			if panelWidth(m.width) == 0 && m.rosterOverlay {
				m.rosterOverlay = false
				m.leavePanel()
				break
			}
			m.focusPanel()
		case "live":
			m.jumpToLatest()
		}
	case hitFilter:
		switch h.id {
		case "clear":
			m.setFilter("", "")
		case "activity":
			m.toggleActivity()
		case "pick":
			m.openFilterPicker()
		default:
			m.toggleForMe()
		}
	case hitChannel:
		if m.offersChannel(h.id) {
			m.closeNarrowPanel()
			// From Your call or Pinned, a channel returns to the messages.
			if m.yourCall != nil {
				m.leaveYourCall()
			}
			return m.chooseChannel(h.id)
		}
	case hitPanelHead:
		m.toggleList(h.id)
	case hitPanelView:
		m.closeNarrowPanel()
		return m.openPanelItem(panelItem{view: h.id})
	case hitPanel:
		if h.item < len(m.layout.panelMembers) {
			mem := m.layout.panelMembers[h.item]
			return m.requestAttach(mem.Nick, mem.Account)
		}
	case hitSuggest:
		m.acceptSuggestion(h.item, true)
	case hitFooter:
		if h.id == "reopen" {
			return m.reopen()
		}
		if h.id == "help" {
			m.openHelp()
			return nil
		}
		if h.id == "quote" {
			return m.quoteSelection()
		}
		for i, a := range m.messageActions() {
			if a.id == h.id {
				m.actionIndex, m.actionID = i, a.id
				m.choiceFocus = action{}
			}
		}
		return m.runAction(h.id)
	case hitStatus:
		if h.id == m.dismissID() {
			m.clearNotice() // only the message: a reply, highlight or jump stays
		}
	case hitNav:
		if h.id == "forward" {
			cmd, _ := m.goForward()
			return cmd
		}
		m.clearNotice()
		cmd, _ := m.goBack()
		return cmd
	case hitReplyCancel:
		m.replyRevision++
		m.replyTo = ""
	case hitComposer:
		m.focus = focusComposer
		m.enterEditing()
		m.placeCursor(mo.X, mo.Y)
		m.refreshSuggest()
	case hitFold:
		// The chip's number names the fold, so a click resolves the same
		// paste even if the draft changed since the last frame. An image
		// never expands: the click puts the cursor after it.
		m.focus = focusComposer
		for i, f := range m.editor.folds {
			switch {
			case f.img != nil && imageHitID+strconv.Itoa(f.n) == h.id:
				m.editor.cursor, m.editor.column = f.end, nil
				m.say(imageLevel(f.img), imageLabel(f.n)+": "+imageDetails(f.img)+" · Backspace removes it")
			case f.img == nil && strconv.Itoa(f.n) == h.id && m.editor.expandFold(i):
				m.say(levelInfo, "Expanded the paste; Ctrl+Z collapses it again")
			}
		}
	case hitOverlayRow:
		if m.overlay != nil && m.overlay.kind == overlayFile {
			return m.chooseFile(h.item)
		}
		if m.overlay != nil && m.overlay.kind == overlayPinned {
			if h.id != "" && h.id == m.pinRowID(h.item) {
				return m.activatePinned(h.item)
			}
			return nil
		}
		if m.overlay != nil && m.overlay.kind == overlayFilter {
			m.overlay.index = h.item
			m.toggleFilterChoice()
			return nil
		}
		if m.overlay != nil && m.overlay.kind == overlayManage {
			m.overlay.index, m.overlay.manage.focus = h.item, -1
			return m.overlayActivate(-1)
		}
		if m.overlay != nil && (m.overlay.kind == overlaySettings && m.overlay.nick == nil) {
			m.overlay.index = h.item
			return m.overlayActivate(-1)
		}
	case hitOverlayClose:
		return m.closeOverlay()
	case hitOverlayButton:
		return m.overlayActivate(h.item)
	}
	return nil
}

// activate runs a clicked target inside message text or a header.
func (m *Model) activate(act action) tea.Cmd {
	switch act.Kind {
	case markdownview.IntentToggleTableRow:
		return m.toggleTableRow(act)
	case markdownview.IntentLocalFile:
		return m.openFileLink(act)
	case markdownview.IntentRun:
		return nil // run with its card's identity (runChipIn), never from here
	case actLink:
		return m.openLink(act.Value)
	case actAuthor:
		return m.requestAttach(act.Extra, act.Value)
	case actReply, actRef:
		return m.showMessage(act.Value)
	case actPreview, actSave:
		k, err := strconv.Atoi(act.Extra)
		if err != nil {
			return nil
		}
		for i := range m.messages {
			if m.messages[i].ID == act.Value {
				if act.Kind == actSave {
					return m.saveChip(&m.messages[i], k)
				}
				return m.togglePreview(&m.messages[i], k)
			}
		}
		return nil
	case actChannel:
		return m.activateChannel(act)
	case actMention:
		m.mentionCard(act.Value)
	case actFilter:
		m.setFilter("", "")
	case actCopyCode:
		return m.copyCode(act.Value)
	case actChoice:
		return m.activateChoice(act)
	case actPin:
		if i := m.indexOfID(act.Value); i >= 0 {
			return m.pinClick(&m.messages[i])
		}
	}
	return nil
}

// showMessage goes to message id in its channel and highlights it: where
// the chat holds it (the shown list, the live list behind a window, then the
// other open channels), else through the server's history. The view it left
// becomes the place Esc returns to.
func (m *Model) showMessage(id string) tea.Cmd {
	origin := m.snapshot()
	origin.via, m.pendingVia = m.pendingVia, nil
	if m.selectHeld(id) {
		m.sel = nil
		m.clearReference()
		m.pushBack(origin)
		return nil
	}
	// A message loaded in another open channel: select that channel the
	// way a person does (joined: at once; otherwise through the ordinary
	// typed join path, showing the message once the join switches to it).
	if name, ok := m.channelHolding(id); ok {
		m.sel = nil
		m.clearReference()
		cmd := m.selectChannel(name)
		switch {
		case m.name == name:
			if m.selectHeld(id) {
				m.pushBack(origin)
			}
		case m.joinSwitch.id != "" && strings.EqualFold(m.joinSwitch.channel, name):
			// The message is shown only by that join's own switch: a refused,
			// uncertain, superseded or reset join, or a move elsewhere before
			// it confirms, drops it with the join intent.
			m.joinSwitch.ref, m.joinSwitch.back = id, &origin
		}
		return cmd
	}
	return m.lookupReference(id, origin.via)
}

// selectHeld selects message id in the visible channel: in the list shown,
// or in the live list behind a window, which then ends.
func (m *Model) selectHeld(id string) bool {
	if m.selectLoaded(id) {
		return true
	}
	if m.win == nil || !slices.ContainsFunc(m.win.live.messages, func(msg Message) bool { return msg.ID == id }) {
		return false
	}
	m.endWindow()
	return m.selectLoaded(id)
}

// selectLoaded selects message id when it is loaded in the visible channel.
func (m *Model) selectLoaded(id string) bool {
	for i := range m.messages {
		if m.messages[i].ID == id {
			if m.filter != nil && !m.shown(m.bindings())[i] {
				m.setFilter("", "")
			}
			m.selected, m.picked, m.focus, m.actionIndex = i, true, focusMessages, 0
			m.choiceFocus = action{}
			m.actionID = ""
			m.follow = false
			m.anchor = &viewAnchor{key: messageKey(m.messages[i]), line: lineTop}
			m.clearInfo()
			m.touch()
			return true
		}
	}
	return false
}

// channelHolding names another open channel where message id is loaded, in
// either of its lists. Only channels this client already shows can hold
// one, so nothing beyond existing membership and history becomes readable.
func (m *Model) channelHolding(id string) (string, bool) {
	for _, name := range m.order {
		if v := m.views[name]; v != nil && v != m.cur && v.holds(id) {
			return name, true
		}
	}
	return "", false
}

// mentionCard opens the card of the participant a mention names: the
// account its token binds (a saved nick, name or known alias, see
// nameBindings), else a connected session with exactly that nick. A token
// that names more than one account opens nothing. A mention in text never
// attaches directly.
func (m *Model) mentionCard(nick string) {
	account, state := m.bindings().resolve(nick)
	switch state {
	case nameConflict:
		m.say(levelNotice, "@"+plain(nick)+" names more than one participant; open a card from the participants panel")
		return
	case nameUnique:
		for _, mem := range m.members {
			if mem.Account == account {
				m.openCard(mem.Nick, account)
				return
			}
		}
		if _, trusted := m.opts.Identities[account]; trusted {
			m.openCard(nick, account) // not connected to this channel
			return
		}
	}
	for _, mem := range m.members {
		if strings.EqualFold(mem.Nick, nick) {
			m.openCard(mem.Nick, mem.Account)
			return
		}
	}
	m.say(levelNotice, "@"+plain(nick)+" is not connected")
}

// placeCursor moves the composer cursor to the clicked cell. The blank
// rows around the draft only focus the composer.
func (m *Model) placeCursor(x, y int) {
	l := m.layout
	n := l.firstDraftRow + y - l.inputTop
	if y < l.inputTop || y >= l.inputTop+l.inputRows || n < 0 || n >= len(l.draftRows) {
		return
	}
	e := &m.editor
	e.cursor = l.draftRows[n].stopAt(x - composerIndent)
	e.column = nil
}
