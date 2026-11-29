package tabs

import (
	"testing"

	"github.com/leogr/yoloctl/internal/tui/panes"
)

// Closing the active tab's last pane shows the tab that takes its place:
// its unseen-output dot clears, its notice mark and its focused pane's mark
// stay until an explicit visit. Closing an inactive tab clears nothing.
func TestClosingTheActiveTabClearsOnlyTheShownTabsDot(t *testing.T) {
	for _, c := range []struct {
		name               string
		active, close, now int
		cleared            bool
	}{
		{"middle", 1, 1, 1, true},
		{"last", 2, 2, 1, true},
		{"first", 0, 0, 0, true},
		{"inactive before", 2, 0, 1, false},
		{"inactive after", 0, 2, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var m Model
			for range 3 {
				p := &panes.Pane{Mark: true} // an empty pane: closing it starts and kills nothing
				m.Tabs = append(m.Tabs, &Tab{Layout: panes.New(p), Badge: true, NoticeAttention: true})
			}
			m.Active = c.active
			closing := m.Tabs[c.close]
			if !m.ClosePane(closing, closing.Focused()) {
				t.Fatal("the tab was not removed")
			}
			if m.Active != c.now {
				t.Fatalf("active %d, want %d", m.Active, c.now)
			}
			shown := m.Tabs[m.Active]
			if shown.Badge == c.cleared {
				t.Fatalf("dot %v, want cleared=%v", shown.Badge, c.cleared)
			}
			if !shown.NoticeAttention || !shown.Focused().Mark {
				t.Fatal("the notice mark or the pane mark was acknowledged without a visit")
			}
		})
	}
}
