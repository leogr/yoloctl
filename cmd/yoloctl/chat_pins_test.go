package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

func TestChatPinResultsAndRequestsStayOnTheirLink(t *testing.T) {
	old := &chatLink{id: 1, ctx: t.Context(), actions: make(chan chatstream.Action, 1)}
	current := &chatLink{id: 2, ctx: t.Context(), actions: make(chan chatstream.Action, 1)}
	s := &chatSession{link: old}
	action := chatstream.Action{ID: "pin-action", Kind: chatstream.PinsAdd, Channel: "#space", Pins: &chatstream.PinQuery{MsgID: "message"}}
	delayed := s.pinControl(chatui.PinRequest{Link: old.id, Action: action})
	s.link = current
	got, ok := delayed().(chatui.PinResultMsg)
	if !ok || got.Link != old.id || got.Event.State != "refused" || got.Event.ID != action.ID {
		t.Fatalf("stale pin request was not refused: %+v", got)
	}
	if len(old.actions) != 0 || len(current.actions) != 0 {
		t.Fatal("late mutation entered the stream")
	}
	capability := chatstream.Event{Kind: "connection", Connected: true, ChannelPins: true}
	reply := chatstream.Event{Kind: "pins", ID: action.ID, Pins: &chatstream.PinEvent{Kind: "ack"}}
	if s.viewEvent(old, capability) != nil || s.viewEvent(old, reply) != nil {
		t.Fatal("old connection supplied pin capability or authority")
	}
	if conn, ok := s.viewEvent(current, capability).(chatui.ConnectionMsg); !ok || !conn.ChannelPins || conn.PinLink != current.id {
		t.Fatalf("live capability lost link: %+v", conn)
	}
	if msg := s.pinControl(chatui.PinRequest{Link: current.id, Action: action})(); msg != nil {
		t.Fatalf("current link returned %v", msg)
	}
	select {
	case request := <-current.actions:
		if request.ID != action.ID || request.Channel != action.Channel || request.Pins.MsgID != action.Pins.MsgID {
			t.Fatalf("queued request: %+v", request)
		}
	default:
		t.Fatal("current action did not reach its stream")
	}
	if result, ok := s.viewEvent(current, reply).(chatui.PinResultMsg); !ok || result.Link != current.id || result.Event.ID != action.ID {
		t.Fatalf("live reply lost correlation: %+v", result)
	}
}
