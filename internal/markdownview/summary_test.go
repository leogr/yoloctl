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

func TestSummary(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"prose", "  hello\n  **bold** _world_  \n\nsecond", "hello bold world"},
		{"link label once", "see [the docs](https://example.org/a) now", "see the docs now"},
		{"message token", "see [" + testRef + "](" + testRef + ")", "see " + testRef},
		{"descriptive message link", "read [the plan](" + testRef + ")", "read the plan"},
		{"bare address", "at https://example.org/x.", "at https://example.org/x."},
		{"code span", "run `a  **b**`", "run a **b**"},
		{"fence body", "```markdown\n# not a heading\n  **x**\n```\nafter", "# not a heading **x**"},
		{"heading", "## Title\n\nbody", "Title"},
		{"list", "- first item\n- second", "first item"},
		{"ordered", "1. first\n2. second", "1. first"},
		{"quote", "> quoted *text*\n\nafter", "quoted text"},
		{"table", "| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |", "a b 1 2"},
		{"picture", "![diagram](pic.png) below", "▣ diagram below"},
		{"blank first", "\n\n   \n\nlater", "later"},
		{"empty", "  \n", ""},
		{"choices body kept without caller", "```choices\nWhich?\n- A\n```", "Which? - A"},
	} {
		if got := Summary(tc.text, SummaryOptions{}); got != tc.want {
			t.Errorf("%s: Summary(%q) = %q, want %q", tc.name, tc.text, got, tc.want)
		}
	}
}

func TestSummaryOutcomes(t *testing.T) {
	text := "```choices:recorded\n" + testRef + "\nNo, wait for the full re-signed plan\n```\nlater prose"
	verified := SummaryOptions{Outcome: func(n int) (string, bool) { return "✓ No, wait for the full re-signed plan", n == 0 }}
	if got := Summary(text, verified); got != "✓ No, wait for the full re-signed plan" {
		t.Fatalf("verified: %q", got)
	}
	skip := SummaryOptions{Outcome: func(int) (string, bool) { return "", true }}
	if got := Summary(text, skip); got != "later prose" {
		t.Fatalf("skipped: %q", got)
	}
	literal := SummaryOptions{Outcome: func(int) (string, bool) { return "", false }}
	if got := Summary(text, literal); got != testRef+" No, wait for the full re-signed plan" {
		t.Fatalf("literal: %q", got)
	}
	two := "```choices:ack\n" + testRef + "\n```\n\n```choices:done\n" + otherRef + "\nshipped\n```"
	second := SummaryOptions{Outcome: func(n int) (string, bool) {
		if n == 0 {
			return "", true
		}
		return "✓ shipped", true
	}}
	if got := Summary(two, second); got != "✓ shipped" {
		t.Fatalf("second occurrence: %q", got)
	}
}
