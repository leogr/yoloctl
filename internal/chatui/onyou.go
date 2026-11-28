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
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// The view of requests waiting on this person. Its label is a placeholder
// leogr may rename; the ID and command stay stable so references to the
// view survive a rename.
const (
	onYouTitle   = "On you"
	onYouViewID  = "on-you"
	onYouCommand = "/waiting"
)

// questionKey names one question: its channel and server message ID.
type questionKey struct{ channel, id string }

// onYouRow is one request in the view.
type onYouRow struct {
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
	return questionKey{"", "term:" + account + "\x00" + l.BoxID + "\x00" + strconv.FormatUint(l.Generation, 10) + "\x00" + l.Holder}
}

// onYouState is the open view. It owns no channel state: opening and
// closing it leaves every channel's unread counts, reading position,
// selection, filter and draft as they were.
type onYouState struct {
	sel      questionKey // the selected row, kept by identity
	action   int         // the focused action of the selected row
	scroll   int
	prepared *questionKey // a reply prepared from here, not yet edited
	// conflict is a row whose choice met an existing draft in its channel:
	// it offers Open existing draft and Back instead of its choices.
	conflict *questionKey
	rows     []transcriptRow
	top      int
	pinned   bool // the wheel moved the view: keep its scroll
	focusRow int  // the row holding the focused action, kept in view
	// press is the action under the last mouse press: a click acts on its
	// release over the same action, as everywhere else.
	press action
	model *Model // for the live screen's state
}

// actOnYou runs one of a row's actions (value: the action, extra: the row's
// key as channel NUL id).
const actOnYou actionKind = 18

func (k questionKey) extra() string { return k.channel + "\x00" + k.id }

func parseQuestionKey(s string) questionKey {
	channel, id, _ := strings.Cut(s, "\x00")
	return questionKey{channel, id}
}

// leadingRecipient is the nickname a message addresses first and alone: the
// first token of its first nonblank line is @name, and no second @mention
// follows it directly. A mention anywhere else addresses nobody personally.
func leadingRecipient(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimLeft(line, " \t")
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "@") {
			return ""
		}
		end := 1
		for end < len(line) && nickByte(line[end]) {
			end++
		}
		if end == 1 || strings.HasPrefix(strings.TrimLeft(line[end:], " \t,:;"), "@") {
			return ""
		}
		return line[1:end]
	}
	return ""
}

// onYouChannel reports whether a channel's questions are listed and can be
// answered: one with confirmed membership, or the legacy single channel.
func (m *Model) onYouChannel(v *channelView) bool {
	return v != nil && !v.deleted && (v.membership == "joined" || v.membership == "" && strings.EqualFold(v.name, m.opts.Channel))
}

// observeAnswer remembers this account's confirmed reply as it enters loaded
// history, whether or not the view is open, so the question it answers stays
// closed while it remains loaded.
func (m *Model) observeAnswer(msg Message) {
	if msg.ReplyTo == "" || msg.ID == "" || m.opts.Account == "" || msg.Account != m.opts.Account || !confirmedMessage(msg) {
		return
	}
	if m.onYouAnswered == nil {
		m.onYouAnswered = map[questionKey]bool{}
	}
	m.onYouAnswered[questionKey{m.name, msg.ReplyTo}] = true
}

// onYouRows lists the questions waiting on this person in the loaded
// history of every joined channel, oldest first, and the channels whose
// older history is not loaded. A question is a confirmed message from
// another authenticated account that ends with a choices block and is
// addressed first and alone to this account. It leaves the list when this
// account's confirmed reply to it is witnessed, on a local Dismiss, or with
// the channel.
func (m *Model) onYouRows() (rows []onYouRow, gaps []string) {
	rows = m.terminalRows(time.Now())
	if m.opts.Account == "" {
		sortOnYou(rows, nil)
		return rows, nil
	}
	if m.onYouAnswered == nil {
		m.onYouAnswered = map[questionKey]bool{}
	}
	b := m.bindings()
	loaded := map[questionKey]bool{}
	order := map[string]int{}
	for i, name := range m.order {
		order[name] = i
		v := m.views[name]
		if !m.onYouChannel(v) {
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
					m.onYouAnswered[questionKey{name, msg.ReplyTo}] = true
				}
			}
		}
	}
	// An answer is remembered while its question is loaded, even if the
	// answer itself left both lists.
	for k := range m.onYouAnswered {
		if !loaded[k] {
			delete(m.onYouAnswered, k)
		}
	}
	seen := map[questionKey]bool{}
	for _, name := range m.order {
		v := m.views[name]
		if !m.onYouChannel(v) {
			continue
		}
		for _, list := range v.lists() {
			for _, msg := range list {
				k := questionKey{name, msg.ID}
				if msg.ID == "" || seen[k] || m.onYouAnswered[k] || m.onYouDismissed[k] || !confirmedMessage(msg) {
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
				to := leadingRecipient(msg.Text)
				if to == "" || strings.EqualFold(to, "all") || strings.EqualFold(to, "here") {
					continue
				}
				if a, state := b.resolve(to); state != nameUnique || a != m.opts.Account {
					continue
				}
				rows = append(rows, onYouRow{key: k, msg: msg, choices: c})
			}
		}
	}
	sortOnYou(rows, order)
	return rows, gaps
}

func sortOnYou(rows []onYouRow, order map[string]int) {
	slices.SortStableFunc(rows, func(a, b onYouRow) int {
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
func (m *Model) terminalRows(now time.Time) []onYouRow {
	var rows []onYouRow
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
		rows = append(rows, onYouRow{key: terminalKey(account, rt.Launch), msg: Message{Time: st.At},
			wait: &terminalWait{account: account, name: w.name, state: st, launch: rt.Launch, unavailable: unavailable}})
	}
	return rows
}

// waitLabel is a terminal wait's short reason.
func waitLabel(kind string) string {
	switch kind {
	case StateWaitingPermission:
		return "Permission"
	case StateWaitingInput:
		return "Input"
	}
	return "Dialog"
}

func confirmedMessage(msg Message) bool {
	return msg.Delivery == "" || msg.Delivery == Confirmed
}

// onYouCount is the number of requests the view lists now.
func (m *Model) onYouCount() int {
	rows, _ := m.onYouRows()
	return len(rows)
}

// openOnYou shows the view. It is the one entry point, for the picker, the
// command and any later reference to the view by its ID.
// The channel's selection and focus stay as they were.
func (m *Model) openOnYou() {
	if m.onYou == nil {
		m.onYou = &onYouState{model: m}
	}
	m.overlay = nil
	m.suggest = nil
	m.clearNotice()
}

// closeOnYou ends the view. Arrivals while it covered the channel stay
// unread until that channel is shown (leaveOnYou, or a later switch).
func (m *Model) closeOnYou() {
	m.onYou = nil
	m.touch()
}

// leaveOnYou closes the view onto the channel it covered, now shown again:
// at the latest, what arrived meanwhile is read.
func (m *Model) leaveOnYou() {
	m.closeOnYou()
	if m.follow {
		m.unread, m.unreadMentions = 0, 0
	}
}

// onYouSelected returns the selected row and its index, keeping the
// selection by identity; a selection that left the list moves to the row
// now at its place.
func (m *Model) onYouSelected(rows []onYouRow) (int, bool) {
	o := m.onYou
	if len(rows) == 0 {
		// Nothing to act on: a pending action is withdrawn, so Esc closes.
		o.sel, o.action, o.prepared, o.conflict = questionKey{}, 0, nil, nil
		return -1, false
	}
	i := slices.IndexFunc(rows, func(r onYouRow) bool { return r.key == o.sel })
	if i < 0 {
		i, o.sel, o.action = 0, rows[0].key, 0
	}
	m.withdrawElsewhere()
	return i, true
}

// withdrawElsewhere drops the view's pending action for any row but the
// selected one: a reply prepared from here stays prepared, inert, in its
// channel, but no key, paste or click here reaches it any more.
func (m *Model) withdrawElsewhere() {
	o := m.onYou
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
	rows, _ := m.onYouRows()
	m.onYouSelected(rows)
	if len(rows) == 0 {
		m.onYou.prepared, m.onYou.conflict = nil, nil
	}
	return m.onYou.prepared != nil
}

type onYouAction struct{ id, label string }

// onYouActions are a selected row's actions: its choices, Write a reply,
// Open message and Dismiss.
func (o *onYouState) actions(r onYouRow) []onYouAction {
	if r.wait != nil {
		if r.wait.unavailable {
			return nil
		}
		if o.model != nil && o.model.acting {
			return []onYouAction{{"back", "Back"}, {"attach", "Full session"}}
		}
		if o.model != nil && o.model.livePeek() {
			return []onYouAction{{"act", "Act here"}, {"attach", "Attach to this session"}}
		}
		return []onYouAction{{"attach", "Attach to this session"}}
	}
	if o.conflict != nil && *o.conflict == r.key {
		return []onYouAction{{"open-draft", "Open existing draft"}, {"back", "Back"}}
	}
	out := make([]onYouAction, 0, len(r.choices.Labels)+3)
	for _, label := range r.choices.Labels {
		out = append(out, onYouAction{"choice:" + label, label})
	}
	return append(out, onYouAction{"write", writeReplyLabel}, onYouAction{"open", "Open message"}, onYouAction{"dismiss", "Dismiss"})
}

// onYouTranscript lays out the view's rows for width: one line per request,
// the selected one followed by its context, prompt and actions.
func (m *Model) onYouTranscript(width int) []transcriptRow {
	t := m.theme
	o := m.onYou
	rows, gaps := m.onYouRows()
	selected, _ := m.onYouSelected(rows)
	o.focusRow = -1
	var out []transcriptRow
	plain := func(text string, st spaceview.Style) transcriptRow {
		return transcriptRow{kind: rowDecor, runs: []run{deco("  ", spaceview.Style{}), deco(truncate(m.widthMethod, text, max(width-3, 1), "…"), st)}}
	}
	if m.actHold != "" {
		// Held after Act here ended by itself: Ctrl+] first, so a narrow
		// pane still shows the way back.
		st := spaceview.Style{FG: t.Label}
		if m.actHoldWarn {
			st = spaceview.Style{FG: t.Warn, Bold: true}
		}
		out = append(out, plain("Ctrl+] back · "+m.actHold, st))
	}
	if len(rows) == 0 {
		out = append(out, plain("No requests in loaded chat or current agent reports.", spaceview.Style{FG: t.Dim}))
	}
	for i, r := range rows {
		mark := deco("  ", spaceview.Style{})
		if i == selected {
			mark = deco("▌ ", spaceview.Style{FG: t.Brand})
		}
		var w who
		where, what := r.key.channel, r.choices.Prompt
		if r.wait != nil {
			w = m.identify(m.opts.Identities[r.wait.account].Nick, r.wait.account)
			where, what = "terminal", waitLabel(r.wait.state.Kind)
		} else {
			w = m.author(&r.msg)
		}
		head := []run{mark,
			deco(fitPlain(m.widthMethod, w.name, 12), spaceview.Style{FG: w.color, Bold: true}), deco(" ", spaceview.Style{}),
			deco(fitPlain(m.widthMethod, where, 12), spaceview.Style{FG: t.Room}), deco(" ", spaceview.Style{}),
		}
		head = append(head, deco(truncate(m.widthMethod, what, max(width-runsWidth(m.widthMethod, head)-1, 1), "…"), spaceview.Style{FG: t.Text}))
		out = append(out, transcriptRow{key: r.key.extra(), kind: rowDecor, runs: head})
		if i != selected {
			continue
		}
		if r.wait != nil && r.wait.unavailable {
			out = append(out, plain("    "+w.name+" · status unavailable", spaceview.Style{FG: t.Dim}))
		} else if r.wait != nil {
			out = append(out, plain("    "+w.name+" is "+stateText(r.wait.state), spaceview.Style{FG: t.Text, Bold: true}))
			for _, row := range m.peekView(width) { // the selected row's own preview
				row.key = r.key.extra()
				out = append(out, row)
			}
		}
		if context := r.choices.Context; context != "" {
			for n, line := range strings.Split(context, "\n") {
				if n == 3 {
					out = append(out, plain("    …", spaceview.Style{FG: t.Dim}))
					break
				}
				out = append(out, plain("    "+line, spaceview.Style{FG: t.Dim}))
			}
		}
		if r.wait == nil {
			out = append(out, plain("    "+r.choices.Prompt, spaceview.Style{FG: t.Text, Bold: true}))
		}
		var cur []run
		used := 4
		flush := func() {
			if len(cur) > 0 {
				out = append(out, transcriptRow{key: r.key.extra(), kind: rowDecor, runs: append([]run{deco("    ", spaceview.Style{})}, cur...)})
				cur, used = nil, 4
			}
		}
		for n, a := range o.actions(r) {
			text := " " + truncate(m.widthMethod, a.label, max(width-8, 1), "…") + " "
			cw := m.widthMethod.StringWidth(text)
			if used > 4 && used+1+cw > width {
				flush()
			}
			if used > 4 {
				cur = append(cur, deco(" ", spaceview.Style{}))
				used++
			}
			st := spaceview.Style{FG: t.Text, BG: t.Surface, Bold: strings.HasPrefix(a.id, "choice:")}
			if n == o.action {
				st = spaceview.Style{FG: t.Bright, BG: t.Brand, Bold: true}
				o.focusRow = len(out) // flush appends cur as this row
			}
			cur = append(cur, run{Text: text, Style: st, Act: action{Kind: actOnYou, Value: a.id, Extra: r.key.extra()}})
			used += cw
		}
		flush()
		if o.prepared != nil && *o.prepared == r.key {
			out = append(out, plain("Tab edits, then Enter · Esc discards", spaceview.Style{FG: t.Label}))
		}
		out = append(out, transcriptRow{kind: rowSpacer})
	}
	if m.runtimeErr != "" {
		out = append(out, plain("Agent reports unavailable: "+m.runtimeErr, spaceview.Style{FG: t.Faint}))
	}
	if len(gaps) > 0 {
		out = append(out, transcriptRow{kind: rowSpacer}, plain("Loaded history only: older messages in "+strings.Join(gaps, ", ")+" are not loaded", spaceview.Style{FG: t.Faint}))
	}
	return out
}

// onYouHeading is the view's name and count, for the top band and picker.
func (m *Model) onYouHeading() string {
	return fmt.Sprintf("%s (%d)", onYouTitle, m.onYouCount())
}

// onYouKey routes a key while the view is open. It reports whether the key
// was handled; other keys (global shortcuts) keep working.
func (m *Model) onYouKey(k tea.KeyPressMsg, key string) (tea.Cmd, bool) {
	o := m.onYou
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
	rows, _ := m.onYouRows()
	i, ok := m.onYouSelected(rows)
	// Text while a reply prepared here waits: the person chose to edit it,
	// in its channel, keeping what they typed.
	if k.Text != "" && (k.Code == 0 || k.Code == tea.KeyExtended || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta|tea.ModHyper) == 0) {
		if o.prepared != nil {
			return m.editPreparedFromOnYou(k.Text), true
		}
		return nil, true
	}
	switch key {
	case "up":
		if ok && i > 0 {
			o.sel, o.action, o.pinned = rows[i-1].key, 0, false
			m.withdrawElsewhere()
		}
	case "down":
		if ok && i < len(rows)-1 {
			o.sel, o.action, o.pinned = rows[i+1].key, 0, false
			m.withdrawElsewhere()
		}
	case "left", "shift+tab":
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 {
			o.action = (max(o.action, 0) + n - 1) % n
		}
	case "right":
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 {
			o.action = (o.action + 1) % n
		}
	case "shift+left", "shift+right", "shift+up", "shift+down":
		m.panPeek(key) // the preview's window, locally
	case "tab":
		if o.prepared != nil {
			return m.editPreparedFromOnYou(""), true
		}
		if n := len(o.actions(rowAt(rows, i))); ok && n > 0 {
			o.action = (o.action + 1) % n
		}
	case "enter", "space":
		if o.prepared != nil || !ok || k.IsRepeat {
			return nil, true // a prepared reply waits for a deliberate edit
		}
		return m.runOnYouSelected(), true
	case "esc":
		// Only a reply prepared for the row shown now is discarded; with
		// that row gone (answered elsewhere) Esc closes and keeps it.
		if m.preparedShown() {
			m.discardOnYouPrepared()
			return nil, true
		}
		m.leaveOnYou()
	case "ctrl+c", "ctrl+g", "ctrl+p":
		return nil, false // quit, the picker and the panel work as anywhere
	case "alt+left", "alt+right", "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9":
		m.closeOnYou() // channel navigation leaves the view
		return nil, false
	}
	return nil, true
}

// runOnYou runs one action of a row.
func (m *Model) runOnYou(r onYouRow, id string) tea.Cmd {
	o := m.onYou
	switch {
	case id == "open":
		m.closeOnYou()
		return m.showMessage(r.key.id)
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
		if m.onYouDismissed == nil {
			m.onYouDismissed = map[questionKey]bool{}
		}
		m.onYouDismissed[r.key] = true
		o.action = 0
		m.say(levelInfo, "Dismissed here; nothing was sent")
	case id == "write" || strings.HasPrefix(id, "choice:"):
		label := strings.TrimPrefix(id, "choice:")
		if id == "write" {
			label = ""
		} else if !slices.Contains(r.choices.Labels, label) {
			m.say(levelWarn, "That choice is no longer offered")
			return nil
		}
		return m.prepareFromOnYou(r, label)
	}
	return nil
}

// prepareFromOnYou prepares a reply in the question's channel without
// showing that channel: the view stays as it is, and Enter stays inert
// until the person edits the reply. A channel already holding a draft or
// another reply keeps it: the row offers Open existing draft and Back.
func (m *Model) prepareFromOnYou(r onYouRow, label string) tea.Cmd {
	o := m.onYou
	v := m.views[r.key.channel]
	if !m.onYouChannel(v) {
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
	m.onYou.conflict = nil
	if !m.onYouChannel(v) {
		m.say(levelWarn, "Not in "+k.channel+" any more; nothing was opened")
		return
	}
	m.showFromOnYou(k.channel)
	m.held = true
	m.say(levelInfo, "Your draft in "+k.channel+": Tab or type to edit it · Esc keeps it")
}

// editPreparedFromOnYou shows the prepared reply's channel for editing,
// with text typed so far. A channel left meanwhile, or a reply no longer
// prepared there, is withdrawn: nothing is joined, edited or sent.
func (m *Model) editPreparedFromOnYou(text string) tea.Cmd {
	if !m.preparedShown() {
		return nil
	}
	k := *m.onYou.prepared
	v := m.views[k.channel]
	if !m.onYouChannel(v) || !v.prepared || v.replyTo != k.id {
		m.onYou.prepared = nil
		m.say(levelWarn, "That prepared reply is gone; nothing was changed")
		return nil
	}
	m.showFromOnYou(k.channel)
	m.enterEditing()
	if text != "" {
		m.edit(m.editor.insert(text))
		m.refreshSuggest()
	}
	return nil
}

// onYouPaste is a paste while the view is open: it edits a reply prepared
// from here, in its channel, and nothing else.
func (m *Model) onYouPaste(text string) {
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
	m.editPreparedFromOnYou("")
	if m.onYou == nil {
		start := m.editor.cursor
		if err := m.editor.insert(text); err != nil {
			m.edit(err)
		} else {
			m.editor.foldPaste(start)
		}
		m.refreshSuggest()
	}
}

// discardOnYouPrepared drops a reply prepared from the view and not edited.
func (m *Model) discardOnYouPrepared() {
	k := *m.onYou.prepared
	m.onYou.prepared = nil
	m.within(k.channel, func() {
		if m.prepared && m.replyTo == k.id {
			m.discardPrepared()
		}
	})
}

// onYouAt is the row and action under a body cell.
func (m *Model) onYouAt(x, y int) (questionKey, action, bool) {
	o := m.onYou
	i := o.scroll + y - o.top
	if i < 0 || i >= len(o.rows) || o.rows[i].key == "" {
		return questionKey{}, action{}, false
	}
	return parseQuestionKey(o.rows[i].key), markdownview.ActionAt(m.widthMethod, o.rows[i].runs, x), true
}

// onYouPress records the action under a press; nothing runs yet.
func (m *Model) onYouPress(x, y int) {
	o := m.onYou
	if m.actHold != "" {
		m.releaseHold() // the click returns to the list and does nothing else
		o.press = action{}
		return
	}
	k, act, ok := m.onYouAt(x, y)
	o.press = action{}
	if m.acting {
		// A click on the live screen, or anywhere outside the rows, keeps
		// the keyboard on the session. Back and Full session stay as they
		// are from press to release, which runs them; a click on another
		// row is the person's own way out (it leaves, with no hold).
		if !ok || k == o.sel {
			if ok && act.Kind == actOnYou {
				o.press = act
			}
			return
		}
		m.acting = false
		m.clearNotice()
	}
	if !ok {
		return
	}
	if act.Kind == actOnYou {
		o.press = act
		return
	}
	if o.prepared == nil {
		o.sel, o.action, o.pinned = k, 0, false
	}
}

// onYouRelease runs the pressed action when the release is over it.
func (m *Model) onYouRelease(x, y int) tea.Cmd {
	o := m.onYou
	pressed := o.press
	o.press = action{}
	k, act, ok := m.onYouAt(x, y)
	if !ok || pressed.Kind != actOnYou || act != pressed || o.prepared != nil {
		return nil // a prepared reply waits for a deliberate edit
	}
	rows, _ := m.onYouRows()
	j := slices.IndexFunc(rows, func(r onYouRow) bool { return r.key == k })
	if j < 0 {
		return nil
	}
	o.sel = k
	for n, a := range o.actions(rows[j]) {
		if a.id == act.Value {
			o.action = n
		}
	}
	return m.runOnYou(rows[j], act.Value)
}

// place keeps the selected request in view, unless the wheel moved the
// view since, and clamps the scroll to the rows.
func (o *onYouState) place(rows []transcriptRow, height int) int {
	if !o.pinned && o.sel.id != "" {
		head := slices.IndexFunc(rows, func(r transcriptRow) bool { return r.key == o.sel.extra() })
		if head >= 0 {
			// The focused action first, then as much of its request above it.
			if f := o.focusRow; f >= head && f < len(rows) && f >= o.scroll+height {
				o.scroll = f - height + 1
			}
			if head < o.scroll && o.focusRow-head < height {
				o.scroll = head
			}
		}
	}
	o.scroll = max(min(o.scroll, len(rows)-height), 0)
	return o.scroll
}

// OpenView shows the chat view named by its stable ID, reporting whether
// the ID names one: the entry point for a later command or reference.
func (m *Model) OpenView(id string) bool {
	if id != onYouViewID {
		return false
	}
	m.openOnYou()
	return true
}

// onYouHints are the keys the composer and footer describe while the view
// covers the channel: the view takes every key, and no draft is edited here.
func (m *Model) onYouHints() (placeholder string, keys [][2]string) {
	o := m.onYou
	switch {
	case m.actHold != "":
		return "Ctrl+] back · " + m.actHold, [][2]string{{"Ctrl+]", "back"}}
	case m.acting:
		return "Keys go to the session · Ctrl+] back", [][2]string{{"Ctrl+]", "back"}}
	case o.prepared != nil:
		return "Prepared · Tab edit · Esc discard",
			[][2]string{{"Tab/type", "edit"}, {"Esc", "discard"}, {"Ctrl+G", "channels"}}
	case o.conflict != nil:
		return o.conflict.channel + " has a draft · Open it or go Back",
			[][2]string{{"←→", "action"}, {"Enter", "run"}, {"Esc", "close"}}
	}
	rows, _ := m.onYouRows()
	i, ok := m.onYouSelected(rows)
	switch {
	case !ok:
		return onYouTitle + " · no requests", [][2]string{{"Esc", "close"}}
	case len(o.actions(rows[i])) == 0:
		// Nothing to run on this row: offer only what works.
		return onYouTitle + " · no action for this request",
			[][2]string{{"↑↓", "request"}, {"Esc", "close"}}
	}
	return onYouTitle + " · Enter runs the focused action",
		[][2]string{{"↑↓", "request"}, {"←→", "action"}, {"Enter", "run"}, {"Esc", "close"}}
}

// showFromOnYou closes the view onto channel: the covered channel itself
// is then read at the latest, like Esc; another keeps its unread.
func (m *Model) showFromOnYou(channel string) {
	if channel == m.name {
		m.leaveOnYou()
		return
	}
	m.closeOnYou()
	m.switchTo(channel)
}

// runOnYouSelected runs the selected row's focused action, as Enter does.
func (m *Model) runOnYouSelected() tea.Cmd {
	rows, _ := m.onYouRows()
	i, ok := m.onYouSelected(rows)
	if !ok {
		return nil
	}
	actions := m.onYou.actions(rows[i])
	if len(actions) == 0 || m.onYou.action < 0 {
		return nil // nothing focused: a new choice comes first
	}
	return m.runOnYou(rows[i], actions[min(m.onYou.action, len(actions)-1)].id)
}

// rowAt is rows[i], or a zero row when i is out of range.
func rowAt(rows []onYouRow, i int) onYouRow {
	if i < 0 || i >= len(rows) {
		return onYouRow{}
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
