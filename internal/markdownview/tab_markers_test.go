package markdownview

import (
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark/v2/parser"
)

// Nested list items separated by TABs parse in linear time: Goldmark before
// v2.2.0 counted a line's columns from its head for every item. The bound is
// relative, so it holds on a slow machine: the same nesting separated by
// spaces sets the scale. At 80,000 items v2.1.17 took more than 100 times as
// long as the spaced input. It times Goldmark's default parser, not Parse: the
// nesting cap (gmDepthParser) stops opening lists after ten, which would hide
// a slow parser here.
func TestNestedTabMarkersParseInLinearTime(t *testing.T) {
	const items = 80000
	p := parser.New()
	fastest := func(text string) time.Duration {
		best := time.Duration(-1)
		for range 3 {
			start := time.Now()
			p.Parse([]byte(text))
			if took := time.Since(start); best < 0 || took < best {
				best = took
			}
		}
		return best
	}
	for _, marker := range []string{"-", "1."} {
		spaced := fastest(strings.Repeat(marker+" ", items) + "x")
		tabbed := fastest(strings.Repeat(marker+"\t", items) + "x")
		if tabbed > 10*spaced+100*time.Millisecond {
			t.Fatalf("%d %q items separated by TABs took %v, by spaces %v: more than 10 times as long", items, marker, tabbed, spaced)
		}
		t.Logf("%q: TABs %v, spaces %v", marker, tabbed, spaced)
	}
}
