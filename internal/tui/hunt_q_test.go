package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A second attachment can leave the first window showing blank padding below
// the shared smaller grid. A double click in that padding must not select a
// word in a different, visible row of the child's screen.
func TestHuntQSelectionInBlankSharedGridPadding(t *testing.T) {
	m := newTestModel(t, 80, 20)
	m.focusPalette = false
	sock, agent := startManagedHolder(t)
	largeRows, largeCols := m.viewRows(), m.width
	large := managedView(t, sock, largeRows, largeCols)
	m.tabs.Add(testTab(large, "yoloctl box attach coder", false))
	m.laidOut(m.tabs.Current()) // the first managed view sends its own initial size
	waitFor(t, func() bool {
		return agent.lastSize() == [2]int{largeCols, largeRows} && large.Frame().Rows == largeRows
	})
	// The second viewer must be the last one to send its size. Avoid a
	// race with the first viewer's initial handshake.
	small := managedView(t, sock, 3, 15)
	waitFor(t, func() bool {
		return agent.lastSize() == [2]int{15, 3} && large.Frame().Rows == 3 && small.Frame().Rows == 3
	})
	agent.emit(t, "\x1b[3;1Hbottomword")
	waitFor(t, func() bool { return strings.Contains(large.GridText(), "bottomword") })
	p := m.tabs.Focused()
	r := p.Rect()
	if r.H <= 8 {
		t.Fatalf("fixture has no blank padding: %+v", r)
	}
	x, y := r.X+3, m.tabTop()+r.Y+8
	for range 2 {
		_, _ = m.Update(click(x, y))
		_, _ = m.Update(releaseAt(x, y))
	}
	got, err := large.SelectedText()
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("double click on blank padding selected %q from the shared grid", got)
	}
	large.ClearSelection()
	_, _ = m.Update(click(r.X, y))
	_, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: r.X + 10, Y: y})
	_, _ = m.Update(releaseAt(r.X+10, y))
	got, err = large.SelectedText()
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("drag on blank padding selected %q from the shared grid", got)
	}
	large.ClearSelection()
	actualY := m.tabTop() + r.Y + 2
	_, _ = m.Update(click(r.X, actualY))
	_, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: r.X + 10, Y: actualY})
	_, _ = m.Update(releaseAt(r.X+10, actualY))
	got, err = large.SelectedText()
	if err != nil || got != "bottomword" {
		t.Fatalf("drag on the actual displayed row: %q, %v", got, err)
	}

	large.ClearSelection()
	agent.emit(t, "\x1b[3;1H\x1b[2K          right")
	waitFor(t, func() bool { return strings.Contains(large.GridText(), "right") })
	// The last real cell is a word, and the large viewer shows blank columns
	// to the right of that cell. A press there must not select the word.
	blankX := r.X + 20
	for range 2 {
		_, _ = m.Update(click(blankX, actualY))
		_, _ = m.Update(releaseAt(blankX, actualY))
	}
	got, err = large.SelectedText()
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Errorf("double click in right padding selected %q", got)
	}
	large.ClearSelection()
	// A real press owns its gesture even when the pointer leaves the grid.
	_, _ = m.Update(click(r.X+10, actualY))
	_, _ = m.Update(tea.MouseMotionMsg{Button: tea.MouseLeft, X: blankX, Y: y})
	_, _ = m.Update(releaseAt(blankX, y))
	got, err = large.SelectedText()
	if err != nil || got != "right" {
		t.Fatalf("drag from text into padding: %q, %v", got, err)
	}
	if _, owned := m.mouseOwners[tea.MouseLeft]; owned || m.selectionPointer != nil {
		t.Fatal("the real-to-padding drag did not release its owner")
	}
}
