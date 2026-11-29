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

// DismissedMessage is one request dismissed in Your call: its channel and
// server message ID.
type DismissedMessage struct{ Channel, ID string }

// YourCallOptions remember Dismiss past this run: the host keeps one list
// per person and room on this computer.
type YourCallOptions struct {
	// Scope names the room and person the list and Dismiss belong to; a
	// write's answer for another scope is not applied here. Room is the
	// room alone: questions loaded before a change of room are not listed.
	Scope, Room string
	// Dismissed are this person's earlier dismissals in this room.
	Dismissed []DismissedMessage
	// Unavailable says why they could not be read; shown once.
	Unavailable string
	// Dismiss remembers one more, in Scope, and answers DismissSavedMsg.
	// Nil remembers nothing past this run.
	Dismiss func(channel, id string) tea.Cmd
	// prior are the messages loaded under an earlier room (setYourCall).
	prior map[questionKey]bool
}

// DismissSavedMsg answers YourCallOptions.Dismiss: the person's whole list
// in Scope after the write, with what other windows added, or why it was
// not remembered.
type DismissSavedMsg struct {
	Scope     string
	Dismissed []DismissedMessage
	Err       error
}

// questionKey names one question: its channel and server message ID.
type questionKey struct{ channel, id string }

// yourCallRow is one request in the view.
type yourCallRow struct {
	key     questionKey
	msg     Message // a terminal wait's row has only Time, its report's time
	choices markdownview.Choices
	wait    *terminalWait // set for an agent's terminal wait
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
	action   int
	prepared *questionKey // a reply prepared from here, not yet edited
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
	listW, seenWidth         int // seenWidth: the width yourCallSettle last saw
	listRows, detailRows     []transcriptRow
	listScroll, detailScroll int
	// The wheel moved a pane: keep its scroll instead of following the
	// selection or the focused action.
	listPinned, detailPinned bool
	detailFor                questionKey // the request the detail's scroll belongs to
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

// observeAnswer remembers this account's confirmed reply as it enters loaded
// history, whether or not the view is open, so the question it answers stays
// closed while it remains loaded.
func (m *Model) observeAnswer(msg Message) {
	if msg.ReplyTo == "" || msg.ID == "" || m.opts.Account == "" || msg.Account != m.opts.Account || !confirmedMessage(msg) {
		return
	}
	if m.yourCallAnswered == nil {
		m.yourCallAnswered = map[questionKey]bool{}
	}
	m.yourCallAnswered[questionKey{m.name, msg.ReplyTo}] = true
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
	if m.yourCallAnswered == nil {
		m.yourCallAnswered = map[questionKey]bool{}
	}
	m.seedDismissed()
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
					m.yourCallAnswered[questionKey{name, msg.ReplyTo}] = true
				}
			}
		}
	}
	// An answer is remembered while its question is loaded, even if the
	// answer itself left both lists.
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
				if msg.ID == "" || seen[k] || m.yourCallAnswered[k] || m.yourCallDismissed[k] || m.opts.YourCall.prior[k] || !confirmedMessage(msg) {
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
				rows = append(rows, yourCallRow{key: k, msg: msg, choices: c})
			}
		}
	}
	if f := m.yourCallFrame; f != nil {
		f.done, f.questions, f.gaps, f.order = true, rows, gaps, order
	}
	return rows, gaps, order
}

// sortYourCall orders boxes before questions, since a waiting agent stops
// until someone answers, then each group oldest first. Boxes reported at the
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

// yourCallCount is the number of requests the view lists now.
func (m *Model) yourCallCount() int {
	rows, _ := m.yourCallRows()
	return len(rows)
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
	if why := m.opts.YourCall.Unavailable; why != "" {
		m.opts.YourCall.Unavailable = "" // said once
		m.say(levelWarn, "Earlier dismissals are not remembered: "+why)
	}
}

// seedDismissed starts the dismissed list from the remembered one.
func (m *Model) seedDismissed() {
	if m.yourCallDismissed != nil {
		return
	}
	m.yourCallDismissed = map[questionKey]bool{}
	for _, d := range m.opts.YourCall.Dismissed {
		m.yourCallDismissed[questionKey{d.Channel, d.ID}] = true
	}
}

// yourCallRemembered takes a write's answer: the whole list (what another
// window dismissed hides here too), or why nothing was remembered. An
// answer for another room or person (the session changed meanwhile) is not
// applied.
func (m *Model) yourCallRemembered(msg DismissSavedMsg) {
	if msg.Scope != m.opts.YourCall.Scope {
		return
	}
	if msg.Err != nil {
		m.say(levelWarn, "Dismissed here; not remembered: "+oneLine(msg.Err.Error()))
		return
	}
	m.seedDismissed()
	for _, d := range msg.Dismissed {
		m.yourCallDismissed[questionKey{d.Channel, d.ID}] = true
	}
}

// setYourCall installs a new session's remembered dismissals. The same room
// and person keep what this run dismissed too; another starts from its own
// list alone, empty when it could not be read, and says why.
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
		m.yourCallDismissed, m.yourCallAnswered = nil, nil
	}
	m.seedDismissed()
	for _, d := range yc.Dismissed {
		m.yourCallDismissed[questionKey{d.Channel, d.ID}] = true
	}
	if why := yc.Unavailable; why != "" && m.yourCall != nil {
		m.opts.YourCall.Unavailable = "" // said now
		m.say(levelWarn, "Earlier dismissals are not remembered: "+why)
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
		o.sel, o.action, o.prepared, o.conflict, o.open = questionKey{}, -1, nil, nil, false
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

// withdrawElsewhere drops the view's pending action for any row but the
// selected one: a reply prepared from here stays prepared, inert, in its
// channel, but no key, paste or click here reaches it any more.
func (m *Model) withdrawElsewhere() {
	o := m.yourCall
	if o.prepared != nil && *o.prepared != o.sel {
		m.say(levelInfo, "The reply stays prepared in "+o.prepared.channel)
		o.prepared = nil
	}
	if o.conflict != nil && *o.conflict != o.sel {
		o.conflict = nil
	}
}

// preparedShown reports whether the view's prepared reply belongs to the
// row it shows selected now.
func (m *Model) preparedShown() bool {
	rows, _ := m.yourCallRows()
	m.yourCallSelected(rows)
	if len(rows) == 0 {
		m.yourCall.prepared, m.yourCall.conflict = nil, nil
	}
	return m.yourCall.prepared != nil
}

type yourCallAction struct{ id, label string }

// yourCallActions are a selected row's actions: its choices, Write a reply,
// Open message and Dismiss.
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
	for _, label := range r.choices.Labels {
		out = append(out, yourCallAction{"choice:" + label, label})
	}
	return append(out, yourCallAction{"write", writeReplyLabel}, yourCallAction{"open", "Open message"}, yourCallAction{"dismiss", "Dismiss"})
}

// yourCallHeading is the view's name and count, for the top band and picker.
func (m *Model) yourCallHeading() string {
	return fmt.Sprintf("%s (%d)", yourCallTitle, m.yourCallCount())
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
	rows, _ := m.yourCallRows()
	i, ok := m.yourCallSelected(rows)
	// Text while a reply prepared here waits: the person chose to edit it,
	// in its channel, keeping what they typed.
	if k.Text != "" && (k.Code == 0 || k.Code == tea.KeyExtended || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta|tea.ModHyper) == 0) {
		if o.prepared != nil {
			return m.editPreparedFromYourCall(k.Text), true
		}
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
		if o.prepared != nil {
			return m.editPreparedFromYourCall(""), true
		}
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 && !listOnly {
			o.action = (o.action + 1) % n
			o.detailPinned = false
		}
	case "enter", "space":
		if o.prepared != nil || !ok || k.IsRepeat {
			return nil, true // a prepared reply waits for a deliberate edit
		}
		if listOnly {
			m.openYourCallRequest()
			return nil, true
		}
		return m.runYourCallSelected(), true
	case "esc":
		// Only a reply prepared for the row shown now is discarded; with
		// that row gone (answered elsewhere) Esc closes and keeps it.
		if m.preparedShown() {
			m.discardYourCallPrepared()
			return nil, true
		}
		if o.open && !m.yourCallSplit() {
			m.yourCallBackToList() // on the same request
			return nil, true
		}
		m.leaveYourCall()
	case "ctrl+p":
		// The panel is not drawn over the view: its setting changes, and
		// shows when the view closes.
		m.toggleParticipants()
		shown := m.rosterOpen
		if panelWidth(m.width) == 0 {
			shown = m.rosterOverlay
		}
		if shown {
			m.say(levelInfo, "The participants panel shows when "+yourCallTitle+" closes")
		} else {
			m.say(levelInfo, "The participants panel stays hidden when "+yourCallTitle+" closes")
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
		// The link lets go of a reply prepared here, as choosing another
		// request does: it stays prepared, inert, in its channel, and the
		// list is an ordinary list again.
		if o.prepared != nil {
			m.say(levelInfo, "The reply stays prepared in "+o.prepared.channel)
			o.prepared = nil
		}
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
	case id == "dismiss":
		m.seedDismissed()
		m.yourCallDismissed[r.key] = true
		o.action = 0
		if remember := m.opts.YourCall.Dismiss; remember != nil {
			m.say(levelInfo, "Dismissed; nothing was sent")
			return remember(r.key.channel, r.key.id)
		}
		m.say(levelInfo, "Dismissed here; nothing was sent")
	case id == "write" || strings.HasPrefix(id, "choice:"):
		label := strings.TrimPrefix(id, "choice:")
		if id == "write" {
			label = ""
		} else if !slices.Contains(r.choices.Labels, label) {
			m.say(levelWarn, "That choice is no longer offered")
			return nil
		}
		return m.prepareFromYourCall(r, label)
	}
	return nil
}

// prepareFromYourCall prepares a reply in the question's channel without
// showing that channel: the view stays as it is, and Enter stays inert
// until the person edits the reply. A channel already holding a draft or
// another reply keeps it: the row offers Open existing draft and Back.
func (m *Model) prepareFromYourCall(r yourCallRow, label string) tea.Cmd {
	o := m.yourCall
	v := m.views[r.key.channel]
	if !m.yourCallChannel(v) {
		m.say(levelWarn, "Not in "+r.key.channel+" any more; nothing was prepared")
		return nil
	}
	if v.editor.text != "" || len(v.editor.folds) > 0 || v.replyTo != "" && v.replyTo != r.key.id {
		k := r.key
		o.conflict, o.action = &k, 0
		m.say(levelWarn, r.key.channel+" has a draft; kept")
		return nil
	}
	ok := false
	m.within(r.key.channel, func() {
		for _, list := range v.lists() {
			for i := range list {
				if list[i].ID == r.key.id {
					msg := list[i]
					ok = m.prepareReply(&msg, label)
					return
				}
			}
		}
	})
	if ok {
		k := r.key
		o.prepared = &k
		m.say(levelInfo, "Reply prepared in "+r.key.channel)
	}
	return nil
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

// editPreparedFromYourCall shows the prepared reply's channel for editing,
// with text typed so far. A channel left meanwhile, or a reply no longer
// prepared there, is withdrawn: nothing is joined, edited or sent.
func (m *Model) editPreparedFromYourCall(text string) tea.Cmd {
	if !m.preparedShown() {
		return nil
	}
	k := *m.yourCall.prepared
	v := m.views[k.channel]
	if !m.yourCallChannel(v) || !v.prepared || v.replyTo != k.id {
		m.yourCall.prepared = nil
		m.say(levelWarn, "That prepared reply is gone; nothing was changed")
		return nil
	}
	m.showFromYourCall(k.channel)
	m.enterEditing()
	if text != "" {
		m.edit(m.editor.insert(text))
		m.refreshSuggest()
	}
	return nil
}

// yourCallPaste is a paste while the view is open: it edits a reply prepared
// from here, in its channel, and nothing else.
func (m *Model) yourCallPaste(text string) {
	if m.actHold != "" {
		return // held: nothing acts until Ctrl+] or a click
	}
	if m.acting && m.peekHandle != nil {
		m.peekHandle.Send(PeekInput{Paste: text})
		return
	}
	if !m.preparedShown() {
		m.say(levelInfo, "Nothing to paste into here · Esc returns to "+m.name)
		return
	}
	m.editPreparedFromYourCall("")
	if m.yourCall == nil {
		start := m.editor.cursor
		if err := m.editor.insert(text); err != nil {
			m.edit(err)
		} else {
			m.editor.foldPaste(start)
		}
		m.refreshSuggest()
	}
}

// discardYourCallPrepared drops a reply prepared from the view and not edited.
func (m *Model) discardYourCallPrepared() {
	k := *m.yourCall.prepared
	m.yourCall.prepared = nil
	m.within(k.channel, func() {
		if m.prepared && m.replyTo == k.id {
			m.discardPrepared()
		}
	})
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
	if !ok || pressed.Kind != actYourCall || act != pressed || o.prepared != nil && act.Value != "row" && act.Value != "list" {
		// A prepared reply waits for a deliberate edit; a list row and the
		// link back to the list (below the split) still work, leaving that
		// reply inert in its channel.
		return nil
	}
	rows, _ := m.yourCallRows()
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
	case o.prepared != nil:
		return [][2]string{{"Tab/type", "edit"}, {"Esc", "discard"}, {"Ctrl+G", "channels"}}
	case o.conflict != nil:
		esc := [2]string{"Esc", "close"}
		if o.open && !m.yourCallSplit() {
			esc = [2]string{"Esc", "list"}
		}
		return [][2]string{{"←→", "action"}, {"Enter", "run"}, esc}
	}
	rows, _ := m.yourCallRows()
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
	if o.open && !m.yourCallSplit() {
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
	rows, _ := m.yourCallRows()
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
