package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/panes"
)

// Three panes side by side (split right twice), the window narrowed to one
// and two columns and back: every draw succeeds (two columns used to panic).
func TestNarrowWindowWithThreeColumnsDraws(t *testing.T) {
	m := newTestModel(t, 120, 30)
	m.tabs.Add(testTab(paneSession(t, m.viewRows(), m.width, "sh", "-c", "echo a; sleep 30"), "a", false))
	m.layoutTab(m.tabs.Current())
	for _, name := range []string{"b", "c"} {
		p := &panes.Pane{Session: paneSession(t, m.viewRows(), 30, "sh", "-c", "echo "+name+"; sleep 30"), Command: name}
		if err := m.tabs.Current().Layout.Split(true, p); err != nil {
			t.Fatal(err)
		}
		m.layoutTab(m.tabs.Current())
	}
	m.focusPalette = false
	_ = m.View()
	for _, w := range []int{2, 1, 120} {
		_, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		_ = m.View()
	}
	if len(m.tabs.Current().Layout.Panes()) != 3 {
		t.Fatal("a pane was lost")
	}
}
