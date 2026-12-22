package chatui

import (
	"strings"
	"testing"
)

func quoteDrag(t *testing.T, m *Model, la, oa, lb, ob int) string {
	t.Helper()
	x0, y0 := cellOf(t, m, "server:q", la, oa)
	x1, y1 := cellOf(t, m, "server:q", lb, ob)
	drag(m, x0, y0, x1, y1)
	_ = m.SetDraft("")
	m.quoteSelection()
	return m.Draft()
}

// A drag that starts on the text of a list item, after its bullet, and ends
// anywhere in a later, indented row can be quoted.
func TestQuoteFromItemTextIntoIndentedRow(t *testing.T) {
	for _, tc := range []struct {
		name, text     string
		la, oa, lb, ob int
		want           string
	}{
		{"to the end of the nested row", "- one\n  - nested\n- last", 0, len("• "), 1, len("  • nested"), "> one\n>   - nested\n\n"},
		{"to a word of the nested row", "- one\n  - nested item\n- last", 0, len("• "), 1, len("  • neste"), "> one\n>   - nested\n\n"},
		{"to the indentation of the nested row", "- one\n  - nested\n- last", 0, len("• "), 1, 0, "> one\n>\n\n"},
		{"to a wrapped line", "1. one\n   second line", 0, len("1. "), 1, len("   second line"), "> one\n>    second line\n\n"},
		{"to a second paragraph", "- one\n\n  two words", 0, len("• "), 2, len("  two words"), "> one\n>\n>   two words\n\n"},
		{"from a nested item to its sub-item", "- a\n  - b\n    - deep item", 1, len("  • "), 2, len("    • deep item"), "> b\n>   - deep item\n\n"},
		{"under a wide number", "10. ten\n    - under", 0, len("10. "), 1, len("    • under"), "> ten\n> - under\n\n"},
		{"across a code block to a later row", "- step one:\n  ```\n  make all\n  ```\n  then this", 0, len("• "), 4, len("  then this"), "> step one:\n>   ```\n>   make all\n>   ```\n>   then this\n\n"},
		{"to indentation drawn narrower than its source", "- a\n   - three", 0, 0, 1, 0, "> - a\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := quoteModel(t, tc.text)
			if got := quoteDrag(t, m, tc.la, tc.oa, tc.lb, tc.ob); got != tc.want {
				t.Errorf("draft %q, want %q (%s)", got, tc.want, m.notice)
			}
		})
	}
}

// Rows below a deep bullet keep their own bullets once the quote is sent.
func TestQuoteFromDeepBulletKeepsItsSubItem(t *testing.T) {
	m := quoteModel(t, "- a\n  - b\n    - c\n      - very deep\n- z")
	draft := quoteDrag(t, m, 2, len("    "), 3, len("      • very deep"))
	if draft == "" {
		t.Fatalf("refused (%s)", m.notice)
	}
	var sent []string
	for _, l := range m.body(&Message{ID: "z", Nick: "qa", Text: draft}, 80).lines {
		sent = append(sent, l.Text)
	}
	if !strings.Contains(strings.Join(sent, "\n"), "• very deep") {
		t.Errorf("draft %q shows as %q once sent", draft, sent)
	}
}

// A list can show other numbers than typed. A quote that starts inside it
// keeps the numbers the person highlighted; the whole list stays as typed.
func TestQuoteNumberedItemsKeepTheNumbersShown(t *testing.T) {
	for _, tc := range []struct {
		text             string
		from, column, to int
		want             string
	}{
		{"1. one\n1. two\n1. three", 1, 0, 1, "> 2. two\n\n"},
		{"1. one\n1. two\n1. three", 1, 0, 2, "> 2. two\n> 3. three\n\n"},
		{"1. one\n1. two\n1. three", 1, 3, 1, "> two\n\n"},
		{"1. one\n1. two\n1. three", 0, 3, 1, "> one\n> 2. two\n\n"},
		{"1. one\n1. two\n1. three", 0, 0, 2, "> 1. one\n> 1. two\n> 1. three\n\n"},
		{"1. one\n3. two", 1, 0, 1, "> 2. two\n\n"},
		{"5) five\n5) six **bold**", 1, 0, 1, "> 6) six **bold**\n\n"},
		{"- a\n  1. one\n  1. two", 2, 0, 2, ">   2. two\n\n"},
		{"> 1. one\n> 1. two", 1, 0, 1, "> > 2. two\n\n"},
		{"1. one\n2. two", 1, 0, 1, "> 2. two\n\n"},
	} {
		m := quoteModel(t, tc.text)
		lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
		highlight(m, "q", tc.from, tc.column, tc.to, len(lines[tc.to].Text))
		m.quoteSelection()
		if m.Draft() != tc.want {
			t.Errorf("%q rows %d to %d from column %d: draft %q, want %q (%s)", tc.text, tc.from, tc.to, tc.column, m.Draft(), tc.want, m.notice)
		}
	}
}
