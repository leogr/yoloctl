package chatui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

type overlayKind int

const (
	overlayHelp overlayKind = iota + 1
	overlaySettings
	overlayCard
	overlayConfirm
	overlayFilter
	overlayTakeOver
	overlayPinned
	overlayManage
	overlayFile
)

// overlayState is the one modal panel drawn over the transcript. While it
// is open, keys and clicks reach only the panel; the room keeps updating.
type overlayState struct {
	kind   overlayKind
	scroll int
	index  int
	// Channels follows the selected row while navigating with the keyboard.
	followSelection bool
	// settings: the nickname field while editing it, and its feedback
	nick    *editor
	saving  bool
	problem string
	// card and confirm
	who    who
	member *Member
	target AttachTarget
	// filter: the picker's rows, fixed while it is open, and the selection
	// Enter applies
	choices      []filterChoice
	staged       []filterPick
	stagedThread bool
	// manage: the Manage channels dialog (manage_view.go)
	manage             *manageState
	files              *fileOpenedMsg
	fileSelectionDrawn int // selected file marked in the last frame, or -1
}

func (m *Model) openOverlay(o overlayState) {
	if m.overlay != nil && m.overlay.kind == overlayPinned && o.kind != overlayPinned {
		m.pins.list = nil
	}
	if m.reference != nil {
		m.clearReference()
	}
	m.overlay = &o
	m.suggest = nil
}

func (m *Model) openHelp() { m.openOverlay(overlayState{kind: overlayHelp}) }

func (m *Model) openSettings() { m.openOverlay(overlayState{kind: overlaySettings}) }

// openCard shows who a participant is and what can be done with them.
func (m *Model) openCard(nick, account string) {
	o := overlayState{kind: overlayCard, who: m.identify(nick, account)}
	for i := range m.members {
		if m.members[i].Account == account && account != "" || account == "" && m.members[i].Nick == nick {
			mem := m.members[i]
			o.member = &mem
			break
		}
	}
	m.openOverlay(o)
}

// refreshParticipantLabels updates open surfaces after the trusted identity
// map changes, keeping the card on the same account and live connection.
func (m *Model) refreshParticipantLabels() {
	if o := m.overlay; o != nil && o.kind == overlayCard {
		o.who = m.identify(o.who.nick, o.who.account)
	}
	if m.suggest != nil {
		m.refreshOpenSuggest()
	}
}

// helpSections is the reference shown by /help. Each entry names
// its keys and what they act on, including the cases where they cannot.
var helpSections = []struct {
	title string
	rows  [][2]string
}{
	{"Sending", [][2]string{
		{"/away [reason] · /back", "Set or clear your connection’s away state after server confirmation; sending never marks you back."},
		{"Enter", "Send the draft. It shows “sending” until the room echoes it back; nothing is ever resent automatically."},
		{"Alt+Enter  Shift+Enter  Ctrl+J", "Insert a new line"},
		{"@name", "Notify someone. Agents wake only for an explicit @name or @all; a plain name notifies nobody."},
		{"Tab  ↑↓  Enter", "Pick from the suggestions that open while you type @ or a leading /"},
		{"Esc", "Close suggestions or clear a highlight, then jump to the latest messages, then cancel a reply or the selection. The draft stays."},
	}},
	{"Editing", [][2]string{
		{"Ctrl+K  Ctrl+U  Ctrl+W", "Cut to the end of the line, to its start, or the previous word"},
		{"Ctrl+Z  Ctrl+Shift+Z", "Undo and redo, including a cut"},
		{"Ctrl+A  Ctrl+E  Home  End", "Start and end of the line"},
		{"Alt+P  click [Pasted #n]", "A long paste shows as one chip but sends in full; this shows its text. Backspace removes it whole."},
		{"Ctrl+V", "Paste a PNG from the host clipboard (seams.clipboard) as [Image #n] at the cursor. Enter sends text and images in draft order, each after the previous one is confirmed; Backspace removes an image whole."},
	}},
	{"Reading", [][2]string{
		{"Reopen · Shift+Tab, r/Enter", "When disconnected, click Reopen or focus it with Shift+Tab, then r/Enter. Tab/Esc returns to the draft. Nothing is resent."},
		{"PgUp  PgDn  Ctrl+↑/↓  wheel", "Scroll through retained history. At a window edge, the next page loads in that direction."},
		{"Alt+End  Esc  click ↓", "Jump to the latest messages, keeping the draft, reply and selection. Scrolled back, the view stays put as messages arrive."},
		{"Esc  Ctrl+[  click ‹  mouse back", "After a jump to a message, go back to where you were (‹ back to where you were on the message, ‹ before Jump to latest). On a Mac, Ctrl keys need no Option setting."},
		{"click ›  mouse forward", "After going back, go to the message you left again (› again after the link you clicked)."},
		{"Ctrl+S", "Show messages as rendered Markdown or as their source"},
		{"For me  Alt+M", "Show only the loaded messages you sent or that @mention you, and loaded replies to those: For me beside the channel name on the composer divider, or Alt+M; again shows everything."},
		{"Alt+F  /filter", "Choose one or more people: a message shows when any of them sent it or is @mentioned in it, or when it replies to a loaded message shown. In the picker Space checks, Enter applies, Esc cancels. A card's Filter messages chooses its participant. Each channel keeps its own; ✕ or All messages shows everything again. Page Up still loads the page before the oldest message."},
		{"Thread  /thread", "Show only the selected message's thread: the first loaded message of its reply chain and every loaded reply under it, all branches, whichever of them you select. It replaces For me or people, and they replace it. If the thread starts above the loaded messages, Page Up loads older ones; nothing loads by itself."},
	}},
	{"Messages", [][2]string{
		{"Alt+↑  Alt+↓  click", "Select a message. Its actions stay at the bottom, naming it, until you send, press Esc or select another; clicking them works while typing."},
		{"← →  Enter  Esc", "With a message selected: choose an action, run it, or return to typing. Typing returns too. Enter starts on Reply, or on Quote while a highlight lies in the selected message."},
		{"Ctrl+R", "Reply to the selected message"},
		{"Alt+Q  ❝ Quote", "Quote the highlighted part of one message in the draft at the cursor, as > lines of its original Markdown, and reply to that message. Uses no clipboard. Ctrl+Z removes the quote; a highlight that cuts formatting the view adds is refused (source view, Ctrl+S, quotes any part). Table Quote keeps selected cell text, separates cells with TAB and rows with newlines; use source view for original Markdown."},
		{"Alt+Y  Ctrl+Shift+C", "Copy the selected message's original text"},
		{"Alt+C", "Copy its first fenced code block"},
		{"Alt+D", "Pan a visible Mermaid card · S switches Text/Source · Esc exits"},
		{"Ctrl+O  click a link", "Open a web link with the host browser policy (seams.browser)"},
		{"Copy reference  m:…", "Copies the selected message's shared reference. Click a reference to go to its message in its channel, highlighted, also when it is older than the messages shown; Esc goes back to where you clicked. msgid: and the full ID work the same. Loaded targets show as ↗ author: text… or ↗ #channel · author: text…. Copy and Quote keep the reference."},
	}},
	{"Selecting text", [][2]string{
		{"Drag", "Select message text; it also selects the message where it starts, so Enter quotes it. Releasing copies it. Names, times, gutters and the participants panel are never copied. Wrapped lines rejoin and messages are separated by a blank line."},
		{"", "Copy uses what is displayed: rendered Markdown, tabs as spaces. Use Alt+Y for the exact original, or Ctrl+S to select source."},
		{"Alt+Q  ❝ Quote", "Quote the highlight in the draft and reply to its message (see Messages); with that message selected, Enter quotes too"},
		{"Esc", "Clear the highlight"},
	}},
	{"Channels", [][2]string{
		{"Ctrl+G  click the channel", "Choose a channel; if not joined, join before showing it when permitted. Each keeps its draft, reply, reading position, selection and unread count"},
		{"Alt+1…9  Alt+← →", "Switch by position, or to the previous/next channel (unread first)"},
		{"/join NAME  /part [NAME]", "Follow or leave a channel; leaving keeps its draft and history but disables sending until you deliberately select or join it again"},
		{"/topic  /topic set TEXT  /topic clear", "Show or change this channel's topic, as the room allows"},
		{"#name", "Suggests channel names as you type; inserting one only adds text"},
	}},
	{"Participants", [][2]string{
		{"Ctrl+P", "Show or hide the panel; on narrow screens it opens over the messages"},
		{"click CHANNELS · PARTICIPANTS", "Collapse that list to its heading, or expand it again (also in /settings)"},
		{"wheel  Alt+PgUp  Alt+PgDn", "Scroll the participants when their cards do not fit: the wheel over the panel moves one card, the keys a page (Shift+PgUp and Shift+PgDn too, where the terminal passes them)"},
		{"Click a box", "Attach that box's session, after its membership and declaration are checked again"},
		{"Right-click a name", "Details. Only boxes can be attached; direct messages are not supported."},
		{"@  +", "Channel operator · voiced"},
		{"Opus 5.5 (max)", "Model and effort the agent reported for its running session. A value that is unknown, or whose last read failed or is over two minutes old, is left out; details show the context window and when it was read."},
	}},
	{"Commands", [][2]string{
		{"/help  /settings", "This reference · nickname, panels and host policies"},
		{"/nick NAME", "Change your nickname; the view saves it, then reconnects"},
		{"/participants  /source  /quit", "Toggle the panel · toggle source view · leave"},
		{"/filter [me | all | NAME …]", "Choose whose messages and mentions to show, or show only yours, everyone's, or those of the participants named"},
		{"/thread", "Show only the thread of the selected message, or of the latest shown one"},
		{yourCallCommand, "Open " + yourCallTitle + ": questions that mention you, and boxes waiting for you; also in Ctrl+G"},
		{"", "Only these exact commands are intercepted; other text starting with / is sent as typed."},
	}},
	{"Leaving", [][2]string{
		{"Ctrl+C  Ctrl+C", "Quit. The first press warns, so an unsent draft is not lost by accident."},
	}},
}

// settingRow is one Settings line. Only real options appear: read-only
// rows explain where a host policy is changed instead of faking a control.
type settingRow struct {
	id, label, value, hint string
	editable               bool
}

func (m *Model) settingRows() []settingRow {
	onOff := func(v bool, on, off string) string {
		if v {
			return on
		}
		return off
	}
	policy := func(v string) string {
		if v == "" {
			return "unknown"
		}
		return v
	}
	account := m.opts.Account
	if account == "" {
		account = "unknown"
	}
	nick := m.savedNick()
	switch {
	case nick == "":
		nick = "—"
	case !strings.EqualFold(nick, m.opts.Nick) && m.opts.Nick != "":
		nick += " · this view: @" + oneLine(m.opts.Nick)
	}
	return []settingRow{
		{"nick", "Nickname", nick, "Enter to change. Saving reconnects this view; your draft and reply stay.", m.opts.SaveNick != nil},
		{"account", "Signed in as", account, "Authenticated room account. A nickname never changes it.", false},
		{"panel", "Participants panel", onOff(m.rosterOpen, "shown", "hidden"), "Enter toggles (also Ctrl+P)", true},
		{"channels", "Channels list", onOff(m.channelsCollapsed, "collapsed", "expanded"), "Enter toggles (also a click on its heading)", true},
		{"participants", "Participants list", onOff(m.participantsCollapsed, "collapsed", "expanded"), "Enter toggles (also a click on its heading)", true},
		{"view", "Message view", onOff(m.source, "source", "Markdown"), "Enter toggles (also Ctrl+S)", true},
		{"copy", "Copy on select", onOff(m.copyOnSelect, "on", "off"), "Releasing a drag copies the selection", true},
		{"clipboard", "Host clipboard", policy(m.opts.Clipboard), "seams.clipboard in ~/.config/yoloctl/tui.yaml", false},
		{"browser", "Open links", policy(m.opts.Browser), "seams.browser (on · ask · off) in ~/.config/yoloctl/tui.yaml", false},
		{"layout", "Layout restore", policy(m.opts.LayoutRestore), "layout_restore in ~/.config/yoloctl/tui.yaml: autosave_closed (closed panes, Reopen all) · save_on_switch_or_quit · reopen_all (can start a stopped box or its agent)", false},
		{"terminal-peek", "Waiting terminals", terminalPeekLabel(m.opts.TerminalPeek), "chat.terminal_peek (live · readonly) in ~/.config/yoloctl/tui.yaml", false},
		{"availability", "Availability", m.availabilityDetail(), "/away [reason] or /back. Connection-wide; typing does not change it.", false},
	}
}

func (m *Model) overlayKey(k tea.KeyPressMsg) tea.Cmd {
	o := m.overlay
	if o.kind == overlayFile && m.pasting {
		return nil
	}
	key := strings.ToLower(k.Keystroke())
	if o.kind == overlaySettings && o.nick != nil {
		return m.nickKey(k, key)
	}
	if o.kind == overlayManage {
		return m.manageKey(k, key)
	}
	if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && key != "space" {
		return nil // text never acts inside a panel
	}
	if o.kind == overlayFilter {
		switch key {
		case "alt+f":
			if !k.IsRepeat {
				m.overlay = nil
			}
			return nil
		case "space":
			m.toggleFilterChoice()
			return nil
		}
	}
	if o.kind == overlayPinned && key == "ctrl+g" {
		// Pinned is beside the panel: Ctrl+G leaves it for the panel.
		m.closeOverlay()
		m.focusPanel()
		return nil
	}
	if o.kind == overlayFile && (key == "pgup" || key == "pgdown") {
		o.followSelection = false
		o.fileSelectionDrawn = -1
		m.drag = dragState{}
	}
	switch key {
	case "esc", "ctrl+c":
		return m.closeOverlay()
	case "up":
		switch o.kind {
		case overlayFile:
			o.followSelection = true
			o.index = linkview.MoveChoice(o.index, -1, len(o.files.search.Matches))
		case overlaySettings, overlayFilter, overlayPinned:
			o.index = max(o.index-1, 0)
		default:
			o.scroll = max(o.scroll-1, 0)
		}
	case "down":
		switch o.kind {
		case overlaySettings:
			o.index = min(o.index+1, len(m.settingRows())-1)
		case overlayPinned:
			o.index = min(o.index+1, max(m.pinRows()-1, 0))
		case overlayFilter:
			o.index = min(o.index+1, len(o.choices)-1)
		case overlayFile:
			o.followSelection = true
			o.index = linkview.MoveChoice(o.index, 1, len(o.files.search.Matches))
		default:
			o.scroll++
		}
	case "pgup":
		if o.kind == overlayPinned {
			o.index = max(o.index-max(m.layout.bodyHeight-4, 1), 0)
			break
		}
		o.scroll = max(o.scroll-max(m.layout.bodyHeight-2, 1), 0)
	case "pgdown":
		switch o.kind {
		case overlayPinned:
			o.index = min(o.index+max(m.layout.bodyHeight-4, 1), max(m.pinRows()-1, 0))
		default:
			o.scroll += max(m.layout.bodyHeight-2, 1)
		}
	case "enter", "space":
		if o.kind == overlayFile {
			if key == "enter" && !k.IsRepeat && o.fileSelectionDrawn == o.index {
				m.enterHeld = true
				return m.chooseFile(o.index)
			}
			return nil
		}
		if o.kind == overlayPinned {
			if k.IsRepeat {
				return nil
			}
			if key == "enter" {
				m.enterHeld = true
			}
		}
		return m.overlayActivate(-1)
	}
	return nil
}

// overlayActivate runs the overlay's primary action, or the numbered button.
func (m *Model) closeOverlay() tea.Cmd {
	o := m.overlay
	if o == nil {
		return nil
	}
	if o.kind == overlayTakeOver {
		return m.overlayActivate(1)
	}
	if o.kind == overlayManage && o.manage.run != nil && o.manage.run.busy {
		return nil // a running step finishes and reports before the dialog closes
	}
	m.overlay = nil
	if o.kind == overlayPinned {
		m.pins.list = nil
	}
	return nil
}

func (m *Model) overlayActivate(button int) tea.Cmd {
	o := m.overlay
	switch o.kind {
	case overlayHelp:
		m.overlay = nil
	case overlaySettings:
		return m.activateSetting(m.settingRows()[o.index].id)
	case overlayPinned:
		return m.activatePinned(o.index)
	case overlayManage:
		return m.manageActivate(button)
	case overlayFilter:
		m.overlay = nil
		m.applyFilterChoices(o)
	case overlayCard:
		actions := m.cardActions()
		if button < 0 {
			button = 0
		}
		if button < len(actions) {
			return m.cardAction(actions[button])
		}
	case overlayTakeOver:
		m.overlay = nil
		if button == 1 {
			// Cancel: this view does not join, and the other session stays.
			return tea.Quit
		}
		m.reconnecting = true
		m.say(levelWait, "Taking over @"+oneLine(m.opts.Nick)+"…")
		return m.opts.TakeOver()
	case overlayConfirm:
		if button == 1 {
			m.overlay = nil
			return nil
		}
		target := o.target
		m.overlay = nil
		if m.opts.Attach == nil {
			m.say(levelWarn, "Attaching is unavailable in this view")
			return nil
		}
		m.say(levelWait, "Starting and attaching "+target.Box+"…")
		return m.opts.Attach(target)
	}
	return nil
}

func (m *Model) activateSetting(id string) tea.Cmd {
	switch id {
	case "nick":
		if m.opts.SaveNick == nil {
			m.overlay.problem = "Nickname changes are unavailable in this view"
			return nil
		}
		m.overlay.nick = &editor{limit: 24}
		_ = m.overlay.nick.replace(0, 0, m.savedNick())
		m.overlay.problem = ""
	case "panel":
		m.toggleParticipants()
	case "channels", "participants":
		m.toggleList(id)
	case "view":
		m.toggleSource()
	case "copy":
		m.copyOnSelect = !m.copyOnSelect
	}
	return nil
}

// nickKey edits the nickname field; Enter saves and then reconnects.
func (m *Model) nickKey(k tea.KeyPressMsg, key string) tea.Cmd {
	o := m.overlay
	e := o.nick
	if o.saving {
		return nil
	}
	if k.Text != "" && (k.Code == 0 || k.Code == tea.KeyExtended || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta|tea.ModHyper) == 0) {
		if err := e.insert(k.Text); err != nil {
			o.problem = "A nickname has at most 24 characters"
		}
		return nil
	}
	switch key {
	case "esc":
		o.nick, o.problem = nil, ""
	case "enter":
		return m.saveNick(e.text)
	case "backspace", "ctrl+h":
		_ = e.replace(e.previous(), e.cursor, "")
	case "delete", "ctrl+d":
		_ = e.replace(e.cursor, e.next(), "")
	case "left":
		e.cursor = e.previous()
	case "right":
		e.cursor = e.next()
	case "home", "ctrl+a":
		e.cursor = 0
	case "end", "ctrl+e":
		e.cursor = len(e.text)
	case "ctrl+u":
		_ = e.replace(0, e.cursor, "")
	}
	return nil
}

// validNick mirrors the room's nickname grammar so mistakes are explained
// before saving: 1–24 ASCII letters, digits, _ or -, starting with a letter
// or _. The host remains authoritative, including for collisions.
func validNick(nick string) bool {
	if len(nick) == 0 || len(nick) > 24 {
		return false
	}
	for i := 0; i < len(nick); i++ {
		c := nick[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
		if !letter && (i == 0 || (c < '0' || c > '9') && c != '-') {
			return false
		}
	}
	return true
}

const nickRule = "1–24 ASCII letters, digits, _ or -, starting with a letter or _"

// savedNick is the local human's saved room nickname from the trusted
// identity map, never derived from the live alias this view connects as;
// without one it is the live nickname.
func (m *Model) savedNick() string {
	if id, ok := m.opts.Identities[m.opts.Account]; ok && m.opts.Account != "" && id.Nick != "" {
		return id.Nick
	}
	return m.opts.Nick
}

// saveNick starts Save and reconnect. It refuses while a send is unresolved,
// because reconnecting must never hide or replay its outcome.
func (m *Model) saveNick(nick string) tea.Cmd {
	problem := ""
	switch {
	case !validNick(nick):
		problem = "Use " + nickRule
	case nick == m.savedNick():
		problem = "That is already your nickname"
	case m.inflight != "":
		problem = "A send is unresolved; wait for its outcome before reconnecting"
	case m.opts.SaveNick == nil:
		problem = "Nickname changes are unavailable in this view"
	}
	if problem != "" {
		if m.overlay != nil && m.overlay.kind == overlaySettings {
			m.overlay.problem = problem
		} else {
			m.say(levelWarn, problem)
		}
		return nil
	}
	if m.overlay != nil && m.overlay.kind == overlaySettings {
		m.overlay.saving, m.overlay.problem = true, ""
	}
	m.say(levelWait, "Saving nickname "+nick+"…")
	return m.opts.SaveNick(nick)
}

type cardAction string

func (m *Model) cardActions() []cardAction {
	o := m.overlay
	var out []cardAction
	if o.who.trusted && o.who.box && !o.who.human {
		out = append(out, "attach")
	}
	if o.member != nil {
		out = append(out, "mention")
	}
	if o.who.account != "" {
		out = append(out, "filter")
	}
	return append(out, "close")
}

func (m *Model) cardAction(a cardAction) tea.Cmd {
	o := m.overlay
	m.overlay = nil
	switch a {
	case "attach":
		return m.requestAttach(o.who.nick, o.who.account)
	case "mention":
		m.focus = focusComposer
		m.edit(m.editor.insert("@" + m.mentionToken(o.member.Nick, o.member.Account) + " "))
	case "filter":
		m.setFilter(o.who.account, o.who.nick)
	}
	return nil
}

// panelBox lays a framed panel of the given inner rows over the body
// region, centered, and records the button targets.
func (m *Model) overlayLines(base []string, width int) []string {
	o := m.overlay
	l := m.layout
	t := m.theme
	if o.kind == overlayPinned {
		return m.pinnedArea(base, width)
	}
	rowTop, frameRows := 2, 4
	if o.kind == overlayFile {
		o.fileSelectionDrawn = -1
		rowTop, frameRows = 1, 2 // leave the body to the paths
		if l.bodyHeight <= frameRows {
			out := slicesClone(base)
			m.paintOverlayRow(out, 0, len(out)-1, fit(m.widthMethod, "Resize to choose", width), width)
			return out
		}
	}
	// The panel's own hit goes beneath its rows and buttons: hitAt prefers
	// the latest hit, so appending it last would swallow every click on them.
	under := len(m.hits)
	inner := min(width-4, 84)
	var title string
	var rows []string
	var buttons []string
	var hint string
	marked := map[int]overlayFormatRow{}
	// rowItems maps a row to the clickable item it shows: the channel or
	// setting index, or -1 for wrapped hints and notes.
	var rowItems []int
	switch o.kind {
	case overlayHelp:
		title = "Help"
		rows = m.helpRows(inner)
		hint = "↑↓ PgUp PgDn scroll"
	case overlaySettings:
		title = "Settings"
		rows, rowItems = m.settingsView(inner)
		hint = "↑↓ choose · Enter change"
		if o.nick != nil {
			hint = "Enter saves and reconnects"
		}
	case overlayCard:
		title = o.who.name
		rows = m.cardRows(inner, marked)
		for _, a := range m.cardActions() {
			switch a {
			case "attach":
				buttons = append(buttons, "Attach session")
			case "mention":
				buttons = append(buttons, "Mention @"+m.mentionToken(o.member.Nick, o.member.Account))
			case "filter":
				buttons = append(buttons, "Filter messages")
			case "close":
				buttons = append(buttons, "Close")
			}
		}
		hint = "Enter runs the first"
	case overlayFilter:
		title = "Filter messages in " + m.name
		rows = m.filterPickerRows(inner)
		for i := range rows {
			item := -1
			if i < len(o.choices) {
				item = i
			}
			rowItems = append(rowItems, item)
		}
		hint = "↑↓ move · Space select · Enter apply"
	case overlayPinned:
		title = m.pinnedHeading()
		rows, rowItems = m.pinnedRows(inner, marked)
		hint = "Enter · Open message"
		switch id := m.pinRowID(o.index); {
		case strings.HasPrefix(id, "more:"):
			hint = "Enter · More pins"
		case strings.HasPrefix(id, "retry:"):
			hint = "Enter · Retry pins"
		}
	case overlayTakeOver:
		title = "@" + m.opts.Nick + " is in use"
		rows = wrapText(m.widthMethod, "Another chat session of your account is connected as @"+m.opts.Nick+". Take over disconnects that session; anything it was still sending becomes uncertain. Cancel closes this view.", inner, spaceview.Style{FG: t.Text})
		buttons = []string{"Take over", "Cancel"}
		hint = "Enter takes over"
	case overlayManage:
		title, rows, rowItems, buttons, hint = m.manageView(inner)
	case overlayFile:
		title, hint = "Choose a file", "↑↓ choose · Enter open"
		pathRows, items := linkview.ChoiceRows(o.files.search.Matches, func(path string) [][]run {
			return flowParts(m.widthMethod, m.markedRuns(deco(path, spaceview.Style{FG: t.Label}), true), max(inner-2, 1), false)
		})
		for _, parts := range pathRows {
			marked[len(rows)] = overlayFormatRow{start: 2, runs: parts}
			rows = append(rows, paint(m.widthMethod, parts, runsWidth(m.widthMethod, parts), 0, nil, spaceview.Style{}))
		}
		rowItems = items
	case overlayConfirm:
		title = "Start and attach " + o.target.Box + "?"
		id := o.target.BoxID
		if len(id) > 12 {
			id = id[:12] + "…"
		}
		rows = wrapText(m.widthMethod, "Box "+o.target.Box+" (declaration "+id+") is not running. Attaching starts it and opens its session in a new tab.", inner, spaceview.Style{FG: t.Text})
		buttons = []string{"Start and attach", "Cancel"}
		hint = "Enter starts"
	}
	// Manage's buttons wrap onto more rows rather than drop off the end:
	// every action stays visible and clickable at any width.
	buttonLines := buttonRows(m.widthMethod, buttons, inner, o.kind == overlayManage)
	height := min(len(rows)+frameRows, l.bodyHeight)
	if len(buttons) > 0 {
		height = min(len(rows)+5+len(buttonLines), l.bodyHeight)
	}
	visible := height - frameRows
	if len(buttons) > 0 {
		visible = height - 5 - len(buttonLines)
	}
	visible = max(visible, 0)
	if (o.kind == overlayPinned || o.kind == overlayFile && o.followSelection) && visible > 0 {
		if pos := slices.Index(rowItems, o.index); pos >= 0 {
			o.scroll = max(min(o.scroll, pos), pos-visible+1)
		}
	} else if o.followSelection && o.kind != overlayManage && visible > 0 {
		o.scroll = min(o.scroll, o.index)
		o.scroll = max(o.scroll, o.index-visible+1)
	}
	if o.kind == overlayManage && o.manage.page != manageConfirm && visible > 0 {
		// The list follows its selected row (rows include notes and wrapped
		// details) after the keyboard moved it or a page opened; the wheel
		// moves the view alone.
		if ms := o.manage; ms.drawn != ms.page || ms.drawnDepth != len(ms.back) {
			ms.drawn, ms.drawnDepth, o.followSelection = ms.page, len(ms.back), true
		}
		if pos := slices.Index(rowItems, o.index); pos >= 0 && o.followSelection {
			last := pos
			for last+1 < len(rowItems) && rowItems[last+1] == o.index {
				last++
			}
			o.scroll = max(o.scroll, last-visible+1)
			o.scroll = min(o.scroll, pos)
		}
	}
	o.scroll = min(o.scroll, max(len(rows)-visible, 0))
	boxW := inner + 4
	x := max((width-boxW)/2, 0)
	y := l.bodyTop + max((l.bodyHeight-height)/2, 0)
	bg := spaceview.Style{BG: t.Popup}
	dialog := spaceview.DialogFrame{Theme: t, Method: m.widthMethod, Width: boxW}
	box := []string{dialog.Header(oneLine(title))}
	if col := spaceview.DialogCloseColumn(boxW); col >= 0 {
		m.hits = append(m.hits, hit{x0: x + col, x1: x + col + 1, y: y, area: hitOverlayClose})
	}
	line := dialog.Row
	if rowTop == 2 {
		box = append(box, line(""))
	}
	for i := range visible {
		s := ""
		if n := o.scroll + i; n < len(rows) {
			s = rows[n]
			if o.kind == overlayFile {
				prefix := "  "
				if rowItems[n] == o.index && (i == 0 || rowItems[n-1] != o.index) {
					prefix = spaceview.StyleText("▸ ", spaceview.Style{FG: t.Brand, Bold: true})
					o.fileSelectionDrawn = o.index
				}
				s = prefix + s
			}
			s = truncate(m.widthMethod, s, inner, "")
			if n < len(rowItems) && rowItems[n] >= 0 && m.hovered(hitOverlayRow, rowItems[n], "") {
				s = hoverLine(s)
			}
		}
		box = append(box, line(s))
	}
	if len(buttons) > 0 {
		box = append(box, line(""))
		for _, indices := range buttonLines {
			var b strings.Builder
			bx := x + 2
			for _, i := range indices {
				label := buttons[i]
				chip := " " + label + " "
				gap := 0
				if b.Len() > 0 {
					gap = 2
				}
				// Put separation before the next button, so no trailing gap can
				// overflow a row whose last button fills the available columns.
				b.WriteString(spaceview.StyleText(strings.Repeat(" ", gap), bg))
				bx += gap
				m.hits = append(m.hits, hit{x0: bx, x1: bx + m.widthMethod.StringWidth(chip), y: y + len(box), area: hitOverlayButton, item: i})
				primary := i == 0
				if o.kind == overlayManage {
					primary = i == o.manage.focus
				}
				b.WriteString(spaceview.DialogButton(t, label, spaceview.ButtonAppearance{Primary: primary, Hovered: m.hovered(hitOverlayButton, i, "")}))
				bx += m.widthMethod.StringWidth(chip)
			}
			box = append(box, line(b.String()))
		}
	}
	for n, item := range rowItems {
		if row := rowTop + n - o.scroll; item >= 0 && row >= rowTop && row < rowTop+visible {
			var id string
			if o.kind == overlayPinned {
				id = m.pinRowID(item)
			}
			m.hits = append(m.hits, hit{x0: x, x1: x + boxW, y: y + row, area: hitOverlayRow, item: item, id: id})
		}
	}
	for i := range visible {
		if r, ok := marked[o.scroll+i]; ok {
			m.trackFormatMarks(r.runs, x+2+r.start, y+rowTop+i, max(inner-r.start, 0))
		}
	}
	if code := m.hoveredFormat(); code != 0 {
		hint = markdownview.FormatMark + " " + formatHintText(code)
	}
	box = append(box, dialog.Footer(hint))
	m.hits = slices.Insert(m.hits, under, hit{x0: x, x1: x + boxW, y: y, y1: y + len(box), area: hitOverlay})
	out := slicesClone(base)
	for i, s := range box {
		if r := y + i; r >= 0 && r < len(out) {
			m.paintOverlayRow(out, x, r, s, width)
		}
	}
	return out
}

// pinnedArea draws Pinned in the message area, beside the panel: a heading
// with the count once the room listed every pin, the rows (Enter or a
// click opens one), and how to return. The area is the view's own click
// target, so a click there never reaches the messages under it.
func (m *Model) pinnedArea(base []string, width int) []string {
	o := m.overlay
	l := m.layout
	t := m.theme
	x0, w := l.transcriptX, l.transcriptWidth
	if w <= 0 || x0+w > width {
		x0, w = 0, width
	}
	height := l.bodyHeight
	if height <= 0 {
		return base
	}
	under := len(m.hits)
	marked := map[int]overlayFormatRow{}
	rows, rowItems := m.pinnedRows(max(w-2, 1), marked)
	heading := m.pinnedHeading()
	hint := "Enter opens the message · Esc back to " + m.name
	switch id := m.pinRowID(o.index); {
	case strings.HasPrefix(id, "more:"):
		hint = "Enter loads more pins · Esc back to " + m.name
	case strings.HasPrefix(id, "retry:"):
		hint = "Enter retries the pin page · Esc back to " + m.name
	}
	if code := m.hoveredFormat(); code != 0 {
		hint = markdownview.FormatMark + " " + formatHintText(code)
	}
	visible := max(height-3, 0) // the heading, a blank row and the hint
	if pos := slices.Index(rowItems, o.index); pos >= 0 && visible > 0 {
		o.scroll = max(min(o.scroll, pos), pos-visible+1)
	}
	o.scroll = max(min(o.scroll, max(len(rows)-visible, 0)), 0)
	out := slicesClone(base)
	// put draws one row of the area: a margin cell, then s cut and padded
	// to the area's width.
	put := func(y int, s string) {
		if y < 0 || y >= len(out) {
			return
		}
		s = truncate(m.widthMethod, s, max(w-1, 0), "")
		m.paintOverlayRow(out, x0, y, " "+s+strings.Repeat(" ", max(w-1-m.widthMethod.StringWidth(s), 0)), width)
	}
	y := l.bodyTop
	put(y, spaceview.StyleText(heading, spaceview.Style{FG: t.Dim, Bold: true}))
	for i := range visible {
		s := ""
		if n := o.scroll + i; n < len(rows) {
			s = rows[n]
			if n < len(rowItems) && rowItems[n] >= 0 && m.hovered(hitOverlayRow, rowItems[n], "") {
				s = hoverLine(s)
			}
			if n < len(rowItems) && rowItems[n] >= 0 {
				m.hits = append(m.hits, hit{x0: x0, x1: x0 + w, y: y + 1 + i, area: hitOverlayRow, item: rowItems[n], id: m.pinRowID(rowItems[n])})
			}
			if r, ok := marked[n]; ok {
				m.trackFormatMarks(r.runs, x0+1+r.start, y+1+i, max(w-1-r.start, 0))
			}
		}
		put(y+1+i, s)
	}
	put(y+1+visible, "")
	put(y+2+visible, spaceview.StyleText(hint, spaceview.Style{FG: t.Faint}))
	m.hits = slices.Insert(m.hits, under, hit{x0: x0, x1: x0 + w, y: l.bodyTop, y1: l.bodyTop + height, area: hitOverlay})
	return out
}

type overlayFormatRow struct {
	start int
	runs  []run
}

// overlayText keeps the mark's runs for hit testing after the panel's
// horizontal and vertical placement are known.
func (m *Model) overlayText(marked map[int]overlayFormatRow, n int, prefix string, value run, width int) string {
	runs := m.markedRuns(value, true)
	if width > 0 {
		runs = m.clipMarked(runs, width)
	}
	if marked != nil {
		marked[n] = overlayFormatRow{start: m.widthMethod.StringWidth(prefix), runs: runs}
	}
	return prefix + paint(m.widthMethod, runs, runsWidth(m.widthMethod, runs), 0, nil, spaceview.Style{})
}

func slicesClone(s []string) []string { return append([]string(nil), s...) }

// paintOverlayRow paints a layer and covers transcript actions in the same cells.
func (m *Model) paintOverlayRow(lines []string, x, y int, box string, width int) {
	m.coverTranscriptActions(y, x, x+m.widthMethod.StringWidth(box))
	lines[y] = overlayLine(m.widthMethod, lines[y], x, box, width)
}

// overlayLine draws box over base starting at cell x. A wide grapheme cut
// by either edge is replaced with spaces, so the row keeps its width.
func overlayLine(wm ansi.Method, base string, x int, box string, width int) string {
	left := truncate(wm, base, x, "")
	left += strings.Repeat(" ", max(x-wm.StringWidth(left), 0))
	end := x + wm.StringWidth(box)
	right := truncateLeft(wm, base, end)
	if pad := width - end - wm.StringWidth(right); pad > 0 {
		right = strings.Repeat(" ", pad) + right
	}
	return left + "\x1b[0m" + box + "\x1b[0m" + right
}

func wrapText(wm ansi.Method, text string, width int, st spaceview.Style) []string {
	var out []string
	for _, r := range wrapRanges(wm, text, width, true) {
		out = append(out, spaceview.StyleText(strings.TrimRight(text[r[0]:r[1]], " "), st))
	}
	return out
}

func (m *Model) helpRows(inner int) []string {
	t := m.theme
	keyW := min(32, inner*2/5)
	var rows []string
	for i, sec := range helpSections {
		if i > 0 {
			rows = append(rows, "")
		}
		rows = append(rows, spaceview.StyleText(sec.title, spaceview.Style{FG: t.Brand, Bold: true}))
		for _, r := range sec.rows {
			desc := wrapRanges(m.widthMethod, r[1], max(inner-keyW-2, 10), true)
			for j, d := range desc {
				k := ""
				if j == 0 {
					k = r[0]
				}
				keys := spaceview.StyleText(fitPlain(m.widthMethod, k, keyW), spaceview.Style{FG: t.Label, Bold: true})
				rows = append(rows, keys+"  "+spaceview.StyleText(strings.TrimRight(r[1][d[0]:d[1]], " "), spaceview.Style{FG: t.Text}))
			}
		}
	}
	return rows
}

func fitPlain(wm ansi.Method, s string, width int) string {
	s = truncate(wm, s, width, "…")
	return s + strings.Repeat(" ", max(width-wm.StringWidth(s), 0))
}

func (m *Model) settingsView(inner int) ([]string, []int) {
	t := m.theme
	o := m.overlay
	labelW := min(22, inner/3)
	var rows []string
	var items []int
	for i, s := range m.settingRows() {
		items = append(items, i)
		marker := "  "
		st := spaceview.Style{FG: t.Text}
		if i == o.index {
			marker = spaceview.StyleText("› ", spaceview.Style{FG: t.Brand, Bold: true})
			st.Bold = true
		}
		value := spaceview.StyleText(s.value, spaceview.Style{FG: t.Bright, Bold: true})
		if !s.editable {
			value = spaceview.StyleText(s.value, spaceview.Style{FG: t.Label})
		}
		if i == o.index && o.nick != nil {
			value = m.nickField()
		}
		rows = append(rows, marker+spaceview.StyleText(fitPlain(m.widthMethod, s.label, labelW), st)+"  "+value)
		if i == o.index {
			hint := s.hint
			hintStyle := spaceview.Style{FG: t.Dim}
			switch {
			case o.saving:
				hint, hintStyle = "Saving…", spaceview.Style{FG: t.Label}
			case o.problem != "":
				hint, hintStyle = o.problem, spaceview.Style{FG: t.Bad}
			case o.nick != nil:
				hint = nickRule
			}
			for _, w := range wrapText(m.widthMethod, hint, max(inner-labelW-4, 10), hintStyle) {
				rows = append(rows, strings.Repeat(" ", labelW+4)+w)
				items = append(items, -1)
			}
		}
	}
	return rows, items
}

func (m *Model) nickField() string {
	t := m.theme
	e := m.overlay.nick
	st := spaceview.Style{FG: t.Bright, BG: t.Raised, Bold: true}
	before, after := e.text[:e.cursor], e.text[e.cursor:]
	cursor := " "
	if after != "" {
		g, _ := ansi.FirstGraphemeCluster(after, m.widthMethod)
		cursor, after = g, after[len(g):]
	}
	return spaceview.StyleText(" "+before, st) + spaceview.StyleText(cursor, spaceview.Style{FG: t.Raised, BG: t.Bright}) + spaceview.StyleText(after+strings.Repeat(" ", max(25-m.widthMethod.StringWidth(e.text), 0)), st)
}

func (m *Model) cardRows(inner int, marked map[int]overlayFormatRow) []string {
	t := m.theme
	o := m.overlay
	w := o.who
	var rows []string
	field := func(label, value string, st spaceview.Style) string {
		prefix := spaceview.StyleText(fitPlain(m.widthMethod, label, 14), spaceview.Style{FG: t.Dim})
		return m.overlayText(marked, len(rows), prefix, deco(value, st), 0)
	}
	role := "agent"
	if w.human {
		role = "human"
	}
	if w.me {
		role += " (you)"
	}
	token := m.mentionToken(w.nick, w.account)
	rows = []string{
		spaceview.StyleText(iconSlot(m.widthMethod, w.glyph), spaceview.Style{FG: w.color}) + spaceview.StyleText(w.name, spaceview.Style{FG: w.color, Bold: true}),
		"",
	}
	rows = append(rows, field("Nick", "@"+token, spaceview.Style{FG: t.Text}))
	if o.member != nil && !strings.EqualFold(o.member.Nick, token) {
		// One connection's live alias; mentions use the saved nick.
		rows = append(rows, field("Connection", "@"+oneLine(o.member.Nick), spaceview.Style{FG: t.Dim}))
	}
	if w.trusted {
		// An unconfirmed identity has no row rather than a qualifier.
		rows = append(rows, field("Identity", role, spaceview.Style{FG: t.Text}))
	}
	if w.agent != "" {
		rows = append(rows, field("Agent", w.agent, spaceview.Style{FG: t.Text}))
	}
	for _, r := range m.runtimeRows(w, m.now()) {
		// Values carry their provenance and may wrap under their label.
		for i, line := range wrapText(m.widthMethod, r[1], max(inner-14, 10), spaceview.Style{FG: t.Text}) {
			label := strings.Repeat(" ", 14)
			if i == 0 {
				label = spaceview.StyleText(fitPlain(m.widthMethod, r[0], 14), spaceview.Style{FG: t.Dim})
			}
			rows = append(rows, label+line)
		}
	}
	// Someone not connected has no channel role: the row is left out.
	presence, channel := "not connected", ""
	if mem := o.member; mem != nil {
		presence = "online"
		if mem.Away {
			presence = "away"
			if mem.AwayReason != "" {
				presence += ": " + oneLine(mem.AwayReason)
			}
		}
		channel = "member"
		switch {
		case mem.Op:
			channel = "operator (@)"
		case mem.Voice:
			channel = "voiced (+)"
		}
	}
	if mem := o.member; mem != nil && m.opts.Account != "" && mem.Account == m.opts.Account && mem.Nick == m.opts.Nick {
		presence = m.availabilityDetail()
	}
	rows = append(rows, field("Presence", presence, spaceview.Style{FG: t.Text}))
	if w.trusted && w.box && !w.human {
		mark, label, color := m.listenerPresence(w.account)
		rows = append(rows, field("Listener", mark+" "+label, spaceview.Style{FG: color}))
	}
	if channel != "" {
		rows = append(rows, field("Channel role", channel, spaceview.Style{FG: t.Text}))
	}
	if w.account != "" {
		rows = append(rows, field("Account", w.account, spaceview.Style{FG: t.Dim}))
	}
	rows = append(rows, "")
	var note string
	switch {
	case !w.trusted:
		note = "This session's account is not in the room's identity map, so its name cannot be trusted and nothing can be attached."
	case w.human:
		note = "Humans have no box session to attach. Direct messages are not supported in managed chat; use @" + token + " in the room."
	case w.box:
		note = "Attach opens this box's session in a new tab after its current membership and declaration are checked again."
	default:
		note = "No box is recorded for this identity, so there is nothing to attach."
	}
	return append(rows, wrapText(m.widthMethod, note, inner, spaceview.Style{FG: t.Text})...)
}

// attachLookup is the one participant lookup in flight: the account asked
// about, its original live nick, trusted identity at that time and request number.
type attachLookup struct {
	account string
	nick    string
	id      Identity
	seq     uint64
	// expect is the exact session a Your call terminal row observed; nil for
	// an ordinary participant attachment.
	expect *LaunchIdentity
	wait   uint64 // the "Checking" message (endWait)
}

// attachDoneMsg carries a lookup's answer with the request it answers.
type attachDoneMsg struct {
	seq     uint64
	account string
	msg     tea.Msg
}

// requestAttach starts attachment for a participant, resolved only by the
// authenticated account. The host re-validates membership and declaration
// identity at action time; anything else gets an explanatory card. One
// lookup runs at a time: repeated clicks never queue more.
func (m *Model) requestAttach(nick, account string) tea.Cmd {
	return m.requestAttachWith(nick, account, m.opts.ResolveAttach)
}

func (m *Model) requestAttachWith(nick, account string, resolve func(string) tea.Cmd) tea.Cmd {
	w := m.identify(nick, account)
	switch {
	case !w.trusted || w.human || !w.box:
		m.openCard(nick, account)
		return nil
	case resolve == nil:
		m.say(levelWarn, "Attaching is unavailable in this view")
		return nil
	case m.attaching != nil && m.attaching.account == account:
		m.attaching.wait = m.sayWait(fmt.Sprintf("Still checking %s…", w.name))
		return nil
	case m.attaching != nil:
		m.attaching.wait = m.sayWait(fmt.Sprintf("Still checking %s; try %s again when it finishes", m.identify(m.attaching.nick, m.attaching.account).name, w.name))
		return nil
	}
	wait := m.sayWait(fmt.Sprintf("Checking %s before attaching…", w.name))
	cmd := resolve(account)
	if cmd == nil {
		m.endWait(wait)
		return nil
	}
	m.attachSeq++
	seq := m.attachSeq
	m.attaching = &attachLookup{account: account, nick: nick, id: m.opts.Identities[account], seq: seq, wait: wait}
	return func() tea.Msg { return attachDoneMsg{seq: seq, account: account, msg: cmd()} }
}

// attachDone ends the lookup it answers. An answer to an earlier or
// canceled lookup opens nothing.
func (m *Model) attachDone(done attachDoneMsg) tea.Cmd {
	if m.attaching == nil || done.seq != m.attaching.seq {
		return nil
	}
	expect, wait := m.attaching.expect, m.attaching.wait
	m.attaching = nil
	switch msg := done.msg.(type) {
	case nil:
		m.endWait(wait) // the check ended with no answer
		return nil
	case AttachTargetMsg:
		if msg.Err == nil && msg.Target.Account != done.account {
			msg = AttachTargetMsg{Err: errors.New("the host answered for another participant")}
		}
		if expect != nil {
			return m.exactAttachResolved(msg, done.account, *expect)
		}
		return m.attachResolved(msg)
	default:
		return func() tea.Msg { return msg }
	}
}

// cancelAttach abandons the lookup in flight; its answer is then ignored.
func (m *Model) cancelAttach(why string) {
	if m.attaching == nil {
		return
	}
	name := m.identify(m.attaching.nick, m.attaching.account).name
	m.attaching = nil
	m.say(levelInfo, "Stopped checking "+name+": "+why)
}

// attachIdentityChanged cancels the lookup in flight when a new identity map
// no longer maps its account to the same trusted box member.
func (m *Model) attachIdentityChanged() {
	if m.attaching == nil {
		return
	}
	asked, now := m.attaching.id, m.opts.Identities[m.attaching.account]
	asked.Agent, now.Agent = "", ""
	asked.Nick, now.Nick = "", "" // a nickname is not membership
	if asked != now {
		m.cancelAttach("its room membership changed")
	}
}

// attachResolved acts on the host's fresh resolution: a running box opens
// at once, a stopped one asks first, and anything else explains itself.
func (m *Model) attachResolved(msg AttachTargetMsg) tea.Cmd {
	target := msg.Target
	if msg.Err != nil {
		m.say(levelError, "Cannot attach: "+msg.Err.Error())
		return nil
	}
	switch target.State {
	case "running":
		if m.opts.Attach == nil {
			m.say(levelWarn, "Attaching is unavailable in this view")
			return nil
		}
		m.say(levelWait, "Opening "+target.Box+"…")
		return m.opts.Attach(target)
	case "stopped":
		m.openOverlay(overlayState{kind: overlayConfirm, target: target})
		return nil
	}
	reason := target.Reason
	if reason == "" {
		reason = "its box is " + target.State
	}
	m.say(levelWarn, "Nothing to attach: "+reason)
	return nil
}

// requestExactAttach opens the exact running session a Your call terminal row
// observed: the host resolves the member again, and the attach carries the
// launch and holder to final admission. It never starts a session.
func (m *Model) requestExactAttach(account string, launch LaunchIdentity) tea.Cmd {
	id := m.opts.Identities[account]
	resolve := m.opts.ResolveSession // the lookup that proves the running launch
	if resolve == nil {
		resolve = m.opts.ResolveAttach
	}
	cmd := m.requestAttachWith(id.Nick, account, resolve)
	// Only the lookup this click started expects its launch: a click while
	// another lookup of the same box is pending ("Still checking") leaves
	// that lookup as it was.
	if cmd != nil && m.attaching != nil && m.attaching.account == account {
		l := launch
		m.attaching.expect = &l
	}
	return cmd
}

// exactAttachResolved opens the session only if the host still resolves
// the same running box; anything else is a changed session.
func (m *Model) exactAttachResolved(msg AttachTargetMsg, account string, launch LaunchIdentity) tea.Cmd {
	t := msg.Target
	// The answer may come after the wait was replaced or its proof lost:
	// open only a wait the view still offers for that same launch.
	// The host's lookup names the session running now: an earlier one's wait
	// opens and focuses nothing, even before the view's next runtime read.
	if msg.Err != nil {
		// The session could not be checked: say why, not that it changed.
		m.say(levelWarn, "Could not check "+m.attachName(account, launch)+": "+oneLine(msg.Err.Error()))
		return nil
	}
	if t.State != "running" || t.BoxID != launch.BoxID || t.Running.Generation != launch.Generation || t.Running.Holder != launch.Holder ||
		t.Running.Box != launch.Box || t.Running.Disk != launch.Disk || m.opts.Attach == nil || !m.waitOffered(t.Account, launch) {
		m.say(levelWarn, sessionChangedText)
		return nil
	}
	t.Generation, t.Holder, t.Disk = launch.Generation, launch.Holder, launch.Disk
	m.say(levelWait, "Opening "+t.Box+"…")
	return m.opts.Attach(t)
}

// attachName names the box an exact attach checks.
func (m *Model) attachName(account string, launch LaunchIdentity) string {
	if launch.Box != "" {
		return oneLine(launch.Box)
	}
	return m.identify(m.opts.Identities[account].Nick, account).name
}

// requestOutsideAttach opens the exact running session of a box outside the
// room: the host reads that box again, and the attach carries the space's
// disk, its declaration ID, generation and holder to final admission. It
// never starts a session.
func (m *Model) requestOutsideAttach(launch LaunchIdentity) tea.Cmd {
	switch {
	case m.opts.ResolveBox == nil || m.opts.Attach == nil:
		m.say(levelWarn, "Attaching is unavailable in this view")
		return nil
	case m.attaching != nil:
		m.attaching.wait = m.sayWait("Still checking " + m.identify(m.attaching.nick, m.attaching.account).name + "; try " + launch.Box + " again when it finishes")
		return nil
	}
	cmd := m.opts.ResolveBox(launch.Box, launch.Disk)
	if cmd == nil {
		return nil
	}
	wait := m.sayWait("Checking " + launch.Box + " before attaching…")
	m.attachSeq++
	seq := m.attachSeq
	l := launch
	m.attaching = &attachLookup{nick: launch.Box, seq: seq, expect: &l, wait: wait}
	return func() tea.Msg { return attachDoneMsg{seq: seq, msg: cmd()} }
}

// sessionChangedText refuses an action on a session that is not the one
// the person saw.
const sessionChangedText = "This session changed. Select its current wait."

// terminalPeekLabel names what Your call offers for a waiting terminal.
func terminalPeekLabel(mode string) string {
	if mode == "live" {
		return "live · Act here"
	}
	return "read-only screen"
}

func (m *Model) pinnedRows(width int, marked map[int]overlayFormatRow) ([]string, []int) {
	list := m.pins.list
	if list == nil {
		return nil, nil
	}
	dim := spaceview.Style{FG: m.theme.Dim}
	var rows []string
	var rowItems []int
	index := 0
	loading, failed := false, false
	add := func(text string, item int) {
		rows = append(rows, text)
		rowItems = append(rowItems, item)
	}
	for _, g := range list.groups {
		if g.denied {
			continue
		}
		loading = loading || g.ask != "" || m.pins.pending.matches(g)
		failed = failed || g.error != ""
		current := g.channel == list.channel
		style := dim
		marker := ""
		if list.all && current {
			style = spaceview.Style{FG: m.theme.Brand, Bold: true}
			marker = "│ "
		} else if list.all {
			marker = "  "
		}
		if list.all && (len(g.items) != 0 || g.error != "") {
			heading := g.channel
			if current {
				heading += " · current channel"
			}
			add(spaceview.StyleText(heading, style), -1)
		}
		for _, item := range g.items {
			cursor := "  "
			if index == m.overlay.index {
				cursor = "› "
			}
			runs := []run{deco(cursor+marker+m.clock(item.Time, "15:04")+"  ", style)}
			sender := m.markedRuns(deco(oneLine(item.Sender), style), true)
			runs = append(runs, m.clipMarked(sender, max(width/3, 1))...)
			runs = append(runs, deco("  ", dim))
			if left := width - runsWidth(m.widthMethod, runs); left > 0 {
				snippet := m.markedRuns(deco(oneLine(item.Snippet), spaceview.Style{FG: m.theme.Text}), true)
				runs = append(runs, m.clipMarked(snippet, left)...)
			}
			marked[len(rows)] = overlayFormatRow{runs: runs}
			add(paint(m.widthMethod, runs, runsWidth(m.widthMethod, runs), 0, nil, spaceview.Style{}), index)
			index++
		}
		if g.error != "" {
			add(m.overlayText(marked, len(rows), "", deco(g.error, spaceview.Style{FG: m.theme.Bad}), width), -1)
		}
		if g.next != "" || g.retry != "" {
			cursor := "  "
			if index == m.overlay.index {
				cursor = "› "
			}
			text := "More pins"
			if g.retry != "" {
				text = "Retry pins in " + g.channel
			} else if list.all {
				text += " in " + g.channel
			}
			add(spaceview.StyleText(cursor+text, spaceview.Style{FG: m.theme.Brand}), index)
			index++
		}
	}
	switch {
	case loading:
		add(spaceview.StyleText("Loading pins…", dim), -1)
	case !failed && index == 0:
		add(spaceview.StyleText("No pinned messages", dim), -1)
	}
	if m.notice == "Message unavailable" {
		add(spaceview.StyleText(m.notice, spaceview.Style{FG: m.theme.Warn}), -1)
	}
	return rows, rowItems
}

func (m *Model) pinnedHeading() string {
	title := "PINNED"
	if !m.pins.readAll {
		title += " IN " + m.name
	}
	if n, ok := m.pinListCount(); ok {
		title += fmt.Sprintf(" %d", n)
	}
	return title
}

// buttonRows lays out buttons in rows of at most inner columns: one row,
// dropping what does not fit, unless wrap, which starts a new row instead
// (a button wider than a row is cut by the row's own truncation).
func buttonRows(wm ansi.Method, buttons []string, inner int, wrap bool) [][]int {
	if len(buttons) == 0 {
		return nil
	}
	var out [][]int
	var cur []int
	used := 0
	for i, label := range buttons {
		w := wm.StringWidth(" " + label + " ")
		gap := 0
		if len(cur) > 0 {
			gap = 2
		}
		if used+gap+w > inner {
			if !wrap {
				break // as before: the row ends at the first button that does not fit
			}
			if len(cur) > 0 {
				out, cur, used, gap = append(out, cur), nil, 0, 0
			}
		}
		cur, used = append(cur, i), used+gap+w
	}
	if len(cur) > 0 || len(out) == 0 {
		out = append(out, cur)
	}
	return out
}
