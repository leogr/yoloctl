package tui

import (
	"strings"
	"testing"
)

// The palette cursor follows the visible cells, even when the editor uses
// rune indices. Exercise edits in the middle as well as typing at the end.
func TestBughuntF4PaletteCursorFollowsWideText(t *testing.T) {
	for _, tc := range []struct {
		text  string
		left  int
		cells int
	}{
		{"ab", 0, 2},
		{"日本", 0, 4},
		{"e\u0301", 0, 1},
		{"日本x", 1, 4},
		{"e\u0301x", 1, 1},
	} {
		m := newTestModel(t, 80, 24)
		m.focusPalette = true
		m.pal.Insert(tc.text)
		for range tc.left {
			m.pal.Left()
		}
		if got, want := m.View().Cursor.X, len([]rune(brandPrefix()))+tc.cells; got != want {
			t.Errorf("%q, left %d: cursor in column %d, want %d", tc.text, tc.left, got, want)
		}
	}
}

func TestPaletteCursorFollowsWindowedText(t *testing.T) {
	m := newTestModel(t, 80, 24)
	m.focusPalette = true
	// The left overflow marker replaces a wide rune. The combining mark
	// at the caret's left still occupies zero additional cells.
	region := m.paletteRegion()
	m.pal.Insert("xx日e\u0301" + strings.Repeat("a", region-4))
	if got, want := m.View().Cursor.X, len([]rune(brandPrefix()))+region-2; got != want {
		t.Errorf("windowed cursor in column %d, want %d", got, want)
	}
}
