package panes

import "testing"

// A layout's shape builds the same tree back: splits, directions, ratios,
// leaves in order and the focus.
func TestShapeRoundTrip(t *testing.T) {
	a, b, c := &Pane{Command: "a"}, &Pane{Command: "b"}, &Pane{Command: "c"}
	l := New(a)
	l.Resize(120, 40)
	if err := l.Split(true, b); err != nil {
		t.Fatal(err)
	}
	if err := l.Split(false, c); err != nil {
		t.Fatal(err)
	}
	s := l.Shape()
	s.Ratio = 0.6
	back, ok := FromShape(s, b)
	if !ok {
		t.Fatal("shape refused")
	}
	got := back.Shape()
	if !got.Vertical || got.Ratio != 0.6 || got.A.Pane != a || got.B.Vertical || got.B.A.Pane != b || got.B.B.Pane != c || back.Focus() != b {
		t.Fatalf("round trip: %+v", got)
	}
	if _, ok := FromShape(&Shape{Vertical: true, A: &Shape{Pane: a}}, nil); ok {
		t.Fatal("a split with one half is refused")
	}
	if l2, ok := FromShape(&Shape{A: &Shape{Pane: a}, B: &Shape{Pane: b}, Ratio: 7}, nil); !ok || l2.Shape().Ratio != 0.5 || l2.Focus() != a {
		t.Fatal("a bad ratio is an even split; focus defaults to the first leaf")
	}
}
