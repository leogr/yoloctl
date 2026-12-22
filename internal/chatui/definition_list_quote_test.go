package chatui

import (
	"strings"
	"testing"
)

// quoteRows drags from the start of the first drawn row showing from to the
// end of the last drawn row showing to, as a person does.
func quoteRows(t *testing.T, text, from, to string) (string, string) {
	t.Helper()
	m, _, _ := filterModel(t)
	m.opts.LinkActions = true
	arrive(m, "q", "mq", "qa", text)
	m.View()
	lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
	la, lb := -1, -1
	for i, l := range lines {
		if l.Hidden {
			continue // takes no row on screen
		}
		if la < 0 && strings.Contains(l.Text, from) {
			la = i
		}
		if strings.Contains(l.Text, to) {
			lb = i
		}
	}
	if la < 0 || lb < la {
		t.Fatalf("%q: rows %q..%q not shown", text, from, to)
	}
	highlight(m, "q", la, 0, lb, len(lines[lb].Text))
	m.quoteSelection()
	return m.Draft(), m.notice
}

// A whole message whose first list item starts with a used definition and an
// empty line can be quoted.
func TestQuoteFromEmptyRowAfterHiddenDefinition(t *testing.T) {
	const text = "- [d]: https://e.org/d\n\n  Read [d].\n- Next"
	if got, notice := quoteRows(t, text, "", "Next"); !strings.HasSuffix(got, ">   Read [d].\n> - Next\n\n") {
		t.Errorf("draft %q; notice %q", got, notice)
	}
}
