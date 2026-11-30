package chatui

import (
	"testing"
	"unsafe"
)

// A body laid out for a new width is kept: the next build at that width
// returns the same rows, which is what lets the assembled rows be reused
// after a resize.
func TestBodyKeepsItsLayoutAfterAResize(t *testing.T) {
	m := rowCacheModel(t)
	arrive(m, "a1", "msol", "sol5", "plain words about the build")
	m.View()
	msg := &m.messages[len(m.messages)-1]
	for _, width := range []int{60, 80} {
		first := m.body(msg, width).rows
		second := m.body(msg, width).rows
		if len(first) == 0 || unsafe.SliceData(first) != unsafe.SliceData(second) {
			t.Fatalf("width %d: the layout was built again", width)
		}
	}
}
