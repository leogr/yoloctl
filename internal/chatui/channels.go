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

// messageList is one list of messages a channel shows, with what belongs to
// it: selection, reading position, text highlight, older-history cursor and
// last layout. A channel shows its live list, or a window of older history in
// its place (window.go); each moves with its own state.
type messageList struct {
	messages    []Message
	selected    int
	picked      bool
	actionIndex int
	choiceFocus action
	// actionID is the selected action's ID, when the person selected one.
	actionID       string
	follow         bool
	scroll         int
	lastRows       int
	anchor         *viewAnchor
	lastTranscript []transcriptRow
	historyEnd     bool
	sel            *selection
	// historyBreakPending marks the gap at the next ordered live row.
	historyBreakPending bool
}

// channelView is one channel's view: its draft and reply, the message list
// it shows (and a live list set aside behind a window), rendering caches,
// roster, notices, topic, unread counts and membership. The Model embeds the
// visible view; events for another channel update that channel's view
// without changing what is shown.
type channelView struct {
	name string
	messageList
	// win is the window shown instead of the live list, if any.
	win            *window
	editor         editor
	replyTo        string
	replyRevision  uint64
	unread         int
	unreadMentions int
	lastBodyHeight int
	lastTextWidth  int
	bodyCache      map[string]cachedBody
	summaries      map[string]summaryResult
	// latestHistoryID is cleared when this join loses continuity.
	latestHistoryID string
	// historyLoaded: a join's history was complete once.
	historyLoaded bool
	// missedAfter names the last ordered row at the first break since the
	// last complete history, "" in a channel known to be empty.
	missedAfter *string
	// rowCache holds each shown message's body rows as the last
	// transcript assembled them (transcript.go assembleRows), at
	// rowCacheWidth, the width of the last build.
	rowCache      map[string]assembledBody
	rowCacheWidth int
	tableRows     map[string]map[markdownview.TableRowID]bool
	members       []Member
	// rosterSeen: a roster of this channel arrived on the current
	// connection, so an absent member is known to be absent.
	rosterSeen       bool
	listenerComplete bool
	joinedAt         time.Time
	presence         []presenceEvent
	topic, topicBy   string
	topicKnown       bool
	// membership is joining, joined, left, kicked, deleted or unknown as the
	// stream reports it; "" means never reported (the legacy single channel).
	membership string
	pins       channelPins
	// deleted: the channel was deleted while this chat was open. The view
	// keeps its history and draft read-only until chat closes, also across
	// an in-view reconnect; a later channel with the name is another one.
	deleted bool
	// channelID is the immutable identity the view was first bound to by a
	// catalog; another identity under the same name is never shown here.
	channelID string
	// filter shows only one account's messages and mentions (filter.go);
	// each channel keeps its own across switches.
	filter *messageFilter
	// literalFor is the question a quick reply answers: while the draft
	// still replies to it, the draft is a message whatever it is edited
	// into, so an answer such as "/part" never runs or suggests a command.
	literalFor string
	// held: a choice was refused because this draft exists; Enter does
	// nothing until the person returns to the draft deliberately.
	held bool
	// choices caches quick-reply recognitions by message (choices.go).
	choices map[string]choiceResult
	// statuses is the same cache for close marks (messageOutcomes).
	statuses map[string]statusResult
	// generation counts changes to transcript rows (see touch); scrolling
	// reuses the rows built for the same generation and width.
	generation uint64
	draft      struct {
		revision      uint64
		cursor, width int
		folds         []fold
		rows          []draftRow
		row, col      int
	}
	diagrams diagramState
	built    struct {
		generation uint64
		width      int
		elsewhere  uint64 // otherLoaded when built: previews of other channels' messages
		when       time.Time
		rows       []transcriptRow
		references []string // candidates only; dispatch checks the painted cells
	}
}

func newChannelView(name string, limit int) *channelView {
	return &channelView{name: name, messageList: messageList{selected: -1, follow: true}, editor: editor{limit: limit}, bodyCache: map[string]cachedBody{}}
}

// Bounds across all channels; each channel keeps its own display bounds.
const (
	maxChannels         = 16
	maxTotalMessages    = 1024
	maxTotalBytes       = 8 << 20
	maxTotalLines       = 65536
	maxChannelNameBytes = 48
)

// canonicalChannel normalizes a typed channel name ("build", "#Build") to
// the canonical "#build" form, or reports false for anything else.
func canonicalChannel(name string) (string, bool) {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "#"))
	if name == "" || len(name)+1 > maxChannelNameBytes {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return "", false
		}
	}
	return "#" + name, true
}

// offeredChannels is the navigation order. A deleted channel stays readable
// while shown; its retained state stops taking a navigation slot on leaving.
func (m *Model) offeredChannels() []string {
	var names []string
	for _, name := range m.order {
		v := m.views[name]
		if v == nil || v.deleted && v != m.cur {
			continue
		}
		if len(names) < maxChannels {
			names = append(names, name)
		} else if v == m.cur {
			// A message reference can return to a retained view after its
			// slot was reused. The channel being read still gets a row.
			names[maxChannels-1] = name
			break
		}
	}
	return names
}

func (m *Model) offersChannel(name string) bool {
	return slices.Contains(m.offeredChannels(), name)
}

// view returns the view for a channel, creating it within the channel bound.
// An empty name is the default channel.
func (m *Model) view(channel string) *channelView {
	if channel == "" {
		channel = m.opts.Channel
	}
	key := strings.ToLower(channel)
	if v, ok := m.views[key]; ok {
		return v
	}
	if len(m.offeredChannels()) >= maxChannels {
		return nil
	}
	v := newChannelView(key, m.opts.MaxMessageBytes)
	v.channelID = m.catalogInfo[key].ID
	if m.cur != nil {
		v.editor.limit = m.cur.editor.limit
	}
	if m.connected {
		v.joinedAt = time.Now()
	}
	m.views[key] = v
	m.order = append(m.order, key)
	m.restoreDraft(v)
	return v
}

// within runs f with the channel's view embedded, as if it were visible.
// Notices from a hidden channel are dropped unless they report an error or
// were said with sayEverywhere, which then name the channel.
func (m *Model) within(channel string, f func()) {
	v := m.view(channel)
	if v == nil {
		return
	}
	if v == m.channelView {
		f()
		return
	}
	prev, notice, level, owner, read := m.channelView, m.notice, m.noticeLevel, m.noticeOwner, m.noticeRead
	seq, armed := m.noticeSeq, m.quitArmed
	m.channelView = v
	m.carry = nil
	f()
	m.channelView = prev
	carry := m.carry
	m.carry = nil
	switch {
	case v == m.cur:
	case carry != nil:
		m.notice, m.noticeLevel, m.noticeOwner, m.noticeRead = v.name+": "+carry.text, carry.level, carry.owner, carry.read
	case m.noticeLevel < levelError:
		// The shown message stays, so does its quit warning and its ✕.
		m.notice, m.noticeLevel, m.noticeOwner, m.noticeRead = notice, level, owner, read
		m.noticeSeq, m.quitArmed = seq, armed
	}
}

// carried is a notice that must reach the user from a hidden channel.
type carried struct {
	owner noticeOwner
	read  CatalogRead
	level noticeLevel
	text  string
}

// sayEverywhere is say for guidance the user must not miss, such as the
// operation to inspect after an uncertain upload: from a hidden channel it
// is shown prefixed with that channel instead of being dropped.
func (m *Model) sayEverywhere(level noticeLevel, text string) {
	m.say(level, text)
	m.carry = &carried{level: level, text: text, owner: m.noticeOwner, read: m.noticeRead}
}

// eachView runs f on every channel view, the visible one last.
func (m *Model) eachView(f func()) {
	for _, name := range m.order {
		if v := m.views[name]; v != m.cur {
			m.within(name, f)
		}
	}
	f()
}

func (m *Model) isCurrent() bool { return m.channelView == m.cur }

func (m *Model) isDefault(v *channelView) bool { return strings.EqualFold(v.name, m.opts.Channel) }

// canSend reports whether the visible channel accepts a message from this user:
// the channel is not deleted and membership is joined. A channel the stream never
// reported (the legacy single channel) counts as joined when it is the default.
// Overall view send readiness also requires an active connection, Send callback,
// and absence of unresolved actions (see composerStatus).
func (m *Model) canSend() bool {
	return m.canSendIn(m.channelView)
}

func (m *Model) canSendIn(v *channelView) bool {
	return v != nil && !v.deleted && (v.membership == "joined" || v.membership == "" && m.isDefault(v))
}

// switchTo shows another channel. Nothing is sent or reconnected; the old
// channel keeps its draft, reading position and selection.
func (m *Model) switchTo(name string) {
	v := m.view(name)
	if v == nil || v == m.cur {
		return
	}
	leftDeleted := m.cur.deleted && !v.deleted
	m.captureAnchor()
	m.clearReference()
	m.channelView, m.cur = v, v
	if leftDeleted {
		m.openCatalogChannels()
	}
	m.linkEpoch++
	m.refreshFile = nil
	m.closeStaleFilePicker()
	m.drag, m.suggest, m.dismissed = dragState{}, nil, ""
	m.focus = focusComposer
	if m.follow {
		m.unread, m.unreadMentions = 0, 0
	}
	m.touch()
	m.refreshSuggest()
	if note := m.membershipNote(); note != "" {
		m.say(m.membershipLevel(), "Now in "+v.name+note)
	} else {
		m.clearNotice()
	}
}

// chooseChannel is the person choosing a channel by hand: the places a jump
// to a message left are not where Esc returns any more.
func (m *Model) chooseChannel(name string) tea.Cmd {
	m.dropHistory()
	return m.selectChannel(name)
}

// selectChannel is a deliberate selection in the human host chat view.
// It uses the ordinary typed join/admission path; catalog events and join
// completion keep using switchTo, which never starts a channel action.
func (m *Model) selectChannel(name string) tea.Cmd {
	key, ok := canonicalChannel(name)
	if !ok {
		return nil
	}
	v := m.views[key]
	if v == nil {
		return nil
	}
	if v.deleted || v.membership == "joined" || v.membership == "" && strings.EqualFold(key, m.opts.Channel) {
		m.switchTo(key)
		return nil
	}
	if m.joinSwitch.id != "" && strings.EqualFold(m.joinSwitch.channel, key) {
		m.joinSwitch.wait = m.sayWait("Joining " + key + "…")
		return nil
	}
	cmd, started := m.control("join", key, nil)
	if started {
		m.joinSwitch.wait = m.sayWait("Joining " + key + "…")
	}
	return cmd
}

// membershipLevel is the level of "Now in" with membershipNote: joining is
// work in progress, a removal or an unknown membership a heads-up.
func (m *Model) membershipLevel() noticeLevel {
	switch {
	case m.deleted:
		return levelInfo
	case m.membership == "joining":
		return levelWait
	case m.membership == "kicked" || m.membership == "unknown":
		return levelNotice
	}
	return levelInfo
}

func (m *Model) membershipNote() string {
	if m.deleted {
		return " (deleted: read-only, no restore)"
	}
	if m.membership == "archived" {
		return " (archived: read-only)"
	}
	switch m.membership {
	case "joining":
		return " (joining…)"
	case "left":
		return " (left: /join " + m.name + " to write here)"
	case "kicked":
		return " (you were removed from this channel)"
	case "unknown":
		return " (membership unknown after a gap)"
	}
	return ""
}

// cycle moves to the next (delta 1) or previous (-1) channel, preferring
// channels with unread messages.
func (m *Model) cycle(delta int) tea.Cmd {
	order := m.offeredChannels()
	if len(order) < 2 {
		m.say(levelInfo, "Only "+m.name+" is open; /join NAME adds a channel")
		return nil
	}
	at, n := slices.Index(order, m.name), len(order)
	for _, unreadOnly := range []bool{true, false} {
		for step := 1; step < n; step++ {
			name := order[((at+delta*step)%n+n)%n]
			if !unreadOnly || m.views[name].unread > 0 {
				return m.chooseChannel(name)
			}
		}
	}
	return nil
}

// CatalogMsg is the host's trusted channel catalog snapshot. A lower
// generation than the last one is ignored; nothing is joined automatically.
type CatalogMsg struct {
	Read       CatalogRead // local accepted-refresh correlation, never native authority
	Generation uint64
	RoomID     string
	DiskID     string
	Default    string
	Channels   []ChannelInfo
	Archived   []ChannelInfo
	// Deleted lists the identities of channels deleted from the room.
	Deleted []string
	// RuntimeUnobserved means no server application check was made.
	RuntimeUnobserved bool
	// Applied is meaningful only for an observed catalog.
	Applied bool
	// Identities, when set, replaces the trusted identity map: members
	// enrolled since the view opened become trusted, revoked ones lose it.
	Identities map[string]Identity
	// Session, when set, is the chat session this catalog belongs to
	// (AgentsMsg.Session): box reads made under it are the current ones.
	Session string
}

// identityRefreshGap bounds automatic catalog refreshes triggered by an
// authenticated account the view does not know yet.
const identityRefreshGap = 15 * time.Second

// refreshForUnknown asks the host for its trusted catalog when an
// authenticated account is not in the identity map, at most once per
// identityRefreshGap. Trust only ever comes from that catalog, never from
// the nick or the roster.
func (m *Model) refreshForUnknown(accounts ...string) tea.Cmd {
	if m.opts.RefreshChannels == nil || time.Since(m.lastRefresh) < identityRefreshGap {
		return nil
	}
	for _, account := range accounts {
		if _, known := m.opts.Identities[account]; account != "" && !known {
			m.lastRefresh = time.Now()
			return m.opts.RefreshChannels()
		}
	}
	return nil
}

// ChannelInfo describes one catalog channel.
type ChannelInfo struct {
	Name string
	ID   string // immutable identity; empty when the host has none
}

// MembershipMsg reports this connection's membership in a channel:
// joining, joined, left, kicked, deleted or unknown. ID names the Action that
// asked for it, if any. Only an authenticated self JOIN reports joined.
// Deleted is final for the view: later reports cannot reopen it.
type MembershipMsg struct {
	Channel, State, ID string
}

// Action is one bounded control: join, part, topic-read, topic-set, topic-clear,
// away or back. Topic is set only for topic-set; Reason only for away.
type Action struct {
	ID, Kind, Channel string
	Topic             *string
	Reason            *string // away only; channel is empty
}

// ControlMsg finishes an Action: confirmed, refused or uncertain. An
// uncertain outcome keeps further controls blocked until reconnect.
type ControlMsg struct {
	ID, Channel, Kind, State string
	// Code classifies a refused join: CodeUnknownChannel or CodeACLDenied;
	// empty for every other outcome, which Err then explains.
	Code string
	Err  error
}

// ControlMsg codes for a refused join.
const (
	CodeUnknownChannel = "unknown-channel"
	CodeACLDenied      = "acl-denied"
)

// HistoryRequest asks for an older page or one exact record in a channel.
type HistoryRequest struct {
	ID, Channel, Before, Lookup string
	// Window asks for a whole page for a window (WindowPageMsg): around
	// Around, after After or before Before.
	Around, After string
	Window        bool
	Preview       bool // background exact lookup; explicit history takes priority
}

func (m *Model) catalog(msg CatalogMsg) tea.Cmd {
	if msg.Read.Link != 0 && !m.refreshLink(msg.Read.Link) {
		return nil
	}
	if msg.Generation < m.catalogGeneration {
		return nil
	}
	if msg.RoomID != "" {
		if m.opts.RoomID != "" && m.opts.RoomID != msg.RoomID {
			m.clearPins()
			m.yourCallClosed = nil
		}
		m.opts.RoomID = msg.RoomID
	}
	m.catalogGeneration, m.catalogApplied = msg.Generation, msg.Applied && !msg.RuntimeUnobserved
	m.catalogUnobserved = msg.RuntimeUnobserved
	if msg.Session != "" {
		// The accepted catalog's generation: reads under it are current,
		// reads under the one it replaced are not.
		m.opts.Session = msg.Session
	}
	m.refreshAccepted(msg.Read)
	if msg.Identities != nil {
		identities := make(map[string]Identity, len(msg.Identities))
		for account, id := range msg.Identities {
			if old, ok := m.opts.Identities[account]; ok && id.Agent == "" {
				id.Agent = old.Agent // agent glyphs come from a separate read
			}
			identities[account] = id
		}
		m.opts.Identities = identities
		m.refreshParticipantLabels()
		m.eachView(m.touch)
		m.attachIdentityChanged()
	}
	m.catalogInfo = map[string]ChannelInfo{}
	m.catalogOrder = m.catalogOrder[:0]
	defaultName, _ := canonicalChannel(msg.Default)
	for _, ch := range msg.Channels {
		name, ok := canonicalChannel(ch.Name)
		if !ok {
			continue
		}
		m.catalogInfo[name] = ch
		if name != defaultName {
			m.catalogOrder = append(m.catalogOrder, name)
		}
	}
	if _, present := m.catalogInfo[defaultName]; present || m.views[defaultName] != nil {
		m.catalogOrder = slices.Insert(m.catalogOrder, 0, defaultName)
	}
	// Apply deletions before the new channels compete for navigation slots.
	m.bindIdentities(msg.Deleted)
	m.openCatalogChannels()
	for _, entry := range msg.Archived {
		v := m.views[entry.Name]
		if v != nil && !v.deleted && v.channelID == entry.ID && v.membership != "archived" {
			m.membershipChanged(MembershipMsg{Channel: entry.Name, State: "archived"})
		}
	}
	for _, entry := range msg.Channels {
		v := m.views[entry.Name]
		if v != nil && !v.deleted && v.channelID == entry.ID && v.membership == "archived" {
			m.within(entry.Name, func() {
				m.membership = "left"
				m.touch()
			})
		}
	}
	m.syncPinGroups()
	return m.choiceOperatorCatalog(msg)
}

// openCatalogChannels fills available slots from the accepted catalog without
// joining. Catalog order comes first, then any other retained views.
func (m *Model) openCatalogChannels() {
	var order []string
	for _, name := range m.catalogOrder {
		if m.view(name) != nil && !slices.Contains(order, name) {
			order = append(order, name)
		}
	}
	for _, name := range m.order {
		if !slices.Contains(order, name) {
			order = append(order, name)
		}
	}
	m.order = order
}

// bindIdentities ties each view to the channel identity it first showed. A
// catalog recording that identity's deletion, or naming another identity
// for the view's name, makes the view read-only: the channel it showed was
// deleted, also if that happened while this chat was disconnected.
func (m *Model) bindIdentities(deleted []string) {
	var gone []string
	for _, name := range m.order {
		v, info := m.views[name], m.catalogInfo[name]
		switch {
		case v == nil || v.deleted || strings.EqualFold(name, m.opts.Channel):
		case v.channelID != "" && (slices.Contains(deleted, v.channelID) || info.ID != "" && info.ID != v.channelID):
			gone = append(gone, name)
		case v.channelID == "":
			v.channelID = info.ID
			m.restoreDraft(v)
		}
	}
	for _, name := range gone {
		m.membershipChanged(MembershipMsg{Channel: name, State: "deleted"})
	}
}

// deletedView reports a view made read-only by a deletion: stream content
// for its name belongs to another channel and is never shown there.
func (m *Model) deletedView(channel string) bool {
	v := m.views[strings.ToLower(channel)]
	return v != nil && v.deleted
}

// membershipChanged records a membership report in its channel's view.
// A report for this view's own join finishes it: joined shows the channel
// unless the user moved elsewhere meanwhile, and a refused join (reported
// as left) is not a departure.
func (m *Model) membershipChanged(msg MembershipMsg) {
	m.referencePreviewMembership(msg)
	if msg.Channel == m.name && msg.State != "joined" {
		m.clearReference()
	}
	join := msg.ID != "" && msg.ID == m.joinSwitch.id
	m.within(msg.Channel, func() {
		if m.deleted {
			return
		}
		before := m.membership
		m.membership = msg.State
		if before != msg.State {
			m.listenerComplete = false
		}
		if msg.State != "joined" {
			m.rosterSeen = false // known again only from the next roster
			if before == "joined" {
				m.breakHistory()
			}
		}
		m.touch()
		switch msg.State {
		case "deleted":
			m.deleted = true
			m.addPresence(presenceSelf, m.name+" was deleted; this view is read-only")
			m.sayEverywhere(levelWarn, m.name+" was deleted with its history; this view stays read-only until chat closes, and a channel created later with this name needs a new chat")
		case "archived":
			if before != "archived" {
				m.addPresence(presenceSelf, m.name+" was archived; this view is read-only until it is restored and you rejoin")
			}
		case "joined":
			if m.joinedAt.IsZero() {
				m.joinedAt = time.Now()
			}
			if before != "joined" {
				m.addPresence(presenceSelf, "You joined "+m.name)
			}
		case "left":
			if !join {
				m.addPresence(presenceSelf, "You left "+m.name)
			}
		case "kicked":
			m.addPresence(presenceSelf, "You were removed from "+m.name)
			m.say(levelWarn, "You were removed from "+m.name+"; it is not rejoined automatically")
		case "unknown":
			m.addPresence(presenceSelf, "Membership in "+m.name+" is unknown after a gap")
		}
	})
	m.pinMembership(msg)
	m.pinReferenceMembership(msg)
	if join && msg.State == "joined" {
		m.showJoined(msg.Channel)
	}
}

// showJoined shows a channel this view asked to join, once, if the user is
// still where the request started.
func (m *Model) showJoined(channel string) {
	js := m.joinSwitch
	m.joinSwitch = joinSwitch{}
	m.endWait(js.wait)
	if m.name == js.from {
		m.switchTo(channel)
		if js.ref != "" && strings.EqualFold(m.name, channel) && m.selectHeld(js.ref) && js.back != nil {
			m.pushBack(*js.back)
		}
	}
}

// joinSwitch remembers an explicit join until the server confirms it, so
// the view follows the confirmation whichever report arrives first. ref is a
// message a reference click asked to show once this join switches; it lives
// and ends with the join intent.
type joinSwitch struct {
	id, from, channel, ref string
	back                   *backEntry // where the jump to ref started
	wait                   uint64     // the join's waiting notice (endWait)
}

// controlReady reports whether a channel action may start now. One send
// or action is outstanding at a time, and an uncertain action blocks the
// next until reconnect.
func (m *Model) controlReady() bool {
	switch {
	case m.opts.Control == nil:
		m.say(levelWarn, "Chat actions are not available in this view")
	case !m.connected:
		m.say(levelWarn, "Chat is disconnected")
	case m.restoringChannels:
		m.say(levelWait, restoringChannelsNotice)
	case m.pending != nil && m.pending.uncertain:
		target := m.pending.Kind
		if m.pending.Channel != "" {
			target += " in " + m.pending.Channel
		}
		m.say(levelWarn, "An earlier "+target+" is uncertain; reconnect to resolve it")
	case m.pending != nil || m.inflight != "":
		m.say(levelWarn, "Another send or action is still unresolved")
	default:
		return true
	}
	return false
}

// control starts a channel action once controlReady allows it, and
// reports whether it started.
func (m *Model) control(kind, channel string, topic *string) (tea.Cmd, bool) {
	if v := m.views[strings.ToLower(channel)]; v != nil && v.deleted {
		m.say(levelWarn, channel+" was deleted while this chat was open; quit and run yoloctl chat again to use a channel created later with that name")
		return nil, false
	}
	if !m.controlReady() {
		return nil, false
	}
	a := Action{ID: rand.Text(), Kind: kind, Channel: channel, Topic: topic}
	m.pending = &pendingAction{Action: a, created: m.views[strings.ToLower(channel)] == nil}
	if kind == "join" {
		m.joinSwitch = joinSwitch{id: a.ID, from: m.name, channel: channel}
	} else if kind == "part" && strings.EqualFold(m.joinSwitch.channel, channel) {
		// Leaving supersedes an acknowledged join whose membership event has
		// not arrived yet; it must not keep selection stuck on “Joining…”.
		m.joinSwitch = joinSwitch{}
	}
	return m.opts.Control(a), true
}

// pendingAction is the outstanding channel action. created records that no
// view of its channel existed, so a refused join leaves nothing behind.
type pendingAction struct {
	Action
	uncertain         bool
	created           bool
	origin, draftText string
	draftRevision     uint64
}

func (m *Model) controlDone(msg ControlMsg) {
	if m.pending == nil || msg.ID != m.pending.ID {
		return
	}
	pending := *m.pending
	if r := m.reference; r != nil && r.joinID == msg.ID && msg.State != "confirmed" {
		m.clearReference()
	}
	kind, channel := pending.Kind, pending.Channel
	what := map[string]string{"join": "Joining " + channel, "part": "Leaving " + channel, "topic-read": "Reading the topic of " + channel, "topic-set": "Setting the topic of " + channel, "topic-clear": "Clearing the topic of " + channel, "away": "Setting away", "back": "Setting back"}[kind]
	switch msg.State {
	case "confirmed":
		m.pending = nil
		switch kind {
		case "away", "back":
			m.within(pending.origin, func() {
				if m.editor.text == pending.draftText && m.editor.revision == pending.draftRevision {
					m.edit(m.editor.replace(0, len(m.editor.text), ""))
				}
			})
		case "join":
			// The stream may confirm before reporting membership; switch only
			// once the view is actually joined.
			if v := m.views[strings.ToLower(channel)]; v != nil && v.membership == "joined" && m.joinSwitch.id == msg.ID {
				m.showJoined(channel)
			}
		case "topic-set", "topic-clear":
			m.say(levelOK, "Topic updated in "+channel)
		case "part":
			m.say(levelOK, "Left "+channel+"; its draft and history stay here")
		}
	case "refused":
		created := m.pending.created
		m.pending = nil
		reason := "refused"
		if msg.Err != nil {
			reason = msg.Err.Error()
		}
		switch {
		case kind == "join" && msg.Code == CodeUnknownChannel:
			// The bare name: in a shell, a leading # would start a comment.
			m.say(levelError, channel+" is not a channel of this room; create it with yoloctl chat channel create "+strings.TrimPrefix(channel, "#")+", then /join "+channel)
		case kind == "join" && msg.Code == CodeACLDenied:
			m.say(levelError, "The room does not give you access to "+channel+". To check the channel's access settings, run yoloctl chat channel list --space "+m.opts.Space+" --json.")
		default:
			m.say(levelError, what+" failed: "+reason)
		}
		if kind == "join" {
			m.noticeOwner = noticeJoin
			m.joinSwitch = joinSwitch{}
			m.unjoined(channel, created)
		}
	case "uncertain":
		m.pending.uncertain = true
		if kind == "away" || kind == "back" {
			m.ownState = "unknown"
			m.ownReason = ""
		}
		advice := "inspect the channel before trying again"
		if kind == "away" || kind == "back" {
			advice = "reconnect before changing availability"
		}
		m.say(levelWarn, what+" is uncertain; "+advice)
		if kind == "join" {
			m.noticeOwner = noticeJoin
			m.joinSwitch = joinSwitch{}
			m.within(channel, func() {
				if m.membership != "joined" {
					m.membership = "unknown"
					m.touch()
				}
			})
		}
	}
}

// unjoined tidies after a refused join. Membership stays whatever the stream
// reported; a view that only this attempt created, and that holds nothing,
// is removed again. The visible view is never removed.
func (m *Model) unjoined(channel string, created bool) {
	key := strings.ToLower(channel)
	v := m.views[key]
	if v == nil {
		return
	}
	if v.membership == "joining" {
		v.membership = "unknown"
	}
	if !created || v == m.cur || len(v.messages) > 0 || v.editor.text != "" {
		return
	}
	delete(m.views, key)
	m.order = slices.DeleteFunc(m.order, func(name string) bool { return name == key })
}

// channelCommand handles /channels, /join, /part and /topic. Arguments keep
// their bytes after one separator; only a complete single-line draft gets here.
func (m *Model) channelCommand(text string, fields []string) (tea.Cmd, bool) {
	clear := func() { m.edit(m.editor.replace(0, len(m.editor.text), "")) }
	switch fields[0] {
	case "/channels":
		if len(fields) != 1 {
			return nil, false
		}
		clear()
		m.focusPanel()
		if m.opts.RefreshChannels != nil {
			return m.opts.RefreshChannels(), true
		}
		return nil, true
	case "/join":
		if len(fields) != 2 {
			m.say(levelWarn, "Usage: /join NAME")
			return nil, true
		}
		name, ok := canonicalChannel(fields[1])
		if !ok {
			m.say(levelWarn, "Channel names use letters, digits, _ or - (at most 47)")
			return nil, true
		}
		if v := m.views[name]; v != nil && !v.deleted && (v.membership == "joined" || v.membership == "" && strings.EqualFold(name, m.opts.Channel)) {
			clear()
			m.switchTo(name)
			return nil, true
		}
		if m.views[name] == nil && len(m.offeredChannels()) >= maxChannels {
			m.say(levelWarn, fmt.Sprintf("This chat view already has %d channels. Use /channels to switch to one.", maxChannels))
			return nil, true
		}
		if !m.controlReady() {
			return nil, true
		}
		// Only the stream reports membership: the view switches once the
		// server confirms the join, never on the request alone.
		clear()
		cmd, started := m.control("join", name, nil)
		if started {
			m.joinSwitch.wait = m.sayWait("Joining " + name + "…")
		}
		return cmd, true
	case "/part":
		name := m.name
		if len(fields) == 2 {
			var ok bool
			if name, ok = canonicalChannel(fields[1]); !ok {
				m.say(levelWarn, "Channel names use letters, digits, _ or -")
				return nil, true
			}
		} else if len(fields) != 1 {
			m.say(levelWarn, "Usage: /part [NAME]")
			return nil, true
		}
		cmd, started := m.control("part", name, nil)
		if started {
			clear()
		}
		return cmd, true
	case "/topic":
		rest := strings.TrimPrefix(text, "/topic")
		switch {
		case len(fields) == 1:
			clear()
			switch {
			case m.topic != "" && m.topicBy != "":
				m.say(levelInfo, "Topic of "+m.name+": "+m.topic+" (set by "+m.topicBy+")")
			case m.topic != "":
				m.say(levelInfo, "Topic of "+m.name+": "+m.topic)
			case m.topicKnown:
				m.say(levelInfo, "No topic is set for "+m.name)
			default:
				cmd, _ := m.control("topic-read", m.name, nil)
				return cmd, true
			}
		case fields[1] == "clear" && len(fields) == 2:
			// The driver encodes the clear itself; a topic-clear carries no text.
			if cmd, started := m.control("topic-clear", m.name, nil); started {
				clear()
				return cmd, true
			}
		case fields[1] == "set" && strings.HasPrefix(rest, " set "):
			topic := strings.TrimPrefix(rest, " set ")
			if len(topic) > 200 {
				m.say(levelWarn, "A topic has at most 200 bytes")
				return nil, true
			}
			if cmd, started := m.control("topic-set", m.name, &topic); started {
				clear()
				return cmd, true
			}
		default:
			m.say(levelWarn, "Usage: /topic, /topic set TEXT or /topic clear")
		}
		return nil, true
	}
	return nil, false
}

// trimAggregate keeps all channels within the whole-view bounds: hidden
// channels lose their oldest messages first, then the visible one. Drafts
// and an unresolved send are never dropped; trimmed channels show where
// older history stops.
func (m *Model) trimAggregate() {
	if m.win != nil && m.win.swapped {
		return // the live event's caller trims once the lists are back
	}
	size := func(v *channelView) int {
		n := 0
		for _, list := range v.lists() {
			n += len(list)
		}
		return n
	}
	for {
		messages, bytes, lines := 0, 0, 0
		for _, v := range m.views {
			for _, list := range v.lists() {
				for _, msg := range list {
					if countsTowardHistoryLimit(msg) {
						messages++
					}
					bytes += len(msg.Text)
					lines += logicalLines(msg.Text)
				}
			}
		}
		if messages <= max(maxTotalMessages, m.historyCount()) && bytes <= maxTotalBytes && lines <= maxTotalLines {
			return
		}
		var victims []*channelView
		for _, name := range m.order {
			if v := m.views[name]; v != m.cur {
				victims = append(victims, v)
			}
		}
		slices.SortStableFunc(victims, func(a, b *channelView) int { return size(b) - size(a) })
		trimmed := false
		for _, v := range append(victims, m.cur) {
			m.within(v.name, func() { trimmed = m.trimOne() })
			if trimmed {
				break
			}
		}
		if !trimmed {
			return
		}
	}
}

// trimOne drops one displayed message of this channel for the whole-view
// bounds: the live list's oldest first (behind a window it is not on
// screen), else a window row off screen. It reports false when nothing may
// go: an unresolved send stays in its live list.
func (m *Model) trimOne() bool {
	trimmed := false
	m.onLive(func() {
		i := m.oldestLiveEvictable()
		if i < 0 {
			return
		}
		m.evict(i)
		trimmed = true
	})
	if trimmed || m.win == nil {
		return trimmed
	}
	m.captureAnchor()
	return m.windowEvictOne(m.visibleKeys())
}
