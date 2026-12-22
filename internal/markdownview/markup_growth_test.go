package markdownview

import (
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// Twice the input may allocate about twice the memory. A copy of the rest of
// the line or document at each '<' allocates four times as much. Allocated
// bytes, unlike time, do not depend on the machine's load.
func TestMarkupParseAllocatesInStep(t *testing.T) {
	for _, c := range []struct{ name, unit string }{
		{"angle brackets on one line", "a < b "},
		{"HTML on one line", `<div class="row"><span>item</span></div>`},
		{"unclosed comments", "<!-- a\n\n"},
		{"unclosed comments on one line", "<!-- x "},
	} {
		t.Run(c.name, func(t *testing.T) {
			allocated := func(size int) uint64 {
				in := "x " + strings.Repeat(c.unit, size/len(c.unit))
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				Parse(in, ParseOptions{MapSource: true, Method: ansi.WcWidth})
				runtime.ReadMemStats(&after)
				return after.TotalAlloc - before.TotalAlloc
			}
			allocated(1 << 10) // fills the parser pool
			one, two := allocated(64<<10), allocated(128<<10)
			if two > 3*one {
				t.Fatalf("64 KiB allocates %d KiB and 128 KiB %d KiB: %.1f times as much", one>>10, two>>10, float64(two)/float64(one))
			}
		})
	}
}
