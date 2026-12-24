package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/mermaid"
	"github.com/leogr/yoloctl/internal/termgate"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// shownTUIPath is the tui.yaml that this host reads, with ~ for the home folder.
func shownTUIPath() string {
	path, err := layout.TUIPath()
	if err != nil {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
			return "~/" + rest
		}
	}
	return path
}

func runChatView(cmd *cobra.Command, _ []string) error {
	// Claim the TUI's image control channel before anything else can start a
	// helper that would inherit it. Without a valid channel, chat simply
	// shows chips.
	previews := claimChatPreviews()
	defer previews.close()
	mode, err := chatCatalogMode(cmd)
	if err != nil {
		return err
	}
	if !stdinIsTerminal(cmd.InOrStdin()) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("chat needs an interactive terminal; use chat ensure/status for scripts")
	}
	// The host can withhold startup while a just-closed chat saves its draft.
	// Claim the private channel before setup could start another helper.
	view, err := termio.InheritedView()
	if err != nil {
		return err
	}
	callerCtx := cmd.Context()
	ctx, cancel := context.WithCancel(callerCtx)
	defer cancel()
	if view != nil {
		// Startup may be inside a VM lookup or interactive repair offer when
		// the pane closes. The caller context still owns the draft flush.
		cmd.SetContext(ctx)
		closeRequested, stopCloseRequests := chatCloseRequests()
		defer stopCloseRequests()
		go func() {
			select {
			case <-closeRequested:
				cancel()
			case <-ctx.Done():
			}
		}()
		stopWait := context.AfterFunc(ctx, func() { _ = view.Close() })
		err := termio.WaitChatStart(view)
		stopWait()
		defer func() { _ = view.Close() }()
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("wait for chat pane: %w", err)
		}
		// A close that preceded signal registration survives as EOF after
		// the startup permit. The host sends no further bytes.
		go func() {
			var unused [1]byte
			_, _ = view.Read(unused[:])
			cancel()
		}()
	}
	passive, _ := cmd.Flags().GetBool(termio.PassiveChatRestoreFlag)
	header, err := openChatHeader(ctx, cmd, nil, passive)
	if err != nil {
		return err
	}
	target, err := selectControllerTarget(ctx, cmd)
	if err != nil {
		return err
	}
	if target.Operator {
		return errors.New("human chat view requires the host controller endpoint")
	}
	prefs, err := config.LoadTUI()
	if err != nil {
		return err
	}
	// Inside the TUI a chat tab may ask for a guarded attach tab.
	requests := tabRequests(ctx)
	if requests != nil {
		defer func() { _ = requests.Close() }()
	}
	clipboard := "off"
	if prefs.ClipboardEnabled() {
		clipboard = "on"
	}
	identities, members := chatIdentities(header)
	opts := chatui.Options{Space: target.Space, RoomID: header.RoomID, Channel: header.Channel, Nick: header.Nick, Account: header.SelfAccount, MaxMessageBytes: chatstream.MaxMessageBytes,
		Clipboard: clipboard, Browser: prefs.BrowserPolicy(), Identities: identities, Icons: prefs.GetAgentIcons(), PassiveRestore: passive}
	opts.HistoryWindowMessages = prefs.ChatHistoryWindowMessages()
	s := &chatSession{catalogRead: mode, ctx: ctx, target: target, members: members, header: header, agentsWake: make(chan struct{}, 1)}
	opts.YourCall = chatYourCall(header)
	if !target.Operator {
		opts.LoadChoiceOperators = s.loadChoiceOperators
	}
	opts.Drafts = chatDrafts(s, header)
	opts.Session = chatSessionKey(header)
	configureChatImages(s, &opts, prefs.ClipboardEnabled(), hostintegration.ReadImage)
	// Inside the TUI only its image channel shows previews; chat never probes
	// the emulated terminal of its tab. On its own, chat owns the host
	// terminal and is its own image host.
	var standalone *standaloneImages
	limit, limitErr := prefs.ImagePreviews()
	if ownsTerminalImages(previews, os.Getenv("YOLOCTL_TUI"), prefs.ImagesEnabled()) {
		standalone = newStandaloneImages(ctx, target.Space, readChatArtifactForPreview)
		standalone.limit = max(limit, 1)
		standalone.configure(s, &opts)
	} else {
		previews.configure(s, &opts)
	}
	downloadPolicy := prefs.DownloadPolicy()
	standaloneSave := previews.conn == nil && os.Getenv("YOLOCTL_TUI") != "1" && downloadPolicy != "off"
	if standaloneSave {
		configureStandaloneDownloads(s, &opts)
	}
	opts.PreviewLimit = limit
	if limitErr != nil {
		// Refused, not guessed: no previews, and the chat says why once.
		opts.PreviewImage, opts.PreviewsRefused = nil, limitErr.Error()
	}
	opts.LookupReference, opts.LoadWindow, opts.FetchReference = s.loadHistory, s.loadHistory, s.loadHistory
	opts.Send = s.send
	opts.Copy = func(text string) tea.Cmd {
		sequence, notice := termio.EvaluateOSC52(termio.OSC52{Selection: "c", Payload: base64.StdEncoding.EncodeToString([]byte(text))}, prefs.ClipboardEnabled())
		if sequence == "" {
			return func() tea.Msg { return chatui.ActionResultMsg{Err: errors.New(notice)} }
		}
		return tea.Raw(sequence)
	}
	configureChatBrowser(ctx, &opts, prefs.BrowserPolicy(), hostintegration.OpenURL)
	defer configureChatDiagrams(&opts, prefs.MermaidEnabled(), mermaid.OnHost())()
	opts.ResolveAttach, opts.ResolveSession = s.attachResolvers(cmd)
	opts.ResolveBox = func(box, disk string) tea.Cmd { return func() tea.Msg { return s.resolveOutsideBox(box, disk) } }
	opts.Attach = chatAttacher(target.Space, requests)
	opts.TerminalPeek = prefs.TerminalPeekMode()
	opts.LayoutRestore = prefs.LayoutRestoreMode()
	opts.SettingsFile = shownTUIPath()
	// Live mode: the in-process live view; read-only: the box-use preview.
	viewer := chatPeeker
	if opts.TerminalPeek == "live" {
		viewer = chatLiveViewer
	}
	opts.Peek = viewer(ctx, target.Space, func(ctx context.Context, account string) tea.Msg { return s.resolveAttachIn(ctx, cmd, account) },
		func(msg tea.Msg) {
			if s.program != nil {
				s.program.Send(msg)
			}
		})
	settingsCtx, settingsCancel := context.WithTimeout(ctx, chatOptionalObservationTimeout)
	workdir, settingsErr := followDefault(settingsCtx, target.Space)
	settingsCancel()
	opts.Context = ctx
	opts.LinkActions = true
	opts.StandaloneFiles = requests == nil
	if settingsErr == nil {
		var open func(filelink.Target) error
		navigation := filelink.Context{Mode: "vm", Space: target.Space, Base: workdir, Root: workdir}
		opts.Navigation, open, settingsErr = registerFileNavigation(ctx, navigation, requests, func(t filelink.Target) bool {
			_, err := verifyFileOrigin(ctx, navigation, t)
			return err == nil
		})
		if settingsErr == nil && standalone != nil {
			// The pictures messages link to are read inside the same context.
			nav := opts.Navigation.Context
			standalone.nav = &nav
		}
		if settingsErr == nil {
			opts.FileSearch = chatFileSearch(navigation)
			opts.OpenFile = func(t filelink.Target) tea.Cmd {
				return func() tea.Msg { return chatui.ActionResultMsg{Err: open(t), Text: "Opened file in follow"} }
			}
		}
	}
	if settingsErr != nil {
		opts.NavigationUnavailable = "Local file links unavailable: " + settingsErr.Error()
	}
	// Command cards in this chat mean its space. Show needs the TUI's request
	// channel; VM operands use the shared file search.
	presenter := presenterView{root: cmd.Root(), space: target.Space, standalone: requests == nil}
	if settingsErr == nil {
		presenter.navigation = &filelink.Context{Mode: "vm", Space: target.Space, Base: workdir, Root: workdir}
		presenter.searchFiles = true
	}
	// ▶ Run, in a host TUI only: bound to the disk of the room on screen,
	// which must be the window's disk and the disk that answers.
	changed := make(chan struct{}, 1)
	presenter.run = newPresenterRun(ctx, target.Space, requests, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	})
	opts.Commands = presenter.commands()
	if run := presenter.run; run != nil {
		opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
			s.mu.Lock()
			disk := s.header.DiskID
			s.mu.Unlock()
			return presenter.commandsAt(disk)(f)
		}
		opts.CommandsChanged = changed
		opts.CommandsShown = run.shown
		opts.Run = func(chip markdownview.Action) tea.Cmd {
			wait := run.claim(chip) // numbered now, written in claim order
			return func() tea.Msg {
				if err := wait(); err != nil {
					return chatui.ActionResultMsg{Err: err}
				}
				return nil
			}
		}
		opts.Withdraw = func(n int) tea.Cmd {
			wait := run.claimWithdraw(n) // bound to its click now
			return func() tea.Msg { _ = wait(); return nil }
		}
	}

	opts.SaveNick = func(nick string) tea.Cmd {
		return func() tea.Msg {
			wait, stop := context.WithTimeout(ctx, chatViewRequestTimeout)
			defer stop()
			var status managedchat.Status
			err := callChatViewControllerInto(wait, cmd, "chat.nickname", chatRuntimeRequest{Nickname: nick}, &status)
			if err != nil {
				return chatui.NickSavedMsg{Err: err}
			}
			if status.Room != nil && status.Room.Human.Nickname != "" {
				nick = status.Room.Human.Nickname
			}
			return chatui.NickSavedMsg{Nick: nick}
		}
	}
	opts.ObserveStopped = func(ctx context.Context) vmapi.SpaceStoppedError {
		return observeStoppedSpace(ctx, target)
	}
	opts.Reconnect = func() tea.Cmd {
		return func() tea.Msg { return s.reconnect(cmd) }
	}
	opts.TakeOver = func() tea.Cmd {
		return func() tea.Msg { return s.takeOver() }
	}
	opts.Control = func(a chatui.Action) tea.Cmd {
		return s.control(a, s.readCatalog)
	}
	opts.Pins = s.pinControl
	if disk := os.Getenv(termio.WindowDiskEnv); requests != nil && layout.ValidateIdentity(disk) == nil {
		// Manage channels: a host TUI's chat only (its reads include the
		// host-only box.run-target); each step runs as a typed command.
		read := func(ctx context.Context) (*chatui.ManageSnapshot, error) {
			return readManageSnapshot(ctx, target.Space)
		}
		opts.Manage = chatui.ManageOptions{
			Read:      manageRead(ctx, target.Space),
			Run:       manageRun(ctx, target, disk, read),
			Templates: manageTemplates(ctx, target.Space),
			Preview:   manageTemplatePreview(ctx, target.Space),
			Roles:     manageRoles(ctx, target.Space),
		}
	}
	opts.RefreshChannels = func() tea.Cmd {
		return func() tea.Msg { return s.refreshCatalog() }
	}
	opts.RefreshCatalogHint = func(hint chatui.CatalogHint) tea.Cmd {
		return func() tea.Msg { return s.refreshCatalogRead(&hint, s.readCatalog) }
	}
	nativeModel := chatui.New(opts)
	defer nativeModel.CloseLinks()
	var model tea.Model = nativeModel
	if standalone != nil {
		model = standalone.wrap(model)
	}
	if standaloneSave {
		downloadCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		model = &standaloneChatDownloads{Model: model, ctx: downloadCtx, policy: downloadPolicy, read: writeChatArtifactForSave}
	}
	program := termgate.NewProgram(model, cmd.InOrStdin(), cmd.OutOrStdout(), chatProgramOptions(os.Getenv)...)
	s.program = program.Program
	if standalone != nil {
		standalone.send = s.program.Send
	}
	s.draftWrites.reportJoinedFailure = func(err error) {
		s.program.Send(chatui.JoinedPreferenceSaveErrorMsg{Err: err})
	}
	previews.relay(s.program.Send)
	s.start(false)
	s.refreshAgents()
	go s.agentsLoop()
	go s.refreshLoop()
	go streamChatTelemetry(ctx, target.Space, s.program.Send)
	programDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.program.Quit()
		case <-programDone:
		}
	}()
	_, err = program.Run()
	if standalone != nil {
		standalone.close(cmd.OutOrStdout()) // free this view's image on the host terminal
	}
	close(programDone)
	closed := ctx.Err() != nil
	cancel()
	s.stop()
	s.finishDraftWrites(callerCtx, cmd.ErrOrStderr())
	if closed {
		return nil
	}
	return err
}

// chatIdentities maps authenticated accounts to trusted display identities
// and enrolled box members to their immutable member IDs. Display names come
// only from the controller's identity map; nicks never select a member.
func chatIdentities(header chatstream.Header) (map[string]chatui.Identity, map[string]string) {
	identities, members := map[string]chatui.Identity{}, map[string]string{}
	for _, identity := range header.Identities {
		if identity.Revoked {
			continue
		}
		identities[identity.Account] = chatui.Identity{Name: identity.Name, Nick: identity.Nick, Human: identity.Role == "human", Box: identity.BoxID != ""}
		if identity.BoxID != "" {
			members[identity.Account] = identity.ID
		}
	}
	return identities, members
}

// chatSession owns the current stream link. An explicit reconnect replaces
// the link: the old stream ends first, so this view holds one connection at
// once. The saved nickname admits one human session: another view of this
// account is replaced only after the user chooses Take over.
type chatSession struct {
	catalogRead chatCatalogReadMode // fixed for this view; zero also selects single

	ctx     context.Context
	target  controllerTarget
	program *tea.Program
	mu      sync.Mutex
	link    *chatLink
	members map[string]string
	// header is the latest trusted room header (under mu); image paste binds
	// its immutable room, disk, human and channel identities.
	header          chatstream.Header
	refreshSequence uint64 // guarded by mu; spans all links of this view
	// agentsWake asks agentsLoop for one more read; requests coalesce.
	agentsWake chan struct{}
	// draftWrites saves accepted drafts and membership changes off the view
	// and stream loops, then drains them on close.
	draftWrites chatDraftWriter
}

var chatLinkSequence atomic.Uint64

type chatLink struct {
	id       uint64 // immutable stream-link identity
	ctx      context.Context
	outgoing chan chatstream.Send
	older    chan chatstream.HistoryRequest
	actions  chan chatstream.Action
	catalogs chan chatstream.Catalog
	cancel   context.CancelFunc
	done     chan struct{}
	stopping atomic.Bool
	// Background triggers share one read. Explicit JOIN reads independently.
	refreshing     atomic.Bool
	hintGeneration uint64 // last admitted inventory hint, under chatSession.mu
	// mu orders queue admission with closing: once the driver has stopped,
	// nothing more is queued, and what it never read is reported unsent.
	mu     sync.Mutex
	closed bool
}

// admit queues v unless the link has closed; it reports whether v was
// queued and whether the link was closed.
func admit[T any](l *chatLink, queue chan T, v T) (queued, closed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false, true
	}
	select {
	case queue <- v:
		return true, false
	default:
		return false, false
	}
}

// close stops admission and returns the requests the driver never read.
func (l *chatLink) close() []tea.Msg {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return l.unread()
}

// offerCatalog queues a refreshed catalog. A snapshot still waiting is
// coalesced only with one of the same room, disk and self identity. The
// higher generation wins, or the later offer if they are equal.
// The driver validates the queued catalog before applying it.
func (l *chatLink) offerCatalog(c chatstream.Catalog) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	select {
	case queued := <-l.catalogs:
		q, n := queued.Header, c.Header
		switch {
		case q.RoomID != n.RoomID || q.DiskID != n.DiskID || q.SelfAccount != n.SelfAccount:
			l.catalogs <- queued
			return errors.New("the room catalog changed identity; reconnect explicitly")
		case q.Generation > n.Generation:
			c = queued
		}
	default:
	}
	l.catalogs <- c // only the driver consumes, so the slot is free
	return nil
}

// catalogRefresh is how often an open view rereads the trusted catalog, so
// enrollments and revocations reach its identity map without reopening.
const catalogRefresh = time.Minute

func (s *chatSession) current() *chatLink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.link
}

// start connects a new stream; its events reach the program in order.
// takeOver replaces this account's other session holding the nickname.
func (s *chatSession) start(takeOver bool) {
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	l := &chatLink{id: chatLinkSequence.Add(1), outgoing: make(chan chatstream.Send, 1), older: make(chan chatstream.HistoryRequest, 1), actions: make(chan chatstream.Action, 1),
		catalogs: make(chan chatstream.Catalog, 1), ctx: ctx, cancel: cancel, done: make(chan struct{})}
	s.link = l
	s.mu.Unlock()
	requestRead, requestWrite := io.Pipe()
	responseRead, responseWrite := io.Pipe()
	transportDone := make(chan struct{})
	go func() {
		defer close(transportDone)
		err := callChatStream(ctx, s.target, takeOver, requestRead, responseWrite)
		_ = responseWrite.CloseWithError(err)
		_ = requestRead.CloseWithError(err)
	}()
	go func() {
		defer close(l.done)
		s.program.Send(chatui.RefreshLinkMsg{Link: l.id})
		_ = chatstream.RunViewChannels(ctx, responseRead, requestWrite, l.outgoing, l.older, l.actions, l.catalogs, s.draftWrites.loadJoined, func(e chatstream.Event) {
			if l.stopping.Load() && e.Kind == "connection" {
				// A requested reconnect ends this stream; it is not a failure.
				s.program.Send(chatui.ConnectionMsg{})
				return
			}
			if e.Kind == "connection" && chatNickHeld(e.Err) {
				// The user decides what happens; nothing retries on its own.
				s.program.Send(chatui.NickHeldMsg{})
				return
			}
			if e.Kind == "catalog" {
				if e.Catalog != nil {
					if !s.adoptCatalogFor(l, e.Catalog.Header) {
						return
					}
					// Even an uncorrelated startup/JOIN catalog keeps its link
					// identity; sequence zero cannot acknowledge a refresh.
					copy := *e.Catalog
					if copy.Read.Link == 0 {
						copy.Read.Link = l.id
					}
					e.Catalog = &copy
				} else if s.current() != l {
					return
				}
			}
			if msg := s.viewEvent(l, e); msg != nil {
				s.program.Send(msg)
			}
		})
		// Before l.done (and so before a reconnect's SessionMsg), report
		// what the stopped driver never took; driver-taken sends keep their
		// genuine uncertain outcome.
		unsent := l.close()
		cancel()
		for _, msg := range unsent {
			s.program.Send(msg)
		}
		_ = responseRead.Close()
		_ = requestWrite.Close()
		<-transportDone
	}()
}

// chatNickHeld reports a stream that ended because another session of this
// account holds the saved nickname: the controller's typed refusal before any
// effect or, when that session connected meanwhile, the confined client's
// NICK_HELD registration failure in the stream's diagnostic.
func chatNickHeld(err error) bool {
	return errors.Is(err, chatstream.ErrNickHeld) || err != nil && strings.Contains(err.Error(), "IRC registration failed (NICK_HELD)")
}

// errChatNickTaken explains AIRC's 433 for the saved nickname: another
// account holds it, which no take-over can change.
var errChatNickTaken = errors.New("another account is connected with your nickname; save a different nickname in settings, then reconnect")

// unread drains requests the stopped driver never read, so the view learns
// they were not sent: a queued message is rejected (its draft stays), an
// action refused and a page request unavailable. Nothing is retried.
func (l *chatLink) unread() []tea.Msg {
	var out []tea.Msg
	for {
		select {
		case s := <-l.outgoing:
			out = append(out, chatui.DeliveryMsg{ID: s.ID, Channel: s.Channel, State: chatui.Rejected, Err: errors.New("the connection ended before this message was sent; draft retained")})
		case a := <-l.actions:
			err := errors.New("the connection ended before this action was sent")
			if a.Pins != nil {
				out = append(out, pinRefused(l.id, a, err))
			} else {
				out = append(out, chatui.ControlMsg{ID: a.ID, Channel: a.Channel, Kind: a.Kind, State: "refused", Err: err})
			}
		case r := <-l.older:
			out = append(out, chatHistoryUnsent(r, errors.New("the connection ended before this history request was sent")))
		default:
			return out
		}
	}
}

func pinRefused(link uint64, a chatstream.Action, err error) chatui.PinResultMsg {
	return chatui.PinResultMsg{Link: link, Event: chatstream.Event{Kind: "pins", ID: a.ID, Channel: a.Channel,
		Action: a.Kind, State: "refused", Err: err, Pins: &chatstream.PinEvent{Kind: "error"}}}
}

func (s *chatSession) pinControl(r chatui.PinRequest) tea.Cmd {
	return func() tea.Msg {
		l := s.current()
		if l == nil || l.id != r.Link || l.ctx.Err() != nil {
			return pinRefused(r.Link, r.Action, errors.New("the chat connection changed before the pin request"))
		}
		queued, closed := admit(l, l.actions, r.Action)
		switch {
		case queued:
			return nil
		case closed:
			return pinRefused(r.Link, r.Action, errors.New("the connection ended before the pin request was queued"))
		default:
			return pinRefused(r.Link, r.Action, errors.New("another channel action is queued"))
		}
	}
}

// stop ends the current stream and waits for its transport.
func (s *chatSession) stop() {
	if l := s.current(); l != nil {
		l.stopping.Store(true)
		l.cancel()
		<-l.done
	}
}

// reconnect applies saved settings: stop the stream, ensure the room again
// for the new header, then connect. Nothing pending is resent.
func (s *chatSession) reconnect(cmd *cobra.Command) tea.Msg {
	s.stop()
	header, err := openChatHeader(s.ctx, cmd, &s.target, false)
	if err != nil {
		return chatui.ConnectionMsg{Err: err}
	}
	identities, members := chatIdentities(header)
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		return nil
	}
	s.members, s.header = members, header
	s.mu.Unlock()
	s.program.Send(s.sessionUpdate(header, identities))
	s.start(false)
	s.refreshAgents()
	return nil
}

// sessionUpdate tells the view about a new session: its nick, identities
// and authenticated account, with that room and account's Your call scope
// and drafts, in one message so they change together.
func (s *chatSession) sessionUpdate(header chatstream.Header, identities map[string]chatui.Identity) chatui.SessionMsg {
	yc := chatYourCall(header)
	dr := chatDrafts(s, header)
	return chatui.SessionMsg{Nick: header.Nick, RoomID: header.RoomID, Identities: identities, Account: header.SelfAccount, YourCall: &yc, Drafts: &dr, Session: chatSessionKey(header)}
}

// chatSessionKey names one chat session: its room, disk, account and room
// generation, the values a box read is checked against. A read made under
// another session is dropped by the view on arrival.
func chatSessionKey(h chatstream.Header) string {
	return h.RoomID + "\x00" + h.DiskID + "\x00" + h.SelfAccount + "\x00" + strconv.FormatUint(h.Generation, 10)
}

// takeOver connects again, replacing this account's other session that holds
// the nickname. Only the user's explicit Take over reaches it; nothing
// pending is resent.
func (s *chatSession) takeOver() tea.Msg {
	s.stop()
	s.start(true)
	s.refreshAgents()
	return nil
}

// refreshAgents asks for one more agents read. A request made while one is
// pending coalesces with it; a nil channel (no loop) drops it.
func (s *chatSession) refreshAgents() {
	select {
	case s.agentsWake <- struct{}{}:
	default:
	}
}

// agentsRefresh is how often an open view rereads its members' agents and
// the reports they made (model, effort, version…), so a change shows within
// about one interval. Each read is one finite box.inventory request that the
// controller bounds with its own live-read budget; Codex in-app changes
// without a hook still wait for the controller's minute-throttled daemon
// refresh, which these reads only wake.
var agentsRefresh = 10 * time.Second

// agentsLoop reads the members' agents and runtime one read at a time: when
// asked (connect, reconnect, membership change) and every agentsRefresh,
// until the view closes.
func (s *chatSession) agentsLoop() {
	s.agentsLoopEvery(agentsRefresh, func(ctx context.Context) ([]controllerBoxView, error) {
		return s.readInventory(ctx)
	}, func(msg tea.Msg) { s.program.Send(msg) })
}

// chatInventoryBootstrap is the space's checked bootstrap for an inventory
// read, and chatInventoryCall its controller call; seams for tests.
var (
	chatInventoryBootstrap = checkControllerSpace
	chatInventoryCall      = controllerJSON
)

// readInventory is one finite box.inventory read of the chat's space, from
// the disk the chat's room is on: a space of the same name on another disk
// is a failed read, so none of its boxes is listed or shown.
func (s *chatSession) readInventory(ctx context.Context) ([]controllerBoxView, error) {
	boot, err := chatInventoryBootstrap(ctx, s.target.Space)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	disk := s.header.DiskID
	s.mu.Unlock()
	if disk != "" && boot.DiskID != disk {
		return nil, fmt.Errorf("space %s is now on another disk", s.target.Space)
	}
	var view []controllerBoxView
	tail := &stderrTail{}
	err = chatInventoryCall(ctx, boot, "box.inventory", nil, nil, &view, tail)
	return view, tail.finishSpace(s.target.Space, "chat participants", err)
}

// readBox is one box.inventory read of a single box, from the disk its row
// was read from: another disk, or a runtime the engine could not list, is a
// failed read.
func (s *chatSession) readBox(ctx context.Context, box, disk string) (controllerBoxView, error) {
	boot, err := chatInventoryBootstrap(ctx, s.target.Space)
	if err != nil {
		return controllerBoxView{}, err
	}
	if boot.DiskID != disk {
		return controllerBoxView{}, fmt.Errorf("space %s is now on another disk", s.target.Space)
	}
	var view []controllerBoxView
	tail := &stderrTail{}
	err = chatInventoryCall(ctx, boot, "box.inventory", []string{box}, nil, &view, tail)
	if err = tail.finishSpace(s.target.Space, "box "+box, err); err != nil {
		return controllerBoxView{}, err
	}
	if err := inventoryUnavailable(view); err != nil {
		return controllerBoxView{}, err
	}
	for _, b := range view {
		if b.State.Name == box && b.Config != nil { // as chatOutsideRuntime lists it
			return b, nil
		}
	}
	return controllerBoxView{}, errors.New("box " + box + " is no longer in this space")
}

// inventoryUnavailable is why an inventory that the controller answered
// cannot show its boxes' runtime: the engine could not list them, so each
// row is kept without a runtime, which proves nothing about a session.
func inventoryUnavailable(view []controllerBoxView) error {
	states := make([]boxstate.Box, len(view))
	for i, b := range view {
		states[i] = b.State
	}
	return plansUnavailable(states)
}

func (s *chatSession) agentsLoopEvery(every time.Duration, read func(context.Context) ([]controllerBoxView, error), send func(tea.Msg)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.agentsWake:
		case <-ticker.C:
		}
		if msg := s.loadAgents(read); msg != nil {
			send(msg)
		}
	}
}

// agentsReadTimeout bounds one inventory read; the controller worker that
// serves it has its own live-observation budget.
var agentsReadTimeout = 5 * time.Second

// loadAgents reads the box inventory once for each member's agent (glyph and
// color) and its model and effort. A box counts only while its declaration
// ID still equals the member's immutable box ID. A read that a catalog
// change superseded is discarded and repeated; a failed read reports an
// error, and the view keeps the earlier values until they age out.
func (s *chatSession) loadAgents(read func(context.Context) ([]controllerBoxView, error)) tea.Msg {
	s.mu.Lock()
	header := s.header
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(s.ctx, agentsReadTimeout)
	defer cancel()
	view, err := read(ctx)
	if err == nil {
		err = ctx.Err()
	}
	at := time.Now()
	s.mu.Lock()
	current := s.header
	s.mu.Unlock()
	if chatSessionKey(current) != chatSessionKey(header) {
		s.refreshAgents()
		return nil
	}
	if err == nil {
		// The controller answered but its engine could not list the boxes:
		// their runtime is unknown, not absent, so this is a failed read.
		err = inventoryUnavailable(view)
	}
	// The view drops a read whose session is no longer its own: a reconnect
	// can publish a new session after this check and before this result.
	session := chatSessionKey(header)
	if err != nil {
		if s.ctx.Err() != nil {
			return nil // the view is closing
		}
		return chatui.AgentsMsg{Err: errors.New("box inventory unavailable: " + err.Error()), Session: session}
	}
	return chatui.AgentsMsg{Agents: chatAgents(header, view), Runtime: chatParticipantRuntime(header, view), Outside: chatOutsideRuntime(header, view), At: at, Session: session}
}

func chatAgents(header chatstream.Header, view []controllerBoxView) map[string]string {
	byID := map[string]string{}
	for _, b := range view {
		if b.Config != nil && b.Config.ID != "" {
			byID[b.Config.ID] = b.Config.Agent
		}
	}
	agents := map[string]string{}
	for _, id := range header.Identities {
		if agent := byID[id.BoxID]; id.BoxID != "" && agent != "" && !id.Revoked {
			agents[id.Account] = agent
		}
	}
	return agents
}

// adoptCatalogFor replaces the member map used for attachment with a trusted
// catalog's, and reloads agent glyphs when membership changed.
func (s *chatSession) adoptCatalogFor(link *chatLink, header chatstream.Header) bool {
	_, members := chatIdentities(header)
	s.mu.Lock()
	if link != nil && s.link != link {
		s.mu.Unlock()
		return false
	}
	changed := !maps.Equal(s.members, members)
	s.members, s.header = members, header
	s.mu.Unlock()
	if changed {
		s.refreshAgents()
	}
	return true
}

// refreshCatalog reads the trusted catalog through the controller and hands
// it to the driver, which checks room identity and generation before the
// view sees it. Nothing is joined or reconnected.
func (s *chatSession) readCatalog(ctx context.Context) (chatstream.Catalog, error) {
	if s.catalogRead == chatCatalogObserved {
		return readChatChannelCatalogTarget(ctx, s.target)
	}
	return readDesiredChatCatalogTarget(ctx, s.target)
}

func (s *chatSession) refreshCatalog() tea.Msg {
	return s.refreshCatalogRead(nil, s.readCatalog)
}

func (s *chatSession) refreshCatalogRead(hint *chatui.CatalogHint, read func(context.Context) (chatstream.Catalog, error)) tea.Msg {
	s.mu.Lock()
	l := s.link
	if l == nil || l.ctx.Err() != nil {
		s.mu.Unlock()
		return nil
	}
	if hint != nil && (hint.Link != l.id || hint.RoomID == "" || hint.RoomID != s.header.RoomID ||
		hint.Generation <= s.header.Generation || hint.Generation <= l.hintGeneration) {
		s.mu.Unlock()
		return nil
	}
	if !l.refreshing.CompareAndSwap(false, true) {
		s.mu.Unlock()
		return nil
	}
	if hint != nil {
		// A busy link leaves the hint eligible. Once admitted, the next
		// generation or an ordinary refresh can recover a failed read.
		l.hintGeneration = hint.Generation
	}
	s.refreshSequence++
	sequence := s.refreshSequence
	s.mu.Unlock()
	defer l.refreshing.Store(false)
	origin := chatstream.CatalogRead{Link: l.id, Sequence: sequence}
	failed := func(prefix string, err error) tea.Msg {
		return chatui.RefreshResultMsg{Read: uiCatalogRead(origin), Err: fmt.Errorf("%s: %w", prefix, err)}
	}
	wait, stop := context.WithTimeout(l.ctx, chatCatalogReadWait)
	defer stop()
	c, err := read(wait)
	if err == nil {
		err = wait.Err()
	}
	if l.ctx.Err() != nil || s.current() != l {
		return nil
	}
	if err != nil && errors.Is(wait.Err(), context.DeadlineExceeded) {
		// The read's own wait ran out on a live link. Its error need not
		// wrap the deadline (a killed bridge child reports its exit), so the
		// wait decides; the cause goes to the host log, the view warns.
		logChatExpiry(s.target.Space, "chat catalog refresh", chatCatalogReadWait, err)
		msg := failed("channel and identity refresh failed", err).(chatui.RefreshResultMsg)
		msg.Expired = true
		return msg
	}
	if err != nil {
		return failed("channel and identity refresh failed", err)
	}
	c.Read = origin
	if err := l.offerCatalog(c); err != nil {
		return failed("channel and identity refresh conflict", err)
	}
	// Enqueue/coalescing is not acceptance. Only a correlated driver event
	// can recover the UI's refresh-owned notice.
	return nil
}

func uiCatalogRead(r chatstream.CatalogRead) chatui.CatalogRead {
	return chatui.CatalogRead{Link: r.Link, Sequence: r.Sequence}
}

// refreshLoop rereads the catalog at stream start and then periodically,
// until the view closes.
func (s *chatSession) refreshLoop() {
	ticker := time.NewTicker(catalogRefresh)
	defer ticker.Stop()
	for {
		if msg := s.refreshCatalog(); msg != nil {
			s.program.Send(msg)
		}
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *chatSession) loadHistory(r chatui.HistoryRequest) tea.Cmd {
	l := s.current()
	request := chatstream.HistoryRequest{ID: r.ID, Channel: r.Channel, Before: r.Before, Lookup: r.Lookup, Around: r.Around, After: r.After, Window: r.Window, Preview: r.Preview}
	return func() tea.Msg {
		if l == nil {
			return chatHistoryUnsent(request, errors.New("no chat connection is available"))
		}
		queued, closed := admit(l, l.older, request)
		switch {
		case queued:
			return nil
		case closed:
			return chatHistoryUnsent(request, errors.New("the connection ended before this history request was queued"))
		default:
			return chatHistoryUnsent(request, errors.New("another history request is queued"))
		}
	}
}

func chatHistoryUnsent(r chatstream.HistoryRequest, err error) tea.Msg {
	if r.Window {
		return chatui.WindowPageMsg{Channel: r.Channel, ID: r.ID, Err: err}
	}
	if r.Lookup != "" {
		return chatui.ReferenceLookupMsg{Channel: r.Channel, ID: r.ID, Err: err}
	}
	return chatui.ActionResultMsg{Err: err}
}

func (s *chatSession) send(out chatui.Outgoing) tea.Cmd {
	l := s.current()
	return func() tea.Msg {
		send := chatstream.Send{ID: out.ID, Channel: out.Channel, Text: out.Text, ReplyTo: out.ReplyTo}
		for _, a := range out.Attach {
			send.Attach = append(send.Attach, chatstream.Attach{ID: a.ID, At: a.At})
		}
		queued, closed := admit(l, l.outgoing, send)
		switch {
		case queued:
			return nil
		case closed:
			return chatui.DeliveryMsg{ID: out.ID, Channel: out.Channel, State: chatui.Rejected, Err: errors.New("the connection ended before this message was queued; draft retained")}
		}
		return chatui.DeliveryMsg{ID: out.ID, Channel: out.Channel, State: chatui.Rejected, Err: errors.New("another send is queued")}
	}
}

// control captures one link and queues one channel action. An explicit JOIN
// carries a fresh trusted catalog in that same driver envelope. The driver
// checks it before admission, even when background refreshes are queued.
// The driver answers with the original action ID; nothing is retried.
func (s *chatSession) control(a chatui.Action, readCatalog func(context.Context) (chatstream.Catalog, error)) tea.Cmd {
	l := s.current()
	return func() tea.Msg {
		refuse := func(err error) tea.Msg {
			return chatui.ControlMsg{ID: a.ID, Channel: a.Channel, Kind: a.Kind, State: "refused", Err: err}
		}
		if l == nil {
			return refuse(errors.New("no chat connection is available"))
		}
		action := chatstream.Action{ID: a.ID, Kind: a.Kind, Channel: a.Channel, Topic: a.Topic, Reason: a.Reason}
		if a.Kind == "join" {
			if readCatalog == nil {
				return refuse(errors.New("JOIN needs a trusted channel catalog refresh"))
			}
			if err := l.ctx.Err(); err != nil {
				return refuse(fmt.Errorf("channel catalog refresh failed before JOIN: %w", err))
			}
			wait, stop := context.WithTimeout(l.ctx, chatViewRequestTimeout)
			catalog, err := readCatalog(wait)
			if err == nil {
				err = wait.Err()
			}
			stop()
			if err != nil {
				return refuse(fmt.Errorf("channel catalog refresh failed before JOIN: %w", err))
			}
			action.Catalog = &catalog
		}
		queued, closed := admit(l, l.actions, action)
		switch {
		case queued:
			return nil
		case closed:
			return chatui.ControlMsg{ID: a.ID, Channel: a.Channel, Kind: a.Kind, State: "refused", Err: errors.New("the connection ended before this action was queued")}
		}
		return chatui.ControlMsg{ID: a.ID, Channel: a.Channel, Kind: a.Kind, State: "refused", Err: errors.New("another channel action is queued")}
	}
}

const chatViewRequestTimeout = 2 * time.Minute

// chatCatalogReadWait is a background catalog refresh's single wait; tests
// shorten it.
var chatCatalogReadWait = chatViewRequestTimeout

// attachLookupTimeout bounds one participant lookup end to end, so a click
// never waits silently on a busy or unreachable controller.
var attachLookupTimeout = chatViewRequestTimeout

// resolveAttach asks the controller, at click time, which declaration the
// account's membership currently names. Only the immutable member ID from
// the trusted identity map selects it; the guarded attach checks again.
func (s *chatSession) resolveAttach(cmd *cobra.Command, account string) tea.Msg {
	return s.resolveAttachIn(s.ctx, cmd, account)
}

// resolveAttachIn is resolveAttach ended early by parent, for a preview the
// person may leave before the controller answers.
func (s *chatSession) resolveAttachIn(parent context.Context, cmd *cobra.Command, account string) tea.Msg {
	return s.resolveAttachLookup(parent, cmd, account, false)
}

// attachResolvers are the chat's two attach lookups: the quick one for an
// ordinary attach, and the one that also proves the running launch, for an
// exact-session action.
func (s *chatSession) attachResolvers(cmd *cobra.Command) (attach, session func(account string) tea.Cmd) {
	attach = func(account string) tea.Cmd {
		return func() tea.Msg { return s.resolveAttach(cmd, account) }
	}
	session = func(account string) tea.Cmd {
		return func() tea.Msg { return s.resolveAttachLookup(s.ctx, cmd, account, true) }
	}
	return attach, session
}

// chatAttachTargetCall asks the controller for an attach target; a seam
// for tests.
var chatAttachTargetCall = callChatViewControllerInto

// resolveAttachLookup is the attach lookup; with launch it also proves the
// running launch, for an exact-session action.
func (s *chatSession) resolveAttachLookup(parent context.Context, cmd *cobra.Command, account string, launch bool) tea.Msg {
	return s.resolveAttachFrom(parent, account, func(ctx context.Context, member string) (managedchat.AttachTarget, error) {
		var target managedchat.AttachTarget
		err := chatAttachTargetCall(ctx, cmd, "chat.attach-target", chatAttachTargetRequest{chatRuntimeRequest: chatRuntimeRequest{MemberID: member}, Launch: launch}, &target)
		return target, err
	})
}

func (s *chatSession) resolveAttachFrom(parent context.Context, account string, lookup func(context.Context, string) (managedchat.AttachTarget, error)) tea.Msg {
	s.mu.Lock()
	member, ok := s.members[account]
	room := s.header.RoomID
	s.mu.Unlock()
	if !ok {
		return chatui.AttachTargetMsg{Err: errors.New("not an enrolled box member of this room")}
	}
	ctx, cancel := context.WithTimeout(parent, attachLookupTimeout)
	defer cancel()
	t, err := lookup(ctx, member)
	if err == nil {
		err = ctx.Err() // an answer at the deadline is too late
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return chatui.AttachTargetMsg{Err: fmt.Errorf("the controller did not answer within %s (busy with a lifecycle operation, or unavailable); try again", attachLookupTimeout)}
	case err != nil:
		return chatui.AttachTargetMsg{Err: err}
	}
	// The trusted catalog may have changed while the controller answered.
	s.mu.Lock()
	current, still := s.members[account]
	currentRoom := s.header.RoomID
	s.mu.Unlock()
	if !still || current != member || currentRoom != room || t.MemberID != member || t.RoomID != room {
		return chatui.AttachTargetMsg{Err: errors.New("the room membership changed during the check; try again")}
	}
	return chatui.AttachTargetMsg{Target: attachTargetView(account, t)}
}

// resolveOutsideBox reads a box outside the room again, alone and from the
// disk its row was read from, for its exact running session: the attach
// opens only when it is the one the row showed (exactAttachResolved), and
// its final admission checks again under the native lock. A failed read is
// reported as such.
func (s *chatSession) resolveOutsideBox(box, disk string) tea.Msg {
	ctx, cancel := context.WithTimeout(s.ctx, attachLookupTimeout)
	defer cancel()
	b, err := s.readBox(ctx, box, disk)
	if err == nil {
		err = ctx.Err()
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return chatui.AttachTargetMsg{Err: fmt.Errorf("the controller did not answer within %s (busy with a lifecycle operation, or unavailable); try again", attachLookupTimeout)}
	case err != nil:
		return chatui.AttachTargetMsg{Err: err}
	}
	launch := outsideLaunch(b, disk)
	state := "running"
	if launch.Holder == "" {
		state = "stopped"
	}
	return chatui.AttachTargetMsg{Target: chatui.AttachTarget{Box: box, BoxID: b.Config.ID, State: state, Running: launch}}
}

// attachTargetView presents a resolved target to the view. Only a current
// declaration that still matches the member (Box set) is attachable; one
// without a running container needs the human's consent to start it, which
// the guarded attach then accepts with --chat-allow-start.
func attachTargetView(account string, t managedchat.AttachTarget) chatui.AttachTarget {
	out := chatui.AttachTarget{Account: account, Box: t.Box, BoxID: t.BoxID, State: t.State, RoomID: t.RoomID, MemberID: t.MemberID,
		Running: chatui.LaunchIdentity{BoxID: t.BoxID, Generation: t.Generation, Holder: t.Holder}}
	switch {
	case t.State == "revoked":
		out.Box, out.Reason = "", "its room membership was revoked"
	case t.Box == "":
		out.State, out.Reason = "missing", "its box was deleted or replaced since it was enrolled"
	case t.State != "running":
		out.State = "stopped" // matching declaration, no running container
	}
	return out
}

// chatAttacher opens a resolved participant's session through the same
// guarded `box attach`: in a TUI tab via the typed request channel,
// otherwise by handing this terminal over until the session detaches.
func chatAttacher(space string, requests *os.File) func(chatui.AttachTarget) tea.Cmd {
	return func(t chatui.AttachTarget) tea.Cmd {
		req := termio.TabRequest{Op: "attach", Space: space, Box: t.Box, ChatRoomID: t.RoomID, ChatMemberID: t.MemberID, ChatBoxID: t.BoxID, ChatAllowStart: t.State == "stopped" && t.Holder == "",
			ChatGeneration: t.Generation, ChatHolder: t.Holder}
		validate, argv := req.ValidateChat, req.ChatAttachArgs
		if t.Disk != "" {
			// A box outside the room: by its exact session.
			req = termio.TabRequest{Op: "attach", Space: space, Box: t.Box, ChatDiskID: t.Disk, ChatDeclarationID: t.BoxID, ChatGeneration: t.Generation, ChatHolder: t.Holder}
			validate, argv = req.ValidateExactSession, req.ExactSessionArgs
		}
		if err := validate(); err != nil {
			return func() tea.Msg { return chatui.ActionResultMsg{Err: err} }
		}
		if requests != nil {
			return func() tea.Msg {
				viewTabMu.Lock()
				defer viewTabMu.Unlock()
				if err := termio.WriteTabRequest(requests, req); err != nil {
					return chatui.ActionResultMsg{Err: errors.New("could not open a tab for " + t.Box + ": " + err.Error())}
				}
				return chatui.ActionResultMsg{Text: "Opened " + t.Box + " in a new tab"}
			}
		}
		self, err := os.Executable()
		if err != nil {
			return func() tea.Msg { return chatui.ActionResultMsg{Err: err} }
		}
		c := exec.Command(self, argv()...)
		c.Env = viewChildEnv()
		return termgate.ExecProcess(c, func(err error) tea.Msg {
			if err != nil {
				return chatui.ActionResultMsg{Err: errors.New("attach " + t.Box + ": " + err.Error())}
			}
			return chatui.ActionResultMsg{Text: "Detached from " + t.Box}
		})
	}
}

func configureChatBrowser(ctx context.Context, opts *chatui.Options, policy string, openURL func(context.Context, string) error) {
	opts.OpenLink = nil
	opts.ConfirmLinks = policy != "on"
	if policy == "off" {
		return
	}
	opts.OpenLink = func(url string) tea.Cmd {
		return func() tea.Msg {
			err := ctx.Err()
			if err == nil {
				err = hostintegration.ValidateURL(url)
			}
			if err == nil {
				err = openURL(ctx, url)
			}
			return chatui.ActionResultMsg{Text: "Opened link", Err: err}
		}
	}
}

// viewEvent fences connection-scoped availability independently of channel
// catalogs; a delayed ended-link observation cannot update its replacement.
func (s *chatSession) viewEvent(link *chatLink, e chatstream.Event) tea.Msg {
	s.mu.Lock()
	current, header := s.link, s.header
	s.mu.Unlock()
	switch e.Kind {
	case "availability", "channels-restored", "connection", "gap", "membership", "message", "membership-preference",
		"history-latest-start", "history-latest", "history-lookup", "history-window", "pins", "restore-error":
		if current != link {
			return nil
		}
	}
	if e.MembershipChange != nil {
		if err := s.draftWrites.enqueueJoined(header, *e.MembershipChange); err != nil {
			return chatui.ActionResultMsg{Err: fmt.Errorf("save joined chat channels: %w", err)}
		}
		return nil
	}
	if e.Kind == "pins" {
		return chatui.PinResultMsg{Link: link.id, Event: e}
	}
	switch msg := chatViewEventFor(e, header).(type) {
	case chatui.ConnectionMsg:
		msg.PinLink = link.id
		return msg
	case chatui.IncomingMsg:
		if msg.Message.Pin != nil {
			msg.Message.Pin.Link = link.id
		}
		return msg
	case chatui.LatestHistoryMsg:
		for i := range msg.Messages {
			if msg.Messages[i].Pin != nil {
				msg.Messages[i].Pin.Link = link.id
			}
		}
		return msg
	case chatui.WindowPageMsg:
		for i := range msg.Messages {
			if msg.Messages[i].Pin != nil {
				msg.Messages[i].Pin.Link = link.id
			}
		}
		return msg
	default:
		return msg
	}
}

func chatViewEvent(e chatstream.Event) tea.Msg { return chatViewEventFor(e, chatstream.Header{}) }

func chatViewEventFor(e chatstream.Event, header chatstream.Header) tea.Msg {
	switch e.Kind {
	case "connection":
		err := e.Err
		if err != nil && strings.Contains(err.Error(), "IRC registration failed (433)") {
			err = errChatNickTaken
		}
		return chatui.ConnectionMsg{Connected: e.Connected, RestoringChannels: e.RestoringChannels, MaxBytes: e.Limits.MaxBytes, MaxLines: e.Limits.MaxLines, ArtifactMaxBytes: header.ArtifactMaxBytes, Attachments: e.Attachments, ChannelPins: e.ChannelPins, ChannelPinReads: e.ChannelPinReads, Err: err}
	case "channels-restored":
		return chatui.ChannelsRestoredMsg{}
	case "catalog":
		if e.Catalog == nil {
			if e.Err != nil {
				if e.CatalogRead.Link != 0 {
					return chatui.RefreshResultMsg{Read: uiCatalogRead(e.CatalogRead), Refused: true, Err: fmt.Errorf("channel catalog refused: %w", e.Err)}
				}
				return chatui.ActionResultMsg{Err: fmt.Errorf("channel catalog refused: %w", e.Err)}
			}
			return nil
		}
		return chatCatalog(*e.Catalog)
	case "availability":
		return chatui.AvailabilityMsg{State: e.State, Reason: e.AwayReason}
	case "members":
		members := make([]chatui.Member, 0, len(e.Members))
		for _, m := range e.Members {
			members = append(members, chatui.Member{Nick: m.Nick, Account: m.Account, Op: m.Op, Voice: m.Voice, Away: m.Away, AwayReason: m.AwayReason, Listener: m.Listener})
		}
		return chatui.MembersMsg{Channel: e.Channel, Members: members, ListenerComplete: e.ListenerComplete}
	case "membership":
		return chatui.MembershipMsg{Channel: e.Channel, State: e.State, ID: e.ID}
	case "restore-error":
		if e.Channel != "" {
			return chatui.ActionResultMsg{Err: fmt.Errorf("restore chat channel %s: %w", e.Channel, e.Err)}
		}
		return chatui.ActionResultMsg{Err: fmt.Errorf("read joined chat channels: %w", e.Err)}
	case "control":
		return chatui.ControlMsg{ID: e.ID, Channel: e.Channel, Kind: e.Action, State: e.State, Code: e.Code, Err: e.Err}
	case "history-lookup":
		return chatui.ReferenceLookupMsg{Channel: e.Channel, ID: e.ID, Err: e.Err, Message: chatViewMessage(e.Message, e.Message.Channel, header)}
	case "delivery":
		d := chatui.DeliveryMsg{ID: e.ID, MessageID: e.MessageID, Channel: e.Channel, State: chatui.Delivery(e.State), Err: e.Err}
		if r := e.Refusal; r != nil {
			d.Refusal = &chatui.AttachmentRefusal{Reason: r.Reason, Index: r.Index, MessageID: r.MessageID}
		}
		return d
	case "history-latest-start", "history-latest":
		page := make([]chatui.Message, 0, len(e.Messages))
		for _, m := range e.Messages {
			page = append(page, chatViewMessage(m, e.Channel, header))
		}
		return chatui.LatestHistoryMsg{Channel: e.Channel, ID: e.ID, Started: e.Kind == "history-latest-start", Messages: page, Err: e.Err}
	case "history-window":
		page := make([]chatui.Message, 0, len(e.Messages))
		for _, m := range e.Messages {
			page = append(page, chatViewMessage(m, e.Channel, header))
		}
		return chatui.WindowPageMsg{Channel: e.Channel, ID: e.ID, Messages: page, Err: e.Err}
	case "message":
		if e.LatestReplay != "" || e.Message.Older {
			return nil // Chat applies history through whole-page results
		}
		channel := e.Channel
		if channel == "" {
			channel = e.Message.Channel
		}
		return chatui.IncomingMsg{Message: chatViewMessage(e.Message, channel, header)}
	case "topic":
		return chatui.TopicMsg{Channel: e.Channel, Text: e.Topic, By: e.TopicBy, Live: e.TopicLive, Unknown: e.State == "unknown"}
	case "gap":
		text := "Chat continuity is unknown"
		if e.Err != nil {
			text = e.Err.Error()
		}
		return chatui.GapMsg{Channel: e.Channel, Text: text}
	}
	return nil
}

// chatCatalog presents a driver-validated catalog: the channel list and the
// complete trusted identity map, which replaces the view's map so newly
// enrolled members become trusted and revoked ones stop being trusted.
func chatCatalog(c chatstream.Catalog) chatui.CatalogMsg {
	h := c.Header
	identities, _ := chatIdentities(h)
	out := chatui.CatalogMsg{Read: uiCatalogRead(c.Read), Generation: h.Generation, RoomID: h.RoomID, DiskID: h.DiskID, Default: h.DefaultChannel, Applied: c.RuntimeApplied, RuntimeUnobserved: c.RuntimeUnobserved, Identities: identities, Session: chatSessionKey(h)}
	if out.Default == "" {
		out.Default = h.Channel
	}
	for _, ch := range h.Channels {
		out.Channels = append(out.Channels, chatui.ChannelInfo{Name: ch.Name, ID: ch.ID})
	}
	for _, ch := range h.ArchivedChannels {
		out.Archived = append(out.Archived, chatui.ChannelInfo{Name: ch.Name, ID: ch.ID})
	}
	for _, deleted := range h.DeletedChannels {
		out.Deleted = append(out.Deleted, deleted.ID)
	}
	if len(out.Channels) == 0 && out.Default != "" {
		out.Channels = []chatui.ChannelInfo{{Name: out.Default, ID: managedchat.LegacyChannelID(h.RoomID)}}
	}
	return out
}

// configureChatDiagrams gives chat the process's Mermaid renderer when
// markdown.mermaid is on and this is the host (a box or space VM keeps code
// cards, with no reason row); the returned func ends its worker.
func configureChatDiagrams(opts *chatui.Options, enabled, onHost bool) func() {
	if !enabled || !onHost {
		return func() {}
	}
	client := mermaid.Default()
	opts.Mermaid = client
	return client.Close
}

// chatViewMessage is a stream message as the view shows it: live rows and
// window pages alike, with replies, the artifact and attachments.
func chatViewMessage(m chatstream.Message, channel string, header chatstream.Header) chatui.Message {
	var artifact *chatui.ArtifactRef
	if a := m.Artifact; a != nil { // only from validated reserved tags
		artifact = &chatui.ArtifactRef{ID: a.ID, Name: a.Name, SHA256: a.SHA256, Bytes: a.Bytes}
	}
	var attachments []chatui.AttachmentRef
	for _, a := range m.Attachments { // only from validated reserved tags
		attachments = append(attachments, chatui.AttachmentRef{ArtifactRef: chatui.ArtifactRef{ID: a.ID, Name: a.Name, SHA256: a.SHA256, Bytes: a.Bytes}, At: a.At})
	}
	var channelID string
	if artifact != nil || len(attachments) > 0 {
		if scope, err := chatImageIdentity(header, channel); err == nil {
			channelID = scope.ChannelID
		}
	}
	row := chatui.Message{ID: m.ID, ClientID: m.ClientID, Channel: channel, RoomID: header.RoomID, ChannelID: channelID, Account: m.Account, Nick: m.Nick, Text: m.Text, ReplyTo: m.ReplyTo, Time: m.Time, Replay: m.Replay, Delivery: chatui.Confirmed, Artifact: artifact, Attachments: attachments}
	if m.Pin != nil {
		row.Pin = &chatui.PinSnapshot{Mark: *m.Pin}
	}
	if s := m.System; s != nil {
		if a := chatActivity(s, m.Text); a != nil {
			row.Activity = a
		} else {
			row.System = &chatui.SystemLine{Severity: chatSystemSeverity(s.Severity)}
		}
	}
	return row
}

// chatProgramOptions starts the chat program; inside the TUI it draws for
// the host's color depth when that is lower than the tab's
// (termio.HostColorsEnv).
func chatProgramOptions(getenv func(string) string) []tea.ProgramOption {
	options := []tea.ProgramOption{tea.WithoutSignalHandler()}
	if profile, ok := termio.HostColorProfile(getenv); ok {
		options = append(options, tea.WithColorProfile(profile))
	}
	return options
}
