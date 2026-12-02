package chatui

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A question's stage in Your call. A closed question is not listed.
type callStage int

const (
	stageOpen      callStage = iota
	stageResolving           // this account replied; it waits for a close
	// stageUnknown: newer messages of its channel are not loaded (the
	// question is only in a paged-back window), so a close or a reply may
	// be among them. It is not counted as open and offers no answer; Load
	// newer messages reads them (evidenceScan).
	stageUnknown
)

// lineStatusChip numbers a close mark's chip row after its body lines.
const lineStatusChip = 1 << 13

// statusResult is one message's parsed close mark, kept like choiceResult.
type statusResult struct {
	text string
	st   markdownview.Status
	ok   bool
}

// closeMarkOf is msg's close mark without a channel's cache: a message with
// images or a file is never a mark, as messageStatus and the transcript
// decide (every path that reads a mark uses one of the two).
func closeMarkOf(msg *Message) (markdownview.Status, bool) {
	if msg.Artifact != nil || len(msg.Attachments) > 0 || !strings.Contains(msg.Text, markdownview.StatusInfo) {
		return markdownview.Status{}, false
	}
	return markdownview.ParseStatus(msg.Text)
}

// messageStatus is msg's close mark, parsed once per text and kept by
// message like messageChoices (dropped with the messages the channel no
// longer holds). A message with images or a file is never a mark.
func (v *channelView) messageStatus(msg *Message) (markdownview.Status, bool) {
	if msg.Artifact != nil || len(msg.Attachments) > 0 || !strings.Contains(msg.Text, markdownview.StatusInfo) {
		return markdownview.Status{}, false
	}
	key := messageKey(*msg)
	if r, ok := v.statuses[key]; ok && r.text == msg.Text {
		return r.st, r.ok
	}
	st, ok := markdownview.ParseStatus(msg.Text)
	if v.statuses == nil {
		v.statuses = map[string]statusResult{}
	}
	v.statuses[key] = statusResult{msg.Text, st, ok}
	held := 0
	for _, list := range v.lists() {
		held += len(list)
	}
	if len(v.statuses) > held+1 {
		for k := range v.statuses {
			if k != key && !v.holdsKey(k) {
				delete(v.statuses, k)
			}
		}
	}
	return st, ok
}

// mayClose reports whether account may close the question q in channel:
// its raiser (q's author), a human member (the person included), or an
// account that has held operator in that channel at any time. Authority is
// the authenticated account, never a nickname.
func (m *Model) mayClose(channel string, q Message, account string) bool {
	switch {
	case account == "":
		return false
	case account == q.Account, account == m.opts.Account, m.opts.Identities[account].Human:
		return true
	}
	return m.opts.YourCall.OperatorsEver[channel][account]
}

// closingMark is msg's close mark when it closes the question q in channel.
// msg may be anywhere in q's channel (leogr): it closes q when its mark
// names q by its reference, it is confirmed, and its author may close q.
func (m *Model) closingMark(v *channelView, channel string, q Message, msg *Message) (markdownview.Status, bool) {
	if q.ID == "" || !confirmedMessage(*msg) || q.Account == "" {
		return markdownview.Status{}, false
	}
	st, ok := v.messageStatus(msg)
	if !ok {
		return markdownview.Status{}, false
	}
	if ref, named := shareRefOf(q.ID); !named || st.Ref != ref {
		return markdownview.Status{}, false
	}
	if _, question := v.messageChoices(&q); !question || !m.mayClose(channel, q, msg.Account) {
		return markdownview.Status{}, false
	}
	return st, true
}

// shownClose is the close mark msg carries in the shown channel when it
// closes the loaded question it names; the transcript then shows its reason
// and a chip instead of the fence. Anything else (no such question loaded
// here, another message, a sender who may not close it) stays the Markdown
// it is.
func (m *Model) shownClose(msg *Message) (markdownview.Status, bool) {
	v := m.channelView
	if v == nil {
		return markdownview.Status{}, false
	}
	st, ok := v.messageStatus(msg)
	if !ok {
		return markdownview.Status{}, false
	}
	q, loaded := v.namedMessage(st.Ref)
	if !loaded {
		return markdownview.Status{}, false
	}
	st, ok = m.closingMark(v, m.name, q, msg)
	if !ok {
		return markdownview.Status{}, false
	}
	// A close is final: only the first allowed close of q is one; a later
	// mark for it stays the Markdown it is. First is by server time, then
	// by place in the channel (message IDs are random, so they order
	// nothing).
	first := (*Message)(nil)
	for _, list := range v.lists() {
		for i := range list {
			other := &list[i]
			if _, closes := m.closingMark(v, m.name, q, other); closes && (first == nil || other.Time.Before(first.Time)) {
				first = other
			}
		}
	}
	if first == nil || messageKey(*first) != messageKey(*msg) {
		return markdownview.Status{}, false
	}
	return st, true
}

// shareRefOf is a message's shared reference (compactRef); tests replace it,
// as their message IDs are short names rather than server IDs.
var shareRefOf = compactRef

// namedMessage is the loaded message whose shared reference is ref.
func (v *channelView) namedMessage(ref string) (Message, bool) {
	if v == nil {
		return Message{}, false
	}
	for _, list := range v.lists() {
		for _, msg := range list {
			if r, ok := shareRefOf(msg.ID); ok && r == ref {
				return msg, true
			}
		}
	}
	return Message{}, false
}

// statusChipRow is a close mark's chip, under its reason: "✓ Done" or
// "— Dismissed" with the closer's name. It is a decoration: never selected
// or copied; Alt+Y copies the original Markdown.
func (m *Model) statusChipRow(msg *Message, key string, st markdownview.Status, indent []run) transcriptRow {
	line := len(m.bodyCache[key].lines) + lineStatusChip
	t := m.theme
	label, fg := "✓ Done", t.OK
	if st.Outcome == markdownview.StatusDismissed {
		label, fg = "— Dismissed", t.Dim
	}
	name := m.identify(msg.Nick, msg.Account).name
	runs := append(slicesCloneRuns(indent), deco(label, spaceview.Style{FG: fg, Bold: true}), deco(" · "+oneLine(name), spaceview.Style{FG: t.Dim}))
	return transcriptRow{key: key, line: line, kind: rowDecor, runs: runs}
}

// questionClose is how the shown channel's question q was closed: its
// first allowed close mark (by server time, then by place in the channel)
// and that mark's message, or only that it closed (closer nil) when the
// close was witnessed or found by a scan and its mark is not loaded.
func (m *Model) questionClose(q *Message) (markdownview.Status, *Message, bool) {
	v := m.channelView
	if v == nil || q.ID == "" {
		return markdownview.Status{}, nil, false
	}
	var best *Message
	var bestSt markdownview.Status
	var bestAt time.Time
	for _, list := range v.lists() {
		for i := range list {
			st, ok := m.closingMark(v, m.name, *q, &list[i])
			if !ok {
				continue
			}
			at := list[i].Time
			if at.IsZero() {
				at = time.Now() // no server time: as the receipt path does
			}
			if best == nil || at.Before(bestAt) {
				best, bestSt, bestAt = &list[i], st, at
			}
		}
	}
	if best != nil {
		return bestSt, best, true
	}
	k := questionKey{m.name, q.ID}
	if _, ok := m.yourCallClosed[k]; ok {
		return markdownview.Status{}, nil, true
	}
	if sc := m.yourCallScans[k]; sc != nil && !sc.closeAt.IsZero() {
		return markdownview.Status{}, nil, true
	}
	return markdownview.Status{}, nil, false
}

// questionStage is q's stage from its loaded thread and the remembered
// replies and closes: closed once an allowed close mark replies to it (a
// close is final; later replies are discussion), in resolution when this
// account replied, Status not known when its newer messages are not loaded,
// otherwise open. closeAt is the close it found, remembered by the scan
// while q stays loaded; answer is this account's latest loaded reply.
func (m *Model) questionStage(v *channelView, channel string, q Message) (stage callStage, closed bool, closeAt time.Time, answer *Message) {
	thread, hole := questionThread(v, q)
	stamp := func(msg *Message) time.Time {
		if msg.Time.IsZero() {
			return time.Now() // no server time: as the receipt path does
		}
		return msg.Time
	}
	// A close may be anywhere in the channel: it names its question. The
	// first one closes it; a close is final.
	for _, list := range v.lists() {
		for i := range list {
			if _, ok := m.closingMark(v, channel, q, &list[i]); ok {
				if at := stamp(&list[i]); closeAt.IsZero() || at.Before(closeAt) {
					closeAt = at
				}
			}
		}
	}
	// An answer is this account's reply in the question's thread (a mark,
	// whatever it names, is no answer).
	var answerAt time.Time
	for i := range thread {
		msg := &thread[i]
		if msg.ReplyTo != q.ID || !confirmedMessage(*msg) || msg.Account != m.opts.Account {
			continue
		}
		if _, mark := v.messageStatus(msg); mark {
			continue
		}
		if at := stamp(msg); !at.Before(answerAt) {
			answerAt, answer = at, msg
		}
	}
	k := questionKey{channel, q.ID}
	if at, ok := m.yourCallClosed[k]; ok && (closeAt.IsZero() || at.Before(closeAt)) {
		closeAt = at
	}
	// What a completed evidence scan found stays with the scan, also once
	// the question and its replies left both lists and were loaded again.
	if sc := m.yourCallScans[k]; sc != nil {
		if !sc.closeAt.IsZero() && (closeAt.IsZero() || sc.closeAt.Before(closeAt)) {
			closeAt = sc.closeAt
		}
		if sc.answerAt.After(answerAt) {
			answerAt = sc.answerAt
		}
	}
	if at, ok := m.yourCallAnswered[k]; ok && at.After(answerAt) {
		answerAt = at
	}
	// The kept first answer (choiceAnswer) outlives the rows: an answered
	// question paged back in later is still answered.
	if a, ok := m.choiceAnswer(k); ok && answerAt.IsZero() {
		answerAt = a.at
		if answerAt.IsZero() {
			answerAt = time.Now()
		}
	}
	switch {
	case !closeAt.IsZero():
		// A close is final: the thread can go on as a discussion
		// (leogr, S2 skill review).
		return stageOpen, true, closeAt, nil
	case (hole || m.inReconnectGap(channel, q)) && !m.scanCovers(k):
		// What is known so far does not close it; the rest is not loaded.
		return stageUnknown, false, closeAt, answer
	case !answerAt.IsZero():
		return stageResolving, false, closeAt, answer
	}
	return stageOpen, false, closeAt, nil
}

// noteClose remembers the latest allowed close of k found by the scan.
func (m *Model) noteClose(k questionKey, at time.Time) {
	if m.yourCallClosed == nil {
		m.yourCallClosed = map[questionKey]time.Time{}
	}
	if old, ok := m.yourCallClosed[k]; !ok || at.Before(old) {
		m.yourCallClosed[k] = at // the first close counts: a close is final
	}
}

// The person's close actions in Your call.
const (
	closeAction   = "close"
	dismissAction = "dismiss-mark"
)

// closeMarkText is the reply the person's Close or Dismiss as not needed
// sends: a status mark alone naming the question by ref, recognised by
// ParseStatus.
func closeMarkText(outcome, ref string) string {
	return "```" + markdownview.StatusInfo + "\n" + outcome + " " + ref + "\n```"
}

// loadNewerAction starts or resumes a question's evidence scan.
const loadNewerAction = "load-newer"

// evidenceScan reads the messages after a question whose newer messages are
// not loaded, page by page with the window's own request, without showing
// them: each reply to the question is remembered as an answer or a close
// (noteOwnReply, noteClose), so its stage holds once the scan reaches the
// live list. Its progress survives an interrupted page, and a retry
// resumes from the last message it read. Nothing pages by itself: the
// person starts it from the request.
type evidenceScan struct {
	request string // the page asked for now, "" when none
	after   string // the last message read; the question itself at first
	done    bool   // reached the live list or the newest history
	failed  string // why the last page did not arrive
	// What the pages held: the first allowed close and this account's
	// latest reply, kept with the scan.
	closeAt, answerAt time.Time
	// epoch is the disconnect count when the scan ended: after a later
	// disconnect it no longer covers the channel.
	epoch uint64
	wait  uint64 // the "Reading newer messages" message (endWait)
}

func (s *evidenceScan) complete() bool { return s != nil && s.done }

// scanCovers reports that k's scan has read its channel up to messages it
// holds now, through any reconnect gap.
func (m *Model) scanCovers(k questionKey) bool {
	s := m.yourCallScans[k]
	return s.complete() && (m.yourCallGaps[k.channel] == nil || s.epoch == m.yourCallEpoch)
}

// loadNewer asks for the next page of k's evidence scan, once at a time.
func (m *Model) loadNewer(k questionKey) tea.Cmd {
	if m.opts.LoadWindow == nil || !m.connected {
		m.say(levelWarn, "Not connected; newer messages cannot be read now")
		return nil
	}
	if m.yourCallScans == nil {
		m.yourCallScans = map[questionKey]*evidenceScan{}
	}
	s := m.yourCallScans[k]
	if s == nil {
		s = &evidenceScan{after: k.id}
		m.yourCallScans[k] = s
	}
	if m.scanCovers(k) || s.request != "" {
		return nil
	}
	// A scan a disconnect left short reads on from where it stopped.
	s.done = false
	s.request, s.failed = rand.Text(), ""
	s.wait = m.sayWait("Reading newer messages in " + k.channel + "…")
	return m.opts.LoadWindow(HistoryRequest{ID: s.request, Channel: k.channel, Window: true, After: s.after})
}

// yourCallLoadAllKey is the list row key of the Status not known heading,
// whose Load newer messages settles the whole group.
const yourCallLoadAllKey = "\x00load-newer"

// loadAllNewer starts or resumes the evidence scan of every question whose
// stage is not known, so one press reads what was missed and settles them
// all; a question whose page fails stays not known and the notice says why.
func (m *Model) loadAllNewer() tea.Cmd {
	rows, _ := m.yourCallRows()
	var keys []questionKey
	for _, r := range rows {
		if r.wait == nil && r.stage == stageUnknown {
			keys = append(keys, r.key)
		}
	}
	m.yourCallScanQueue = keys
	cmd := m.nextQueuedScan()
	if len(keys) > 1 && m.connected && m.opts.LoadWindow != nil {
		m.yourCallScanWait = m.sayWait(fmt.Sprintf("Reading newer messages for %d questions…", len(keys)))
	}
	return cmd
}

// nextQueuedScan starts the next queued question's scan that needs a read,
// after the one before it ended (read, failed or left).
func (m *Model) nextQueuedScan() tea.Cmd {
	for len(m.yourCallScanQueue) > 0 {
		k := m.yourCallScanQueue[0]
		m.yourCallScanQueue = m.yourCallScanQueue[1:]
		if m.opts.LoadWindow == nil || !m.connected {
			m.yourCallScanQueue = nil
			return m.loadNewer(k) // says why nothing is read
		}
		cmd := m.loadNewer(k)
		if s := m.yourCallScans[k]; s != nil && s.request != "" {
			return cmd // one read at a time
		}
	}
	return nil
}

// evidencePage takes a page an evidence scan asked for; false when msg is
// not one. A page that reaches the live list, or an empty one, ends the
// scan; another asks for the next.
func (m *Model) evidencePage(msg WindowPageMsg) (bool, tea.Cmd) {
	for k, s := range m.yourCallScans {
		if s.request == "" || s.request != msg.ID || !strings.EqualFold(msg.Channel, k.channel) {
			continue
		}
		s.request = ""
		if msg.Err != nil {
			s.failed = oneLine(msg.Err.Error())
			m.say(levelWarn, "Newer messages are unavailable: "+s.failed)
			return true, m.nextQueuedScan()
		}
		v := m.views[k.channel]
		q, ok := v.loadedMessage(k.id)
		if v == nil || !ok {
			delete(m.yourCallScans, k) // the question left: nothing to keep
			m.endWait(s.wait)
			m.endWait(m.yourCallScanWait)
			return true, m.nextQueuedScan()
		}
		// The scan ends where the channel holds messages again: the live
		// list, or after a disconnect only what arrived on the new
		// connection (what was held before it is behind the gap).
		live := map[string]bool{}
		if gap := m.yourCallGaps[k.channel]; gap != nil {
			live = gap.fresh
		} else {
			for _, l := range v.liveMessages() {
				live[l.ID] = true
			}
		}
		for i := range msg.Messages {
			r := &msg.Messages[i]
			if live[r.ID] {
				s.done = true
			}
			if r.ID != "" {
				s.after = r.ID
			}
			at := r.Time
			if at.IsZero() {
				at = time.Now()
			}
			if _, mark := m.closingMark(v, k.channel, q, r); mark {
				if s.closeAt.IsZero() || at.Before(s.closeAt) {
					s.closeAt = at // anywhere in the channel
				}
			} else if _, other := v.messageStatus(r); !other && r.ReplyTo == k.id && r.Account == m.opts.Account && confirmedMessage(*r) {
				if at.After(s.answerAt) {
					s.answerAt = at
				}
				// Also the transcript's answered-once record, so its chips
				// offer no second answer.
				reply := *r
				m.within(k.channel, func() { m.recordAnswer(reply, m.opts.Account, m.opts.RoomID) })
			}
		}
		if len(msg.Messages) == 0 {
			s.done = true
		}
		m.yourCallKept = nil // the stage may have changed
		if s.done {
			s.epoch = m.yourCallEpoch
			m.say(levelInfo, "Newer messages in "+k.channel+" read")
			return true, m.nextQueuedScan()
		}
		return true, m.loadNewer(k)
	}
	return false, nil
}

// loadedMessage is the message id in either of the channel's lists.
func (v *channelView) loadedMessage(id string) (Message, bool) {
	if v == nil {
		return Message{}, false
	}
	for _, list := range v.lists() {
		for _, msg := range list {
			if msg.ID == id {
				return msg, true
			}
		}
	}
	return Message{}, false
}

// yourCallDisconnected reopens every completed evidence scan: a reconnect
// replays only the newest messages, so what arrived between the scan's end
// and that replay is not loaded. A question still in a paged-back window is
// Status not known again; Load newer messages reads on from the last message
// the scan read, and what it found so far stays.
func (m *Model) yourCallDisconnected() {
	m.yourCallEpoch++
	m.yourCallScanQueue = nil // a new press reads them again
	for _, s := range m.yourCallScans {
		s.request = "" // a page asked for on the old stream does not arrive
	}
	m.yourCallGaps = map[string]*reconnectGap{}
	for name := range m.views {
		m.yourCallGaps[name] = &reconnectGap{fresh: map[string]bool{}}
	}
}

// reconnectGap is a channel's possible unread interval after a disconnect:
// a reconnect replays only the newest messages. A question held before the
// disconnect, open or in resolution, in the live list or a window, is
// Status not known until its scan reaches a message that arrived on the new
// connection (fresh), unless the replay met a message held before (no gap).
type reconnectGap struct {
	fresh map[string]bool
}

// yourCallArrival notes a message arriving while a channel has a gap: a
// replayed message already held closes the gap (the replay reached back);
// any other is fresh, received on the new connection.
func (m *Model) yourCallArrival(msg Message) {
	name := strings.ToLower(msg.Channel)
	if name == "" {
		name = strings.ToLower(m.opts.Channel)
	}
	gap := m.yourCallGaps[name]
	if gap == nil || msg.ID == "" {
		return
	}
	if _, held := m.views[name].loadedMessage(msg.ID); held && msg.Replay && !gap.fresh[msg.ID] {
		delete(m.yourCallGaps, name)
		return
	}
	gap.fresh[msg.ID] = true
}

// inReconnectGap reports that q was held before the channel's open gap.
func (m *Model) inReconnectGap(channel string, q Message) bool {
	gap := m.yourCallGaps[channel]
	return gap != nil && !gap.fresh[q.ID]
}
