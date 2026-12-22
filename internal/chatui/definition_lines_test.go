package chatui

import (
	"slices"
	"testing"
)

// A definition line that is shown as typed keeps what it opened as text.
func TestShownDefinitionLineStillOpens(t *testing.T) {
	for _, tc := range []struct{ text, value string }{
		{"[docs]: https://e.org/x", "https://e.org/x"},
		{"See [docs].\n\n[docs]: https://e.org/x\n[other]: https://e.org/y", "https://e.org/y"},
		{"See `[docs]`.\n\n[docs]: https://e.org/x", "https://e.org/x"},
	} {
		m, _, _ := filterModel(t)
		m.opts.LinkActions = true
		arrive(m, "q", "mq", "qa", tc.text)
		m.View()
		var opens []string
		for _, row := range m.body(&m.messages[m.indexOf("server:q")], 80).rows {
			for _, run := range row.Runs {
				if run.Act.Kind != 0 {
					opens = append(opens, run.Act.Value)
				}
			}
		}
		if !slices.Contains(opens, tc.value) {
			t.Errorf("%q: opens %q, want %s", tc.text, opens, tc.value)
		}
	}
}

// Quote accepts a selection across a definition line whose use is outside it.
func TestQuoteAcrossHiddenDefinition(t *testing.T) {
	const text = "See [docs].\n\none\n\n[docs]: https://e.org/x\n\ntwo"
	m, _, _ := filterModel(t)
	m.opts.LinkActions = true
	arrive(m, "q", "mq", "qa", text)
	m.View()
	highlight(m, "q", 2, 0, 6, 3)
	m.quoteSelection()
	if want := "> one\n>\n> [docs]: https://e.org/x\n>\n> two\n\n"; m.Draft() != want {
		t.Fatalf("draft %q, want %q; notice %q", m.Draft(), want, m.notice)
	}
}

func TestQuoteAcrossHiddenDefinitionVariants(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"See [docs].\n\none\n\n[docs]: https://e.org/x\n  \"title\"\n\ntwo", "> one\n>\n> [docs]: https://e.org/x\n>   \"title\"\n>\n> two\n\n"},
		{"| h |\n|---|\n| [docs] |\n\none\n\n[docs]: https://e.org/x\n\ntwo", "> one\n>\n> [docs]: https://e.org/x\n>\n> two\n\n"},
		{"See [docs].\n\none\n\n[docs]: https://e.org/x\n[docs]: https://e.org/y\n\ntwo", "> one\n>\n> [docs]: https://e.org/x\n> [docs]: https://e.org/y\n>\n> two\n\n"},
		{"See [docs].\n\n```\none\n```\n\n[docs]: https://e.org/x\n\ntwo", "> ```\n> one\n> ```\n>\n> [docs]: https://e.org/x\n>\n> two\n\n"},
	} {
		m, _, _ := filterModel(t)
		m.opts.LinkActions = true
		arrive(m, "q", "mq", "qa", tc.text)
		m.View()
		lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
		from, to := -1, -1
		for i, l := range lines {
			if l.Text == "one" {
				from = i
			}
			if l.Text == "two" {
				to = i
			}
		}
		if from < 0 || to < 0 {
			t.Fatalf("missing rows for %q", tc.text)
		}
		highlight(m, "q", from, 0, to, 3)
		m.quoteSelection()
		if got := m.Draft(); got != tc.want {
			t.Errorf("%q: draft %q, want %q (%s)", tc.text, got, tc.want, m.notice)
		}
	}
}

// The item of a hidden definition keeps its bullet, and a drag can start there.
func TestQuoteFromTheBulletOfAHiddenDefinition(t *testing.T) {
	for column, want := range map[int]string{
		0: ">   - [docs]: https://e.org/d\n>   - use [docs]\n\n",
		2: "> - [docs]: https://e.org/d\n>   - use [docs]\n\n",
	} {
		m := quoteModel(t, "- a\n  - [docs]: https://e.org/d\n  - use [docs]")
		lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
		highlight(m, "q", 1, column, 2, len(lines[2].Text))
		m.quoteSelection()
		if m.Draft() != want {
			t.Errorf("from column %d: draft %q, want %q (%s)", column, m.Draft(), want, m.notice)
		}
	}
}

// A partial fence quote can insert a longer synthetic quote prefix than
// the original code row had. Reference lookup must align the later rows.
func TestQuoteShorterFenceRowWithReference(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"   > ~~~\n>abc\n> ~~~\n\nSee [d].\n\n[d]: https://example.org", ">    > ~~~\n>    > bc\n> > ~~~\n>\n> See [d].\n\n"},
		{"  > ~~~\n> abc\n> ~~~\n\nSee [d].\n\n[d]: https://example.org", ">   > ~~~\n>   > bc\n> > ~~~\n>\n> See [d].\n\n"},
	} {
		m, _, _ := filterModel(t)
		m.opts.LinkActions = true
		arrive(m, "q", "mq", "qa", tc.text)
		m.View()
		lines := m.body(&m.messages[m.indexOf("server:q")], 80).lines
		from, to := -1, -1
		for i, l := range lines {
			if l.Code && l.Text == "abc" {
				from = i
			}
			if l.Text == "See d." {
				to = i
			}
		}
		if from < 0 || to < from {
			t.Fatalf("missing rows in %q: %+v", tc.text, lines)
		}
		highlight(m, "q", from, 1, to, len(lines[to].Text))
		m.quoteSelection()
		if got := m.Draft(); got != tc.want {
			t.Errorf("%q: draft %q, want %q (%s)", tc.text, got, tc.want, m.notice)
		}
	}
}

func TestQuoteOrdinaryExcerptWithReference(t *testing.T) {
	m, _, _ := filterModel(t)
	m.opts.LinkActions = true
	arrive(m, "q", "mq", "qa", "one\n\nSee [d].\n\n[d]: https://example.org")
	m.View()
	highlight(m, "q", 0, 1, 2, len("See d."))
	m.quoteSelection()
	if want := "> ne\n>\n> See [d].\n\n"; m.Draft() != want {
		t.Errorf("draft %q, want %q (%s)", m.Draft(), want, m.notice)
	}
}
