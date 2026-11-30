package tabs

import (
	"testing"

	"github.com/leogr/yoloctl/internal/tui/panes"
)

func TestClosingTheActiveTabSelectsItsNeighbour(t *testing.T) {
	for _, c := range []struct {
		name               string
		active, close, now int
		shown              int
		cleared            bool
	}{
		{"middle", 1, 1, 1, 2, true},
		{"last", 2, 2, 1, 1, true},
		{"first", 0, 0, 0, 1, true},
		{"inactive before", 2, 0, 1, 2, false},
		{"inactive after", 0, 2, 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var m Model
			for range 3 {
				p := &panes.Pane{Mark: true} // an empty pane: closing it starts and kills nothing
				m.Tabs = append(m.Tabs, &Tab{Layout: panes.New(p), Badge: true, NoticeAttention: true})
			}
			m.Active = c.active
			want := m.Tabs[c.shown]
			closing := m.Tabs[c.close]
			if !m.ClosePane(closing, closing.Focused()) {
				t.Fatal("the tab was not removed")
			}
			if m.Active != c.now {
				t.Fatalf("active %d, want %d", m.Active, c.now)
			}
			shown := m.Tabs[m.Active]
			if shown != want {
				t.Fatalf("tab %d from the original strip should be shown", c.shown)
			}
			if shown.Badge == c.cleared || shown.NoticeAttention == c.cleared || shown.Focused().Mark == c.cleared {
				t.Fatalf("dot %v, notice %v, pane mark %v, want cleared=%v", shown.Badge, shown.NoticeAttention, shown.Focused().Mark, c.cleared)
			}
		})
	}
}
