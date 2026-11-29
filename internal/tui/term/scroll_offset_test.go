package term

import (
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
)

// ScrollOffset answers Frame().Offset without capturing the rows. Random
// output, scrolling, resizes, resets and synchronized holds compare the two
// after every step, with and without the console's trimmed frame.
func TestScrollOffsetMatchesFrame(t *testing.T) {
	for _, trim := range []bool{false, true} {
		for seed := int64(1); seed <= 40; seed++ {
			t.Run(fmt.Sprintf("trim=%v/seed=%d", trim, seed), func(t *testing.T) {
				r := rand.New(rand.NewSource(seed))
				e := newTestEmulator(t, 6, 20, io.Discard, 30)
				e.trimFrame = trim
				pinned := 0
				for step := 0; step < 150; step++ {
					var op string
					switch k := r.Intn(10); {
					case k < 4:
						n := r.Intn(8)
						op = fmt.Sprintf("write %d lines", n)
						var b strings.Builder
						for i := 0; i < n; i++ {
							fmt.Fprintf(&b, "%d.%d\r\n", step, i)
						}
						feed(t, e, b.String())
					case k < 7:
						d := r.Intn(15) - 5
						op = fmt.Sprintf("scroll %d", d)
						e.Scroll(d)
					case k == 7:
						op = "bottom"
						e.ScrollToBottom()
					case k == 8:
						rows, cols := 2+r.Intn(8), 5+r.Intn(30)
						op = fmt.Sprintf("resize %dx%d", rows, cols)
						e.Resize(rows, cols)
					default:
						switch r.Intn(4) {
						case 0:
							op = "clear"
							e.Clear()
						case 1:
							op = "clear keep history"
							e.ClearKeepHistory()
						case 2:
							op = "hold"
							feed(t, e, "\x1b[?2026h")
						default:
							op = "end hold"
							feed(t, e, "\x1b[?2026l")
						}
					}
					got := e.ScrollOffset()
					if want := e.Frame().Offset; got != want {
						t.Fatalf("step %d (%s): ScrollOffset %d, Frame().Offset %d", step, op, got, want)
					}
					if got != 0 {
						pinned++
					}
				}
				if pinned == 0 {
					t.Fatal("no step left the viewport scrolled back")
				}
			})
		}
	}
}
