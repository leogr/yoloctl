// Package chatui is a transport-neutral human chat component. Its caller owns
// the confined AIRC client, credentials, lifecycle, and host integration policy.
package chatui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/timefmt"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// Delivery describes a whole logical message, never an individual wire chunk.
type Delivery string

const (
	Pending   Delivery = "pending"
	Confirmed Delivery = "confirmed"
	Rejected  Delivery = "rejected"
	Uncertain Delivery = "uncertain"
)

// Outgoing is one send attempt to Channel. The adapter must preserve ID for
// correlation. Attach publishes staged images with this one message.
type Outgoing struct {
	ID, Channel, Text, ReplyTo string
	Attach                     []AttachRef
}

// Message preserves the original logical text, independent of its rendering.
// Account must come from authenticated transport metadata; Nick is display text.
type Message struct {
	ID, ClientID, Account, Nick, Text, ReplyTo string
	// Channel is the message's channel; empty means the default channel.
	Channel string
	Time    time.Time
	Replay  bool
	// Older inserts a message from an explicitly requested older page.
	Older    bool
	Delivery Delivery
	Error    string
	// Artifact is set only from validated server-reserved artifact tags.
	Artifact *ArtifactRef
	// Attachments are the images this one message published, each at its
	// marker's byte offset in Text, from validated reserved tags only.
	Attachments []AttachmentRef
	// Publication scope is assigned by the verified stream, never by the text.
	RoomID, ChannelID string
	Pin               *PinSnapshot
	// Activity marks one of yoloctl's activity records, drawn as one dim
	// line (activity_line.go). Only the chat view's trust check sets it.
	Activity *Activity
	// System marks any other SYSTEM record: one dim event row.
	System *SystemLine
	// A receipt can acknowledge a send before its ordered message arrives.
	awaitingOrder   bool
	breakBefore     bool
	latestHistoryID string
}

// Identity is a trusted room mapping for one authenticated account.
type Identity struct {
	Name string // canonical identity name, used only for input matching/comparison
	// Nick is the saved room nickname: how the account is @mentioned, also
	// while each connection of one human uses its own live alias.
	Nick  string
	Human bool
	// Box marks an enrolled box member: the host can resolve it for
	// attachment, re-validating membership and declaration identity.
	Box bool
	// Agent names the box's agent, for its configured glyph and color.
	Agent string
}

// Member is one connected channel session. Account is empty until the
// transport observes it; such members display as unverified.
type Member struct {
	Nick, Account string
	Op, Voice     bool
	// Away is explicit AWAY state with its reason; it is never inferred.
	Away       bool
	AwayReason string
	Listener   string // authenticated on/off for this connection, or empty
}

// MembersMsg replaces a channel's roster snapshot.
type MembersMsg struct {
	Channel          string
	Members          []Member
	ListenerComplete bool // the viewer negotiated listener support and saw a complete roster
}

// HistoryPageMsg finishes an older-history request: Count messages arrived;
// 0 means no older retained history, negative means the request failed. ID
// is the HistoryRequest's, when the stream reports it.
type HistoryPageMsg struct {
	Channel, ID string
	Count       int
}

// IncomingMsg carries one assembled message from the caller's client stream.
type IncomingMsg struct{ Message Message }

// DeliveryMsg correlates a complete receipt to an Outgoing.ID. Queued/accepted
// responses are Pending; only an observed complete echo/receipt is Confirmed.
type DeliveryMsg struct {
	ID, MessageID, Channel string
	State                  Delivery
	Err                    error
	// Refusal details a definite refusal of a message with attachments.
	Refusal *AttachmentRefusal
}

// ConnectionMsg reports the client connection, not container/server liveness.
type ConnectionMsg struct {
	Connected         bool
	RestoringChannels bool
	// Negotiated per-message bounds; zero keeps the current limits.
	MaxBytes, MaxLines int
	// Attachments: this connection can send text and images as one message.
	Attachments                  bool
	ChannelPins, ChannelPinReads bool
	PinLink                      uint64
	Err                          error
}

// ChannelsRestoredMsg marks the end of startup JOIN and WHO work.
type ChannelsRestoredMsg struct{}

const restoringChannelsNotice = "Restoring chat channels"

// GapMsg makes bounded history loss visible without inventing missing
// context. An empty Channel means the whole connection: every channel's
// continuity, roster, topic and membership evidence becomes unknown.
type GapMsg struct{ Channel, Text string }

// ActionResultMsg reports a host copy/link callback outcome without coupling
// the component to a desktop opener or a clipboard implementation.
type ActionResultMsg struct {
	Text string
	Err  error
}

// JoinedPreferenceSaveErrorMsg reports a local write failure after the room
// confirmed a membership change.
type JoinedPreferenceSaveErrorMsg struct{ Err error }

// AttachTarget is the host's action-time resolution of a participant's box.
// State is running, stopped, missing or revoked; Box is set only when the
// current declaration matches the member's immutable identity. The IDs go
// back to Attach unchanged, so the host can verify them again.
type AttachTarget struct {
	Account, Box, BoxID, State, Reason string
	RoomID, MemberID                   string
	// Generation and Holder, when set, name the exact running session a
	// terminal wait was observed on: the attach joins only it. Only an
	// explicit exact-session action sets them.
	Generation uint64
	Holder     string
	// Running is the session the host's lookup proves running now; an exact
	// action opens only when it is the wait's.
	Running LaunchIdentity
	// Disk is set for a box outside the room: the attach names its exact
	// session (the space's disk, BoxID as its declaration ID, generation and
	// holder) instead of a membership.
	Disk string
}

// AttachTargetMsg answers Options.ResolveAttach.
type AttachTargetMsg struct {
	Target AttachTarget
	Err    error
}

// NickSavedMsg answers Options.SaveNick.
type NickSavedMsg struct {
	Nick string
	Err  error
}

// TopicMsg reports the channel topic: the state on joining, or a Live
// change made by By. An empty Text means no topic is set.
type TopicMsg struct {
	Channel, Text, By string
	Live              bool
	// Unknown marks a topic the stream could not establish (for example
	// after a gap); it is distinct from an unset (empty) topic.
	Unknown bool
}

// AgentsMsg names the agent of trusted members' boxes, by account, for
// their glyphs and colors. It never adds or changes an identity.
type AgentsMsg struct {
	Agents map[string]string
	// Runtime is each box's model and effort evidence by account, read at
	// At; nil leaves the current values. Err reports a failed read: the
	// earlier values stay and show as stale.
	Runtime map[string]AgentRuntime
	// Outside is the same evidence for the agent boxes of the space that
	// are not members of this room, by box name.
	Outside map[string]AgentRuntime
	At      time.Time
	Err     error
	// Session names the chat session the read was made for
	// (Options.Session, SessionMsg.Session): a read or failure for another
	// session has no effect.
	Session string
}

// NickHeldMsg reports that the stream refused, before connecting, because
// another session of this account is connected: the view asks whether to
// take that session over (Options.TakeOver) or close.
type NickHeldMsg struct{}

// SessionMsg updates the local identity after an explicit reconnect.
type SessionMsg struct {
	Nick       string
	RoomID     string
	Identities map[string]Identity
	// Account is the session's authenticated local account; empty keeps it.
	// YourCall is that room and account's remembered dismissals; nil keeps
	// them. Both change together.
	Account  string
	YourCall *YourCallOptions
	Drafts   *DraftOptions
	// Session names the new session; box reads made for another are
	// dropped (AgentsMsg.Session).
	Session string
}

// Options injects every effect. Callbacks return promptly with a tea.Cmd; send
// acceptance alone must not return Confirmed. Copy/OpenLink are explicit user
// actions and must apply the outer host's clipboard/browser policy.
type Options struct {
	DiagramControl func(chatimage.Frame) tea.Cmd
	Now            func() time.Time // nil uses time.Now for display clocks
	Context        context.Context
	// Commands gives each ```yoloctl command fence its card (the command as
	// it would be typed, and a Show chip); nil keeps them as code cards. It
	// must not block or do I/O.
	Commands func(markdownview.CommandFence) (markdownview.CommandCard, bool)
	// Run asks the TUI to run a ▶ Run chip's line; CommandsChanged signals
	// that the cards' chips changed (their targets were read again).
	Run func(markdownview.Action) tea.Cmd
	// Withdraw closes the TUI's popup for the nth ⚠ Confirm chip activated
	// here (counting from 1), when its card changed (edited, removed or
	// another target). The host counts Confirm activations the same way.
	Withdraw        func(n int) tea.Cmd
	CommandsChanged <-chan struct{}
	// CommandsShown is told the command lines of the cards on screen (and
	// of the footer's Run actions) each time that set changes: only those
	// cards' targets are read.
	CommandsShown         func(lines []string)
	Navigation            *filelink.Navigator
	LinkActions           bool
	NavigationUnavailable string
	OpenFile              func(filelink.Target) tea.Cmd
	Space, Channel, Nick  string
	RoomID                string
	// Account is the local human's authenticated account.
	Account         string
	MaxMessageBytes int
	Send            func(Outgoing) tea.Cmd
	// PreviewImage asks the host to show one artifact's image; nil means no
	// previews. ReleasePreview frees a shown image by its host token.
	PreviewImage   func(PreviewRequest) tea.Cmd
	SaveArtifact   func(SaveRequest) tea.Cmd
	StandaloneSave bool
	ReleasePreview func(token string) tea.Cmd
	// PreviewLimit is how many previews show at once (seams.image_previews),
	// 1 when unset; showing one more releases the oldest. PreviewsRefused,
	// when set, is why previews are off (an invalid limit), said once.
	PreviewLimit    int
	PreviewsRefused string
	Copy, OpenLink  func(string) tea.Cmd
	// ConfirmLinks requires a second explicit Ctrl+O for the fixed URL shown
	// in a local prompt. The caller still owns URL validation and opening.
	ConfirmLinks bool
	// Clipboard and Browser describe the host's seams.clipboard and
	// seams.browser policies for Help and Settings; "" means unknown.
	Clipboard, Browser string
	// Identities maps authenticated accounts to trusted display names.
	Identities map[string]Identity
	// Icons are the TUI agent_icons, for agent glyphs and colors.
	Icons map[string]config.AgentIcon
	// LoadOlder requests the page of a channel before its oldest message ID;
	// the caller answers with older IncomingMsgs and one HistoryPageMsg.
	LoadOlder func(HistoryRequest) tea.Cmd
	// LookupReference asks the same stream for one exact retained record.
	LookupReference func(HistoryRequest) tea.Cmd
	// FetchReference looks up one record for a preview without opening a history page.
	FetchReference func(HistoryRequest) tea.Cmd
	// LoadWindow asks the same stream for a window page (HistoryRequest
	// with Window: around a message, or after or before one); the caller
	// answers with one WindowPageMsg once the page's batch closed.
	LoadWindow func(HistoryRequest) tea.Cmd
	// Control runs one channel or connection-availability action and answers with
	// ControlMsg; membership and topic changes arrive as their own messages.
	Control func(Action) tea.Cmd
	// Manage reads the room's channels and boxes and runs one confirmed
	// management step (manage.go); a nil Read offers no Manage dialog.
	Manage ManageOptions
	Pins   func(PinRequest) tea.Cmd
	// LoadChoiceOperators reads optional controller-confirmed channel history.
	LoadChoiceOperators func(ChoiceOperatorsRequest) tea.Cmd
	// RefreshChannels asks the host for its trusted catalog (CatalogMsg).
	RefreshChannels func() tea.Cmd
	// RefreshCatalogHint wakes the existing catalog read from inventory.
	RefreshCatalogHint func(CatalogHint) tea.Cmd
	// ResolveAttach checks, at action time, which box an authenticated
	// account's membership currently names and answers AttachTargetMsg.
	// LayoutRestore is the TUI's layout_restore, shown read-only in Settings.
	LayoutRestore string
	ResolveAttach func(account string) tea.Cmd
	// ResolveSession is ResolveAttach that also proves the running launch,
	// for an exact-session action; nil uses ResolveAttach.
	ResolveSession func(account string) tea.Cmd
	// ResolveBox proves the running launch of a box outside the room by
	// reading that box again on the disk its row was read from, and answers
	// AttachTargetMsg; nil offers no attach.
	ResolveBox func(box, disk string) tea.Cmd
	// Session names the chat session the view starts in (AgentsMsg.Session).
	Session string
	// Attach opens a resolved target's session; it reports ActionResultMsg.
	Attach func(AttachTarget) tea.Cmd
	// Peek starts a screen of the exact running session a terminal wait
	// was observed on, delivering PeekFrameMsg for req.Key until stopped.
	// It sends nothing to the session until the view sends input through
	// the handle, only after an explicit Act here. Nil offers no preview.
	Peek func(req PeekRequest) PeekHandle
	// TerminalPeek is "live" (Act here is offered) or "readonly".
	TerminalPeek string
	YourCall     YourCallOptions // Your call's remembered Dismiss (yourcall.go)
	Drafts       DraftOptions    // per-channel remembered unsent drafts (drafts.go)
	// SaveNick persists a new display nickname and answers NickSavedMsg.
	SaveNick func(nick string) tea.Cmd
	// Reconnect restarts the client stream with saved settings. The host
	// sends ConnectionMsg updates and a SessionMsg; nothing is resent.
	Reconnect func() tea.Cmd
	// PassiveRestore identifies a chat opened from a saved layout.
	PassiveRestore bool
	// ObserveStopped checks the pinned host space during a disconnect.
	// An empty result keeps the transport's notice and retries with backoff.
	ObserveStopped func(context.Context) vmapi.SpaceStoppedError
	// TakeOver connects again, replacing this account's other session that
	// holds the nickname; the user chose it after NickHeldMsg. The host sends
	// ConnectionMsg updates; nothing is resent.
	TakeOver func() tea.Cmd
	// ReadImage reads one host clipboard PNG after a local Ctrl+V and
	// answers ImagePreparedMsg; nil when seams.clipboard is off or image
	// paste is unavailable, so no desktop read happens.
	ReadImage func(ImageRequest) tea.Cmd
	// UploadImage publishes one prepared image and answers
	// ImageUploadedMsg; it never retries.
	UploadImage func(ImageUpload) tea.Cmd
	// NoMotion holds active participant dots steady instead of breathing.
	NoMotion bool
	// Mermaid draws admitted mermaid fences on the screen; nil
	// (markdown.mermaid off, or not the host) keeps them as code cards.
	Mermaid DiagramRenderer
}

const maxMessages = 256
const maxHistoryBytes = 2 << 20
const maxLogicalLines = 32768

type focusMode int

const (
	focusComposer focusMode = iota
	// focusMessages gives arrows and Enter to the selected message's
	// actions. Typing returns to the composer, so text is never a command.
	focusMessages
	// focusReopen explicitly gives r/Enter to the disconnected action.
	focusReopen
	// focusPanel gives arrows and Enter to the side panel's rows (Ctrl+G).
	focusPanel
)

type noticeLevel int

const (
	levelInfo noticeLevel = iota
	// levelWait is work in progress (a spinner); levelNotice a heads-up.
	// Both clear like info: every level up to levelOK goes at the next key.
	levelWait
	levelNotice
	levelOK
	levelWarn
	levelError
)

// Model implements tea.Model. Feed transport messages via the hosting program.
type Model struct {
	diagramImages markdownview.DiagramImages
	pins          pinView
	// commandGen counts redraws of the command cards' chips (their targets
	// were read again), in every channel; it is part of each body's cache key.
	commandGen uint64
	// enterHeld is set by an Enter that showed a file or ran a command, until
	// the next fresh key press: its repeats do nothing.
	enterHeld bool
	// shownCards is the last set of cards on screen told to CommandsShown.
	shownCards     *string
	fileLinks      map[linkCacheKey]filelink.Admissions
	pictureLinks   map[string]map[int]string // each message's admitted picture destinations by reference
	postedPictures postedPictureState
	linkJobs       *linkJobs
	linksBusy      bool
	linksOpening   bool
	linksObserved  map[linkCacheKey]map[string]bool
	linkEpoch      uint64
	diagramActive  *diagramJob
	// channelView is the visible channel; within embeds another one while
	// applying its events. Per-channel state lives there.
	*channelView
	cur               *channelView
	views             map[string]*channelView
	order             []string
	savedDrafts       map[string]Draft
	lastSavedDraft    map[string]Draft
	catalogGeneration uint64
	catalogApplied    bool
	catalogUnobserved bool
	catalogInfo       map[string]ChannelInfo
	catalogOrder      []string
	pending           *pendingAction
	reference         *referenceLookup
	referencePreviews referencePreviews
	// back is where Esc returns after jumps to messages, newest last;
	// backSeq numbers its entries. fwd holds the places going back left,
	// newest last, for forward; pendingVia is the link a click is opening.
	back        []backEntry
	fwd         []backEntry
	backSeq     uint64
	pendingVia  *linkVia
	lastRefresh time.Time
	opts        Options
	// previewCap is the host's image capability; previews are the pane's
	// requested or shown images, oldest first, at most opts.PreviewLimit;
	// previewSeq numbers requests.
	previewCap PreviewCapabilityMsg
	previews   []*imagePreview
	// autoTried holds files (artifact ID and digest) the chat already asked
	// for by itself, or the person hid: they are never shown automatically
	// again in this view. autoFailed is why such a request failed, shown on
	// the chip.
	autoTried   map[string]bool
	autoFailed  map[string]string
	autoLooked  [3]uint64 // what auto-show last looked at (autoLook)
	autoBatch   *autoBatch
	autoEnded   map[string]bool // messages whose batch ended: never another
	refusalSaid bool            // opts.PreviewsRefused was said
	// autoWaitShown holds automatic previews after the host answered
	// hidden, until it says the pane is shown.
	autoWaitShown bool
	// notImage holds files (artifact ID and digest) the host refused as no
	// image it decodes: they offer no preview again in this view.
	notImage   map[string]bool
	previewSeq uint64
	// previewOrder is the newest order received from the host. It also
	// numbers ready replies from hosts that omit an order.
	previewOrder uint64
	// A refit owns the read until the host replies, even if the user hides it.
	previewRefit uint64
	// trueColor says the pane's colour profile keeps 24-bit colours, which a
	// placeholder's image ID needs.
	trueColor     bool
	width, height int
	// Zero is WcWidth, as in Bubble Tea before a supported mode-2027 report.
	widthMethod       ansi.Method
	connected         bool
	restoringChannels bool
	pasting           bool
	hoverY            int // the screen row of the last hover
	// pointerMsg is the message under a buttonless pointer, any of its rows:
	// a channel operator sees its blue pin mark (hoverPinMark). It is found
	// again on each frame from where the pointer is (pointer), so rows that
	// move under a still pointer take the mark with them.
	pointerMsg string
	pointer    struct {
		x, y int
		on   bool
	}
	inflight          string
	inflightChannel   string
	sentFromDraft     bool
	sentRevision      uint64
	sentReplyRevision uint64
	sentText          string
	notice            string
	noticeLevel       noticeLevel
	noticeOwner       noticeOwner
	noticeRead        CatalogRead
	refresh           refreshState
	focus             focusMode
	source            bool
	theme             spaceview.Theme
	tele              boxTelemetry
	rosterOpen        bool
	rosterOverlay     bool
	// panelCursor is the panel row the keyboard is on while focus is
	// focusPanel; panelOverlayFocus records that Ctrl+G opened the panel
	// over the messages, so leaving closes it again.
	panelCursor       int
	panelOverlayFocus bool

	// Confirmed connection availability; offline/gaps are unknown, not back.
	ownState, ownReason string
	// The side panel's lists, each collapsed to its heading by the user.
	channelsCollapsed     bool
	participantsCollapsed bool
	maxLines              int
	quitArmed             bool
	linkPrompt            *linkPrompt
	suggest               *suggestState
	dismissed             string
	pendingRun            bool
	drag                  dragState
	copyOnSelect          bool
	overlay               *overlayState
	layout                viewLayout
	hits                  []hit
	reconnecting          bool
	stopProbe             uint64
	cancelStopProbe       context.CancelFunc
	stoppedSpace          vmapi.SpaceStoppedError
	// rosterScroll is how many participant cards the panel has scrolled
	// past; each frame clamps it to the cards that do not fit.
	rosterScroll    int
	connectionEnded bool
	// gesture identifies the current mouse press, so a drag tick scheduled
	// by an earlier gesture is ignored rather than doubling auto-scroll.
	gesture uint64
	// hover is the click target under a buttonless pointer (see hover.go).
	hover           hoverKey
	answerClick     answerClick
	replyButtons    []paintedActionSpan // reply button cells in the latest frame
	answerEnterHeld bool                // consume repeats even after sending moves focus to the composer
	// marquee scrolls the hovered participant's clipped row (marquee.go).
	marquee marquee
	status  statusAnim // the status message's scroll and spinner
	// noticeSeq numbers the shown message, so a ✕ click applies only to
	// the message it was pressed on.
	noticeSeq uint64
	// joinSwitch is the explicit join whose confirmation shows its channel.
	joinSwitch joinSwitch
	// imageRead and imageUpload are the outstanding clipboard read and image
	// upload, one of each at a time (see attachments.go).
	imageRead   *imageRead
	imageUpload *imageUpload
	// late lists images that left their draft while a host outcome was due.
	late []lateImage
	// attachments: this connection sends text and images as one message
	// (staging.go); sentImages are the images of that message in flight.
	attachments bool
	sentImages  []*draftImage
	// carry is a notice said with sayEverywhere inside within.
	carry *carried
	// sentDraft and sentEnd are the draft when the inflight text left and
	// the length of its prefix that text covers; a draft holding images
	// sends its parts in order (see sendDraft).
	sentDraft string
	sentEnd   int
	// A receipt can establish an answer only for the account and room that sent it.
	sentAccount, sentRoom string
	// resume names the channel whose confirmed part leaves more of an
	// unchanged draft to send.
	resume string
	// attaching is the one participant lookup in flight (see requestAttach);
	// attachSeq numbers lookups so a superseded answer is ignored.
	attaching *attachLookup
	attachSeq uint64
	// runtime is the members' model and effort by account, as last read at
	// runtimeAt; runtimeErr is the failure of a later read (see runtime.go).
	runtime    map[string]AgentRuntime
	outside    map[string]AgentRuntime // the space's boxes outside the room, by name
	runtimeAt  time.Time
	runtimeErr string
	// self is the local user's mention tokens as the last transcript build
	// resolved them (see selfNames); bound is the name bindings the views
	// last reconciled with (see reconcile).
	self  string
	bound nameBindings
	// choiceAnswers remembers confirmed replies across display and account changes.
	choiceAnswers map[choiceAnswerKey]choiceAnswer
	// yourCall is the open Your call view (yourcall.go), nil while a channel shows.
	yourCall         *yourCallState
	yourCallAnswered map[questionKey]time.Time // this account's latest reply (not a close mark)
	choiceOperators  choiceOperatorState
	yourCallClosed   map[questionKey]closeWitness  // the first allowed close mark
	yourCallScans    map[questionKey]*evidenceScan // Load newer messages, per question
	// yourCallScanQueue holds the not-known questions one Load newer
	// messages still has to read, one after another: the host keeps a
	// single waiting history request and refuses a second.
	yourCallScanQueue []questionKey
	yourCallScanWait  uint64                   // the "for N questions" message (endWait)
	yourCallGaps      map[string]*reconnectGap // per channel, since the last disconnect
	yourCallEpoch     uint64                   // counts disconnects, for scans and gaps
	// yourCallFrame shares one View's question scan (yourCallQuestions).
	yourCallFrame *yourCallFrame
	// yourCallKept is the last View's complete scan, reused while only
	// events that change nothing it reads follow (yourCallInert).
	yourCallKept *yourCallFrame
	// confirmChips are the ⚠ Confirm chips activated here whose popup may
	// still be open, each with its count, kept until withdrawn (syncConfirm);
	// confirmCount counts every Confirm activation.
	confirmChips []clickedChip
	confirmCount int
	// keepChip is the opened picture whose chip line a pane-size change
	// keeps in view at the next placed frame (preview_image.go).
	keepChip *openedChip
	// peekKey names the running screen (peek.go), peekHandle drives
	// it, peek is its newest frame.
	peekRow    string // the row whose preview runs
	peekKey    string // its run's own key
	peekRuns   uint64
	peekHandle PeekHandle
	peek       *PeekFrameMsg
	// acting: Act here gave the live screen the keyboard (peek.go);
	// actSkip consumes the activating key's repeats; livePaste collects a
	// streamed paste; peekPanX/Y move the shown window locally.
	acting  bool
	actSkip bool
	// livePressed: keys whose press the live session got, so their
	// release goes to that same session.
	livePressed        map[string]PeekHandle
	livePaste          string
	peekPanX, peekPanY int
	// actHold: Act here ended by itself; the view says why and takes
	// every key, doing nothing, until Ctrl+] or a click. peekReq is the
	// running peek's request.
	actHold     string
	actHoldWarn bool
	peekReq     PeekRequest
	// actHoldReq is the request the hold is about; actHoldScreen marks a
	// hold made because its screen ended, which a later replacement names.
	actHoldReq    PeekRequest
	actHoldScreen bool
}

// wireLineBytes approximates the text one IRC line carries after the relay
// prefix; the AIRC client remains authoritative and refuses what does not fit.
const wireLineBytes = 440

// New creates a disconnected view. The caller supplies ConnectionMsg once its
// authenticated client stream is ready; no network connection is opened here.
func New(opts Options) *Model {
	if opts.Channel == "" {
		opts.Channel = "#space"
	}
	if opts.MaxMessageBytes <= 0 {
		opts.MaxMessageBytes = DefaultMessageBytes
	}
	opts.MaxMessageBytes = min(opts.MaxMessageBytes, MaxMessageBytes)
	if name, ok := canonicalChannel(opts.Channel); ok {
		opts.Channel = name
	}
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithCancel(ctx)
	v := newChannelView(opts.Channel, opts.MaxMessageBytes)
	m := &Model{fileLinks: map[linkCacheKey]filelink.Admissions{}, linksObserved: map[linkCacheKey]map[string]bool{}, linkJobs: &linkJobs{ctx: ctx, cancel: cancel}, channelView: v, cur: v, views: map[string]*channelView{v.name: v}, order: []string{v.name},
		opts: opts, rosterOpen: true, copyOnSelect: true, theme: spaceview.NewTheme(true, nil, opts.Icons)}
	m.seedDrafts(opts.Drafts)
	return m
}

// Draft returns unrendered editable text.
func (m *Model) Draft() string { return m.editor.text }

// SetDraft restores a textual draft, subject to the same bounds as paste.
func (m *Model) SetDraft(text string) error {
	text, err := cleanInput(text)
	if err != nil {
		return err
	}
	return m.editor.replace(0, len(m.editor.text), text)
}

// Messages returns a detached snapshot, including local delivery state.
func (m *Model) Messages() []Message { return slices.Clone(m.messages) }

func (m *Model) Init() tea.Cmd {
	if m.opts.NavigationUnavailable != "" {
		m.say(levelWarn, m.opts.NavigationUnavailable)
	}
	return tea.Batch(tea.RequestBackgroundColor, m.watchCommands())
}

// compact reports the window too small to show anything but the channel
// names and "Resize to at least 20×7".
func (m *Model) compact() bool { return m.width < 20 || m.height < 7 }

// syncAction keeps the selected action the one the person selected, by its
// ID, whatever drew the message's actions again since: a Run that appeared
// never takes another action's place, and a selected action that is gone (a
// Run whose target changed) leaves the first action selected, so Enter runs
// no command without a fresh selection.
func (m *Model) syncAction() {
	if m.actionID == "" {
		return
	}
	if i := slices.IndexFunc(m.messageActions(), func(a messageAction) bool { return a.id == m.actionID }); i >= 0 {
		m.actionIndex = i
		return
	}
	m.actionIndex, m.actionID = 0, ""
}

// commandsChangedMsg redraws the cards after their chips' targets changed.
type commandsChangedMsg struct{}

// reportShown tells CommandsShown the Watch keys of the command cards on
// screen, and of the Run actions the footer offers, when that set changed.
func (m *Model) reportShown(rows []transcriptRow, footer bool) {
	if m.opts.CommandsShown == nil {
		return
	}
	if m.linkPrompt != nil {
		rows, footer = nil, false // the browser confirmation covers every card
	}
	var shown []string
	add := func(line string) {
		if line != "" && !slices.Contains(shown, line) {
			shown = append(shown, line)
		}
	}
	for _, r := range rows {
		if b, ok := m.bodyCache[r.key]; ok && r.key != "" && r.line >= 0 && r.line < len(b.lines) {
			add(b.lines[r.line].Card)
		}
		if r.kind == rowEvent && r.line == lineHeader {
			if i := m.indexOf(r.key); i >= 0 {
				if c, ok := m.activityChip(&m.messages[i]); ok {
					add(c.watch)
				}
			}
		}
	}
	if footer && m.focus == focusMessages && m.actionsShown() {
		for _, c := range m.messageChips(m.selectedMessage()) {
			if c.act.Kind == markdownview.IntentRun {
				add(c.watch)
			}
		}
	}
	key := strings.Join(shown, "\x00")
	if m.shownCards != nil && *m.shownCards == key {
		return
	}
	m.shownCards = &key
	m.opts.CommandsShown(shown)
}

func (m *Model) watchCommands() tea.Cmd {
	if m.opts.CommandsChanged == nil {
		return nil
	}
	changed := m.opts.CommandsChanged
	return func() tea.Msg {
		if _, ok := <-changed; !ok {
			return nil
		}
		return commandsChangedMsg{}
	}
}

func (m *Model) say(level noticeLevel, text string) {
	m.notice, m.noticeLevel = text, level
	m.noticeOwner, m.noticeRead = noticeGeneric, CatalogRead{}
	// A new message replaces the one shown: a quit warning it replaces no
	// longer stands, and a click begun on the old ✕ does not reach it.
	m.quitArmed = false
	m.noticeSeq++
}

// sayWait shows work in progress (a spinner) and returns its message's
// sequence, for endWait once the work ends.
func (m *Model) sayWait(text string) uint64 {
	m.say(levelWait, text)
	return m.noticeSeq
}

// endWait removes the work-in-progress message seq when the work ended
// without a message of its own, so no spinner outlives it. A newer message
// stays.
func (m *Model) endWait(seq uint64) {
	if seq != 0 && m.noticeSeq == seq && m.noticeLevel == levelWait {
		m.clearNotice()
	}
}

// touch marks the transcript rows stale. Scrolling, typing, key releases
// and pointer motion do not touch, so they repaint only visible rows.
func (m *Model) touch() { m.generation++ }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	before := m.cur
	cmd := m.updateView(msg)
	if before != m.cur {
		m.pinChannelSelected()
	}
	return m, tea.Batch(cmd, m.syncDiagramImages(), m.settlePinReference(), m.settleReferencePreviews(), m.settlePins(), m.settleStatus())
}

func (m *Model) updateView(msg tea.Msg) tea.Cmd {
	if !yourCallInert(msg) {
		m.yourCallKept = nil // anything else may change what the scan reads
	}
	if cmd, handled := m.updateDiagramImages(msg); handled {
		return cmd
	}
	answeredAuto := m.answersAutomatic(msg)
	previewCmd, handled := m.previewUpdate(msg)
	if handled {
		cmd := tea.Batch(previewCmd, m.resizePreview())
		switch msg.(type) {
		case PreviewCapabilityMsg, PreviewShownMsg:
			// Support arrived, or the pane is shown again: the newest image
			// message's pictures may show now.
			cmd = tea.Batch(cmd, m.autoPreview())
		case PreviewReadyMsg, PreviewErrorMsg:
			if answeredAuto {
				// The host answered what the chat asked by itself: the next
				// picture of the batch is asked now, with no other event to
				// wait for (a busy answer still waits for the next change).
				cmd = tea.Batch(cmd, m.autoPreview())
			}
		}
		return cmd
	}
	room, account, link := m.opts.RoomID, m.opts.Account, m.refresh.link
	var keepPanelCursor func()
	switch msg.(type) {
	case CatalogMsg, MembershipMsg:
		keepPanelCursor = m.keepPanelCursor()
	}
	_, cmd := m.update(msg)
	if keepPanelCursor != nil {
		keepPanelCursor()
		if m.suggest != nil && strings.HasPrefix(m.suggest.word, "#") &&
			slices.ContainsFunc(m.suggest.items, func(s suggestion) bool { return !m.offersChannel(s.label) }) {
			m.refreshSuggest()
		}
	}
	resetPosted := room != m.opts.RoomID || account != m.opts.Account || link != m.refresh.link
	switch msg := msg.(type) {
	case ConnectionMsg:
		resetPosted = resetPosted || !msg.Connected
	case MembershipMsg:
		m.observePostedMembership(msg)
	}
	switch msg.(type) {
	case CatalogMsg, ConnectionMsg, MembershipMsg, SessionMsg, RefreshLinkMsg:
		cmd = tea.Batch(cmd, m.syncPostedPictures(resetPosted))
	}
	m.cancelStalePostedLookup()
	if resetPosted {
		m.resetReferencePreviews()
	}
	switch event := msg.(type) {
	case GapMsg:
		if event.Channel == "" {
			m.resetReferencePreviews()
		}
	}

	m.syncPeek()
	cmd = tea.Batch(cmd, m.syncConfirm())
	cmd = tea.Batch(previewCmd, cmd, m.syncDrafts())
	if v := m.cur; v.win == nil && v.follow {
		// The reader is at the latest messages again, by whatever means:
		// a later Esc must not jump to an old place.
		m.dropBack()
	}
	switch msg.(type) {
	case AvailabilityMsg, MembersMsg, IncomingMsg, DeliveryMsg, CatalogMsg, SessionMsg, ConnectionMsg, GapMsg, MembershipMsg:
		m.reconcile()
	}
	if m.focus == focusReopen && !m.reopenOffered() {
		m.focus = focusComposer
	}
	m.settleImages()
	if next := m.resizePreview(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	// Previews belong to the channel on screen: another channel's are
	// released, so a switch leaves no image registered.
	if next := m.releaseWhere(func(p *imagePreview) bool {
		return m.cur == nil || !strings.EqualFold(p.channel, m.cur.name) ||
			p.posted != nil && (m.source || m.indexOf(p.key) < 0)
	}); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	if next := m.autoPreview(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	if next := m.settleFileLinks(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	if next := m.settleDiagrams(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	if next := m.settleMarquee(); next != nil {
		cmd = tea.Batch(cmd, next)
	}
	if channel := m.resume; channel != "" {
		m.resume = ""
		var next tea.Cmd
		m.within(channel, func() { next = m.sendDraft() })
		if next != nil {
			cmd = tea.Batch(cmd, next)
		}
	}
	return cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case commandsChangedMsg:
		// Every card is drawn again with its chip's new target. A press
		// in progress stays valid: its release acts only on the same chip.
		m.commandGen++
		m.built.rows = nil
		return m, m.watchCommands()
	case linkAdmissionMsg:
		m.receiveFileLinks(msg)
	case fileOpenedMsg:
		return m, m.checkedFile(msg)
	case diagramResultMsg:
		m.diagramResult(msg)
	case diagramSettleMsg:
	case tea.ModeReportMsg:
		// Mirror Bubble Tea v2.0.10's renderer predicate, including Reset
		// (supported but currently off). The renderer never reverts.
		if msg.Mode == ansi.ModeUnicodeCore && (msg.Value == ansi.ModeReset || msg.Value == ansi.ModeSet || msg.Value == ansi.ModePermanentlySet) {
			m.setWidthMethod(ansi.GraphemeWidth)
		}
	case tea.WindowSizeMsg:
		width, height := max(msg.Width, 0), max(msg.Height, 0)
		if width == m.width && height == m.height {
			break
		}
		m.replyButtons = m.replyButtons[:0]
		if m.keepChip == nil {
			m.keepChip = m.openedChipOnScreen() // judged on the frame before the change
		}
		m.captureAnchor()
		m.width, m.height = width, height
		m.hover = hoverKey{} // every target may have moved
		if m.linkPrompt != nil {
			m.linkPrompt.closeWidth = 0
		}
	case tea.BackgroundColorMsg:
		m.theme = spaceview.NewTheme(msg.IsDark(), msg.Color, m.opts.Icons)
		m.eachView(func() {
			m.bodyCache = map[string]cachedBody{}
			m.touch()
		})
	case tea.PasteStartMsg:
		m.pasting = true
		m.suggest = nil
	case tea.PasteEndMsg:
		m.pasting = false
		if paste := m.livePaste; paste != "" {
			m.livePaste = ""
			if m.acting && m.peekHandle != nil {
				m.peekHandle.Send(PeekInput{Paste: paste})
			}
		}
		m.refreshSuggest()
	case tea.PasteMsg:
		if m.linkPrompt != nil || m.overlay != nil {
			break
		}
		if m.yourCall != nil {
			m.yourCallPaste(msg.Content)
			break
		}
		m.quitArmed = false
		m.focus = focusComposer
		m.enterEditing() // a paste is a deliberate edit
		start := m.editor.cursor
		if err := m.editor.insert(msg.Content); err != nil {
			m.edit(err)
		} else {
			m.editor.foldPaste(start)
		}
		m.refreshSuggest()
	case tea.KeyReleaseMsg:
		if msg.Code == tea.KeyEnter {
			m.answerEnterHeld = false
		}
		m.liveRelease(msg)
	case tea.KeyPressMsg:
		return m, m.runPending(m.key(msg))
	case tea.MouseMsg:
		return m, m.runPending(m.mouse(msg))
	case dragTickMsg:
		return m, m.dragStep(msg)
	case TelemetryMsg, TelemetryLostMsg:
		return m, m.applyTelemetry(msg)
	case pulseTickMsg:
		return m, m.pulseTick(msg)
	case marqueeTickMsg:
		return m, m.marqueeAdvance(msg)
	case statusTickMsg:
		return m, m.statusAdvance(msg)
	case ImagePreparedMsg:
		m.imagePrepared(msg)
	case ImageUploadedMsg:
		return m, m.imageUploaded(msg)
	case AvailabilityMsg:
		m.availability(msg)
	case ManageSnapshotMsg:
		m.manageSnapshot(msg)
		return m, nil
	case ManageResultMsg:
		return m, m.manageResult(msg)
	case TemplatesMsg:
		m.manageTemplates(msg)
		return m, nil
	case RolesMsg:
		m.manageRoles(msg)
		return m, nil
	case TemplatePreviewMsg:
		m.managePreview(msg)
		return m, nil
	case MembersMsg:
		if m.deletedView(msg.Channel) {
			break
		}
		m.within(msg.Channel, func() {
			m.observeMembers(slices.Clone(msg.Members))
			m.rosterSeen = true
			m.listenerComplete = msg.ListenerComplete
			m.channelView.pins.roster = m.channelView.pins.joined
			m.touch()
		})
		m.refreshSuggest()
		accounts := make([]string, 0, len(msg.Members))
		for _, member := range msg.Members {
			accounts = append(accounts, member.Account)
		}
		return m, m.refreshForUnknown(accounts...)
	case LatestHistoryMsg:
		m.latestHistory(msg)
	case HistoryPageMsg:
		m.within(msg.Channel, func() { m.onLive(func() { m.historyPage(msg) }) })
	case ReferenceLookupMsg:
		if cmd, handled := m.referencePreviewResult(msg); handled {
			return m, cmd
		}
		if cmd, handled := m.postedPictureResult(msg); handled {
			return m, cmd
		}
		return m, m.referenceResult(msg)
	case WindowPageMsg:
		if ok, cmd := m.evidencePage(msg); ok {
			return m, cmd
		}
		m.windowPage(msg)
	case IncomingMsg:
		if m.deletedView(msg.Message.Channel) {
			break
		}
		m.yourCallArrival(msg.Message)
		m.within(msg.Message.Channel, func() {
			m.onLive(func() {
				m.captureAnchor()
				m.incoming(msg.Message)
				m.published(msg.Message)
				m.pinHistory(msg.Message)
			})
			if m.win != nil && !msg.Message.Replay {
				m.win.end = false // something newer exists again
			}
			m.trimAggregate()
			m.touch()
		})
		if !msg.Message.Replay {
			return m, m.refreshForUnknown(msg.Message.Account)
		}
	case DeliveryMsg:
		channel := msg.Channel
		if channel == "" && msg.ID == m.inflight {
			channel = m.inflightChannel
		}
		m.within(channel, func() {
			m.onLive(func() {
				m.captureAnchor()
				m.delivery(msg)
			})
			m.touch()
		})
	case ConnectionMsg:
		if !msg.Connected {
			m.yourCallDisconnected()
		}
		cmd := m.connection(msg)
		m.pinConnection(msg)
		return m, cmd
	case ChannelsRestoredMsg:
		m.restoringChannels = false
		if m.notice == restoringChannelsNotice || m.notice == restoringChannelsNotice+". Draft retained" {
			m.clearNotice()
		}
	case PinResultMsg:
		m.pinResult(msg)
	case stoppedSpaceMsg:
		if msg.probe == m.stopProbe && m.reopenOffered() {
			m.stoppedSpace = msg.space
			m.say(levelError, msg.notice)
			m.noticeOwner = noticeStopped
		}
	case NickHeldMsg:
		m.nickHeld()
	case GapMsg:
		m.gap(msg)
	case CatalogMsg:
		return m, m.catalog(msg)
	case ChoiceOperatorsMsg:
		return m, m.choiceOperatorResult(msg)
	case MembershipMsg:
		m.membershipChanged(msg)
	case ControlMsg:
		m.controlDone(msg)
	case RefreshLinkMsg:
		if m.refreshLink(msg.Link) && m.choiceOperators.latest.Read.Link != msg.Link {
			m.choiceOperators.active = 0
			m.choiceOperators.latest = ChoiceOperatorsRequest{}
		}
		m.pinNewLink(msg.Link)
	case RefreshResultMsg:
		m.refreshResult(msg)
	case ActionResultMsg:
		if msg.Err != nil {
			m.say(levelError, msg.Err.Error())
		} else if msg.Text != "" {
			m.say(levelOK, msg.Text)
		}
	case JoinedPreferenceSaveErrorMsg:
		if msg.Err != nil {
			text := oneLine(msg.Err.Error())
			m.addPresence(presenceGuide, text)
			m.say(levelError, text)
		}
	case PeekFrameMsg:
		m.peekFrame(msg)
	case AttachTargetMsg:
		// Answers come wrapped by requestAttach; a bare one acts only when
		// no lookup is pending, so it cannot stand in for another's answer.
		if m.attaching == nil {
			return m, m.attachResolved(msg)
		}
	case attachDoneMsg:
		return m, m.attachDone(msg)
	case NickSavedMsg:
		return m, m.nickSaved(msg)
	case AgentsMsg:
		m.agents(msg)
	case TopicMsg:
		if m.deletedView(msg.Channel) {
			break
		}
		m.within(msg.Channel, func() {
			m.topic, m.topicBy, m.topicKnown = oneLine(msg.Text), oneLine(msg.By), !msg.Unknown
			if msg.Unknown {
				m.topic, m.topicBy = "", ""
			}
			if msg.Live {
				m.addPresence(presenceTopic, m.topicBy+"\x00"+m.topic)
			}
			m.touch()
		})
	case SessionMsg:
		oldAccount, oldRoom := m.opts.Account, m.opts.RoomID
		m.clearPins()
		m.clearReference()
		m.dropHistory()
		m.opts.Nick = msg.Nick
		if msg.RoomID != "" {
			m.opts.RoomID = msg.RoomID
		}
		if msg.Identities != nil {
			m.opts.Identities = msg.Identities
		}
		if msg.Account != "" {
			m.opts.Account = msg.Account
		}
		if oldRoom != m.opts.RoomID {
			m.choiceOperators.accounts = nil
		}
		if msg.YourCall != nil {
			m.setYourCall(*msg.YourCall)
		}
		if msg.Drafts != nil {
			m.setDrafts(*msg.Drafts)
		}
		m.opts.Session = msg.Session
		m.refreshParticipantLabels()
		// A new session may map accounts differently: nothing read or asked
		// under the old one applies.
		m.runtime, m.outside, m.runtimeAt, m.runtimeErr = nil, nil, time.Time{}, ""
		m.cancelAttach("the chat session changed")
		indexAnswers := (oldRoom == "" || oldRoom == m.opts.RoomID) &&
			(oldRoom != m.opts.RoomID || oldAccount != m.opts.Account)
		m.eachView(func() {
			m.bodyCache = map[string]cachedBody{}
			m.touch()
			if indexAnswers {
				for _, list := range m.lists() {
					for _, reply := range list {
						m.observeAnswer(reply)
					}
				}
			}
		})
	}
	return m, nil
}

// historyPage finishes the visible-or-hidden view's older-page request.
func (m *Model) historyPage(msg HistoryPageMsg) {
	if msg.ID != "" && m.olderRequest != "" && msg.ID != m.olderRequest {
		return // a page this view did not ask for
	}
	m.captureAnchor()
	wait := m.olderWait
	m.loadingOlder, m.olderRequest, m.olderWait = false, "", 0
	m.touch()
	switch {
	case msg.Count == 0:
		m.historyEnd, m.evictedOldest = true, false
		m.say(levelInfo, "Beginning of retained history")
	case msg.Count < 0:
		m.say(levelWarn, "Older history is unavailable")
	case m.olderSkipped > 0:
		m.say(levelWarn, fmt.Sprintf("Display history is full; %d older messages were not shown", m.olderSkipped))
	case m.filter != nil:
		// The page is the one before the oldest underlying message, matched
		// or not; nothing else is fetched until the next explicit Page Up.
		keep, shown := m.shown(m.bindings()), 0
		for i := range min(m.olderAt, len(m.messages)) {
			if keep[i] {
				shown++
			}
		}
		m.say(levelInfo, fmt.Sprintf("Loaded %d older messages; %d shown by the filter · Page Up loads more", msg.Count, shown))
	default:
		m.endWait(wait)
	}
}

// gap marks continuity lost in one channel or, for an empty channel, in all
// of them: their roster, topic and membership are unknown until reported.
func (m *Model) gap(msg GapMsg) {
	mark := func() {
		m.breakHistory()
		m.addPresence(presenceGap, oneLine(msg.Text))
		m.touch()
	}
	if msg.Channel != "" {
		m.within(msg.Channel, mark)
	} else {
		m.eachView(mark)
	}
	m.say(levelWarn, "History gap: "+msg.Text)
}

// runPending runs a command chosen from the suggestions with Enter or a
// click, after the input that chose it.
func (m *Model) runPending(cmd tea.Cmd) tea.Cmd {
	if !m.pendingRun {
		return cmd
	}
	m.pendingRun = false
	return tea.Batch(cmd, m.submit())
}

func (m *Model) connection(msg ConnectionMsg) tea.Cmd {
	m.endStopProbe()
	m.captureAnchor()
	m.clearReference()
	m.dropHistory() // positions read before a new stream may not mean the same
	wasConnected := m.connected
	m.connected, m.connectionEnded = msg.Connected, !msg.Connected
	m.restoringChannels = msg.RestoringChannels
	m.ownState, m.ownReason = "unknown", ""
	if msg.Connected {
		m.ownState, m.attachments = "back", msg.Attachments
	}
	m.eachView(func() {
		m.listenerComplete = false
		if msg.Connected && msg.MaxBytes > 0 {
			m.editor.limit = min(msg.MaxBytes, m.opts.MaxMessageBytes)
		}
		if msg.Connected && m.joinedAt.IsZero() && m.canSend() {
			m.joinedAt = time.Now()
		}
		if !msg.Connected {
			m.breakHistory()
			if wasConnected && m.canSend() {
				m.addPresence(presenceDisconnect, "Chat disconnected")
			}
			// Unknown until the next stream lists the room again.
			m.members, m.rosterSeen = nil, false
			if m.reconnecting && msg.Err == nil {
				m.onLive(func() { m.loadingOlder, m.historyEnd, m.olderWait = false, false, 0 })
			}
			if m.win != nil {
				// A window stays like any reading position; its pending
				// page is lost with the stream.
				m.win.edge, m.win.end = nil, false
			}
		}
		m.touch()
	})
	if msg.Connected && msg.MaxLines > 0 {
		m.maxLines = msg.MaxLines
	}
	if msg.Connected {
		if m.reconnecting {
			m.reconnecting = false
			m.say(levelOK, "Reconnected as "+m.opts.Nick)
		} else if msg.Err != nil {
			m.say(levelWarn, msg.Err.Error())
		}
		return nil
	}
	m.linkPrompt = nil
	m.pending, m.joinSwitch = nil, joinSwitch{} // a new stream starts with no outstanding action
	uncertain := m.inflight != ""
	if uncertain {
		m.within(m.inflightChannel, func() {
			m.onLive(func() {
				m.delivery(DeliveryMsg{ID: m.inflight, State: Uncertain, Err: errors.New("connection lost; delivery must be inspected")})
			})
		})
	}
	m.lostImage()
	if m.reconnecting && msg.Err == nil {
		m.say(levelWait, "Reconnecting…")
		return nil
	}
	m.reconnecting = false
	// Reconnect is explicit: a new view loads history; nothing is resent.
	notice := "Disconnected; rerun yoloctl chat to reconnect"
	if m.opts.Reconnect != nil {
		notice = "Disconnected; choose Reopen to reconnect"
	}
	if msg.Err != nil {
		notice += " (" + msg.Err.Error() + ")"
	}
	if uncertain {
		notice += uncertainSendNotice
	}
	m.say(levelError, notice)
	return m.probeStoppedSpace(uncertain)
}

// nickHeld asks whether to replace this account's other session holding the
// nickname. The refused stream connected nothing; without a host TakeOver
// the refusal is only reported.
func (m *Model) nickHeld() {
	m.reconnecting = false
	if m.opts.TakeOver == nil {
		m.say(levelError, "@"+oneLine(m.opts.Nick)+" is in use by another chat session of your account")
		return
	}
	m.openOverlay(overlayState{kind: overlayTakeOver})
}

// nickSaved continues Save and reconnect once the host saved the nickname.
func (m *Model) nickSaved(msg NickSavedMsg) tea.Cmd {
	if m.overlay != nil && m.overlay.kind == overlaySettings {
		m.overlay.saving = false
	}
	if msg.Err != nil {
		if m.overlay != nil && m.overlay.kind == overlaySettings {
			m.overlay.problem = msg.Err.Error()
		}
		m.say(levelError, "Nickname not saved: "+msg.Err.Error())
		return nil
	}
	m.overlay = nil
	if m.opts.Reconnect == nil {
		m.say(levelOK, "Saved nickname "+msg.Nick+"; it applies the next time you open chat")
		return nil
	}
	if m.inflight != "" {
		m.say(levelWarn, "Saved nickname "+msg.Nick+"; reconnect after the unresolved send settles (/settings)")
		return nil
	}
	m.reconnecting = true
	m.say(levelWait, "Saved nickname "+msg.Nick+"; reconnecting…")
	return m.opts.Reconnect()
}

func (m *Model) edit(err error) {
	if err != nil {
		m.say(levelError, err.Error())
	}
}

func (m *Model) key(k tea.KeyPressMsg) tea.Cmd {
	m.answerClick = answerClick{}
	if k.Code == tea.KeyEnter {
		if k.IsRepeat && m.answerEnterHeld {
			return nil
		}
		if !k.IsRepeat {
			m.answerEnterHeld = false
		}
	}
	e := &m.editor
	k.Mod &^= tea.ModCapsLock | tea.ModNumLock
	if k.Code == '[' && k.Mod == tea.ModCtrl {
		// The same key as Esc in a terminal; some report it apart. Every
		// Esc path (prompts, panels, back) takes it.
		k = tea.KeyPressMsg{Code: tea.KeyEscape}
	}
	// The repeats of an Enter that showed a file or ran a command are its
	// own, whatever is selected or focused by then (the action may be gone):
	// only a fresh press acts again.
	if !k.IsRepeat {
		m.enterHeld = false
	} else if m.enterHeld && strings.ToLower(k.Keystroke()) == "enter" {
		return nil
	}
	if m.linkPrompt != nil {
		return m.linkPromptKey(k)
	}
	if m.overlay != nil {
		return m.overlayKey(k)
	}
	if m.noticeLevel <= levelOK {
		m.clearNotice()
	}
	if m.pasting && m.yourCall != nil {
		// No editor takes a paste while the view covers it; the live
		// screen, while acting, takes it as text.
		// The whole paste is sent at its end, as one input.
		if m.acting && m.peekHandle != nil {
			switch k.Code {
			case tea.KeyEnter:
				m.livePaste += "\n"
			case tea.KeyTab:
				m.livePaste += "\t"
			default:
				m.livePaste += k.Text
			}
		}
		return nil
	}
	if m.pasting {
		m.quitArmed = false
		m.focus = focusComposer
		m.enterEditing()
		switch k.Code {
		case tea.KeyEnter:
			m.edit(e.insert("\n"))
		case tea.KeyTab:
			m.edit(e.insert("\t"))
		default:
			m.edit(e.insert(k.Text))
		}
		return nil
	}
	// Only the explicitly focused, displayed action owns r. Pasted or
	// extended committed text above/below always goes to the composer.
	// Act here and its held state own every key, before any other action
	// such as Reconnect can take one.
	if m.yourCall != nil && (m.acting || m.actHold != "") {
		cmd, _ := m.yourCallKey(k, strings.ToLower(k.Keystroke()))
		return cmd
	}
	if cmd, handled := m.reopenKey(k); handled {
		return cmd
	}
	if m.focus == focusPanel {
		if cmd, handled := m.panelKey(k); handled {
			return cmd
		}
	}
	if m.yourCall != nil {
		if cmd, handled := m.yourCallKey(k, strings.ToLower(k.Keystroke())); handled {
			return cmd
		}
	}
	if cmd, handled := m.diagramKey(k); handled {
		return cmd
	}
	// Text-only/extended events are committed data, including payloads that
	// spell a command name. Printable text with Shift is data too.
	if k.Text != "" && (k.Code == 0 || k.Code == tea.KeyExtended || k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta|tea.ModHyper) == 0) {
		m.quitArmed = false
		m.focus = focusComposer
		m.enterEditing()
		m.edit(e.insert(k.Text))
		m.refreshSuggest()
		return nil
	}
	// String() prefers committed Text, which may literally be "enter" or
	// "ctrl+c". Only physical keystrokes may dispatch commands.
	key := strings.ToLower(k.Keystroke())
	if key != "up" && key != "down" {
		e.column = nil
	}
	if key != "ctrl+c" {
		m.quitArmed = false
	}
	switch key {
	case "ctrl+c":
		// Quit is explicit: a second Ctrl+C confirms, so a draft is not lost.
		if m.quitArmed {
			return tea.Quit
		}
		notice := "Press Ctrl+C again to quit"
		if strings.TrimSpace(e.text) != "" {
			notice += "; the unsent draft will be lost"
		}
		m.say(levelWarn, notice)
		m.quitArmed = true // only while this warning is the message shown
		return nil
	case "ctrl+p":
		m.toggleParticipants()
		return nil
	case "ctrl+g":
		m.focusPanel()
		return nil
	case "alt+m":
		if !k.IsRepeat {
			m.toggleForMe()
		}
		return nil
	case "alt+f":
		if !k.IsRepeat {
			m.openFilterPicker()
		}
		return nil
	case quoteKey:
		if k.IsRepeat {
			return nil
		}
		return m.quoteSelection()
	case "alt+left":
		return m.cycle(-1)
	case "alt+right":
		return m.cycle(1)
	case "alt+1", "alt+2", "alt+3", "alt+4", "alt+5", "alt+6", "alt+7", "alt+8", "alt+9":
		order := m.offeredChannels()
		if i := int(key[len(key)-1] - '1'); i < len(order) {
			return m.chooseChannel(order[i])
		}
		return nil
	case "ctrl+s":
		m.toggleSource()
		return nil
	case "pgup":
		return m.scrollUp(m.page())
	case "pgdown":
		return m.scrollDown(m.page())
	case "alt+pgup", "shift+pgup":
		m.scrollRoster(-max(m.layout.rosterPage, 1))
		return nil
	case "alt+pgdown", "shift+pgdown":
		m.scrollRoster(max(m.layout.rosterPage, 1))
		return nil
	case "ctrl+up":
		return m.scrollUp(1)
	case "ctrl+down":
		return m.scrollDown(1)
	case "alt+end":
		m.jumpToLatest()
		return nil
	case "alt+up":
		m.selectMessage(-1)
		return nil
	case "alt+down":
		m.selectMessage(1)
		return nil
	case "ctrl+r":
		return m.runAction("reply")
	case "alt+t":
		// The selected message's pin mark, as a click on it, on a fresh
		// press only: a held key would pin, unpin, pin as each answer lands.
		if k.IsRepeat {
			return nil
		}
		return m.pinClick(m.selectedMessage())
	case "ctrl+shift+c", "alt+y":
		return m.runAction("copy")
	case "alt+c":
		return m.runAction("code")
	case "ctrl+o":
		if k.IsRepeat {
			return nil
		}
		return m.runAction("link")
	}
	if m.focus == focusMessages {
		// A held Enter shows a file or runs a command once: its repeats are
		// consumed. The action is resolved once, by the ID the person
		// selected, for this check and the dispatch alike.
		m.syncAction()
		if key == "enter" && k.IsRepeat {
			actions := m.messageActions()
			if m.choiceFocus.Kind == actChoice || m.actionIndex < len(actions) && (strings.HasPrefix(actions[m.actionIndex].id, "show:") || strings.HasPrefix(actions[m.actionIndex].id, "run:")) {
				return nil
			}
		}
		if cmd, handled := m.messageFocusKey(key); handled {
			return cmd
		}
		m.focus = focusComposer
	}
	if m.held && m.heldDraftKey(key) {
		return nil
	}
	if m.suggest != nil {
		if m.suggestKey(key) {
			return nil
		}
	}
	switch key {
	case "enter":
		return m.submit()
	case "alt+enter", "shift+enter", "ctrl+j":
		m.edit(e.insert("\n"))
	case "tab":
		if !m.complete() {
			m.edit(e.insert("\t"))
		}
	case "left", "ctrl+b":
		e.cursor = e.previous()
	case "right", "ctrl+f":
		e.cursor = e.next()
	case "home", "ctrl+a":
		e.cursor = e.lineStart()
	case "end", "ctrl+e":
		e.cursor = e.lineEnd()
	case "ctrl+home":
		e.cursor = 0
	case "ctrl+end":
		e.cursor = len(e.text)
	case "up":
		e.vertical(m.widthMethod, -1, m.composerWidth())
	case "down":
		e.vertical(m.widthMethod, 1, m.composerWidth())
	case "backspace", "ctrl+h":
		m.edit(e.replace(e.previous(), e.cursor, ""))
	case "ctrl+v":
		return m.pasteImage()
	case "delete", "ctrl+d":
		m.edit(e.replace(e.cursor, e.next(), ""))
	case "ctrl+k":
		end := e.lineEnd()
		if end == e.cursor && end < len(e.text) {
			end++ // at EOL, kill its newline
		}
		m.edit(e.kill(e.cursor, end))
	case "ctrl+u":
		m.edit(e.kill(e.lineStart(), e.cursor))
	case "ctrl+w", "alt+backspace":
		m.edit(e.kill(e.wordStart(), e.cursor))
	case "ctrl+y":
		m.edit(e.insert(e.killed))
	case "ctrl+z":
		m.edit(e.restore(false))
	case "ctrl+shift+z":
		m.edit(e.restore(true))
	case "alt+p":
		if !e.expand() {
			m.say(levelInfo, "No collapsed paste beside the cursor")
		}
	case "esc":
		cmd := m.escape()
		m.refreshSuggest()
		return cmd
	default:
		if k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 && k.Text != "" {
			m.edit(e.insert(k.Text))
		}
	}
	m.refreshSuggest()
	return nil
}

// escape steps back one level: a message being opened, highlight, back to
// where a jump to a message started, the jump back to the latest messages,
// reply, then selection; any notice clears. The jump keeps the draft, reply
// and selection.
func (m *Model) escape() tea.Cmd {
	switch {
	case m.rosterOverlay && panelWidth(m.width) == 0:
		// The panel over the messages closes first: it covers them.
		m.rosterOverlay = false
	case m.reference != nil:
		m.clearReference() // nothing of it was applied
	case m.sel != nil:
		// The pick stays; Enter returns to the first action, Reply.
		m.sel, m.actionIndex = nil, 0
		m.choiceFocus = action{}
		m.actionID = ""
	case len(m.back) > 0:
		m.clearNotice()
		cmd, _ := m.goBack()
		return cmd
	case m.behindLatest():
		m.jumpToLatest()
		return nil
	case m.replyTo != "":
		m.replyRevision++
		m.replyTo = ""
	case m.picked:
		m.picked = false
		m.touch()
	}
	m.clearNotice()
	return nil
}

// suggestKey routes keys while the suggestion popup is open and reports
// whether it handled the key. Enter accepts only an open popup;
// Alt/Shift+Enter still insert a newline.
func (m *Model) suggestKey(key string) bool {
	s := m.suggest
	switch key {
	case "up":
		s.index = (s.index + len(s.items) - 1) % len(s.items)
	case "down":
		s.index = (s.index + 1) % len(s.items)
	case "tab":
		m.acceptSuggestion(s.index, false)
	case "enter":
		// Enter inserts only a row that differs from the typed word, so an
		// already complete command or nick still runs or sends.
		if strings.EqualFold(strings.TrimSpace(s.items[s.index].insert), s.word) {
			m.suggest = nil
			return false
		}
		m.acceptSuggestion(s.index, true)
	case "esc":
		m.dismissed, m.suggest = s.word, nil
	default:
		return false
	}
	return true
}

// messageFocusKey handles keys while a message is selected for actions.
func (m *Model) messageFocusKey(key string) (tea.Cmd, bool) {
	switch key {
	case "up":
		m.selectMessage(-1)
	case "down":
		m.selectMessage(1)
	case "home":
		m.selectMessage(-len(m.messages))
	case "end":
		m.selectMessage(len(m.messages))
	case "left", "shift+tab":
		m.moveMessageAction(-1)
	case "right", "tab":
		m.moveMessageAction(1)
	case "enter":
		if m.choiceFocus.Kind == actChoice {
			focused := m.focusedChoice()
			if focused.Kind != actChoice {
				return nil, true
			}
			before := m.inflight
			cmd := m.activateChoice(focused)
			m.answerEnterHeld = m.inflight != "" && m.inflight != before
			return cmd, true
		}
		if actions := m.messageActions(); m.actionIndex < len(actions) {
			id := actions[m.actionIndex].id
			m.enterHeld = strings.HasPrefix(id, "show:") || strings.HasPrefix(id, "run:")
			return m.runAction(id), true
		}
	case "esc":
		m.choiceFocus = action{}
		switch {
		case m.reference != nil:
			m.clearReference()
		case m.sel != nil && len(m.back) > 0:
			m.sel, m.actionIndex = nil, 0 // the highlight gets its own Esc before going back
			m.actionID = ""
		case len(m.back) > 0:
			m.clearNotice()
			cmd, _ := m.goBack()
			return cmd, true
		default:
			m.focus, m.picked = focusComposer, false
			m.clearNotice()
		}
		m.touch()
	default:
		return nil, false
	}
	return nil, true
}

type messageAction struct{ id, label, keys string }

type messageChip struct {
	label string
	act   action
	watch string // its card's Watch
	line  int    // its display line in the message's body
}

// id is the chip's message action: show:FILE, or run:LINE with the target
// its chip shows, so a press on one target never releases on another.
func (c messageChip) id() string {
	if c.act.Kind == markdownview.IntentRun {
		return "run:" + c.act.Value + "\x1f" + c.act.Extra
	}
	return "show:" + c.act.Value
}

// chipDetail is what a hovered Show chip, or else a focused Show action,
// shows in full: its whole command and the file it opens, and the command
// alone for when both do not fit ("" for anything else). The hover comes
// first: it names the file a click there would open.
func (m *Model) chipDetail() (full, command string) {
	if h := m.activeHover(); h.area == hitTranscript && h.act.Kind == markdownview.IntentLocalFile {
		if _, hint := chipHint(h.act); hint != "" {
			return markdownview.ShowDetail(hint)
		}
	}
	if h := m.activeHover(); h.area == hitTranscript && h.act.Kind == markdownview.IntentRun {
		return markdownview.RunDetail(h.act.Value, h.act.Extra)
	}
	if m.focus == focusMessages && m.actionsShown() {
		if actions := m.messageActions(); m.actionIndex < len(actions) {
			for _, c := range m.messageChips(m.selectedMessage()) {
				if c.id() == actions[m.actionIndex].id {
					if c.act.Kind == markdownview.IntentRun {
						return markdownview.RunDetail(c.act.Value, c.act.Extra)
					}
					return markdownview.ShowDetail(c.act.Extra)
				}
			}
		}
	}
	return "", ""
}

// messageChips are the admitted Show chips of msg's command cards, in order:
// what its Show actions offer from the keyboard.
func (m *Model) messageChips(msg *Message) []messageChip {
	var out []messageChip
	if c, ok := m.activityChip(msg); ok {
		return append(out, c) // on the line itself (lineHeader), not in a body
	}
	for n, dl := range m.body(msg, max(m.lastTextWidth, 1)).lines {
		if !dl.Command || len(dl.Pieces) == 0 {
			continue
		}
		if a := dl.Pieces[0].Act; (a.Kind == markdownview.IntentLocalFile || a.Kind == markdownview.IntentRun) && a.Extra != "" {
			out = append(out, messageChip{label: dl.Text, act: a, watch: dl.Card, line: n})
		}
	}
	return out
}

// messageActions lists what applies to the selected message, so the footer
// never offers an action that would silently do nothing.
func (m *Model) messageActions() []messageAction {
	msg := m.selectedMessage()
	if msg == nil {
		return nil
	}
	var out []messageAction
	// A highlight in this message makes Quote the first action, so Enter
	// quotes it; without one, Reply comes first and Enter replies.
	if i, _, why := m.quoteTarget(); why == "" && &m.messages[i] == msg {
		out = append(out, messageAction{"quote", quoteLabel, "Alt+Q"})
	}
	if msg.ID != "" {
		out = append(out, messageAction{"reply", "↩ Reply", "Ctrl+R"})
	}
	out = append(out, messageAction{"copy", "Copy", "Alt+Y"})
	if messageID(msg.ID) {
		out = append(out, messageAction{"reference", "Copy reference", ""})
	}
	if msg.ID != "" {
		out = append(out, messageAction{"thread", "Thread", ""})
	}
	if _, ok := firstCode(msg.Text); ok {
		out = append(out, messageAction{"code", "Copy code", "Alt+C"})
	}
	for _, c := range m.messageChips(msg) {
		out = append(out, messageAction{c.id(), c.label, ""})
	}
	if m.canSave(msg) {
		refs := chipRefs(msg)
		for k, ref := range refs {
			label := "Save"
			if len(refs) > 1 {
				label += " · " + oneLine(ref.Name)
			}
			out = append(out, messageAction{"save:" + strconv.Itoa(k), label, ""})
		}
	}
	// Refused files (no image in their bytes) offer no Show image.
	if m.previewShown(msg) || m.canPreview(msg) && m.nextPreview(msg) >= 0 {
		out = append(out, messageAction{"image", m.imageActionLabel(msg), ""})
	}
	switch {
	case msg.Artifact != nil:
		out = append(out, messageAction{"artifact", "Copy file id", ""})
	case len(msg.Attachments) == 1:
		out = append(out, messageAction{"artifact", "Copy file id", ""})
	case len(msg.Attachments) > 1:
		out = append(out, messageAction{"artifact", "Copy file ids", ""})
	}
	for _, art := range previewArtifacts(msg) {
		if _, ok := m.postedMarkdown(msg, art.ID); ok {
			label := "Copy Markdown image"
			if len(msg.Attachments) > 1 {
				label += " · " + oneLine(art.Name)
			}
			out = append(out, messageAction{"copy-markdown-image:" + art.ID, label, ""})
		}
	}
	if msg.Artifact == nil && firstLink(msg.Text) != "" && m.opts.OpenLink != nil {
		out = append(out, messageAction{"link", "↗ Open link", "Ctrl+O"})
	}
	w := m.author(msg)
	if w.trusted && w.box && !w.human && !w.me {
		out = append(out, messageAction{"attach", "Attach " + w.name, ""})
	}
	if !w.me && msg.Nick != "" {
		out = append(out, messageAction{"mention", "@" + m.mentionToken(msg.Nick, msg.Account), ""})
	}
	return out
}

// runChipIn asks the TUI to run a chip's line (the TUI decides), the chip
// on display line of the message with key. A ⚠ Confirm is remembered there,
// so the TUI's popup is withdrawn when that card changes.
func (m *Model) runChipIn(a action, key string, line int) tea.Cmd {
	if m.opts.Run == nil || m.compact() {
		return nil // nothing to run from a window showing only "Resize to…"
	}
	if _, confirm := markdownview.RunConfirm(a.Extra); confirm {
		m.confirmCount++
		m.confirmChips = append(m.confirmChips, clickedChip{n: m.confirmCount, channel: m.name, key: key, line: line, act: a})
	}
	return m.opts.Run(a)
}

// clickedChip is the ⚠ Confirm chip activated here: its channel, message,
// display line and action, its card's identity.
type clickedChip struct {
	n            int // its count among this view's Confirm activations
	channel, key string
	line         int
	act          action
}

// syncConfirm withdraws the TUI's popup once the clicked ⚠ Confirm card
// is not the same any more: its message gone or edited so that line holds
// another chip, or its target read again differently. Identical cards
// elsewhere do not keep it.
func (m *Model) syncConfirm() tea.Cmd {
	var cmds []tea.Cmd
	kept := m.confirmChips[:0]
	for _, c := range m.confirmChips {
		if c.channel != m.name || m.sameChip(c) {
			kept = append(kept, c)
			continue
		}
		if m.opts.Withdraw != nil {
			cmds = append(cmds, m.opts.Withdraw(c.n))
		}
	}
	m.confirmChips = kept
	return tea.Batch(cmds...)
}

// sameChip reports whether c's card is still on its message's line.
func (m *Model) sameChip(c clickedChip) bool {
	if i := m.indexOf(c.key); i >= 0 {
		for _, chip := range m.messageChips(&m.messages[i]) {
			if chip.line == c.line && chip.act == c.act {
				return true
			}
		}
	}
	return false
}

// copyCode copies one fenced block's code, from its copy button, under the
// same seams.clipboard policy as every other explicit copy.
func (m *Model) copyCode(code string) tea.Cmd {
	if m.opts.Copy == nil || m.opts.Clipboard == "off" {
		m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
		return nil
	}
	m.say(levelOK, "Copied the code block")
	return m.opts.Copy(code)
}

// runAction acts on the selected message and names it in the outcome, or
// explains why the action does not apply.
func (m *Model) runAction(id string) tea.Cmd {
	msg := m.selectedMessage()
	if msg == nil {
		m.say(levelWarn, "No message selected: Alt+↑ or click one")
		return nil
	}
	target := m.messageName(msg)
	if strings.HasPrefix(id, "run:") {
		for _, c := range m.messageChips(msg) {
			if c.id() == id {
				return m.runChipIn(c.act, messageKey(*msg), c.line)
			}
		}
		return nil
	}
	if value, ok := strings.CutPrefix(id, "show:"); ok {
		for _, c := range m.messageChips(msg) {
			if c.act.Kind == markdownview.IntentLocalFile && c.act.Value == value {
				c.act.Extra = stampFileAction(messageKey(*msg), c.act.Extra)
				return m.openFileLink(c.act)
			}
		}
		return nil
	}
	if chip, ok := strings.CutPrefix(id, "save:"); ok {
		k, err := strconv.Atoi(chip)
		if err != nil {
			return nil
		}
		return m.saveChip(msg, k)
	}
	if artifact, ok := strings.CutPrefix(id, "copy-markdown-image:"); ok {
		return m.copyPostedMarkdown(msg, artifact)
	}
	switch id {
	case "image":
		return m.stepPreview(msg)
	case "reply":
		if msg.ID == "" {
			m.say(levelWarn, "Not confirmed yet; you can reply once the room echoes it")
			return nil
		}
		if m.replyTo != msg.ID {
			m.literalFor = "" // replying to the same question keeps it literal
		}
		m.replyTo = msg.ID
		m.replyRevision++
		m.focus = focusComposer
		m.say(levelInfo, "Replying to "+target+" · Esc cancels")
	case "copy":
		if m.opts.Copy == nil || m.opts.Clipboard == "off" {
			m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
			return nil
		}
		m.say(levelOK, "Copied the original text of "+target)
		return m.opts.Copy(msg.Text)
	case "reference":
		switch {
		case !messageID(msg.ID):
			m.say(levelWarn, "Not confirmed yet; it has a reference once the room echoes it")
			return nil
		case m.opts.Copy == nil || m.opts.Clipboard == "off":
			m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
			return nil
		}
		ref, _ := compactRef(msg.ID)
		m.say(levelOK, "Copied a reference to "+target+"; in a message, a click on it shows that message")
		return m.opts.Copy(ref)
	case "thread":
		if msg.ID == "" {
			m.say(levelWarn, "Not confirmed yet; its thread shows once the room echoes it")
			return nil
		}
		for i := range m.messages {
			if &m.messages[i] == msg {
				m.setThread(i)
			}
		}
	case "artifact":
		var ids []string
		if msg.Artifact != nil {
			ids = append(ids, msg.Artifact.ID)
		}
		for _, a := range msg.Attachments {
			ids = append(ids, a.ID)
		}
		switch {
		case len(ids) == 0:
			m.say(levelWarn, "No file in "+target)
			return nil
		case m.opts.Copy == nil || m.opts.Clipboard == "off":
			m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
			return nil
		case len(ids) > 1:
			m.say(levelOK, fmt.Sprintf("Copied the %d file ids of %s, one per line", len(ids), target))
			return m.opts.Copy(strings.Join(ids, "\n"))
		}
		m.say(levelOK, "Copied the file id of "+target)
		return m.opts.Copy(ids[0])
	case "code":
		code, ok := firstCode(msg.Text)
		// A command card copies the command as typed, like its Copy button.
		for _, dl := range m.body(msg, max(m.lastTextWidth, 1)).lines {
			if dl.Fence == markdownview.FenceOpen {
				if dl.Text == markdownview.CommandInfo && dl.Block != "" {
					code = dl.Block
				}
				break
			}
		}
		switch {
		case !ok:
			m.say(levelWarn, "No fenced code block in "+target)
			return nil
		case m.opts.Copy == nil || m.opts.Clipboard == "off":
			m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
			return nil
		}
		m.say(levelOK, "Copied the first code block of "+target)
		return m.opts.Copy(code)
	case "link":
		link := firstLink(msg.Text)
		switch {
		case msg.Artifact != nil:
			m.say(levelNotice, "A file announcement has no web link to open; copy its file id instead")
			return nil
		case link == "":
			m.say(levelWarn, "No web link in "+target)
			return nil
		case m.opts.OpenLink == nil:
			m.say(levelWarn, "Opening links is off (seams.browser)")
			return nil
		}
		return m.openLink(link)
	case "quote":
		return m.quoteSelection()
	case "attach":
		return m.requestAttach(msg.Nick, msg.Account)
	case "mention":
		m.focus = focusComposer
		m.edit(m.editor.insert("@" + m.mentionToken(msg.Nick, msg.Account) + " "))
	}
	return nil
}

func (m *Model) now() time.Time {
	if m.opts.Now != nil {
		return m.opts.Now()
	}
	return time.Now()
}

func (m *Model) clock(at time.Time, layout string) string {
	return timefmt.Clock(at.Local(), m.now(), layout)
}

// messageName is how notices name a message: its author and time.
func (m *Model) messageName(msg *Message) string {
	w := m.author(msg)
	if w.me {
		return "your message from " + m.clock(msg.Time, "15:04")
	}
	return fmt.Sprintf("%s's message from %s", w.name, m.clock(msg.Time, "15:04"))
}

func (m *Model) openLink(link string) tea.Cmd {
	if m.opts.OpenLink == nil {
		m.say(levelWarn, "Opening links is off (seams.browser)")
		return nil
	}
	if m.opts.ConfirmLinks {
		m.linkPrompt = &linkPrompt{url: link}
		return nil
	}
	return m.opts.OpenLink(link)
}

// page is one screen of transcript minus two rows of overlap, so the
// reader keeps context across PgUp/PgDn.
func (m *Model) page() int { return max(m.lastBodyHeight-2, 1) }

func (m *Model) toggleParticipants() {
	if m.yourCall == nil {
		m.replyButtons = m.replyButtons[:0]
	}
	// A side panel narrows the transcript; keep the reading position.
	m.captureAnchor()
	if panelWidth(m.width) == 0 {
		m.rosterOverlay = !m.rosterOverlay
		return
	}
	m.rosterOpen = !m.rosterOpen
	m.rosterOverlay = false
}

func (m *Model) toggleSource() {
	m.captureAnchor()
	m.touch()
	m.source = !m.source
	m.sel = nil // display text changes, so a selection would point elsewhere
}

func (m *Model) composerWidth() int { return max(m.width-composerIndent-1, 1) }

// composerIndent is the accent bar, a space, the prompt and a space.
const composerIndent = 4

func (m *Model) submit() tea.Cmd {
	text := m.editor.text
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if cmd, ok := m.slashCommand(text); ok {
		return cmd
	}
	return m.sendDraft()
}

// sendDraft sends the part that leads the draft. A draft without images is
// one message. Otherwise its text and images go in draft order, one part at
// a time: each confirmed part leaves the draft, and the next follows only if
// the draft and reply did not change meanwhile. A refused or uncertain part
// stops there, keeping the rest as the draft.
func (m *Model) sendDraft() tea.Cmd {
	e := &m.editor
	if why := m.draftSendBlock(); why != "" {
		m.say(levelWarn, why)
		return nil
	}
	if m.attachments && m.hasImages() {
		return m.sendStaged()
	}
	text, end := e.text, len(e.text)
	if i := slices.IndexFunc(e.folds, func(f fold) bool { return f.img != nil }); i >= 0 {
		end = e.folds[i].start
		text = strings.TrimRight(e.text[:end], " \t\n")
		if strings.TrimSpace(text) == "" {
			return m.uploadImage(e.folds[i].img)
		}
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if !m.checkSendLines(text) {
		return nil
	}
	m.sentRevision = e.revision
	m.sentDraft, m.sentEnd, m.sentReplyRevision = e.text, end, m.replyRevision
	m.clearReference() // nor may a jump still being fetched take it away again
	return m.sendText(text, m.replyTo, true)
}

func (m *Model) checkSendLines(text string) bool {
	if lines := wireLines(text); m.maxLines > 0 && lines > m.maxLines {
		m.sayEverywhere(levelWarn, fmt.Sprintf("Message needs about %d lines; the room accepts %d per message. Shorten it or share a file", lines, m.maxLines))
		return false
	}
	return true
}

// sendText queues either the leading text of a draft or an explicit reply.
// A direct reply stays in the live list beside any open history window.
func (m *Model) sendText(text, replyTo string, fromDraft bool) tea.Cmd {
	out := Outgoing{ID: rand.Text(), Channel: m.name, Text: text, ReplyTo: replyTo}
	m.inflight, m.inflightChannel, m.sentText = out.ID, m.name, out.Text
	m.sentAccount, m.sentRoom, m.sentFromDraft = m.opts.Account, m.opts.RoomID, fromDraft
	pending := Message{ClientID: out.ID, Channel: m.name, Nick: m.opts.Nick, Text: out.Text, ReplyTo: out.ReplyTo, Time: time.Now(), Delivery: Pending}
	if fromDraft {
		m.endWindow()
		m.follow, m.anchor, m.picked = true, nil, false
	}
	m.onLive(func() { m.append(pending) })
	m.clearNotice()
	return m.opts.Send(out)
}

func (m *Model) sendChoiceReply(msg *Message, text string) tea.Cmd {
	if msg.ID == "" || !confirmedMessage(*msg) {
		m.sayEverywhere(levelWarn, "Not confirmed yet; you can reply once the room echoes it")
		return nil
	}
	if why := m.draftSendBlock(); why != "" {
		m.sayEverywhere(levelWarn, why)
		return nil
	}
	if len(text) > m.editor.limit || strings.Count(text, "\n") >= maxDraftLines {
		m.sayEverywhere(levelError, "Reply exceeds the message limit")
		return nil
	}
	if !m.checkSendLines(text) {
		return nil
	}
	return m.sendText(text, msg.ID, false)
}

func (m *Model) draftSendBlock() string {
	switch {
	case !m.connected || m.opts.Send == nil:
		return "Chat is disconnected; draft retained"
	case m.restoringChannels:
		return restoringChannelsNotice + ". Draft retained"
	case !m.canSend():
		if m.deleted {
			return m.name + " was deleted; this view is read-only. Draft retained"
		}
		if m.membership == "archived" {
			return m.name + " is archived; restore it and rejoin. Draft retained"
		}
		return "You are not in " + m.name + "; /join " + m.name + " to write here. Draft retained"
	case m.inflight != "" || m.pending != nil:
		return "A send or channel action is unresolved; inspect it before sending again"
	}
	return m.imageUnresolved()
}

// slashCommand runs an exact known command typed as the whole draft. Any
// other text, including paths such as /workdir/x, is an ordinary message.
func (m *Model) slashCommand(text string) (tea.Cmd, bool) {
	fields := strings.Fields(text)
	// A collapsed paste is content the user did not see typed out: a draft
	// holding one is always a message, never a command.
	// So is what remains of a draft whose other parts were sent or dropped.
	if strings.Contains(strings.TrimSpace(text), "\n") || len(fields) == 0 || len(m.editor.folds) > 0 || m.editor.remainder || m.literalDraft() {
		return nil, false
	}
	clear := func() { m.edit(m.editor.replace(0, len(m.editor.text), "")) }
	switch {
	case len(fields) == 1 && fields[0] == "/help":
		clear()
		m.openHelp()
	case len(fields) == 1 && fields[0] == "/settings":
		clear()
		m.openSettings()
	case len(fields) == 1 && fields[0] == yourCallCommand:
		clear()
		m.openYourCall()
	case len(fields) == 1 && fields[0] == "/participants":
		clear()
		m.toggleParticipants()
	case fields[0] == "/filter":
		if m.filterCommand(fields[1:]) {
			clear()
		}
	case fields[0] == "/thread":
		if len(fields) > 1 {
			m.say(levelWarn, "/thread takes no arguments; it shows the selected message's thread")
			return nil, true
		}
		clear()
		m.runAction("thread")
	case len(fields) == 1 && fields[0] == "/source":
		clear()
		m.toggleSource()
	case len(fields) == 1 && fields[0] == "/quit":
		// The submitted command is consumed like the others, so the draft
		// sync of this same update clears this channel's remembered draft.
		clear()
		return tea.Quit, true
	case fields[0] == "/away" || fields[0] == "/back":
		return m.availabilityCommand(strings.TrimSpace(text), fields)
	case fields[0] == "/channels" || fields[0] == "/join" || fields[0] == "/part" || fields[0] == "/topic":
		// Channel actions go through typed, bounded host operations; this
		// view never sends raw IRC.
		return m.channelCommand(strings.TrimSpace(text), fields)
	case fields[0] == "/nick" && len(fields) == 2:
		if !validNick(fields[1]) {
			m.say(levelWarn, "Nicknames use "+nickRule)
			return nil, true
		}
		cmd := m.saveNick(fields[1])
		if cmd != nil {
			clear()
		}
		return cmd, true
	case fields[0] == "/nick":
		m.say(levelWarn, "Usage: /nick NAME, with "+nickRule)
	default:
		return nil, false
	}
	return nil, true
}

func (m *Model) delivery(d DeliveryMsg) {
	for i := range m.messages {
		msg := &m.messages[i]
		if msg.ClientID != d.ID || d.ID == "" || msg.Delivery == Confirmed || msg.Delivery == Rejected {
			continue
		}
		if d.State != Pending && d.State != Confirmed && d.State != Rejected && d.State != Uncertain {
			return
		}
		if msg.Delivery == Uncertain && d.State == Pending {
			return
		}
		msg.Delivery = d.State
		msg.Error = ""
		if d.Err != nil {
			msg.Error = d.Err.Error()
			m.say(levelError, d.Err.Error())
		} else if d.State == Rejected || d.State == Uncertain {
			msg.Error = "Send " + string(d.State)
			if m.sentFromDraft && m.inflight == d.ID {
				msg.Error += "; draft retained"
			}
			m.say(levelError, msg.Error)
		}
		if d.State == Confirmed {
			if msg.ID == "" {
				msg.awaitingOrder = true
			}
			msg.ID = d.MessageID
			msg.Error = ""
			if m.inflight == d.ID {
				m.recordAnswer(*msg, m.sentAccount, m.sentRoom)
			}
			if m.inflight == d.ID && m.sentFromDraft && m.editor.revision == m.sentRevision && m.replyRevision == m.sentReplyRevision && m.editor.text == m.sentDraft {
				mixed := m.editor.remainder
				if m.sentEnd < len(m.editor.text) {
					m.edit(m.editor.remove(0, m.sentEnd))
					m.editor.remainder = true
					m.resume = m.name // the rest of the unchanged draft follows
				} else {
					m.edit(m.editor.replace(0, len(m.editor.text), ""))
				}
				if mixed || m.editor.remainder {
					// A part of a draft with images was published: no undo
					// brings it back to be sent again.
					m.editor.commit()
				}
				m.replyTo, m.literalFor = "", ""
				m.suggest = nil
			}
			if m.inflight == d.ID {
				m.clearNotice()
			}
		}
		if m.inflight == d.ID && m.sentFromDraft && m.sentImages != nil {
			m.stagedOutcome(d, *msg)
		}
		if m.inflight == d.ID && (d.State == Confirmed || d.State == Rejected) {
			m.inflight, m.inflightChannel, m.sentText, m.sentDraft = "", "", "", ""
			m.sentFromDraft = false
		}
		return
	}
}

func (m *Model) incoming(msg Message) {
	if msg.ID == "" || len(msg.Text) > MaxMessageBytes {
		m.say(levelWarn, "Invalid or oversized incoming logical message")
		return
	}
	for i, old := range m.messages {
		if old.ID == msg.ID {
			if old.Text != msg.Text {
				m.say(levelWarn, "Conflicting text for an existing message ID; original retained")
				return
			}
			if old.ClientID != "" {
				m.messages[i].Account, m.messages[i].Nick = msg.Account, msg.Nick
				if !msg.Time.IsZero() {
					m.messages[i].Time = msg.Time
				}
				// A delivery receipt may have given the optimistic row this
				// ID before the authenticated echo supplies the publication.
				if msg.ClientID == old.ClientID && msg.RoomID != "" && msg.ChannelID != "" {
					m.messages[i].RoomID, m.messages[i].ChannelID = msg.RoomID, msg.ChannelID
					m.messages[i].Artifact, m.messages[i].Attachments = msg.Artifact, msg.Attachments
				}
			}
			if old.awaitingOrder && !msg.Replay {
				row := m.messages[i]
				row.awaitingOrder = false
				m.orderLiveRow(i, row)
			}
			m.observeAnswer(msg)
			return // history/live replay overlap must not duplicate or wake unread
		}
		if msg.ClientID != "" && old.ClientID == msg.ClientID {
			if old.Text != msg.Text {
				m.say(levelWarn, "Correlated echo text differs; delivery remains unresolved")
				return
			}
			m.delivery(DeliveryMsg{ID: msg.ClientID, MessageID: msg.ID, State: Confirmed})
			msg.Delivery = Confirmed
			if msg.Replay {
				m.messages[i] = msg
			} else {
				m.orderLiveRow(i, msg)
			}
			m.observeAnswer(msg)
			return
		}
	}
	msg.Delivery = Confirmed
	if msg.Older {
		// Older pages arrive oldest first, before the previously oldest message.
		// They never displace newer messages: past the display bounds this
		// page's oldest messages give way, so what is shown stays contiguous,
		// and paging stops visibly for this view.
		for !m.olderFits(msg) && m.olderAt > 0 {
			m.evict(0)
			m.olderSkipped++
		}
		fits := m.olderFits(msg)
		if !fits {
			m.olderSkipped++
		}
		if m.olderSkipped > 0 {
			m.historyEnd = true
			m.say(levelWarn, "Display history is full; some older messages were not shown")
		}
		if !fits {
			return
		}
		at := min(m.olderAt, len(m.messages))
		m.observeAnswer(msg)
		m.messages = slices.Insert(m.messages, at, msg)
		m.olderAt = at + 1
		if m.selected >= at {
			m.selected++
		}
		return
	}
	if !msg.Replay {
		m.markLiveOrder(&msg)
	}
	m.append(msg)
	if msg.eventLine() {
		return // an event row reports: it is never unread, new or a mention
	}
	if m.filter != nil && !msg.Replay && !m.arrivalShown(msg) {
		m.filter.hiddenNew++
	}
	if (!m.follow || !m.isCurrent() || m.yourCall != nil) && !msg.Replay {
		m.unread++
		if msg.Account != m.opts.Account && mentions(msg.Text, m.selfNames()) {
			m.unreadMentions++
		}
	}
}

// scrollUp moves toward older messages; at the top it requests the page before
// the oldest message once, while the display has room for it.
func (m *Model) scrollUp(rows int) tea.Cmd {
	atTop := !m.follow && m.scroll == 0 || m.lastRows <= m.lastBodyHeight
	m.moveScroll(-rows)
	if m.win != nil {
		if atTop {
			return m.windowEdge(false)
		}
		return nil
	}
	if atTop && m.historyEnd {
		m.say(levelInfo, "Beginning of retained history")
	}
	if !atTop || m.loadingOlder || m.historyEnd || m.opts.LoadOlder == nil || !m.connected || m.deleted || m.membership == "archived" {
		return nil
	}
	oldest := m.edgeID(false)
	switch {
	case oldest == "":
		return nil
	case len(m.messages) > maxMessages-50:
		m.say(levelNotice, "Display history is full; older pages are not loaded in this view")
		return nil
	}
	m.loadingOlder, m.olderAt, m.olderSkipped = true, 0, 0
	m.olderRequest = rand.Text()
	m.olderWait = m.sayWait("Loading older history…")
	return m.opts.LoadOlder(HistoryRequest{ID: m.olderRequest, Channel: m.name, Before: oldest})
}

// wireLines estimates the IRC lines a logical message needs.
func wireLines(text string) int {
	n := 0
	for _, line := range strings.Split(text, "\n") {
		n += max((len(line)+wireLineBytes-1)/wireLineBytes, 1)
	}
	return n
}

// complete is the Tab fallback when no popup is open: it expands an
// "@prefix" before the cursor to a unique roster nickname. It reports false
// when there is nothing to complete, so Tab still indents.
func (m *Model) complete() bool {
	e := &m.editor
	start, _ := e.word()
	word := e.text[start:e.cursor]
	if !strings.HasPrefix(word, "@") {
		return false
	}
	prefix := strings.ToLower(word[1:])
	var matches []string
	for _, member := range sortedMembers(m.members) {
		token := m.mentionToken(member.Nick, member.Account)
		if strings.HasPrefix(strings.ToLower(token), prefix) && !slices.Contains(matches, token) {
			matches = append(matches, token)
		}
	}
	switch len(matches) {
	case 0:
		m.say(levelWarn, "No connected participant matches "+word)
	case 1:
		m.edit(e.replace(start, e.cursor, "@"+matches[0]+" "))
	default:
		m.say(levelInfo, "Matches: @"+strings.Join(matches, " @"))
	}
	return true
}

func (m *Model) append(msg Message) {
	m.captureAnchor()
	m.touch()
	m.observeAnswer(msg)
	m.messages = append(m.messages, msg)
	m.boundLive()
	// A deliberately picked message stays the target of its actions.
	if m.follow && !m.picked || m.selected < 0 {
		m.selected = len(m.messages) - 1
	}
	m.trimAggregate()
}

func (m *Model) boundLive() {
	bytes := 0
	lines := 0
	for _, message := range m.messages {
		bytes += len(message.Text)
		lines += logicalLines(message.Text)
	}
	for (len(m.messages) > maxMessages || bytes > maxHistoryBytes || lines > maxLogicalLines) && len(m.messages) > 1 {
		i := 0
		if m.messages[0].ClientID == m.inflight && m.inflight != "" {
			// Never evict the only receipt correlation while a send is unresolved.
			i = 1
		}
		bytes -= len(m.messages[i].Text)
		lines -= logicalLines(m.messages[i].Text)
		m.evict(i)
	}
	if len(m.bodyCache) > maxMessages {
		m.bodyCache = map[string]cachedBody{}
	}
}

// evict drops the displayed message at i with its cached body and anchor. It
// keeps olderAt counting only this page's inserted messages, so overflow never
// evicts a newer one. A selection touching it is dropped with it.
func (m *Model) evict(i int) {
	msg := m.messages[i]
	evicted := messageKey(msg)
	m.touch()
	if i == 0 {
		m.evictedOldest = true // the start of retained history is gone
	}
	m.messages = slices.Delete(m.messages, i, i+1)
	if m.win == nil || m.win.swapped {
		if gap := m.yourCallGaps[m.name]; gap != nil {
			delete(gap.fresh, msg.ID)
		}
	}
	if !m.heldBeside(evicted) {
		// A copy in the other list (window or live) still shows it.
		delete(m.channelView.pins.marks, msg.ID)
		delete(m.bodyCache, evicted)
		delete(m.tableRows, evicted)
		delete(m.choices, evicted)
		delete(m.pictureLinks, evicted)
		delete(m.postedPictures.failed, evicted)
	}
	if i < m.olderAt {
		m.olderAt--
	}
	if i == m.selected && m.picked {
		// Its actions must not move to a neighbour. Keyboard focus belongs
		// to the list on screen: a hidden list's pick goes quietly.
		m.picked = false
		if m.showsList() {
			m.focus = focusComposer
		}
	}
	if m.selected >= i {
		m.selected = max(m.selected-1, 0)
	}
	if m.anchor == nil || m.anchor.key == evicted {
		m.anchor = nil
		m.scroll = 0
	}
	if m.sel != nil && (m.sel.anchor.key == evicted || m.sel.focus.key == evicted) {
		m.sel = nil
		if m.showsList() {
			m.drag.active = false
		}
	}
}

// showsList reports whether the list in use is the one on screen: the
// visible channel's, not a list set aside behind its window.
func (m *Model) showsList() bool {
	return m.isCurrent() && (m.win == nil || !m.win.swapped)
}

// olderFits reports whether an older message fits the display bounds.
func (m *Model) olderFits(msg Message) bool {
	bytes, lines := len(msg.Text), logicalLines(msg.Text)
	for _, held := range m.messages {
		bytes += len(held.Text)
		lines += logicalLines(held.Text)
	}
	return len(m.messages) < maxMessages && bytes <= maxHistoryBytes && lines <= maxLogicalLines
}

func logicalLines(text string) int { return strings.Count(text, "\n") + 1 }

func (m *Model) selectedMessage() *Message {
	if m.selected < 0 || m.selected >= len(m.messages) {
		return nil
	}
	if !m.picked && (m.messages[m.selected].eventLine() || m.filter != nil && !m.shown(m.bindings())[m.selected]) {
		// The implicit target is the latest message shown, never a hidden
		// one or an event line.
		shown := slices.DeleteFunc(m.shownIndexes(), func(i int) bool { return m.messages[i].eventLine() })
		if len(shown) == 0 {
			return nil
		}
		return &m.messages[shown[len(shown)-1]]
	}
	if m.messages[m.selected].eventLine() {
		return nil // an event line is never an action's target
	}
	return &m.messages[m.selected]
}

// selectMessage moves the explicit selection over the shown messages and
// gives arrows and Enter to its actions; the transcript scrolls to keep it
// in view.
func (m *Model) selectMessage(delta int) {
	shown := m.shownIndexes()
	shownCount := len(shown)
	// An event line (Activity or plain SYSTEM) is never selected.
	shown = slices.DeleteFunc(shown, func(i int) bool { return m.messages[i].eventLine() })
	if len(shown) == 0 {
		switch {
		case len(m.messages) == 0:
			m.say(levelInfo, "No messages yet")
		case m.filter != nil && shownCount == 0:
			m.say(levelInfo, "No matches in loaded history. Page Up or clear the filter.")
		default:
			m.say(levelInfo, "No selectable messages in loaded history.")
		}
		return
	}
	// From the current message, or the nearest shown one before it.
	at := -1
	for i, n := range shown {
		if n <= m.selected {
			at = i
		}
	}
	m.selected = shown[min(max(at+delta, 0), len(shown)-1)]
	m.picked, m.focus, m.actionIndex = true, focusMessages, 0
	m.choiceFocus = action{}
	m.actionID = ""
	m.clearInfo()
	m.follow = false
	m.diagrams.moves++
	m.anchor = &viewAnchor{key: messageKey(m.messages[m.selected]), line: lineTop}
	m.suggest = nil
	m.touch()
}

// pick selects a clicked message without moving the reading position.
func (m *Model) pick(key string) {
	if i := m.indexOf(key); i >= 0 {
		m.captureAnchor()
		m.selected, m.picked, m.focus, m.actionIndex = i, true, focusMessages, 0
		m.choiceFocus = action{}
		m.actionID = ""
		m.suggest = nil
		m.clearInfo()
		m.touch()
	}
}

// clearInfo drops an informational or success notice, as any key does, so
// an explicit selection is not followed by an outdated message. Warnings
// and errors stay until read.
func (m *Model) clearInfo() {
	if m.noticeLevel <= levelOK {
		m.clearNotice()
	}
}

// behindLatest reports whether the reader is away from the live tail with
// something to return to: the condition for the jump to the latest messages.
func (m *Model) behindLatest() bool {
	return m.win != nil || !m.follow && (m.unread > 0 || m.scrolledBack())
}

// jumpToLatest returns to the live tail, from a click on the jump, Alt+End
// or Esc. It changes only the reading position: the draft, reply, staged
// images and a picked message stay.
func (m *Model) jumpToLatest() {
	m.clearReference() // a jump still being fetched must not take the reader away again
	m.endWindow()
	m.follow, m.unread, m.unreadMentions, m.anchor = true, 0, 0, nil
	m.dropHistory()
}
