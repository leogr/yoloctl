package chatui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func disconnectedReopen(t *testing.T) (*Model, *[]Outgoing, *int) {
	t.Helper()
	m, sends := readyModel()
	n := new(int)
	m.opts.Reconnect = func() tea.Cmd { *n++; return func() tea.Msg { return nil } }
	m.Update(ConnectionMsg{Err: errors.New("link lost")})
	return m, sends, n
}

func TestDisconnectedChatReopenPreservesUncertainDelivery(t *testing.T) {
	m, sends := readyModel()
	n := 0
	m.opts.Reconnect = func() tea.Cmd { n++; return func() tea.Msg { return nil } }
	paste(m, "draft reply")
	m.replyTo = "previous"
	press(m, tea.KeyEnter, 0)
	id := m.inflight
	if len(*sends) != 1 || id == "" {
		t.Fatal("missing pending send")
	}
	m.Update(ConnectionMsg{Err: errors.New("lost")})
	if m.Messages()[0].Delivery != Uncertain {
		t.Fatal("missing uncertain marker")
	}
	before := m.Draft()
	out := view(m)
	h, ok := hitWith(m, hitFooter, "reopen")
	if !ok || !strings.Contains(out, " Reopen ") {
		t.Fatal("disconnected live view lacks action")
	}
	if cmd := clickAt(m, h.x0, h.y); cmd == nil {
		t.Fatal("no reconnect command")
	}
	clickAt(m, h.x0, h.y)
	if n != 1 || !m.reconnecting || m.Draft() != before || m.replyTo != "previous" || m.inflight != id || len(*sends) != 1 || m.Messages()[0].Delivery != Uncertain {
		t.Fatal("reopen replayed or lost draft/history/uncertainty")
	}
	m.Update(ConnectionMsg{}) // old stream shuts down during explicit replacement
	m.Update(SessionMsg{Nick: "human"})
	m.Update(ConnectionMsg{Connected: true})
	if n != 1 || m.reconnecting || m.Draft() != before || m.replyTo != "previous" || m.inflight != "" || len(*sends) != 1 || m.Messages()[0].Delivery != Uncertain {
		t.Fatal("connection success changed the draft, resent it or lost the uncertain mark")
	}
}

// reopened drops the link and completes an explicit Reopen of the same room
// and account, with both channels joined again.
func reopened(t *testing.T, m *Model) {
	t.Helper()
	m.opts.Reconnect = func() tea.Cmd { return func() tea.Msg { return nil } }
	m.Update(ConnectionMsg{Err: errors.New("link lost")})
	if m.reopen() == nil {
		t.Fatal("Reopen was not offered")
	}
	m.Update(ConnectionMsg{}) // the old stream ends during the replacement
	m.Update(SessionMsg{Nick: "human", RoomID: m.opts.RoomID, Account: m.opts.Account})
	m.Update(ConnectionMsg{Connected: true})
	for _, channel := range []string{"#space", "#build"} {
		m.Update(MembershipMsg{Channel: channel, State: "joined"})
	}
}

func uncertainSend(t *testing.T, text string) (*Model, *[]Outgoing) {
	t.Helper()
	m, sends, _ := channelModel(t)
	m.opts.Account, m.opts.RoomID = "mhuman", "room"
	paste(m, text)
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 {
		t.Fatal("the first message was not sent")
	}
	reopened(t, m)
	return m, sends
}

// A send was on the wire when the link dropped. After Reopen the person can
// write in every channel again, and the old message keeps its uncertain mark.
func TestChatReopenAllowsSendingAfterAnUncertainSend(t *testing.T) {
	m, sends := uncertainSend(t, "deploy the fix")
	if len(*sends) != 1 || m.Draft() != "deploy the fix" {
		t.Fatalf("Reopen resent or lost the draft: %d sends, draft %q", len(*sends), m.Draft())
	}
	m.edit(m.editor.replace(0, len(m.editor.text), "next message"))
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 2 || (*sends)[1].Text != "next message" {
		t.Fatalf("cannot send in #space after Reopen: %q", m.notice)
	}
	m.Update(DeliveryMsg{Channel: "#space", ID: (*sends)[1].ID, MessageID: "srv2", State: Confirmed})
	alt(m, '2')
	paste(m, "hello build")
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 3 || (*sends)[2].Channel != "#build" {
		t.Fatalf("cannot send in #build after Reopen: %q", m.notice)
	}
	alt(m, '1')
	if got := m.Messages()[0]; got.Text != "deploy the fix" || got.Delivery != Uncertain {
		t.Fatalf("the uncertain message lost its mark: %+v", got)
	}
}

// The Enter that chose Reopen, or Take over after it, may still be held down
// when the new stream is ready. It never sends the retained draft again; only
// a fresh press does.
func TestChatReopenHeldEnterSendsNothing(t *testing.T) {
	held := tea.KeyPressMsg{Code: tea.KeyEnter, IsRepeat: true}
	for _, takeOver := range []bool{false, true} {
		m, sends, _ := channelModel(t)
		m.opts.Account, m.opts.RoomID = "mhuman", "room"
		m.opts.Reconnect = func() tea.Cmd { return func() tea.Msg { return nil } }
		m.opts.TakeOver = m.opts.Reconnect
		paste(m, "deploy")
		press(m, tea.KeyEnter, 0)
		m.Update(ConnectionMsg{Err: errors.New("link lost")})
		press(m, tea.KeyTab, tea.ModShift)
		press(m, tea.KeyEnter, 0)
		if !m.reconnecting {
			t.Fatal("Enter did not choose Reopen")
		}
		if takeOver {
			m.nickHeld()
			m.Update(held)
			if m.overlay == nil || m.overlay.kind != overlayTakeOver {
				t.Fatal("the Enter held on Reopen also chose Take over")
			}
			press(m, tea.KeyEnter, 0)
			if m.overlay != nil || !m.reconnecting {
				t.Fatal("Enter did not choose Take over")
			}
		}
		m.Update(held)
		m.Update(SessionMsg{Nick: "human", RoomID: m.opts.RoomID, Account: m.opts.Account})
		m.Update(ConnectionMsg{Connected: true})
		m.Update(MembershipMsg{Channel: "#space", State: "joined"})
		m.Update(held)
		if len(*sends) != 1 || m.Draft() != "deploy" {
			t.Fatalf("take over %v: a held Enter sent the draft again: %d sends, draft %q", takeOver, len(*sends), m.Draft())
		}
		press(m, tea.KeyEnter, 0)
		if len(*sends) != 2 {
			t.Fatalf("take over %v: a fresh Enter did not send: %q", takeOver, m.notice)
		}
	}
}

// Only the link's own echo proves that the uncertain message arrived. It is
// then shown once, as confirmed, and what the person wrote since then stays.
func TestChatReopenShowsAProvenUncertainSendOnce(t *testing.T) {
	m, sends := uncertainSend(t, "deploy the fix")
	m.edit(m.editor.replace(0, len(m.editor.text), "next message"))
	m.Update(IncomingMsg{Message: Message{ID: "srv1", ClientID: (*sends)[0].ID, Channel: "#space", Account: "mhuman", Nick: "human", Text: "deploy the fix"}})
	if rows := m.Messages(); len(rows) != 1 || rows[0].ID != "srv1" || rows[0].Delivery != Confirmed || m.Draft() != "next message" {
		t.Fatalf("proven echo: %+v, draft %q", rows, m.Draft())
	}
}

// The person may send the same text again: it is another message. Neither its
// receipt nor equal text in the history proves that the first one arrived.
func TestChatReopenKeepsTwoIdenticalSendsApart(t *testing.T) {
	m, sends := uncertainSend(t, "deploy the fix")
	press(m, tea.KeyEnter, 0) // the retained draft, by the person's own Enter
	if len(*sends) != 2 || (*sends)[1].Text != "deploy the fix" || (*sends)[1].ID == (*sends)[0].ID {
		t.Fatalf("manual resend after Reopen: %+v, %q", *sends, m.notice)
	}
	m.Update(DeliveryMsg{Channel: "#space", ID: (*sends)[1].ID, MessageID: "srv2", State: Confirmed})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Started: true})
	m.Update(LatestHistoryMsg{Channel: "#space", ID: "replay", Messages: []Message{
		{ID: "srv2", Channel: "#space", Account: "mhuman", Nick: "human", Text: "deploy the fix", Replay: true},
	}})
	states := map[string]Delivery{}
	for _, row := range m.Messages() {
		states[row.ClientID] = row.Delivery
	}
	if len(m.Messages()) != 2 || states[(*sends)[0].ID] != Uncertain || states[(*sends)[1].ID] != Confirmed || m.Draft() != "" {
		t.Fatalf("two identical sends: %v, draft %q", states, m.Draft())
	}
}

func TestChatReopenKeyboardFocusAndTextPriority(t *testing.T) {
	m, sends, n := disconnectedReopen(t)
	paste(m, "unsent ")
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	if *n != 0 || m.Draft() != "unsent r" {
		t.Fatal("composer r was stolen")
	}
	press(m, tea.KeyTab, tea.ModShift)
	if m.focus != focusReopen || !strings.Contains(view(m), "r/Enter") {
		t.Fatal("Shift+Tab did not focus visible action")
	}
	// IME/committed data and bracketed paste stay literal even from action focus.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyExtended, Text: "r"}))
	if m.focus != focusComposer || m.Draft() != "unsent rr" || *n != 0 {
		t.Fatal("committed text became action")
	}
	press(m, tea.KeyTab, tea.ModShift)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, Text: "enter"}))
	if *n != 0 || m.Draft() != "unsent rrenter" {
		t.Fatal("committed control-looking text became an action")
	}
	press(m, tea.KeyTab, tea.ModShift)
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	press(m, tea.KeyEnter, 0)
	m.Update(tea.PasteEndMsg{})
	if *n != 0 || m.Draft() != "unsent rrenterr\n" {
		t.Fatal("paste dispatched action")
	}
	press(m, tea.KeyTab, tea.ModShift)
	press(m, tea.KeyTab, 0)
	if m.focus != focusComposer {
		t.Fatal("Tab did not return to draft")
	}
	press(m, tea.KeyTab, tea.ModShift)
	press(m, tea.KeyEscape, 0)
	if m.focus != focusComposer {
		t.Fatal("Esc did not return to draft")
	}
	press(m, tea.KeyTab, tea.ModShift)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "R", Mod: tea.ModCapsLock | tea.ModNumLock}))
	if *n != 1 || len(*sends) != 0 {
		t.Fatal("focused r did not reconnect exactly once without sending")
	}
}

func TestChatReopenFailureModalAndAvailability(t *testing.T) {
	m, _, n := disconnectedReopen(t)
	m.openHelp()
	press(m, tea.KeyTab, tea.ModShift)
	press(m, 'r', 0)
	if *n != 0 {
		t.Fatal("modal dispatched reopen")
	}
	m.overlay = nil
	m.View()
	stale, ok := hitWith(m, hitFooter, "reopen")
	if !ok {
		t.Fatal("missing fixture button")
	}
	m.Update(tea.WindowSizeMsg{Width: 19, Height: 6})
	m.View()
	clickAt(m, stale.x0, stale.y)
	if *n != 0 {
		t.Fatal("invisible stale button reopened")
	}
	press(m, tea.KeyTab, tea.ModShift)
	if m.focus == focusReopen {
		t.Fatal("invisible action captured keyboard")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	press(m, tea.KeyTab, tea.ModShift)
	if cmd := press(m, tea.KeyEnter, 0); cmd == nil || *n != 1 {
		t.Fatal("Enter did not activate")
	}
	m.Update(ConnectionMsg{Err: errors.New("still unavailable")})
	// The error is the status message (it may scroll in the separator line).
	if !strings.Contains(m.notice, "still unavailable") || !m.reopenOffered() {
		t.Fatal("retry lost error or action")
	}
	m.View()
	h, ok := hitWith(m, hitFooter, "reopen")
	if !ok {
		t.Fatal("missing retry button")
	}
	clickAt(m, h.x0, h.y)
	if *n != 2 {
		t.Fatal("explicit retry failed")
	}
	m.Update(ConnectionMsg{Connected: true})
	if m.reopenOffered() {
		t.Fatal("connected chat offers reopen")
	}
	m.Update(TelemetryLostMsg{Err: errors.New("telemetry only")})
	if m.reopenOffered() {
		t.Fatal("telemetry loss offers IRC reopen")
	}
	m.Update(ConnectionMsg{Err: errors.New("lost")})
	m.deleted = true
	m.View()
	if m.reopenOffered() {
		t.Fatal("deleted channel offers reopen")
	}
}

func TestChatReopenDoesNotTakeOverNick(t *testing.T) {
	m, _, n := disconnectedReopen(t)
	takes := 0
	m.opts.TakeOver = func() tea.Cmd { takes++; return nil }
	m.Update(NickHeldMsg{})
	if m.overlay == nil || m.overlay.kind != overlayTakeOver {
		t.Fatal("nickname refusal lost its explicit prompt")
	}
	m.reopen()
	if *n != 0 || takes != 0 {
		t.Fatal("reopen bypassed nickname prompt")
	}
}

func TestChatStoppedSpaceObservationDoesNotDelayDisconnectOrReopen(t *testing.T) {
	m, sends := readyModel()
	t.Cleanup(m.CloseLinks)
	paste(m, "draft")
	press(m, tea.KeyEnter, 0)
	m.opts.Reconnect = func() tea.Cmd { return func() tea.Msg { return ConnectionMsg{Connected: true} } }
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	releaseProbe := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseProbe)
	m.opts.ObserveStopped = func(ctx context.Context) vmapi.SpaceStoppedError {
		entered <- ctx
		<-release
		return vmapi.SpaceStoppedError(m.opts.Space)
	}
	_, probe := m.Update(ConnectionMsg{Err: errors.New("lost")})
	if !strings.Contains(m.notice, "Disconnected") || m.Messages()[0].Delivery != Uncertain {
		t.Fatalf("waiting for adapter delayed loss handling: %q, %v", m.notice, m.Messages())
	}
	if probe == nil {
		t.Fatal("missing asynchronous stopped-space observation")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- probe() }()
	var old context.Context
	select {
	case old = <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("adapter observation did not start")
	}

	generation := m.stopProbe
	cmd := m.reopen()
	if cmd == nil {
		t.Fatal("blocked adapter prevented reopening")
	}
	m.Update(SessionMsg{Nick: "human"})
	m.Update(cmd())
	select {
	case <-old.Done():
	default:
		t.Fatal("reopen left the old observation active")
	}
	releaseProbe()
	select {
	case msg := <-result:
		if msg != nil {
			t.Fatalf("cancelled observation emitted %v", msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("adapter observation did not finish")
	}
	// A result can already be queued when the old probe is cancelled.
	m.Update(stoppedSpaceMsg{probe: generation, space: "trial", notice: "stale stopped result"})
	if !m.connected || m.Draft() != "draft" || len(*sends) != 1 ||
		m.Messages()[0].Delivery != Uncertain || m.stoppedSpace != "" || strings.Contains(m.notice, "stale stopped result") {
		t.Fatalf("old stop changed the recovered view: connected=%v draft=%q sends=%d notice=%q", m.connected, m.Draft(), len(*sends), m.notice)
	}
}

func TestChatStoppedSpaceNoticeRetainsDeliveryState(t *testing.T) {
	m, sends := readyModel()
	t.Cleanup(m.CloseLinks)
	paste(m, "draft")
	press(m, tea.KeyEnter, 0)
	m.opts.Reconnect = func() tea.Cmd { return func() tea.Msg { return nil } }
	m.opts.ObserveStopped = func(context.Context) vmapi.SpaceStoppedError { return "trial" }
	_, cmd := m.Update(ConnectionMsg{Err: errors.New("lost")})
	m.Update(cmd())
	for _, want := range []string{"Space trial stopped", "Draft kept.", "last send is uncertain"} {
		if !strings.Contains(m.notice, want) {
			t.Errorf("notice lacks %q: %q", want, m.notice)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	frame := view(m)
	for _, want := range []string{"Space trial stopped", "\nyoloctl space start trial", " Reopen ", "draft"} {
		if !strings.Contains(frame, want) {
			t.Errorf("40-column frame lacks %q: %s", want, frame)
		}
	}
	if !m.reopenOffered() || m.Draft() != "draft" || len(*sends) != 1 || m.Messages()[0].Delivery != Uncertain {
		t.Fatal("stop notice changed draft, delivery or reopen")
	}
}

func TestChatObservesStopAfterTheLinkEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _ := readyModel()
		t.Cleanup(m.CloseLinks)
		m.opts.Reconnect = func() tea.Cmd { return nil }
		calls := 0
		m.opts.ObserveStopped = func(context.Context) vmapi.SpaceStoppedError {
			calls++
			if calls == 1 {
				return ""
			}
			return "trial"
		}
		_, check := m.Update(ConnectionMsg{Err: errors.New("link lost before VM stop")})
		if !strings.Contains(view(m), "Disconnected") {
			t.Fatal("chat did not show the link failure at once")
		}
		m.Update(check())
		frame := view(m)
		if calls != 2 || !strings.Contains(frame, "Space trial stopped") || !strings.Contains(frame, "yoloctl space start trial") {
			t.Fatalf("late VM stop did not replace Disconnected after %d checks: %s", calls, frame)
		}
	})
}

func TestChatStoppedSpaceCommandWrapsAndLeavesWithItsNotice(t *testing.T) {
	m, _ := readyModel()
	t.Cleanup(m.CloseLinks)
	const space = "production-eu-west-1"
	m.opts.Space = space
	m.opts.Reconnect = func() tea.Cmd { return nil }
	m.opts.ObserveStopped = func(context.Context) vmapi.SpaceStoppedError { return space }
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 12})
	_, check := m.Update(ConnectionMsg{Err: errors.New("link lost")})
	stopped := check()
	m.Update(stopped)
	frame := view(m)
	if !strings.Contains(frame, "Space stopped.") || !strings.Contains(frame, "\nyoloctl space start ") ||
		!strings.Contains(frame, "\n"+space) || !strings.Contains(frame, " Reopen ") {
		t.Fatalf("incomplete stopped guidance at 30 columns: %s", frame)
	}
	m.Update(ActionResultMsg{Text: "Copied 12 characters"})
	if frame := view(m); strings.Contains(frame, "yoloctl space start") || !strings.Contains(sepLineOf(m), "Copied 12") {
		t.Fatalf("a later notice left an orphaned command: %s", frame)
	}
	m.Update(stopped)
	press(m, tea.KeyEscape, 0)
	if frame := view(m); strings.Contains(frame, "yoloctl space start") || strings.Contains(frame, "Space stopped.") {
		t.Fatalf("dismissed notice left stopped guidance: %s", frame)
	}
}

func TestChatStoppedSpaceWrapsTheFullStatusAt40Columns(t *testing.T) {
	m, _ := readyModel()
	t.Cleanup(m.CloseLinks)
	const space = "work-01234567890"
	m.opts.Space = space
	m.opts.Reconnect = func() tea.Cmd { return nil }
	m.opts.ObserveStopped = func(context.Context) vmapi.SpaceStoppedError { return space }
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	if err := m.SetDraft("draft still here"); err != nil {
		t.Fatal(err)
	}
	_, check := m.Update(ConnectionMsg{Err: errors.New("link lost")})
	m.Update(check())
	frame := view(m)
	for _, want := range []string{"Space " + space + " stopped.", "kept.", "yoloctl space start " + space, "draft still here", " Reopen "} {
		if !strings.Contains(frame, want) {
			t.Fatalf("40-column stopped frame lacks %q: %s", want, frame)
		}
	}
}

func TestChatReopenNoticeScopesDraftToThisView(t *testing.T) {
	m, _, _ := disconnectedReopen(t)
	paste(m, "unsent draft")
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	press(m, tea.KeyTab, tea.ModShift)
	if cmd := press(m, tea.KeyEnter, 0); cmd == nil {
		t.Fatal("Reopen did not start reconnecting")
	}
	if line := sepLineOf(m); !strings.Contains(line, "Reopening… Drafts") {
		t.Fatalf("Reopen did not show the notice in the divider: %q", line)
	}
	if !strings.Contains(m.notice, "Drafts stay in this view. Uncertain sends stay marked.") {
		t.Fatalf("Reopen lost its draft and uncertain-send guidance: %q", m.notice)
	}

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for range statusHoldTicks + m.status.steps {
		m.Update(statusTickMsg{gen: m.status.gen})
	}
	if line := sepLineOf(m); !strings.Contains(line, "Uncertain sends stay marked.") {
		t.Fatalf("Reopen did not scroll to the end of the notice: %q", line)
	}

	m.opts.TakeOver = func() tea.Cmd { return nil }
	m.Update(NickHeldMsg{})
	if frame := view(m); !strings.Contains(frame, "Cancel closes this view.") {
		t.Fatalf("nickname prompt did not explain Cancel:\n%s", frame)
	}
}

func TestChatReopenKeepsDraftUntilSavedChannelsFinishSetup(t *testing.T) {
	m, sends, _ := channelModel(t)
	m.opts.Reconnect = func() tea.Cmd { return func() tea.Msg { return nil } }
	m.Update(MembershipMsg{Channel: "#build", State: "joined"})
	m.switchTo("#build")
	paste(m, "draft for #build")
	m.Update(ConnectionMsg{Err: errors.New("space stopped")})
	if cmd := m.reopen(); cmd == nil {
		t.Fatal("Reopen was not offered")
	}
	m.Update(SessionMsg{Nick: "human"})
	m.Update(ConnectionMsg{Connected: true, RestoringChannels: true})
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || !strings.Contains(m.notice, "Restoring chat channels") {
		t.Fatalf("previous membership let the draft send: %v, %q", *sends, m.notice)
	}
	for _, channel := range []string{"#space", "#build"} {
		m.Update(MembershipMsg{Channel: channel, State: "left"})
		m.Update(MembershipMsg{Channel: channel, State: "joined"})
	}
	if frame := view(m); strings.Contains(frame, "Enter send") || !strings.Contains(frame, "restoring…") {
		t.Fatalf("composer footer advertised a send before WHO completed: %q", frame)
	}
	if placeholder := m.composerStatus().placeholder; !strings.HasPrefix(placeholder, "Restoring chat channels") {
		t.Fatalf("composer placeholder before restore completion: %q", placeholder)
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 0 || m.Draft() != "draft for #build" {
		t.Fatalf("JOIN treated as completed setup: %v, draft %q", *sends, m.Draft())
	}
	m.Update(ChannelsRestoredMsg{})
	if frame := view(m); !strings.Contains(frame, "Enter send") || !strings.Contains(frame, "draft for #build") {
		t.Fatalf("composer footer or draft after restore completion: %q", frame)
	}
	if len(*sends) != 0 || strings.Contains(m.notice, "Restoring chat channels") {
		t.Fatal("completed setup replayed the draft or left its wait notice")
	}
	press(m, tea.KeyEnter, 0)
	if len(*sends) != 1 || (*sends)[0].Channel != "#build" || (*sends)[0].Text != "draft for #build" {
		t.Fatalf("explicit send after setup: %v", *sends)
	}
}
