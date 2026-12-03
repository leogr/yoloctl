package chatui

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestChatConnectionLossRendersOneTimedLine(t *testing.T) {
	m := New(Options{Channel: "#space"})
	m.rosterOpen = false
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	m.Update(ConnectionMsg{Err: errors.New("initial connection failed")})
	if frame := view(m); strings.Contains(frame, "← Chat disconnected") {
		t.Fatalf("initial connection failure rendered a departure:\n%s", frame)
	}

	m.Update(ConnectionMsg{Connected: true})
	m.Update(MembershipMsg{Channel: "#build", State: "joined"})
	m.Update(ConnectionMsg{Err: errors.New("connection closed")})
	m.Update(ConnectionMsg{Err: errors.New("reopen failed")})

	line := regexp.MustCompile(`(?m)^ *← Chat disconnected  [0-9]{2}:[0-9]{2} *$`)
	for _, channel := range []string{"#space", "#build"} {
		m.switchTo(channel)
		if frame := view(m); len(line.FindAllString(frame, -1)) != 1 {
			t.Errorf("%s: expected one timed disconnect line:\n%s", channel, frame)
		}
	}
}
