package panes

import (
	"math"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// randomLayout splits a random pane, in a random direction, n-1 times, in a
// window large enough for every split.
func randomLayout(t *testing.T, r *rand.Rand, n int) (*Layout, []*Pane) {
	t.Helper()
	ps := []*Pane{live("")}
	l := New(ps[0])
	l.Resize(800, 400)
	for len(ps) < n {
		l.SetFocus(ps[r.Intn(len(ps))])
		p := live("")
		if err := l.Split(r.Intn(2) == 0, p); err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	return l, ps
}

// A window narrower or shorter than its splits squeezes every pane to zero
// cells inside the window. Drawing it never writes past a row (three panes
// side by side at two columns used to panic).
func TestNarrowWindowKeepsPanesInside(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for round := 0; round < 60; round++ {
		l, ps := randomLayout(t, r, 2+r.Intn(5))
		before := rects(ps)
		for w := 1; w <= 24; w++ {
			for h := 1; h <= 12; h++ {
				l.Resize(w, h)
				rows := map[*Pane][]string{}
				for _, p := range ps {
					pr := p.Rect()
					if pr.X < 0 || pr.Y < 0 || pr.W < 0 || pr.H < 0 || pr.X+pr.W > w || pr.Y+pr.H > max(h-1, 0) {
						t.Fatalf("round %d at %dx%d: pane %+v outside the window", round, w, h, pr)
					}
					rows[p] = []string{strings.Repeat("x", w+2), "漢字" + strings.Repeat("y", w)}
				}
				func() {
					defer func() {
						if v := recover(); v != nil {
							t.Fatalf("round %d at %dx%d: Compose panicked: %v", round, w, h, v)
						}
					}()
					if out := Compose(l, rows); len(out) != h {
						t.Fatalf("round %d at %dx%d: %d rows", round, w, h, len(out))
					}
				}()
			}
		}
		// The squeeze is only a layout: back at full size, the panes have
		// the rectangles their split ratios gave before.
		l.Resize(800, 400)
		if after := rects(ps); !slices.Equal(after, before) {
			t.Fatalf("round %d: back at 800x400 the panes are %+v, were %+v", round, after, before)
		}
	}
}

func rects(ps []*Pane) []Rect {
	out := make([]Rect, len(ps))
	for i, p := range ps {
		out[i] = p.Rect()
	}
	return out
}

// Wherever every split has room for its border and a cell on each side,
// the clamp changes nothing: the rectangles are the unclamped formula's.
func TestRoomyLayoutUnchangedByTheClamp(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	for round := 0; round < 200; round++ {
		l, _ := randomLayout(t, r, 2+r.Intn(6))
		w, h := 30+r.Intn(300), 12+r.Intn(150)
		l.Resize(w, h)
		var walk func(*node, Rect) bool
		walk = func(n *node, rc Rect) bool {
			if n.rect != rc {
				t.Fatalf("round %d at %dx%d: rect %+v, unclamped %+v", round, w, h, n.rect, rc)
			}
			if n.pane != nil {
				return true
			}
			if n.vertical {
				free := rc.W - 1
				if free < 2 {
					return false
				}
				aw := min(max(int(math.Round(n.ratio*float64(free))), 1), max(free-1, 1))
				return walk(n.a, Rect{rc.X, rc.Y, aw, rc.H}) && walk(n.b, Rect{rc.X + aw + 1, rc.Y, free - aw, rc.H})
			}
			free := rc.H - 1
			if free < 2 {
				return false
			}
			ah := min(max(int(math.Round(n.ratio*float64(free))), 1), max(free-1, 1))
			return walk(n.a, Rect{rc.X, rc.Y, rc.W, ah}) && walk(n.b, Rect{rc.X, rc.Y + ah + 1, rc.W, free - ah})
		}
		_ = walk(l.root, Rect{0, 0, w, h - 1})
	}
}

// Chains of 2 to 6 panes side by side and stacked (each split of the newest
// pane), every width or height from 1 cell up: each nested split used to
// push the next pane two cells further out (5 side by side panicked up to
// 14 columns).
func TestNarrowWindowChainsStayInside(t *testing.T) {
	for _, vertical := range []bool{true, false} {
		for n := 2; n <= 6; n++ {
			ps := []*Pane{live("")}
			l := New(ps[0])
			l.Resize(800, 400)
			for len(ps) < n {
				p := live("")
				if err := l.Split(vertical, p); err != nil {
					t.Fatal(err)
				}
				ps = append(ps, p)
			}
			before := rects(ps)
			for size := 1; size <= 40; size++ {
				w, h := size, 30
				if !vertical {
					w, h = 60, size
				}
				l.Resize(w, h)
				rows := map[*Pane][]string{}
				for _, p := range ps {
					pr := p.Rect()
					if pr.X < 0 || pr.Y < 0 || pr.W < 0 || pr.H < 0 || pr.X+pr.W > w || pr.Y+pr.H > max(h-1, 0) {
						t.Fatalf("vertical=%v n=%d at %dx%d: pane %+v outside the window", vertical, n, w, h, pr)
					}
					rows[p] = []string{strings.Repeat("x", w+2)}
				}
				func() {
					defer func() {
						if v := recover(); v != nil {
							t.Fatalf("vertical=%v n=%d at %dx%d: Compose panicked: %v", vertical, n, w, h, v)
						}
					}()
					_ = Compose(l, rows)
				}()
			}
			l.Resize(800, 400)
			if after := rects(ps); !slices.Equal(after, before) {
				t.Fatalf("vertical=%v n=%d: back at 800x400 the panes are %+v, were %+v", vertical, n, after, before)
			}
		}
	}
}
