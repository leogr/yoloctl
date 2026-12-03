package chatui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const (
	firstPin  = "11111111-1111-4111-8111-111111111111"
	secondPin = "22222222-2222-4222-8222-222222222222"
)

func pinsView(capable bool, op bool) (*Model, *[]PinRequest) {
	var requests []PinRequest
	m := New(Options{Space: "dev", Channel: "#space", Account: "human-id", Nick: "human", Pins: func(r PinRequest) tea.Cmd {
		requests = append(requests, r)
		return nil
	}})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m.Update(ConnectionMsg{Connected: true, ChannelPins: capable, PinLink: 1})
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "human", Account: "human-id", Op: op}}})
	return m, &requests
}

func pinHistoryRow(id string, revision uint64, pin bool) IncomingMsg {
	return IncomingMsg{Message: Message{
		ID: id, Channel: "#space", Nick: "qa", Text: "Decision " + id[:1], Time: time.Unix(1, 0), Replay: true,
		Delivery: Confirmed, Pin: &PinSnapshot{Link: 1, Mark: chatstream.PinMark{Revision: revision, Pinned: pin}},
	}}
}

func pinReply(m *Model, request PinRequest, event chatstream.PinEvent) {
	a := request.Action
	m.Update(PinResultMsg{Link: request.Link, Event: chatstream.Event{ID: a.ID, Channel: a.Channel, Action: a.Kind, Pins: &event}})
}

func pinUpdate(m *Model, event chatstream.PinEvent) {
	m.Update(PinResultMsg{Link: 1, Event: chatstream.Event{Channel: "#space", Pins: &event}})
}

// pinActionShown reports the pin action the selected message's mark and
// Alt+T offer, by label (the bar under the composer no longer lists them).
func pinActionShown(m *Model, label string) bool {
	msg := m.selectedMessage()
	if msg == nil {
		return false
	}
	a, ok := m.pinAction(msg)
	return ok && a.label == label && !slices.ContainsFunc(m.messageActions(), func(a messageAction) bool { return pinActionID(a.id) })
}

func TestPinsCapabilityRoleAndConfirmedMutation(t *testing.T) {
	for _, test := range []struct {
		name        string
		capable, op bool
	}{
		{name: "old server", op: true},
		{name: "member", capable: true},
		{name: "operator", capable: true, op: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			m, requests := pinsView(test.capable, test.op)
			row := pinHistoryRow(firstPin, 4, true)
			m.Update(row)
			m.pick(messageKey(row.Message))

			frame := ansi.Strip(m.View().Content)
			if mark := strings.Contains(frame, pinMark); mark != test.capable || strings.Contains(frame, "▴ Pinned") {
				t.Fatalf("frame marker=%v, capability=%v\n%s", mark, test.capable, frame)
			}
			if got := pinActionShown(m, "Unpin"); got != (test.capable && test.op) {
				t.Fatalf("Unpin offered=%v for %+v", got, test)
			}
			press(m, 't', tea.ModAlt)
			if !test.capable || !test.op {
				for _, r := range *requests {
					if r.Action.Kind == chatstream.PinsAdd || r.Action.Kind == chatstream.PinsRemove {
						t.Fatalf("mutation without authority: %+v", *requests)
					}
				}
				// A member's Alt+T on a pinned message opens the Pinned list.
				if test.capable && (m.overlay == nil || m.overlay.kind != overlayPinned) {
					t.Fatalf("a member's Alt+T on a pinned message did not open Pinned: %+v", m.overlay)
				}
				return
			}
			if len(*requests) != 1 || (*requests)[0].Action.Kind != chatstream.PinsRemove || (*requests)[0].Action.Pins.MsgID != firstPin {
				t.Fatalf("bad Unpin request: %+v", *requests)
			}
			if !m.pinnedMark(&row.Message) {
				t.Fatal("queueing Unpin removed the marker before acknowledgement")
			}
			pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "ack", Revision: 5, MsgID: firstPin, Status: "unpinned"})
			if !pinActionShown(m, "Pin") || m.pinnedMark(&row.Message) || m.notice != "Message unpinned" {
				t.Fatalf("Unpin ACK did not take effect: %q, %+v", m.notice, m.messageActions())
			}
			m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "human", Account: "human-id"}}})
			press(m, 't', tea.ModAlt)
			if len(*requests) != 1 {
				t.Fatal("stale operator action made a second request")
			}
		})
	}
}

func TestPinsRefreshFloorGapAndNewerUpdateWithListClosed(t *testing.T) {
	m, requests := pinsView(true, true)
	first := pinHistoryRow(firstPin, 4, true)
	m.Update(first)
	second := pinHistoryRow(secondPin, 4, false)
	second.Message.Pin = nil
	m.Update(second)
	m.pick(messageKey(first.Message))
	if len(*requests) != 1 {
		t.Fatalf("want one in-flight STATE: %+v", *requests)
	}
	stale := (*requests)[0]
	pinUpdate(m, chatstream.PinEvent{Kind: "invalidate", Revision: 5})
	if m.pinnedMark(&first.Message) || pinActionShown(m, "Pin") || pinActionShown(m, "Unpin") {
		t.Fatal("invalidate left an old marker or action")
	}
	pinReply(m, stale, chatstream.PinEvent{Kind: "state", Revision: 4, States: []chatstream.PinStatus{{MsgID: secondPin, State: "pinned"}}})
	if len(*requests) != 2 || m.pinnedMark(&second.Message) {
		t.Fatalf("old STATE took effect or no fresh STATE: %+v", *requests)
	}
	refresh := (*requests)[1]
	if !slices.Equal(refresh.Action.Pins.MsgIDs, []string{firstPin, secondPin}) {
		t.Fatalf("refresh skipped cached rows: %+v", refresh.Action.Pins)
	}
	pinUpdate(m, chatstream.PinEvent{Kind: "update", Revision: 6, MsgID: firstPin, Status: "pinned"})
	pinReply(m, refresh, chatstream.PinEvent{Kind: "state", Revision: 5, States: []chatstream.PinStatus{
		{MsgID: firstPin, State: "unpinned"}, {MsgID: secondPin, State: "pinned"},
	}})
	if !m.pinnedMark(&first.Message) || !m.pinnedMark(&second.Message) || len(*requests) != 2 {
		t.Fatal("STATE overrode the newer per-ID update or failed to resolve the second row")
	}

	pinUpdate(m, chatstream.PinEvent{Kind: "invalidate", Revision: 7})
	preGap := (*requests)[2]
	pinUpdate(m, chatstream.PinEvent{Kind: "gap"})
	pinReply(m, preGap, chatstream.PinEvent{Kind: "state", Revision: 90, States: []chatstream.PinStatus{{MsgID: firstPin, State: "pinned"}}})
	if m.pinnedMark(&first.Message) || len(*requests) != 3 {
		t.Fatal("gap admitted old reply or sent STATE before membership")
	}
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	fresh := (*requests)[3]
	pinReply(m, fresh, chatstream.PinEvent{Kind: "state", Revision: 1, States: []chatstream.PinStatus{
		{MsgID: firstPin, State: "unpinned"}, {MsgID: secondPin, State: "unpinned"},
	}})
	m.Update(pinHistoryRow(firstPin, 2, true))
	if !m.pinnedMark(&first.Message) || len(m.Messages()) != 2 {
		t.Fatal("duplicate history row did not update only pin metadata")
	}
}

func TestPinnedViewOpensExactOlderMessageAndRefreshesExpiredEntry(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	for _, expiry := range []string{"lookup", "window"} {
		t.Run(expiry, func(t *testing.T) {
			expireInWindow := expiry == "window"
			m, requests := pinsView(true, false)
			m.opts.Now = func() time.Time { return time.Unix(3*86400, 0) }
			m.Update(MembershipMsg{Channel: "#other", State: "joined"})
			var lookups, windows []HistoryRequest
			m.opts.LookupReference = func(r HistoryRequest) tea.Cmd { lookups = append(lookups, r); return nil }
			m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { windows = append(windows, r); return nil }
			m.openPinned()
			m.Update(tea.KeyPressMsg(tea.Key{})) // any update sends the read
			if len(*requests) != 1 || (*requests)[0].Action.Kind != chatstream.PinsList || (*requests)[0].Action.Pins.Cursor != "*" {
				t.Fatalf("opening Pinned did not read page one: %+v", *requests)
			}
			pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "list", Revision: 8, Next: "opaque-cursor", Items: []chatstream.PinItem{
				{MsgID: firstPin, Sender: "qa", Snippet: "First https://example.test", Time: time.Unix(60, 0)},
				{MsgID: secondPin, Sender: "qa", Snippet: "Second decision", Time: time.Unix(120, 0)},
			}})
			for _, width := range []int{32, 120} {
				m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				frame := ansi.Strip(m.View().Content)
				want := "Second decision"
				if width == 32 {
					want = "Secon…"
				}
				date := time.Unix(120, 0).Local().Format("2006-01-02 15:04")
				if !strings.Contains(frame, "PINNED IN #space") || !strings.Contains(frame, date) || !strings.Contains(frame, want) {
					t.Fatalf("missing list at %d columns\n%s", width, frame)
				}
			}
			press(m, tea.KeyDown, 0)
			press(m, tea.KeyEnter, 0)
			if len(lookups) != 1 || lookups[0].Lookup != secondPin || lookups[0].Channel != "#space" {
				t.Fatalf("wrong history target: %+v", lookups)
			}
			reply := ReferenceLookupMsg{ID: lookups[0].ID, Channel: "#space"}
			if expireInWindow {
				reply.Message = pinHistoryRow(secondPin, 8, true).Message
			}
			m.Update(reply)
			if expireInWindow {
				if len(windows) != 1 || windows[0].Around != secondPin {
					t.Fatalf("wrong page around the expiring message: %+v", windows)
				}
				m.Update(WindowPageMsg{ID: windows[0].ID, Channel: "#space"})
				windows = nil
			}
			if len(lookups) != 1 || m.notice != "Message unavailable" || len(*requests) != 2 || (*requests)[1].Action.Pins.Cursor != "*" {
				t.Fatalf("expired item was searched elsewhere or failed to refresh: %q, %+v, %+v", m.notice, lookups, *requests)
			}
			pinReply(m, (*requests)[1], chatstream.PinEvent{Kind: "list", Revision: 9, Items: []chatstream.PinItem{
				{MsgID: firstPin, Sender: "qa", Snippet: "Still here"},
			}})
			m.View()
			press(m, tea.KeyEnter, 0)
			if len(lookups) != 2 || lookups[1].Lookup != firstPin {
				t.Fatalf("refreshed selection did not open the retained pin: %+v", lookups)
			}
			original := pinHistoryRow(firstPin, 9, true).Message
			m.Update(ReferenceLookupMsg{ID: lookups[1].ID, Channel: "#space", Message: original})
			if len(windows) != 1 || windows[0].Around != firstPin || windows[0].Channel != "#space" {
				t.Fatalf("wrong page around the source message: %+v", windows)
			}
			m.Update(WindowPageMsg{ID: windows[0].ID, Channel: "#space", Messages: []Message{original}})
			if msg := m.selectedMessage(); msg == nil || msg.ID != original.ID || msg.Text != original.Text || m.overlay != nil {
				t.Fatalf("pin did not land on the source message: %+v", msg)
			}
			if len(m.Messages()) != 1 {
				t.Fatal("listing pins created transcript messages")
			}
		})
	}
}

func TestPinsInvalidationRefreshSurvivesOlderStateFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate bool
		failFresh  bool
	}{
		{name: "failure without invalidation"},
		{name: "invalidation refreshes", invalidate: true},
		{name: "fresh failure stops", invalidate: true, failFresh: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, requests := pinsView(true, true)
			first := pinHistoryRow(firstPin, 3, true)
			m.Update(first)
			second := pinHistoryRow(secondPin, 3, false)
			second.Message.Pin = nil
			m.Update(second)
			if len(*requests) != 1 {
				t.Fatalf("wanted one initial state read, got %+v", *requests)
			}
			if tc.invalidate {
				pinUpdate(m, chatstream.PinEvent{Kind: "invalidate", Revision: 4})
			}
			fail := func(r PinRequest) {
				a := r.Action
				m.Update(PinResultMsg{Link: r.Link, Event: chatstream.Event{ID: a.ID, Channel: a.Channel, Action: a.Kind,
					State: "refused", Pins: &chatstream.PinEvent{Kind: "error"}, Err: errors.New("state request timed out")}})
			}
			fail((*requests)[0])
			if !tc.invalidate {
				if len(*requests) != 1 || !m.pinnedMark(&first.Message) {
					t.Fatalf("failed read changed the existing state or retried: %+v", *requests)
				}
				return
			}
			if len(*requests) != 2 || m.pinnedMark(&first.Message) {
				t.Fatalf("old failure consumed invalidation or kept a stale marker: %+v", *requests)
			}
			fresh := (*requests)[1]
			if fresh.Action.Kind != chatstream.PinsState || !slices.Equal(fresh.Action.Pins.MsgIDs, []string{firstPin, secondPin}) {
				t.Fatalf("fresh state missed retained messages: %+v", fresh.Action)
			}
			if tc.failFresh {
				fail(fresh)
				m.Update(tea.WindowSizeMsg{Width: 48, Height: 20})
				if len(*requests) != 2 {
					t.Fatalf("failed fresh read retried: %+v", *requests)
				}
				return
			}
			pinReply(m, fresh, chatstream.PinEvent{Kind: "state", Revision: 4, States: []chatstream.PinStatus{
				{MsgID: firstPin, State: "pinned"}, {MsgID: secondPin, State: "unpinned"},
			}})
			if !m.pinnedMark(&first.Message) || len(*requests) != 2 {
				t.Fatal("fresh state did not restore the first pin exactly once")
			}
		})
	}
}

func TestPinnedViewMarksFormatControlsBeforeClipping(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, requests := pinsView(true, false)
			m.openPinned()
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			pinReply(m, (*requests)[0], chatstream.PinEvent{Kind: "list", Revision: 4, Items: []chatstream.PinItem{
				{MsgID: firstPin, Sender: "a\u2066lice", Snippet: "Tea\u2068X\u2069 " + strings.Repeat("x", 38)},
			}})
			frame := ansi.Strip(m.View().Content)
			mark := markdownview.FormatMark
			if strings.ContainsAny(frame, "\u2066\u2068\u2069") || !strings.Contains(frame, "a"+mark+"lice") ||
				!strings.Contains(frame, "Tea"+mark+"X"+mark) {
				t.Fatalf("format controls were not rendered as marks at %d columns\n%s", width, frame)
			}
			if width == 40 && !strings.Contains(frame, "…") {
				t.Fatalf("the marked snippet did not clip at %d columns\n%s", width, frame)
			}
		})
	}
}

func TestPinPickerKeepsKeyboardSelectionVisible(t *testing.T) {
	for _, height := range []int{18, 40} {
		t.Run(fmt.Sprint(height), func(t *testing.T) {
			m, requests := pinsView(true, false)
			for i := range 10 {
				m.Update(MembershipMsg{Channel: fmt.Sprintf("#room%d", i), State: "joined"})
			}
			m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
			press(m, 'g', tea.ModCtrl)
			m.View()
			for range len(m.order) {
				press(m, tea.KeyDown, 0)
			}
			if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "›⏳ Your call") {
				t.Fatalf("focused Your call is offscreen at 80×%d\n%s", height, frame)
			}
			press(m, tea.KeyPgDown, 0)
			if frame := ansi.Strip(m.View().Content); !strings.Contains(frame, "›⊡  Pinned") {
				t.Fatalf("focused Pinned is offscreen at 80×%d\n%s", height, frame)
			}
			press(m, tea.KeyEnter, 0)
			if m.overlay == nil || m.overlay.kind != overlayPinned || len(*requests) != 1 {
				t.Fatal("Enter should open the visible Pinned row")
			}
		})
	}
}
