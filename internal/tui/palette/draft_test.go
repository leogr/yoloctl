package palette

import "testing"

// Browsing history keeps the line typed before it, as a shell does: past
// the newest submitted line it comes back (it used to be emptied).
func TestHistoryGivesBackTheTypedLine(t *testing.T) {
	var m Model
	for _, line := range []string{"box list", "space status"} {
		m.Insert(line)
		m.Submit()
	}
	m.Insert("box exec api -- ls")
	steps := []struct {
		move func()
		want string
	}{
		{m.HistPrev, "space status"},
		{m.HistPrev, "box list"},
		{m.HistNext, "space status"},
		{m.HistNext, "box exec api -- ls"},
		{m.HistNext, "box exec api -- ls"},
	}
	for i, s := range steps {
		s.move()
		if got, cursor := m.Line(); got != s.want || cursor != len([]rune(s.want)) {
			t.Fatalf("step %d: %q (cursor %d), want %q at its end", i, got, cursor, s.want)
		}
	}
	// A recalled line edited and browsed away from becomes the new draft.
	m.HistPrev()
	m.Insert(" -n")
	m.HistPrev()
	m.HistNext()
	if got, _ := m.Line(); got != "space status -n" {
		t.Fatalf("edited recall came back as %q", got)
	}
}
