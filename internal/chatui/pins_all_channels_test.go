package chatui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
)

func allPinsView(channels ...string) (*Model, *[]PinRequest) {
	m, requests := pinsView(true, false)
	m.Update(ConnectionMsg{Connected: true, ChannelPins: true, ChannelPinReads: true, PinLink: 1})
	catalog := CatalogMsg{Default: "#space", Channels: []ChannelInfo{{Name: "#space"}}}
	for _, name := range channels {
		catalog.Channels = append(catalog.Channels, ChannelInfo{Name: name})
	}
	m.Update(catalog)
	m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	m.openPinned()
	m.Update(tea.KeyPressMsg(tea.Key{}))
	return m, requests
}

func pinsPage(items ...chatstream.PinItem) chatstream.PinEvent {
	return chatstream.PinEvent{Kind: "list", Revision: 1, Items: items}
}

func pinFailure(m *Model, request PinRequest, code string) {
	a := request.Action
	m.Update(PinResultMsg{Link: request.Link, Event: chatstream.Event{
		ID: a.ID, Channel: a.Channel, Action: a.Kind, Code: code, Err: errors.New("page unavailable"),
		Pins: &chatstream.PinEvent{Kind: "error"},
	}})
}

func TestAllChannelPinsProgressPriorityAndRefusal(t *testing.T) {
	m, requests := allPinsView("#design", "#later", "#private")
	if len(*requests) != 1 || (*requests)[0].Action.Channel != "#space" || (*requests)[0].Action.Kind != chatstream.PinsRead {
		t.Fatalf("first request: %+v", *requests)
	}
	first := pinsPage(chatstream.PinItem{MsgID: firstPin, Sender: "qa", Snippet: "Current decision"})
	first.Next = "space-more"
	pinReply(m, (*requests)[0], first)
	if len(*requests) != 2 || (*requests)[1].Action.Channel != "#design" {
		t.Fatalf("second request: %+v", *requests)
	}
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "#space · current channel") || !strings.Contains(frame, "│") ||
		!strings.Contains(frame, "Current decision") || !strings.Contains(frame, "Loading pins…") {
		t.Fatalf("missing current highlight or progressive render:\n%s", frame)
	}
	m.activatePinned(1)
	m.Update(tea.KeyPressMsg(tea.Key{}))
	if len(*requests) != 2 {
		t.Fatal("sent a second request before the pending group settled")
	}
	design := pinsPage(chatstream.PinItem{MsgID: secondPin, Sender: "qa", Snippet: "Unvisited design"})
	design.Next = "design-more"
	pinReply(m, (*requests)[1], design)
	if len(*requests) != 3 || (*requests)[2].Action.Channel != "#space" || (*requests)[2].Action.Pins.Cursor != "space-more" {
		t.Fatalf("continuation did not precede first pages: %+v", *requests)
	}
	pinReply(m, (*requests)[2], pinsPage(chatstream.PinItem{MsgID: "older", Sender: "qa", Snippet: "Earlier decision"}))
	pinFailure(m, (*requests)[3], chatstream.PinAccessDenied)
	pinFailure(m, (*requests)[4], "")
	frame = ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "Unvisited design") || !strings.Contains(frame, "Retry pins in #private") ||
		strings.Contains(frame, "No pinned messages") || m.views["#design"].membership == "joined" {
		t.Fatalf("wrong partial or retry view:\n%s", frame)
	}
	if _, ok := m.pinListCount(); ok {
		t.Fatal("reported an exact total with unresolved pages")
	}
	m.activatePinned(4)
	m.Update(tea.KeyPressMsg(tea.Key{}))
	if got := (*requests)[5].Action; got.Channel != "#private" || got.Pins.Cursor != "*" {
		t.Fatalf("retry targeted the wrong page: %+v", got)
	}
	pinReply(m, (*requests)[5], pinsPage())
	m.activatePinned(3)
	m.Update(tea.KeyPressMsg(tea.Key{}))
	if got := (*requests)[6].Action; got.Channel != "#design" || got.Pins.Cursor != "design-more" {
		t.Fatalf("requested the wrong group's continuation: %+v", got)
	}
	pinFailure(m, (*requests)[6], chatstream.PinAccessDenied)
	if frame = ansi.Strip(m.View().Content); strings.Contains(frame, "Unvisited design") || strings.Contains(frame, "More pins in #design") {
		t.Fatalf("read denial retained earlier pin data:\n%s", frame)
	}
	if n, ok := m.pinListCount(); !ok || n != 2 {
		t.Fatalf("total after the confirmed denials = %d, %t", n, ok)
	}
	m.closeOverlay()
	if _, ok := m.pinListCount(); ok {
		t.Fatal("kept an all-channel count after close")
	}
}

func TestAllChannelPinsExplicitVisitWaitsForExactTarget(t *testing.T) {
	for _, outcome := range []string{"opens", "expired", "blocked", "cancelled", "superseded", "kicked"} {
		t.Run(outcome, func(t *testing.T) {
			m, requests := allPinsView("#design")
			var joins []Action
			var lookups, windows []HistoryRequest
			m.opts.Control = func(a Action) tea.Cmd { joins = append(joins, a); return nil }
			m.opts.LookupReference = func(r HistoryRequest) tea.Cmd { lookups = append(lookups, r); return nil }
			m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { windows = append(windows, r); return nil }
			pinReply(m, (*requests)[0], pinsPage())
			pinReply(m, (*requests)[1], pinsPage(chatstream.PinItem{MsgID: firstPin, Sender: "qa", Snippet: "Design pin"}))
			if len(joins) != 0 {
				t.Fatal("opening Pinned joined a channel")
			}
			m.activatePinned(0)
			if len(joins) != 1 || joins[0].Kind != "join" || joins[0].Channel != "#design" || len(lookups) != 0 {
				t.Fatalf("activation did not first request a deliberate join: %v, %v", joins, lookups)
			}
			join := joins[0]
			if outcome == "blocked" {
				m.Update(ControlMsg{ID: join.ID, Kind: "join", Channel: "#design", State: "refused"})
				if m.reference != nil || m.name != "#space" {
					t.Fatal("join denial left an active target or moved the view")
				}
				return
			}
			switch outcome {
			case "cancelled":
				m.clearReference()
			case "superseded":
				m.openPinned()
			}
			m.Update(MembershipMsg{Channel: "#design", State: "joined", ID: join.ID})
			m.Update(ControlMsg{ID: join.ID, Kind: "join", Channel: "#design", State: "confirmed"})
			if m.name != "#space" {
				t.Fatal("JOIN switched the view before the pin target was ready")
			}
			if outcome == "cancelled" || outcome == "superseded" {
				if len(lookups) != 0 || m.views["#design"].membership != "joined" {
					t.Fatal("cancellation lost the ordinary join effect or opened a target")
				}
				if outcome == "superseded" && (m.pins.list == nil || m.overlay == nil) {
					t.Fatal("superseding the jump cleared the new Pinned overlay")
				}
				return
			}
			if len(lookups) != 1 || lookups[0].Channel != "#design" || lookups[0].Lookup != firstPin {
				t.Fatalf("wrong channel lookup: %+v", lookups)
			}
			lookup := ReferenceLookupMsg{ID: lookups[0].ID, Channel: "#design"}
			if outcome != "expired" {
				lookup.Message = Message{ID: firstPin, Channel: "#design", Nick: "qa", Text: "Design pin", Delivery: Confirmed}
			}
			m.Update(lookup)
			if outcome == "expired" {
				if len(windows) != 0 || m.name != "#space" || m.overlay == nil ||
					(*requests)[2].Action.Channel != "#design" || (*requests)[2].Action.Pins.Cursor != "*" {
					t.Fatalf("expired target did not refresh its group: %+v", *requests)
				}
				return
			}
			if len(windows) != 1 || windows[0].Channel != "#design" || windows[0].Around != firstPin {
				t.Fatalf("wrong around-target page: %+v", windows)
			}
			if outcome == "kicked" {
				m.Update(MembershipMsg{Channel: "#design", State: "kicked"})
			}
			m.Update(WindowPageMsg{ID: windows[0].ID, Channel: "#design", Messages: []Message{lookup.Message}})
			if outcome == "kicked" {
				if m.name != "#space" || m.reference != nil {
					t.Fatal("late target opened a kicked channel")
				}
				return
			}
			if m.name != "#design" || m.selectedMessage() == nil || m.selectedMessage().ID != firstPin {
				t.Fatal("exact pin did not open")
			}
			m.escape()
			if m.name != "#space" {
				t.Fatal("Esc did not return to the origin")
			}
		})
	}
}

func TestAllChannelPinsReadsEachCatalogEntryOnceAndStopsAtClose(t *testing.T) {
	var channels []string
	for i := 1; i < maxChannels; i++ {
		channels = append(channels, fmt.Sprintf("#room%02d", i))
	}
	m, requests := allPinsView(channels...)
	order := append([]string{"#space"}, channels...)
	for i, name := range order {
		if len(*requests) != i+1 {
			t.Fatalf("sent %d exchanges for %d completed sources", len(*requests), i)
		}
		r := (*requests)[i]
		if r.Action.Channel != name || r.Action.Pins.Cursor != "*" || r.Action.Pins.Limit != pinnedPageSize {
			t.Fatalf("page %d: %+v", i, r.Action)
		}
		pinReply(m, r, pinsPage())
	}
	if len(*requests) != len(order) {
		t.Fatalf("unrequested continuation after reading all channels: %+v", *requests)
	}
	m.closeOverlay()
	m.openPinned()
	m.Update(tea.KeyPressMsg(tea.Key{}))
	r := (*requests)[len(order)]
	m.closeOverlay()
	pinReply(m, r, pinsPage())
	if len(*requests) != len(order)+1 || m.pins.list != nil {
		t.Fatal("a response after closing resumed the scan")
	}
}

func TestAllChannelPinsKeepsSelectionAcrossGroupRefreshAndFencesReplies(t *testing.T) {
	m, requests := allPinsView("#design")
	pinReply(m, (*requests)[0], pinsPage(chatstream.PinItem{MsgID: firstPin, Snippet: "Current"}))
	pinReply(m, (*requests)[1], pinsPage(chatstream.PinItem{MsgID: secondPin, Snippet: "Design"}))
	m.overlay.index = 1
	selected := m.pinRowID(1)
	pinUpdate(m, chatstream.PinEvent{Kind: "invalidate", Revision: 2})
	if m.pinRowID(m.overlay.index) != selected {
		t.Fatal("invalidation lost the selection in another group")
	}
	refreshed := pinsPage(chatstream.PinItem{MsgID: "fresh-current", Snippet: "Fresh current"}, chatstream.PinItem{MsgID: firstPin, Snippet: "Current"})
	refreshed.Revision = 2
	pinReply(m, (*requests)[2], refreshed)
	if m.overlay.index != 2 || m.pinRowID(m.overlay.index) != selected {
		t.Fatal("inserting earlier rows moved the selection off its channel and message")
	}
	m.closeOverlay()
	m.openPinned()
	m.Update(tea.KeyPressMsg(tea.Key{}))
	prior := (*requests)[3]
	m.closeOverlay()
	m.openPinned()
	m.Update(tea.KeyPressMsg(tea.Key{}))
	pinReply(m, prior, pinsPage(chatstream.PinItem{MsgID: "stale", Snippet: "Stale page"}))
	if len(*requests) != 5 || strings.Contains(ansi.Strip(m.View().Content), "Stale page") {
		t.Fatal("closing and reopening the overlay accepted its predecessor's reply")
	}
	m.Update(ConnectionMsg{Connected: true, ChannelPins: true, ChannelPinReads: true, PinLink: 2})
	pinReply(m, (*requests)[4], pinsPage(chatstream.PinItem{MsgID: "late", Snippet: "Late page"}))
	if m.pins.list != nil || m.overlay != nil {
		t.Fatal("a replaced link restored an old pin list")
	}
}

func TestAllChannelPinsRetriesDeniedGroupAfterConfirmedJoin(t *testing.T) {
	m, requests := allPinsView("#design", "#other")
	pinReply(m, (*requests)[0], pinsPage())
	design := pinsPage(chatstream.PinItem{MsgID: firstPin, Snippet: "Former design pin"})
	design.Next = "design-more"
	pinReply(m, (*requests)[1], design)
	pinReply(m, (*requests)[2], pinsPage())

	m.activatePinned(1)
	m.Update(tea.KeyPressMsg(tea.Key{}))
	if len(*requests) != 4 {
		t.Fatalf("expected one continuation request, got %d requests", len(*requests))
	}
	continuation := (*requests)[3]
	if a := continuation.Action; a.Channel != "#design" || a.Pins.Cursor != "design-more" {
		t.Fatalf("wrong continuation: %+v", a)
	}
	pinFailure(m, continuation, chatstream.PinAccessDenied)

	m.Update(MembershipMsg{Channel: "#other", State: "joined"})
	if len(*requests) != 4 {
		t.Fatalf("unrelated join retried a denied channel: %+v", *requests)
	}
	m.Update(MembershipMsg{Channel: "#design", State: "joined"})
	if len(*requests) != 5 {
		t.Fatalf("confirmed join should queue one fresh read, got %d requests", len(*requests))
	}
	refresh := (*requests)[4]
	if a := refresh.Action; a.Kind != chatstream.PinsRead || a.Channel != "#design" || a.Pins.Cursor != "*" {
		t.Fatalf("wrong read after confirmed join: %+v", a)
	}
	pinReply(m, continuation, design)
	if g := m.pins.list.group("#design"); len(g.items) != 0 || g.next != "" {
		t.Fatalf("read restored prior pin data before authorization: %+v", g)
	}
	if _, ok := m.pinListCount(); ok {
		t.Fatal("reported an exact total before the fresh page arrived")
	}

	pinReply(m, refresh, pinsPage(chatstream.PinItem{MsgID: secondPin, Snippet: "Current design pin"}))
	g := m.pins.list.group("#design")
	if len(g.items) != 1 || g.items[0].MsgID != secondPin {
		t.Fatalf("first page after rejoin did not replace the denied group: %+v", g)
	}
	if n, ok := m.pinListCount(); !ok || n != 1 {
		t.Fatalf("total after the authorized page = %d, %t", n, ok)
	}
}
