package chatui

import "testing"

// F2: a drag over a whole indented row, from its first column.
func TestQuoteWholeIndentedRow(t *testing.T) {
	for _, tc := range []struct {
		text string
		line int
		want string
	}{
		{"- a\n  - nested item", 1, ">   - nested item\n\n"},
		{"- one\n\n  two words", 2, ">   two words\n\n"},
		{"1. one\n   second line", 1, ">    second line\n\n"},
	} {
		quoteWholeRow(t, tc.text, tc.line, tc.want)
	}
}

// F3: a drag over a whole row that holds a reference link.
func TestQuoteRowWithReferenceLink(t *testing.T) {
	quoteWholeRow(t, "see [moon][ref] for more\n\n[ref]: https://x.y", 0, "> see [moon][ref] for more\n\n")
	quoteWholeRow(t, "see [ref] for more\n\n[ref]: https://x.y", 0, "> see [ref] for more\n\n")
	quoteWholeRow(t, "[ref]: https://x.y\n\nsee [moon][ref] for more", 2, "> see [moon][ref] for more\n\n")
	quoteWholeRow(t, "- a\n  - [moon][ref]\n\n[ref]: https://x.y", 1, ">   - [moon][ref]\n\n")
}

func quoteWholeRow(t *testing.T, text string, line int, want string) {
	t.Helper()
	m := quoteModel(t, text)
	end := len(m.body(&m.messages[m.indexOf("server:q")], 80).lines[line].Text)
	x0, y0 := cellOf(t, m, "server:q", line, 0)
	x1, y1 := cellOf(t, m, "server:q", line, end)
	drag(m, x0, y0, x1, y1)
	_ = m.SetDraft("")
	m.quoteSelection()
	if m.Draft() != want {
		t.Errorf("%q line %d: draft %q, want %q (notice %q)", text, line, m.Draft(), want, m.notice)
	}
}

func TestQuoteContinuesFromIndentedRow(t *testing.T) {
	m := quoteModel(t, "- a\n  - nested item\n    continuation\n\nnext")
	lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
	highlight(m, "q", 1, 0, 2, len(lines[2].Text))
	m.quoteSelection()
	if want := ">   - nested item\n>     continuation\n\n"; m.Draft() != want {
		t.Fatalf("draft %q, want %q (notice %q)", m.Draft(), want, m.notice)
	}
}

func TestQuoteReferenceLinkPartial(t *testing.T) {
	m := quoteModel(t, "see [moon][ref] for more\n\n[ref]: https://x.y")
	highlightText(t, m, "q", 0, "moon (https://x.y)")
	m.quoteSelection()
	if m.Draft() != "> [moon][ref]\n\n" {
		t.Fatalf("draft %q (notice %q)", m.Draft(), m.notice)
	}
	_ = m.SetDraft("keep")
	highlightText(t, m, "q", 0, "moon (https")
	m.quoteSelection()
	if m.Draft() != "keep" || m.notice != quoteCut {
		t.Fatalf("partial target: draft %q (notice %q)", m.Draft(), m.notice)
	}
}

func TestQuoteWholeDeepRowRefusesIndentedCode(t *testing.T) {
	for _, text := range []string{"- a\n  - b\n    - deep item", "> - a\n>   - b\n>     - deep item", "- a\n  > - b\n  >   - c\n  >     - d"} {
		m := quoteModel(t, text)
		lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
		last := len(lines) - 1
		highlight(m, "q", last, 0, last, len(lines[last].Text))
		m.quoteSelection()
		if m.Draft() != "" || m.notice != quoteCut {
			t.Errorf("%q: draft %q, notice %q", text, m.Draft(), m.notice)
		}
	}
}
