package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// From archyAstra's review of 36161838: a picture request still out for an
// older message must not delay recording the newest image message's chips
// in view when it arrives; the pane growing or shrinking before that reply
// changes nothing.
func TestReviewPendingPreviewKeepsNewMessagesArrivalFrame(t *testing.T) {
	for _, tt := range []struct {
		name     string
		from, to int
		before   string
		after    string
		want     []string
	}{
		{"growing pane leaves initially hidden image manual", 16, 60, "3 2 1", "3 2 1 0",
			[]string{"earlier.png", "p4.png", "p3.png", "p2.png"}},
		{"shrinking pane keeps initially visible images", 60, 16, "3 2 1 0", "3 2 1",
			[]string{"earlier.png", "p4.png", "p3.png", "p2.png", "p1.png"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, h := autoModel(t, 5)
			m.Update(tea.WindowSizeMsg{Width: 100, Height: tt.from})
			m.View()
			a := imageMsg("bbeb4b77-cfbd-4b90-aec6-538014c41077", "earlier.png", strings.Repeat("a", 64))
			m.Update(IncomingMsg{Message: a})
			wantAsked(t, h, "earlier.png")

			// Use the four-picture message from TestATallPictureKeepsTheOthersInTheBatch.
			b := manyImages("b4eb4b77-cfbd-4b90-aec6-538014c4108d", 4, 0)
			gap := strings.Repeat("a line between the pictures\n", 20)
			cut := strings.Index(b.Text, "picture 2: ")
			b.Text = b.Text[:cut] + gap + b.Text[cut:]
			for i := 1; i < len(b.Attachments); i++ {
				b.Attachments[i].At += len(gap)
			}
			m.Update(IncomingMsg{Message: b})
			m.View()
			if got := strings.Join(m.newestImageChipsInView(), " "); got != tt.before {
				t.Fatalf("B's chips at arrival: got %q, want %q", got, tt.before)
			}
			m.Update(tea.WindowSizeMsg{Width: 100, Height: tt.to})
			m.View()
			if got := strings.Join(m.newestImageChipsInView(), " "); got != tt.after {
				t.Fatalf("B's chips at A's reply: got %q, want %q", got, tt.after)
			}
			wantAsked(t, h, "earlier.png")
			for i := 0; i < len(h.requests) && i < 7; i++ {
				ready(m, h.requests[i], fmt.Sprint("ready", i))
			}
			wantAsked(t, h, tt.want...)
		})
	}
}
