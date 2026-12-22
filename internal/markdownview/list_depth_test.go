package markdownview

import (
	"slices"
	"testing"
)

// List items are drawn at their parsed depth, not at the columns typed
// before their markers (leogr's choice 4.4: follow CommonMark). Each case
// is one way typed indentation and parsed depth differ.
func TestListItemsDrawAtParsedDepth(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []string
	}{
		// CommonMark 0.31.2 example 295: up to 3 extra columns keep a sibling.
		{"uneven siblings", "- foo\n - bar\n  - baz\n   - boo", []string{"• foo", "• bar", "• baz", "• boo"}},
		// Example 310: siblings typed back out stay in the same column.
		{"siblings returning", "- a\n - b\n  - c\n   - d\n  - e\n - f\n- g", []string{"• a", "• b", "• c", "• d", "• e", "• f", "• g"}},
		// Example 311: ordered siblings across blank lines.
		{"ordered siblings", "1. a\n\n  2. b\n\n   3. c", []string{"1. a", "", "2. b", "", "3. c"}},
		// Example 312: a line indented 4 is d's lazy text, drawn at d's content.
		{"lazy line at its item's content", "- a\n - b\n  - c\n   - d\n    - e", []string{"• a", "• b", "• c", "• d", "  - e"}},
		// Example 297: a marker short of the item's content column opens a new list.
		{"new list after an item", "10) foo\n   - bar", []string{"10) foo", "• bar"}},
		// Example 280: text after an empty item and a blank line is a top-level paragraph.
		{"text after an empty item", "-\n\n  foo", []string{"•", "", "foo"}},
		// Example 313: 4 columns after the list is indented code at the top level.
		{"indented code after the list", "1. a\n\n  2. b\n\n    3. c", []string{"1. a", "", "2. b", "", "                                   copy", " 3. c", ""}},
		{"typed lead before a top-level list", "   - a\n   - b", []string{"• a", "• b"}},
		{"nested under a bullet", "- a\n    - b", []string{"• a", "  • b"}},
		{"nested under an ordered item", "10. a\n    - b", []string{"10. a", "    • b"}},
		{"nested by a TAB", "- a\n\t- b", []string{"• a", "  • b"}},
		{"nested twice", "- a\n   - b\n      - c", []string{"• a", "  • b", "    • c"}},
		{"continuation at the content column", "- a\n  - b\n\n     more", []string{"• a", "  • b", "", "    more"}},
		{"spaces after the marker kept", "-   a\n    b", []string{"•   a", "    b"}},
		{"siblings inside a quote", "> - a\n>  - b", []string{"│ • a", "│ • b"}},
		{"heading in an item unindented", "- a\n\n  # h", []string{"• a", "", "h"}},
		{"code at the item's content", "  - a\n\n        code", []string{"• a", "", "                                   copy", "   code", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := documentOptions()
			doc := Parse(tc.text, options)
			rows, got := painted(t, doc, options, 40)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("%q:\n got %q\nwant %q", tc.text, got, tc.want)
			}
			checkCoverage(t, doc, rows)
		})
	}
}

// A block under an item draws the same whatever was typed before the
// item's marker: the code's indentation follows the item's drawn column.
func TestItemBlocksFollowTheDrawnColumn(t *testing.T) {
	options := documentOptions()
	_, typed := painted(t, Parse("  - a\n\n        code", options), options, 40)
	_, plain := painted(t, Parse("- a\n\n      code", options), options, 40)
	if !slices.Equal(typed, plain) {
		t.Fatalf("typed lead changed the drawing:\n%q\n%q", typed, plain)
	}
}
