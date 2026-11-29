package panes

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// EachPane visits exactly Panes(), in the same order, through random
// splits, removals, replacements, an empty pane and zoom.
func TestEachPaneVisitsPanesInOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	maxPanes := 0
	for run := 0; run < 300; run++ {
		l := New(&Pane{})
		l.Resize(400, 200)
		for step := 0; step < 40; step++ {
			all := l.Panes()
			if len(all) == 0 {
				var got []*Pane
				l.EachPane(func(q *Pane) { got = append(got, q) })
				if len(got) != 0 {
					t.Fatalf("run %d: an empty layout visits %v", run, got)
				}
				break
			}
			p := all[r.IntN(len(all))]
			switch r.IntN(7) {
			case 0, 1:
				l.SetFocus(p)
				_ = l.Split(r.IntN(2) == 0, &Pane{})
			case 2:
				_ = l.Remove(p)
			case 3:
				l.Replace(p, &Pane{})
			case 4:
				l.SetFocus(p)
				l.ToggleZoom()
			case 5:
				l.SetFocus(p)
			case 6:
				l.SetFocus(p)
				_ = l.SwapFocused(r.IntN(2) == 0)
			}
			l.Resize(400, 200)
			var got []*Pane
			l.EachPane(func(q *Pane) { got = append(got, q) })
			maxPanes = max(maxPanes, len(got))
			if want := l.Panes(); !slices.Equal(got, want) {
				t.Fatalf("run %d step %d: EachPane %v, Panes %v", run, step, got, want)
			}
		}
	}
	t.Logf("up to %d panes in one layout", maxPanes)
}
