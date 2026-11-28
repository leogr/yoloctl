package markdownview

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// line is text with one piece per byte, so any offset is a piece boundary.
func line(text string) DisplayLine {
	dl := DisplayLine{Text: text}
	for i := range len(text) {
		dl.Pieces = append(dl.Pieces, Piece{Start: i, End: i + 1})
	}
	return dl
}

func copyAll(dl DisplayLine) string { return dl.CopyText(0, len(dl.Text)) }

// A second pass may insert exactly at an earlier range's edges and use empty
// text; copying the line still gives back the original (archyFable, #9e
// slice 1 r2).
func TestTwoPassesKeepTheOriginalCopy(t *testing.T) {
	first := ApplyReplacements([]DisplayLine{line("ab cd ef")}, [][]Replacement{{{Start: 3, End: 5, Text: "[CHIP]"}}})[0]
	if got := copyAll(first); got != "ab cd ef" {
		t.Fatalf("first pass copy %q", got)
	}
	// The chip is display bytes 3..9; insert at both its edges, and replace
	// "ab" with nothing.
	for _, reps := range [][]Replacement{
		{{Start: 3, End: 3, Text: "<"}},
		{{Start: 9, End: 9, Text: ">"}},
		{{Start: 3, End: 3, Text: "<"}, {Start: 9, End: 9, Text: ">"}},
		{{Start: 0, End: 2, Text: ""}},
		{{Start: 0, End: 2, Text: ""}, {Start: 3, End: 3, Text: ""}},
	} {
		second := ApplyReplacements([]DisplayLine{first}, [][]Replacement{reps})[0]
		if got := copyAll(second); got != "ab cd ef" {
			t.Errorf("%+v: copy %q (text %q, subs %+v)", reps, got, second.Text, second.Subs)
		}
	}
}

// Random lines and two passes whose second never overlaps the first's
// ranges (it may touch their edges, insert, or use empty text): copying the
// whole line never panics and gives back the original.
func TestRandomTwoPassesCopyTheOriginal(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 14))
	texts := []string{"", "x", "y", "zz", "[t]"}
	pass := func(dl DisplayLine, avoid []TextSub) []Replacement {
		var reps []Replacement
		at := 0
		for at <= len(dl.Text) {
			start := at + rng.IntN(3)
			if start > len(dl.Text) {
				break
			}
			end := min(start+rng.IntN(3), len(dl.Text))
			ok := true
			for _, s := range avoid {
				if start < s.End && s.Start < end || start == end && s.Start < start && start < s.End {
					ok = false
				}
			}
			if ok && rng.IntN(2) == 0 {
				reps = append(reps, Replacement{Start: start, End: end, Text: texts[rng.IntN(len(texts))]})
				at = max(end, start+1)
				continue
			}
			at = start + 1
		}
		return reps
	}
	for i := range 20000 {
		orig := strings.Repeat("abcdefgh", 3)[:1+rng.IntN(16)]
		first := ApplyReplacements([]DisplayLine{line(orig)}, [][]Replacement{pass(line(orig), nil)})[0]
		second := ApplyReplacements([]DisplayLine{first}, [][]Replacement{pass(first, first.Subs)})[0]
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("case %d: copy panicked: %v (text %q subs %+v)", i, r, second.Text, second.Subs)
				}
			}()
			if got := copyAll(second); got != orig {
				t.Fatalf("case %d: copy %q, want %q (text %q subs %+v)", i, got, orig, second.Text, second.Subs)
			}
		}()
	}
}
