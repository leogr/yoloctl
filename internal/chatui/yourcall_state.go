package chatui

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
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

// statusResult caches the ordered close marks for one message text.
type statusResult struct {
	text  string
	marks []markdownview.ChoiceOutcome
}

func (v *channelView) messageOutcomes(msg *Message) []markdownview.ChoiceOutcome {
	if msg.Artifact != nil || len(msg.Attachments) > 0 || !strings.Contains(msg.Text, markdownview.ChoiceOutcomePrefix) {
		return nil
	}
	if v == nil {
		return markdownview.ParseChoiceOutcomes(msg.Text)
	}
	key := messageKey(*msg)
	if r, ok := v.statuses[key]; ok && r.text == msg.Text {
		return r.marks
	}
	marks := markdownview.ParseChoiceOutcomes(msg.Text)
	if v.statuses == nil {
		v.statuses = map[string]statusResult{}
	}
	v.statuses[key] = statusResult{msg.Text, marks}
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
	return marks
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
	if v := m.views[channel]; v != nil && !v.deleted {
		id := m.choiceChannelID(v)
		if id == m.catalogInfo[channel].ID && m.choiceOperators.accounts[id][account] {
			return true
		}
	}
	return m.opts.YourCall.OperatorsEver[channel][account]
}

// closingMark returns the first authorized outcome for q in this message.
func (m *Model) closingMark(v *channelView, channel string, q Message, msg *Message, account string) (markdownview.ChoiceOutcome, bool) {
	marks := v.messageOutcomes(msg)
	if len(marks) == 0 {
		return markdownview.ChoiceOutcome{}, false
	}
	ref, named := shareRefOf(q.ID)
	if !named {
		return markdownview.ChoiceOutcome{}, false
	}
	for _, mark := range marks {
		if mark.Ref == ref && m.canCloseQuestion(v, channel, q, msg, account) {
			return mark, true
		}
	}
	return markdownview.ChoiceOutcome{}, false
}

func (m *Model) canCloseQuestion(v *channelView, channel string, q Message, msg *Message, account string) bool {
	if v == nil || q.ID == "" || msg.ID == "" || !confirmedMessage(q) || !confirmedMessage(*msg) || q.Account == "" ||
		!m.inQuestionChannel(v, channel, q) || !m.inQuestionChannel(v, channel, *msg) {
		return false
	}
	_, question := v.messageChoices(&q)
	return question && m.mayClose(channel, q, account)
}

func (m *Model) inQuestionChannel(v *channelView, channel string, msg Message) bool {
	id := m.choiceChannelID(v)
	return (msg.Channel == "" || strings.EqualFold(msg.Channel, channel)) &&
		(msg.RoomID == "" || m.opts.RoomID == "" || msg.RoomID == m.opts.RoomID) &&
		(msg.ChannelID == "" || id == "" || msg.ChannelID == id)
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

// closeWitness holds the winning publication even after it leaves the view.
// The account and nick are filled only by authenticated transport evidence.
type closeWitness struct {
	mark              markdownview.ChoiceOutcome
	id, account, nick string
	at                time.Time
}

func witnessedClose(msg *Message, mark markdownview.ChoiceOutcome) closeWitness {
	witness := closeWitness{mark: mark, id: msg.ID, account: msg.Account, nick: msg.Nick}
	if msg.Account != "" {
		witness.at = msg.Time // the receipt's draft clock is not server order
	}
	return witness
}

// questionClose is shared by the transcript, outcome links and Your call.
func (m *Model) questionClose(v *channelView, channel string, q Message) closeWitness {
	k := questionKey{channel, q.ID}
	if v == nil || q.ID == "" {
		return closeWitness{}
	}
	for _, list := range v.lists() {
		for i := range list {
			msg := &list[i]
			if mark, ok := m.closingMark(v, channel, q, msg, msg.Account); ok {
				m.noteClose(k, witnessedClose(msg, mark), list)
			}
		}
	}
	return m.yourCallClosed[k]
}

// noteClose merges a confirmed close. Tied timestamps use known channel
// order, retaining the witnessed winner when neither order is established.
func (m *Model) noteClose(k questionKey, w closeWitness, rows []Message) {
	old := m.yourCallClosed[k]
	if old.id != "" {
		switch {
		case w.id == old.id:
			if w.mark.Occurrence > old.mark.Occurrence ||
				w.mark.Occurrence == old.mark.Occurrence && (w.account == "" || old.account != "") {
				return
			}
		case !old.at.IsZero() && (w.at.IsZero() || w.at.After(old.at)):
			return
		case w.at.Equal(old.at):
			order := [][]Message{rows}
			if v := m.views[k.channel]; v != nil {
				order = append(order, v.lists()...)
			}
			if !publicationPrecedes(w.id, old.id, order) {
				return
			}
		}
	}
	if m.yourCallClosed == nil {
		m.yourCallClosed = map[questionKey]closeWitness{}
	}
	m.yourCallClosed[k] = w
}

// publicationPrecedes follows known order through shared messages in
// overlapping pages and windows. Disjoint lists do not establish order.
func publicationPrecedes(first, second string, lists [][]Message) bool {
	after := map[string]bool{first: true}
	for {
		moved := false
		for _, rows := range lists {
			seen := false
			for _, row := range rows {
				if row.ID == "" {
					continue
				}
				seen = seen || after[row.ID]
				if !seen {
					continue
				}
				if row.ID == second {
					return true
				}
				if !after[row.ID] {
					after[row.ID], moved = true, true
				}
			}
		}
		if !moved {
			return false
		}
	}
}

// questionStage uses the same winning close as the transcript. A close is
// final. Otherwise the latest reply by this account puts q in resolution.
func (m *Model) questionStage(v *channelView, channel string, q Message) (stage callStage, closed bool, answer *Message) {
	if m.questionClose(v, channel, q).id != "" {
		return stageOpen, true, nil
	}
	thread, hole := questionThread(v, q)
	var answerAt time.Time
	for i := range thread {
		msg := &thread[i]
		if msg.ReplyTo != q.ID || !confirmedMessage(*msg) || msg.Account != m.opts.Account || len(v.messageOutcomes(msg)) != 0 {
			continue
		}
		at := msg.Time
		if at.IsZero() {
			at = time.Now()
		}
		if !at.Before(answerAt) {
			answerAt, answer = at, msg
		}
	}
	k := questionKey{channel, q.ID}
	if sc := m.yourCallScans[k]; sc != nil && sc.answerAt.After(answerAt) {
		answerAt = sc.answerAt
	}
	if at := m.yourCallAnswered[k]; at.After(answerAt) {
		answerAt = at
	}
	if a, ok := m.choiceAnswer(k); ok && answerAt.IsZero() {
		answerAt = a.at
		if answerAt.IsZero() {
			answerAt = time.Now()
		}
	}
	switch {
	case (hole || m.inReconnectGap(channel, q)) && !m.scanCovers(k):
		return stageUnknown, false, answer
	case !answerAt.IsZero():
		return stageResolving, false, answer
	}
	return stageOpen, false, nil
}

// The person's close actions in Your call.
const (
	closeAction   = "close"
	dismissAction = "dismiss-mark"
)

// closeMarkText is the reply the person's Close or Dismiss as not needed
// sends: a choice outcome alone naming the question by ref.
func closeMarkText(outcome, ref string) string {
	return "```" + markdownview.ChoiceOutcomePrefix + outcome + "\n" + ref + "\n```"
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
	// This account's latest reply, kept with the scan.
	answerAt time.Time
	// Keep the first close by time and scan order until an overlap ties it
	// to the winner already seen in the live or displayed list.
	close closeWitness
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
				if l.ID != "" && !l.awaitingOrder {
					live[l.ID] = true
				}
			}
		}
		priorClose := s.close.id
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
			if mark, ok := m.closingMark(v, k.channel, q, r, r.Account); ok {
				w := witnessedClose(r, mark)
				if s.close.id == "" || !w.at.IsZero() && (s.close.at.IsZero() || w.at.Before(s.close.at)) {
					s.close = w
				}
			} else if len(v.messageOutcomes(r)) == 0 && r.ReplyTo == k.id && r.Account == m.opts.Account && confirmedMessage(*r) {
				if at.After(s.answerAt) {
					s.answerAt = at
				}
				// Also the transcript's answered-once record, so its chips
				// offer no second answer.
				reply := *r
				m.within(k.channel, func() { m.recordAnswer(reply, m.opts.Account, m.opts.RoomID) })
			}
		}
		if s.close.id != "" {
			rows := msg.Messages
			if s.close.id == priorClose && len(rows) > 0 {
				// An AFTER reply omits its cursor. This close was read at
				// or before that cursor, so it precedes the whole page.
				rows = append([]Message{{ID: priorClose}}, rows...)
			}
			m.noteClose(k, s.close, rows)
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

// yourCallHistoryGap invalidates one channel's reads when a gap or membership
// change makes previously requested pages unusable.
func (m *Model) yourCallHistoryGap(channel string) {
	if m.yourCallGaps == nil {
		m.yourCallGaps = map[string]*reconnectGap{}
	}
	m.yourCallGaps[channel] = &reconnectGap{fresh: map[string]bool{}}
	for key, scan := range m.yourCallScans {
		if key.channel == channel {
			m.endWait(scan.wait)
			scan.done, scan.request = false, ""
		}
	}
	m.yourCallScanQueue = slices.DeleteFunc(m.yourCallScanQueue, func(key questionKey) bool {
		return key.channel == channel
	})
}

func (m *Model) yourCallCompletedLatest(gap *reconnectGap, overlappedOld bool) {
	clear(gap.fresh)
	sawBreak := false
	for _, row := range m.messages {
		if row.breakBefore {
			sawBreak = true
			clear(gap.fresh)
		}
		if row.ID != "" && !row.awaitingOrder {
			gap.fresh[row.ID] = true
		}
	}
	if overlappedOld && !sawBreak {
		delete(m.yourCallGaps, m.name)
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

// yourCallArrival notes evidence from the current stream. A BEFORE page reads
// older history and cannot place its rows on the live side of a gap.
func (m *Model) yourCallArrival(msg Message) {
	if msg.Older {
		return
	}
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
