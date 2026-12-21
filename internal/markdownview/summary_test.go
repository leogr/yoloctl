package markdownview

import "testing"

func TestSummaryUsesRenderedBlocks(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"# **Heading**\nbody text", "Heading"},
		{"heading one\nheading two\n---\nnext", "heading one heading two"},
		{"one **bold**\ntwo [label](https://example.org/a_(b))\n\nnext", "one bold two label"},
		{"<!-- hidden -->\n```go\n[code](literal)\nnext\n```\nafter", "[code](literal) next"},
		{"| one | two |\n|---|---|\n| **three** | [four](url) |\n| five | six |", "one two three four"},
		{"- one\n- two", "one"},
		{"**run `git status` now**", "run git status now"},
	} {
		if got := Summary(tc.raw, SummaryOptions{}); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.raw, got, tc.want)
		}
	}
}
