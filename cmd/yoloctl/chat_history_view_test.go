package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

func TestChatViewFencesHistoryOnTheCurrentLink(t *testing.T) {
	link, old := &chatLink{id: 2}, &chatLink{id: 1}
	session := chatSession{link: link}
	for _, kind := range []string{"history-latest-start", "history-latest", "history-window"} {
		event := chatstream.Event{Kind: kind, Channel: "#space", ID: "request"}
		if got := session.viewEvent(old, event); got != nil {
			t.Fatalf("%s escaped an ended link: %T", kind, got)
		}
		switch result := session.viewEvent(link, event).(type) {
		case chatui.LatestHistoryMsg:
			if kind == "history-window" || result.ID != event.ID || result.Started != (kind == "history-latest-start") {
				t.Fatalf("incorrect latest result: %+v", result)
			}
		case chatui.WindowPageMsg:
			if kind != "history-window" || result.ID != event.ID {
				t.Fatalf("incorrect window result: %+v", result)
			}
		default:
			t.Fatalf("current %s was lost: %T", kind, result)
		}
	}
}
