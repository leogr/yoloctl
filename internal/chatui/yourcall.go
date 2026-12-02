package chatui

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// The view of requests waiting on this person. Its label may change;
// the ID and command stay stable so references to the view survive a
// rename.
const (
	yourCallTitle   = "Your call"
	yourCallViewID  = "on-you"
	yourCallCommand = "/waiting"
)

// YourCallOptions bind Your call to one room and person.
type YourCallOptions struct {
	// Scope names the room and person; Room is the room alone: questions
	// loaded before a change of room are not listed.
	Scope, Room string
	// OperatorsEver are, per channel, the accounts that have held channel
	// operator there at any time: they may close that channel's questions.
	OperatorsEver map[string]map[string]bool
	// prior are the messages loaded under an earlier room (setYourCall).
	prior map[questionKey]bool
}

// questionKey names one question: its channel and server message ID.
type questionKey struct{ channel, id string }

// yourCallRow is one request in the view.
type yourCallRow struct {
	key     questionKey
	msg     Message // a terminal wait's row has only Time, its report's time
	choices markdownview.Choices
	wait    *terminalWait // set for an agent's terminal wait
	answer  *choiceAnswer // an answered question's first answer (its chips)
	// stage is a question's Open, In resolution or Status not known; reply
	// is this account's latest loaded reply to it, when there is one.
	stage callStage
	reply *Message
}

// terminalWait is a box whose current agent session reports a wait, bound
// to the exact launch the report belongs to. An unavailable one (its report
// is stale, or the latest read failed) is still shown, with no action.
type terminalWait struct {
	account, name string
	state         RuntimeState
	launch        LaunchIdentity
	unavailable   bool
}

// terminalKey names a wait by account and exact launch: a replacement
// launch is another row, so no action meant for one reaches the other.
func terminalKey(account string, l LaunchIdentity) questionKey {
	if l.Box != "" {
		// A box outside the room: by the space's disk, its name, its
		// declaration ID and the launch.
		return questionKey{"", "box:" + l.Disk + "\x00" + l.Box + "\x00" + l.BoxID + "\x00" + strconv.FormatUint(l.Generation, 10) + "\x00" + l.Holder}
	}
	return questionKey{"", "term:" + account + "\x00" + l.BoxID + "\x00" + strconv.FormatUint(l.Generation, 10) + "\x00" + l.Holder}
}

// yourCallState is the open view. It owns no channel state: opening and
// closing it leaves every channel's unread counts, reading position,
// selection, filter and draft as they were.
type yourCallState struct {
	sel questionKey // the selected row, kept by identity
	// index is the selected row's last position: when the selected request
	// leaves the list, the one now at that position is selected instead.
	index int
	// action is the focused action of the selected row; -1 focuses none,
	// so Enter runs nothing until the person chooses one.
	action int
	// conflict is a row whose choice met an existing draft in its channel:
	// it offers Open existing draft and Back instead of its choices.
	conflict *questionKey
	// open: below the split, the selected request is shown at full width
	// instead of the list.
	open bool
	// What the last draw laid out, for clicks and the wheel: the body's
	// place and size, the list's width when the panes sit side by side, and
	// the rows of each pane from its scroll. lead counts the rows above the
	// panes (the hold line).
	top, width, height, lead int
	// left is the body's first screen column: after the panel when it is
	// beside the message area.
	left                     int
	listW, seenWidth         int // seenWidth: the width yourCallSettle last saw
	listRows, detailRows     []transcriptRow
	listScroll, detailScroll int
	// The wheel moved a pane: keep its scroll instead of following the
	// selection or the focused action.
	listPinned, detailPinned bool
	detailFor                questionKey // the request the detail's scroll belongs to
	answerOpen               bool        // the detail has switched to the answered actions
	focusRow                 int         // the detail row holding the focused action
	// press is the action under the last mouse press: a click acts on its
	// release over the same action, as everywhere else.
	press action
	model *Model // for the live screen's state
}

// actYourCall runs one of a row's actions (value: the action, extra: the row's
// key as channel NUL id).
const actYourCall actionKind = 18

func (k questionKey) extra() string { return k.channel + "\x00" + k.id }

func parseQuestionKey(s string) questionKey {
	channel, id, _ := strings.Cut(s, "\x00")
	return questionKey{channel, id}
}

// mentionsMe reports whether text mentions this account by name: an explicit
// @mention, anywhere in the text, that the name resolver binds uniquely to
// it, as the For me filter counts mentions. @all and @here mention no one.
func (m *Model) mentionsMe(text string, b nameBindings) bool {
	found := false
	eachMention(text, func(token string) bool {
		if strings.EqualFold(token, "all") || strings.EqualFold(token, "here") {
			return true
		}
		a, state := b.resolve(token)
		found = state == nameUnique && a == m.opts.Account
		return !found
	})
	return found
}

// yourCallChannel reports whether a channel's questions are listed and can be
// answered: one with confirmed membership, or the legacy single channel.
func (m *Model) yourCallChannel(v *channelView) bool {
	return v != nil && !v.deleted && (v.membership == "joined" || v.membership == "" && strings.EqualFold(v.name, m.opts.Channel))
}

// noteOwnReply remembers this account's confirmed reply to k: a close mark
// as a close of the question it names in k's channel (the person may always
// close), any other reply as an answer to k. The later of two wins.
func (m *Model) noteOwnReply(k questionKey, msg Message) {
	at := msg.Time
	if at.IsZero() {
		at = time.Now()
	}
	into := &m.yourCallAnswered
	if st, mark := closeMarkOf(&msg); mark {
		q, loaded := m.views[k.channel].namedMessage(st.Ref)
		if !loaded {
			return // the scan finds the mark itself while it is loaded
		}
		k, into = questionKey{k.channel, q.ID}, &m.yourCallClosed
	}
	if *into == nil {
		*into = map[questionKey]time.Time{}
	}
	if at.After((*into)[k]) {
		(*into)[k] = at
	}
}

// yourCallRows lists the boxes and questions waiting on this person, in the
// loaded history of every joined channel (sortYourCall), and the channels whose
// older history is not loaded. A question is a confirmed message from
// another authenticated account that ends with a choices block and mentions
// this account anywhere (mentionsMe). It leaves the list when this
// account's confirmed reply to it is witnessed, on a local Dismiss, or with
// the channel.
func (m *Model) yourCallRows() (rows []yourCallRow, gaps []string) {
	// Waits are read at each call, as the clock decides when one is stale.
	rows = m.terminalRows(time.Now())
	if m.opts.Account == "" {
		sortYourCall(rows, nil)
		return rows, nil
	}
	questions, gaps, order := m.yourCallQuestions()
	rows = append(rows, questions...)
	sortYourCall(rows, order)
	return rows, slices.Clone(gaps)
}

// yourCallDisplayRows are the rows the view draws. An answered question is
// listed, in resolution; when it is the selected one, its detail switches
// once to the answered actions, with none focused.
func (m *Model) yourCallDisplayRows() (rows []yourCallRow, gaps []string) {
	rows, gaps = m.yourCallRows()
	o := m.yourCall
	for _, r := range rows {
		if r.key == o.sel && r.wait == nil && r.answer != nil {
			if !o.answerOpen {
				o.answerOpen, o.action, o.conflict = true, -1, nil
			}
			return rows, gaps
		}
	}
	o.answerOpen = false
	return rows, gaps
}

// yourCallFrame is one View's question scan, made by its first request.
//
// The rule that makes this safe: drawing must not change what the scan
// reads (the loaded messages, the answered and dismissed sets, the
// identities and bindings, the earlier room's marks, the channel order).
// Anything a View does between two requests may write only layout and
// selection. TestYourCallSharedScanDrawsTheSame holds the rule.
type yourCallFrame struct {
	done      bool
	questions []yourCallRow
	gaps      []string
	order     map[string]int
	self      string
}

// yourCallShareScan lets a test draw without the shared scan.
var yourCallShareScan = true

// yourCallInert reports whether msg changes nothing the question scan
// reads, so the last View's scan still holds after it (yourCallKept): a
// pointer motion changes only hover and a drag's selection, a frame of the
// read-only screen only that screen and Act here. Every other message
// drops the kept scan before it is handled.
func yourCallInert(msg tea.Msg) bool {
	switch msg.(type) {
	case tea.MouseMotionMsg, PeekFrameMsg:
		return true
	}
	return false
}

// yourCallQuestions is the history scan of yourCallRows: the questions, the
// channels whose older history is not loaded, and the channels' order.
// Within one View it is made once (yourCallFrame).
func (m *Model) yourCallQuestions() (rows []yourCallRow, gaps []string, order map[string]int) {
	if f := m.yourCallFrame; f != nil && f.done {
		return f.questions, f.gaps, f.order
	}
	b := m.bindings()
	loaded := map[questionKey]bool{}
	order = map[string]int{}
	for i, name := range m.order {
		order[name] = i
		v := m.views[name]
		if !m.yourCallChannel(v) {
			continue
		}
		end := (v.historyEnd || v.win != nil && v.win.live.historyEnd) && !v.evictedOldest
		if !end {
			gaps = append(gaps, name)
		}
		for _, list := range v.lists() {
			for _, msg := range list {
				if msg.ID == "" {
					continue
				}
				loaded[questionKey{name, msg.ID}] = true
				if msg.ReplyTo != "" && msg.Account == m.opts.Account && confirmedMessage(msg) {
					m.noteOwnReply(questionKey{name, msg.ReplyTo}, msg)
				}
			}
		}
	}
	// An answer is remembered while its question is loaded, even if the
	// reply itself left both lists (the kept first answer, choiceAnswer,
	// lasts the open chat). A witnessed close lasts the open chat too: a
	// close is final, also once the question and its mark left the screen
	// and the question is loaded again.
	for k := range m.yourCallAnswered {
		if !loaded[k] {
			delete(m.yourCallAnswered, k)
		}
	}
	seen := map[questionKey]bool{}
	for _, name := range m.order {
		v := m.views[name]
		if !m.yourCallChannel(v) {
			continue
		}
		for _, list := range v.lists() {
			for _, msg := range list {
				k := questionKey{name, msg.ID}
				if msg.ID == "" || seen[k] || m.opts.YourCall.prior[k] || !confirmedMessage(msg) {
					continue
				}
				seen[k] = true
				if msg.Account == "" || msg.Account == m.opts.Account {
					continue
				}
				c, ok := v.messageChoices(&msg) // the source channel owns its cache
				if !ok {
					continue
				}
				if !m.mentionsMe(msg.Text, b) {
					continue
				}
				stage, closed, closeAt, reply := m.questionStage(v, name, msg)
				if !closeAt.IsZero() {
					// Remembered while the question stays loaded, also once
					// the mark leaves both lists.
					m.noteClose(k, closeAt)
				}
				if closed {
					continue
				}
				row := yourCallRow{key: k, msg: msg, choices: c, stage: stage, reply: reply}
				if a, answered := m.choiceAnswer(k); answered {
					row.answer = &a // its chips show the answer given
				}
				rows = append(rows, row)
			}
		}
	}
	if f := m.yourCallFrame; f != nil {
		f.done, f.questions, f.gaps, f.order = true, rows, gaps, order
		f.self = b.namesFor(m.opts.Account)
	}
	return rows, gaps, order
}

// sortYourCall orders boxes before questions, since a waiting agent stops
// until someone answers, and open questions before those in resolution,
// then each group oldest first. Boxes reported at the
// same time keep their account order (terminalRows); questions sent at the
// same time follow the channels' order.
func sortYourCall(rows []yourCallRow, order map[string]int) {
	slices.SortStableFunc(rows, func(a, b yourCallRow) int {
		if (a.wait != nil) != (b.wait != nil) {
			if a.wait != nil {
				return -1
			}
			return 1
		}
		if a.stage != b.stage {
			return cmp.Compare(a.stage, b.stage)
		}
		if c := a.msg.Time.Compare(b.msg.Time); c != 0 {
			return c
		}
		return cmp.Compare(order[a.key.channel], order[b.key.channel])
	})
}

// terminalRows are the enrolled boxes whose current agent session reports
// a wait for a launch the host proved: a stale or missing report, a state
// taken from activity, or an unproven launch lists nothing. They come in
// account order, so waits reported at the same instant keep their places
// from one draw to the next.
func (m *Model) terminalRows(now time.Time) []yourCallRow {
	var rows []yourCallRow
	for _, account := range slices.Sorted(maps.Keys(m.runtime)) {
		rt := m.runtime[account]
		id := m.opts.Identities[account]
		if !id.Box || id.Human || rt.Launch.BoxID == "" || rt.Launch.Holder == "" {
			continue
		}
		w := m.identify(id.Nick, account)
		if !w.trusted || !w.box || w.human || !agentBox(w.agent) {
			continue
		}
		st := rt.State
		if st.Source == SourceActivity || st.Kind != StateWaitingPermission && st.Kind != StateWaitingInput && st.Kind != StateWaitingDialog {
			continue
		}
		// A stale report, or a failed latest read, no longer proves the
		// launch: the wait stays visible without an action.
		unavailable := runtimeStale(rt, now) || m.runtimeErr != ""
		rows = append(rows, yourCallRow{key: terminalKey(account, rt.Launch), msg: Message{Time: st.At},
			wait: &terminalWait{account: account, name: w.name, state: st, launch: rt.Launch, unavailable: unavailable}})
	}
	// The space's agent boxes outside the room, by name: the same waits and
	// the same proof, for the exact session the read saw.
	for _, name := range slices.Sorted(maps.Keys(m.outside)) {
		rt := m.outside[name]
		st := rt.State
		if rt.Launch.Box != name || rt.Launch.Disk == "" || rt.Launch.Holder == "" || st.Source == SourceActivity ||
			st.Kind != StateWaitingPermission && st.Kind != StateWaitingInput && st.Kind != StateWaitingDialog {
			continue
		}
		unavailable := runtimeStale(rt, now) || m.runtimeErr != ""
		rows = append(rows, yourCallRow{key: terminalKey("", rt.Launch), msg: Message{Time: st.At},
			wait: &terminalWait{name: oneLine(name), state: st, launch: rt.Launch, unavailable: unavailable}})
	}
	return rows
}

// outside reports a wait of a box outside the room.
func (w *terminalWait) outside() bool { return w.launch.Box != "" }

func confirmedMessage(msg Message) bool {
	return msg.Delivery == "" || msg.Delivery == Confirmed
}

// yourCallCount is the number of requests still waiting on this person.
func (m *Model) yourCallCount() int {
	open, _, _ := m.yourCallCounts()
	return open
}

// yourCallCounts are the requests still waiting on this person (boxes and
// open questions), the questions in resolution, and those whose stage is
// not known (never counted as open).
func (m *Model) yourCallCounts() (open, resolving, unknown int) {
	rows, _ := m.yourCallRows()
	for _, r := range rows {
		switch {
		case r.wait != nil || r.stage == stageOpen:
			open++
		case r.stage == stageResolving:
			resolving++
		default:
			unknown++
		}
	}
	return open, resolving, unknown
}

// openYourCall shows the view. It is the one entry point, for the picker, the
// command and any later reference to the view by its ID.
// The channel's selection and focus stay as they were.
func (m *Model) openYourCall() {
	m.yourCallKept = nil // OpenView reaches here outside Update
	if m.yourCall == nil {
		m.yourCall = &yourCallState{model: m}
	}
	m.overlay = nil
	m.suggest = nil
	m.clearNotice()
}

// setYourCall installs a new session's room and person. The same room and
// person keep what this run saw answered and closed; another starts afresh.
func (m *Model) setYourCall(yc YourCallOptions) {
	same := yc.Scope == m.opts.YourCall.Scope
	yc.prior = m.opts.YourCall.prior
	if old := m.opts.YourCall.Room; old != "" && yc.Room != old {
		// Another room numbers its catalogs from its own start: the
		// earlier room's generation says nothing about them, and its first
		// catalog sets the session's generation (CatalogMsg.Session).
		m.catalogGeneration = 0
		// What was loaded under the earlier room is no request here,
		// however it reads.
		if yc.prior == nil {
			yc.prior = map[questionKey]bool{}
		}
		for _, name := range m.order {
			for _, list := range m.views[name].lists() {
				for _, msg := range list {
					if msg.ID != "" {
						yc.prior[questionKey{name, msg.ID}] = true
					}
				}
			}
		}
	}
	m.opts.YourCall = yc
	if !same {
		m.yourCallAnswered, m.yourCallClosed, m.yourCallScans, m.yourCallGaps, m.yourCallScanQueue = nil, nil, nil, nil, nil
	}
}

// closeYourCall ends the view. Arrivals while it covered the channel stay
// unread until that channel is shown (leaveYourCall, or a later switch).
func (m *Model) closeYourCall() {
	m.yourCall, m.yourCallKept = nil, nil
	m.touch()
}

// leaveYourCall closes the view onto the channel it covered, now shown again:
// at the latest, what arrived meanwhile is read.
func (m *Model) leaveYourCall() {
	m.closeYourCall()
	if m.follow {
		m.unread, m.unreadMentions = 0, 0
	}
}

// yourCallSelected returns the selected row and its index, keeping the
// selection by identity; a selection that left the list moves to the row
// now at its place.
func (m *Model) yourCallSelected(rows []yourCallRow) (int, bool) {
	o := m.yourCall
	if len(rows) == 0 {
		// Nothing to act on: a pending action is withdrawn, so Esc closes. A
		// request arriving later starts with no action focused.
		o.sel, o.action, o.conflict, o.open = questionKey{}, -1, nil, false
		return -1, false
	}
	i := slices.IndexFunc(rows, func(r yourCallRow) bool { return r.key == o.sel })
	switch {
	case i >= 0:
	case o.sel == questionKey{}:
		// The view's first draw keeps its first action focused; after the
		// list was empty, none is.
		i, o.sel = 0, rows[0].key
	default:
		// The selected request left (answered elsewhere, or the box went
		// on): the one now at its place, or the one before it when it was
		// last, with no action focused. Below the split the list is shown
		// again. A press on the old request never runs on the new one: a
		// release runs only the same action of the same request.
		i = min(o.index, len(rows)-1)
		o.sel, o.action, o.open = rows[i].key, -1, false
	}
	o.index = i
	m.withdrawElsewhere()
	return i, true
}

// withdrawElsewhere clears a draft-conflict offer for an unselected row.
func (m *Model) withdrawElsewhere() {
	o := m.yourCall
	if o.conflict != nil && *o.conflict != o.sel {
		o.conflict = nil
	}
}

type yourCallAction struct{ id, label string }

// yourCallActions are a selected row's actions: its choices (while open),
// Write a reply, Close, Dismiss as not needed and Open message.
func (o *yourCallState) actions(r yourCallRow) []yourCallAction {
	if r.wait != nil {
		if r.wait.unavailable {
			return nil
		}
		if o.model != nil && o.model.acting {
			return []yourCallAction{{"back", "Back"}, {"attach", "Full session"}}
		}
		if o.model != nil && o.model.livePeek() {
			return []yourCallAction{{"act", "Act here"}, {"attach", "Attach to this session"}}
		}
		return []yourCallAction{{"attach", "Attach to this session"}}
	}
	if o.conflict != nil && *o.conflict == r.key {
		return []yourCallAction{{"open-draft", "Open existing draft"}, {"back", "Back"}}
	}
	out := make([]yourCallAction, 0, len(r.choices.Labels)+3)
	if r.stage == stageOpen && r.answer == nil {
		// In resolution the person has replied: another answer would be a
		// second one, so only Write a reply stays.
		for _, label := range r.choices.Labels {
			out = append(out, yourCallAction{choiceActionPrefix + label, label})
		}
	}
	if r.stage == stageUnknown {
		out = append(out, yourCallAction{loadNewerAction, "Load newer messages"})
	}
	return append(out, yourCallAction{"write", writeReplyLabel}, yourCallAction{closeAction, "Close"},
		yourCallAction{dismissAction, "Dismiss as not needed"}, yourCallAction{"open", "Open message"})
}

// yourCallHeading is the view's name and counts, the panel row's hover hint.
func (m *Model) yourCallHeading() string {
	open, resolving, unknown := m.yourCallCounts()
	more := ""
	if resolving > 0 {
		more += fmt.Sprintf(" · %d in resolution", resolving)
	}
	if unknown > 0 {
		more += fmt.Sprintf(" · %d not known", unknown)
	}
	return fmt.Sprintf("%s (%d%s)", yourCallTitle, open, more)
}

// yourCallKey routes a key while the view is open. It reports whether the key
// was handled; other keys (global shortcuts) keep working.
func (m *Model) yourCallKey(k tea.KeyPressMsg, key string) (tea.Cmd, bool) {
	o := m.yourCall
	if m.actHold != "" {
		// Keys typed for the session reach it or nothing: none act here
		// until a deliberate Ctrl+] (or a click).
		if key == peekBackKey {
			m.releaseHold()
		}
		return nil, true
	}
	if m.acting && m.peekHandle != nil {
		m.actingKey(k, key) // every key goes to the session but Ctrl+]
		return nil, true
	}
	rows, _ := m.yourCallDisplayRows()
	i, ok := m.yourCallSelected(rows)
	if k.Text != "" && (k.Code == 0 || k.Code == tea.KeyExtended || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta|tea.ModHyper) == 0) {
		return nil, true
	}
	// Below the split with the list alone, a request is only chosen and
	// opened: its actions are not on screen, so no key runs one.
	listOnly := !m.yourCallDetailShown()
	switch key {
	case "up":
		if ok && i > 0 {
			o.sel, o.action, o.listPinned = rows[i-1].key, 0, false
			m.withdrawElsewhere()
		}
	case "down":
		if ok && i < len(rows)-1 {
			o.sel, o.action, o.listPinned = rows[i+1].key, 0, false
			m.withdrawElsewhere()
		}
	case "left", "shift+tab":
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 && !listOnly {
			o.action = (max(o.action, 0) + n - 1) % n
			o.detailPinned = false // the focused action comes into view
		}
	case "right":
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 && !listOnly {
			o.action = (o.action + 1) % n
			o.detailPinned = false
		}
	case "shift+left", "shift+right", "shift+up", "shift+down":
		if !listOnly {
			m.panPeek(key) // the preview's window, locally
		}
	case "tab":
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 && !listOnly {
			o.action = (o.action + 1) % n
			o.detailPinned = false
		}
	case "enter", "space":
		if !ok || k.IsRepeat {
			return nil, true
		}
		if listOnly {
			m.openYourCallRequest()
			return nil, true
		}
		return m.runYourCallSelected(), true
	case "esc":
		if o.open && !m.yourCallSplit() {
			m.yourCallBackToList() // on the same request
			return nil, true
		}
		m.leaveYourCall()
	case "ctrl+p":
		// Beside the view (from 80 columns) the panel shows or hides at
		// once; narrower it is not drawn over the view: its setting
		// changes, and shows when the view closes.
		m.toggleParticipants()
		if panelWidth(m.width) == 0 {
			if m.rosterOverlay {
				m.say(levelInfo, "The participants panel shows when "+yourCallTitle+" closes")
			} else {
				m.say(levelInfo, "The participants panel stays hidden when "+yourCallTitle+" closes")
			}
		}
	case "ctrl+c", "ctrl+g":
		return nil, false // quit and the picker work as anywhere
	case "alt+left", "alt+right", "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9":
		m.closeYourCall() // channel navigation leaves the view
		return nil, false
	}
	return nil, true
}

// openYourCallRequest opens the selected request at full width below the
// split. Its focus is the selection's: the first action for a request the
// person chose, none for one that took the place of a request that left,
// until the person chooses an action.
func (m *Model) openYourCallRequest() {
	o := m.yourCall
	o.open, o.detailScroll, o.detailPinned = true, 0, false
}

// yourCallBackToList returns from an open request to the list on the same
// request: keys typed next stay here (Act here ends, as Back does), and a
// draft a choice met stays in its channel, with the offer withdrawn.
func (m *Model) yourCallBackToList() {
	o := m.yourCall
	if m.acting || o.conflict != nil {
		// As Back does: the request's own actions again, the first one
		// focused.
		m.acting, o.conflict, o.action = false, nil, 0
		m.clearNotice()
	}
	o.open = false
}

// runYourCall runs one action of a row.
func (m *Model) runYourCall(r yourCallRow, id string) tea.Cmd {
	o := m.yourCall
	switch {
	case id == "row":
		// A click on a list row selects it; below the split it opens it.
		// A completed click on another row while acting is the person's
		// own way out of Act here (it leaves, with no hold).
		if o.sel != r.key {
			if m.acting {
				m.acting = false
				m.clearNotice()
			}
			o.sel, o.action = r.key, 0
			m.withdrawElsewhere()
		}
		if !m.yourCallSplit() && !o.open {
			m.openYourCallRequest()
		}
	case id == "list":
		m.yourCallBackToList()
	case id == "open":
		m.closeYourCall()
		return m.showMessage(r.key.id)
	case id == "attach" && r.wait != nil && r.wait.outside():
		m.acting = false
		return m.requestOutsideAttach(r.wait.launch)
	case id == "attach" && r.wait != nil:
		m.acting = false
		return m.requestExactAttach(r.wait.account, r.wait.launch)
	case id == "act" && r.wait != nil && m.livePeek():
		// The click or Enter that chose Act here is consumed here; only
		// later keys reach the session.
		m.acting, m.actSkip = true, true
		m.peekHandle.Activate() // a deliberate choice: input is taken again
		o.action = 0
		m.say(levelInfo, "Keys go to "+r.wait.name+" · Ctrl+] back")
	case id == "back" && r.wait != nil:
		m.acting = false
		o.action = 0
	case id == "open-draft":
		m.openExistingDraft(r.key)
	case id == "back":
		o.conflict, o.action = nil, 0
	case id == loadNewerAction:
		o.action = 0
		return m.loadAllNewer()
	case id == closeAction || id == dismissAction:
		// The person closes with the same mark as anyone: a reply to the
		// question, closed once the room confirms it.
		outcome := markdownview.StatusDone
		if id == dismissAction {
			outcome = markdownview.StatusDismissed
		}
		ref, named := shareRefOf(r.key.id)
		if !named {
			m.say(levelWarn, "This question has no shared reference; nothing was sent")
			return nil
		}
		o.action = 0
		return m.replyFromYourCall(r, closeMarkText(outcome, ref))
	case id == "write" || strings.HasPrefix(id, choiceActionPrefix):
		if !m.replyButtonDrawn(action{Kind: actYourCall, Value: id, Extra: r.key.extra()}) {
			return nil
		}
		label := strings.TrimPrefix(id, choiceActionPrefix)
		if id == "write" {
			label = ""
		} else if !slices.Contains(r.choices.Labels, label) {
			m.say(levelWarn, "That choice is no longer offered")
			return nil
		}
		return m.replyFromYourCall(r, label)
	}
	return nil
}

// replyFromYourCall sends a chosen answer in place or opens an empty reply in
// the question's channel. An existing draft keeps its text and reply target.
func (m *Model) replyFromYourCall(r yourCallRow, label string) tea.Cmd {
	o := m.yourCall
	v := m.views[r.key.channel]
	if !m.yourCallChannel(v) {
		m.say(levelWarn, "Not in "+r.key.channel+" any more; nothing was sent")
		return nil
	}
	ok := false
	var conflict bool
	var blocked string
	var cmd tea.Cmd
	m.within(r.key.channel, func() {
		if label != "" {
			// A close mark is not an answer: an answered question (In
			// resolution) is the one Close and Dismiss are mostly for.
			if _, mark := markdownview.ParseStatus(label); !mark {
				if _, answered := m.choiceAnswer(r.key); answered {
					return
				}
			}
			blocked = m.draftSendBlock()
			if blocked != "" {
				return
			}
		}
		if v.hasChoiceDraft(r.key.id) {
			conflict = true
			return
		}
		for _, list := range v.lists() {
			for i := range list {
				if list[i].ID == r.key.id {
					msg := list[i]
					ok = m.prepareReply(&msg, label)
					if ok && label != "" {
						cmd = m.sendDraftWithHistory(true)
					}
					return
				}
			}
		}
	})
	if blocked != "" {
		m.say(levelWarn, blocked)
	}
	if conflict {
		k := r.key
		o.conflict, o.action = &k, 0
		m.say(levelWarn, r.key.channel+" has a draft; kept")
	}
	if ok && label == "" {
		m.showFromYourCall(r.key.channel)
		m.selectHeld(r.key.id)
		m.focus = focusComposer
		m.say(levelInfo, "Editing the reply · Enter sends")
	}
	return cmd
}

// openExistingDraft shows the channel whose draft a choice met, holding
// Enter until the person returns to that draft deliberately.
func (m *Model) openExistingDraft(k questionKey) {
	v := m.views[k.channel]
	m.yourCall.conflict = nil
	if !m.yourCallChannel(v) {
		m.say(levelWarn, "Not in "+k.channel+" any more; nothing was opened")
		return
	}
	m.showFromYourCall(k.channel)
	m.held = true
	m.say(levelInfo, "Your draft in "+k.channel+": Tab or type to edit it · Esc keeps it")
}

// yourCallPaste forwards paste only during Act here.
func (m *Model) yourCallPaste(text string) {
	if m.actHold != "" {
		return // held: nothing acts until Ctrl+] or a click
	}
	if m.acting && m.peekHandle != nil {
		m.peekHandle.Send(PeekInput{Paste: text})
		return
	}
	m.say(levelInfo, "Nothing to paste into here · Esc returns to "+m.name)
}

// yourCallPress records the action under a press; nothing runs yet.
func (m *Model) yourCallPress(x, y int) {
	o := m.yourCall
	if m.actHold != "" {
		m.releaseHold() // the click returns to the list and does nothing else
		o.press = action{}
		return
	}
	_, act, ok := m.yourCallAt(x, y)
	o.press = action{}
	if m.sameAnswerClick(x, y) && (act.Value == "write" || strings.HasPrefix(act.Value, choiceActionPrefix)) {
		return
	}
	// A list row or an action runs on its release over the same target.
	// While acting, nothing changes before then: a click on the live screen
	// keeps the keyboard on the session, Back and Full session run on their
	// release, and a release over another row leaves Act here (runYourCall).
	if ok && act.Kind == actYourCall {
		o.press = act
	}
}

// yourCallRelease runs the pressed action when the release is over it.
func (m *Model) yourCallRelease(x, y int) tea.Cmd {
	o := m.yourCall
	pressed := o.press
	o.press = action{}
	k, act, ok := m.yourCallAt(x, y)
	if !ok || pressed.Kind != actYourCall || act != pressed {
		// A prepared reply waits for a deliberate edit; a list row and the
		// link back to the list (below the split) still work, leaving that
		// reply inert in its channel.
		return nil
	}
	if act.Extra == yourCallLoadAllKey {
		return m.loadAllNewer()
	}
	rows, _ := m.yourCallDisplayRows()
	j := slices.IndexFunc(rows, func(r yourCallRow) bool { return r.key == k })
	if j < 0 {
		return nil
	}
	if act.Value == "row" {
		return m.runYourCall(rows[j], act.Value)
	}
	o.sel = k
	for n, a := range o.actions(rows[j]) {
		if a.id == act.Value {
			o.action = n
		}
	}
	return m.runYourCall(rows[j], act.Value)
}

// OpenView shows the chat view named by its stable ID, reporting whether
// the ID names one: the entry point for a later command or reference.
func (m *Model) OpenView(id string) bool {
	if id != yourCallViewID {
		return false
	}
	m.openYourCall()
	return true
}

// yourCallHints are the keys the footer describes while the view covers the
// channel: the view takes every key, and no draft is edited here.
func (m *Model) yourCallHints() [][2]string {
	o := m.yourCall
	switch {
	case m.actHold != "":
		return [][2]string{{"Ctrl+]", "back"}}
	case m.acting:
		return [][2]string{{"Ctrl+]", "back"}}
	case o.conflict != nil:
		esc := [2]string{"Esc", "close"}
		if o.open && !m.yourCallSplit() {
			esc = [2]string{"Esc", "list"}
		}
		return [][2]string{{"←→", "action"}, {"Enter", "run"}, esc}
	}
	rows, _ := m.yourCallDisplayRows()
	i, ok := m.yourCallSelected(rows)
	esc := [2]string{"Esc", "close"}
	if o.open && !m.yourCallSplit() {
		esc = [2]string{"Esc", "list"}
	}
	switch {
	case !ok:
		return [][2]string{{"Esc", "close"}}
	case !m.yourCallDetailShown():
		return [][2]string{{"↑↓", "request"}, {"Enter", "open"}, esc}
	case len(o.actions(rows[i])) == 0:
		// Nothing to run on this row: offer only what works.
		return [][2]string{{"↑↓", "request"}, esc}
	}
	act := [][2]string{{"←→", "action"}, {"Enter", "run"}}
	if o.action < 0 {
		// No action focused (this request took the place of one that
		// left): Enter runs nothing until an action is chosen.
		act = act[:1]
	}
	if o.open && !m.yourCallSplit() || len(rows) == 1 && rows[i].answer != nil {
		return append(act, esc)
	}
	return append(append([][2]string{{"↑↓", "request"}}, act...), esc)
}

// showFromYourCall closes the view onto channel: the covered channel itself
// is then read at the latest, like Esc; another keeps its unread.
func (m *Model) showFromYourCall(channel string) {
	if channel == m.name {
		m.leaveYourCall()
		return
	}
	m.closeYourCall()
	m.switchTo(channel)
}

// runYourCallSelected runs the selected row's focused action, as Enter does.
func (m *Model) runYourCallSelected() tea.Cmd {
	rows, _ := m.yourCallDisplayRows()
	i, ok := m.yourCallSelected(rows)
	if !ok {
		return nil
	}
	actions := m.yourCall.actions(rows[i])
	if len(actions) == 0 || m.yourCall.action < 0 {
		return nil // nothing focused: a new choice comes first
	}
	return m.runYourCall(rows[i], actions[min(m.yourCall.action, len(actions)-1)].id)
}

// rowAt is rows[i], or a zero row when i is out of range.
func rowAt(rows []yourCallRow, i int) yourCallRow {
	if i < 0 || i >= len(rows) {
		return yourCallRow{}
	}
	return rows[i]
}

// waitOffered reports whether the view still offers Attach for account's
// wait on exactly launch.
func (m *Model) waitOffered(account string, launch LaunchIdentity) bool {
	for _, r := range m.terminalRows(time.Now()) {
		if r.wait.account == account && r.wait.launch == launch && !r.wait.unavailable {
			return true
		}
	}
	return false
}
