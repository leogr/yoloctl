package markdownview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestReferenceDefinitionsShownUnlessUsedByAction(t *testing.T) {
	links := func(dest string) Action {
		if dest == "https://example.org" {
			return Action{Kind: IntentURL, Value: dest}
		}
		return Action{}
	}
	images := func(p Picture) (Action, bool) {
		if p.Destination == "https://example.org" {
			return Action{}, false // an ordinary web link
		}
		if p.Destination == "logo.png" {
			return Action{Kind: IntentLocalFile, Value: p.Destination}, true
		}
		return Action{}, true
	}
	for _, tc := range []struct {
		name, text    string
		shown, hidden []string
	}{
		{"shortcut", "Read [docs].\n\n[docs]: https://example.org", nil, []string{"[docs]: https://example.org"}},
		{"full before", "[docs]: https://example.org\n\nRead [documentation][docs].", nil, []string{"[docs]: https://example.org"}},
		{"collapsed", "[docs][]\n\n[DOCS]: https://example.org", nil, []string{"[DOCS]: https://example.org"}},
		{"collapsed in quote", "> [read\n> docs][]\n\n[read docs]: https://example.org\n[read > docs]: https://example.net", []string{"[read > docs]: https://example.net"}, []string{"[read docs]: https://example.org"}},
		{"empty title on own line", "[docs]\n\n[docs]: https://example.org\n  \"\"", nil, []string{"[docs]: https://example.org", "\"\""}},
		{"alone", "[docs]: https://example.org", []string{"[docs]: https://example.org"}, nil},
		{"note", "[Note]: done", []string{"[Note]: done"}, nil},
		{"refused", "[docs]\n\n[docs]: bad", []string{"[docs]: bad"}, nil},
		{"code", "`[docs]`\n\n[docs]: https://example.org", []string{"[docs]: https://example.org"}, nil},
		{"duplicate", "[docs]\n\n[docs]: https://example.org\n[docs]: unused", []string{"[docs]: unused"}, []string{"[docs]: https://example.org"}},
		{"same destination", "[a]\n\n[a]: https://example.org\n[b]: https://example.org", []string{"[b]: https://example.org"}, []string{"[a]: https://example.org"}},
		{"table", "| h |\n|---|\n| [docs] |\n\n[docs]: https://example.org", nil, []string{"[docs]: https://example.org"}},
		{"table collapsed name", "| h |\n|---|\n| [docs][] |\n\n[docs]: https://example.org\n[other]: https://example.org", []string{"[other]: https://example.org"}, []string{"[docs]: https://example.org"}},
		{"table web image link", "| h |\n|---|\n| ![docs][] |\n\n[docs]: https://example.org", nil, []string{"[docs]: https://example.org"}},
		{"picture in a link", "[![logo][pic]](https://example.org)\n\n[pic]: logo.png", []string{"[pic]: logo.png"}, nil},
		{"picture", "![logo][docs]\n\n[docs]: logo.png", nil, []string{"[docs]: logo.png"}},
		{"refused picture", "![logo][docs]\n\n[docs]: absent.png", []string{"[docs]: absent.png"}, nil},
		{"empty label", "[][docs]\n\n[docs]: https://example.org", []string{"[docs]: https://example.org"}, nil},
		{"quote", "> [Note]: done", []string{"[Note]: done"}, nil},
		{"list", "- [Note]: done", []string{"[Note]: done"}, nil},
		{"multiline", "[docs]: https://example.org\n  \"title\"", []string{"[docs]: https://example.org", "  \"title\""}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, maps := range []bool{false, true} {
				doc := Parse(tc.text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, Images: images, MapSource: maps})
				shown := RenderText(doc)
				for _, line := range tc.shown {
					if !strings.Contains(shown, line) {
						t.Errorf("missing %q in %q", line, shown)
					}
				}
				for _, line := range tc.hidden {
					if strings.Contains(shown, line) {
						t.Errorf("unexpected %q in %q", line, shown)
					}
				}
				if maps && len(doc.Sources) != len(doc.Lines) {
					t.Fatalf("%d sources for %d lines", len(doc.Sources), len(doc.Lines))
				}
			}
		})
	}
}

func TestDefinitionInListKeepsMarker(t *testing.T) {
	for _, marker := range []string{"1.", "-"} {
		second, drawn := "2.", "1."
		indent := "   "
		if marker == "-" {
			second, drawn, indent = "-", "•", "  "
		}
		text := marker + " [d]: https://example.org\n" + indent + "Read [d].\n" + second + " Next"
		for _, admitted := range []bool{false, true} {
			links := func(dest string) Action {
				if admitted {
					return Action{Kind: IntentURL, Value: dest}
				}
				return Action{}
			}
			for _, maps := range []bool{false, true} {
				doc := Parse(text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, MapSource: maps})
				want := drawn + " [d]: https://example.org"
				if admitted {
					want = drawn + " Read d."
				}
				var visible []DisplayLine
				for _, l := range doc.Lines {
					if !l.Decor {
						visible = append(visible, l)
					}
				}
				if len(visible) < 2 || visible[0].Text != want || visible[0].List.Content == 0 {
					t.Errorf("%q admitted=%v maps=%v: %q, want first row %q", text, admitted, maps, RenderText(doc), want)
				}
			}
		}
	}
}

func TestDefinitionInListKeepsTaskAndEmptyMarkers(t *testing.T) {
	links := func(dest string) Action { return Action{Kind: IntentURL, Value: dest} }
	for _, tc := range []struct{ text, want string }{
		{"- [d]: https://example.org\n  [ ] Read [d].\n- Next", "• [ ] Read d.\n• Next"},
		{"- [d]: https://example.org\n\nRead [d].", "•\n\nRead d."},
		{"1. [d]: https://example.org\n\n   ```\n   code\n   ```\n\nRead [d].", "1.\n\ncode\n\nRead d."},
	} {
		for _, maps := range []bool{false, true} {
			doc := Parse(tc.text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, MapSource: maps})
			if got := RenderText(doc); got != tc.want {
				t.Errorf("%q maps=%v: %q, want %q", tc.text, maps, got, tc.want)
			}
		}
	}
}

func TestDefinitionInQuoteInsideListKeepsMarker(t *testing.T) {
	for _, tc := range []struct {
		text, marker, next string
	}{
		{"1. > [d]: https://example.org\n   > Read [d].\n2. Next", "1.", "2. Next"},
		{"- > [d]: https://example.org\n  > Read [d].\n- Next", "•", "• Next"},
	} {
		for _, admitted := range []bool{false, true} {
			links := func(dest string) Action {
				if admitted {
					return Action{Kind: IntentURL, Value: dest}
				}
				return Action{}
			}
			for _, maps := range []bool{false, true} {
				doc := Parse(tc.text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, MapSource: maps})
				want := tc.marker + " [d]: https://example.org\nRead d (https://example.org).\n" + tc.next
				if admitted {
					want = tc.marker + "\nRead d.\n" + tc.next
				}
				got := RenderText(doc)
				if got != want || doc.Lines[0].List.Content == 0 || !doc.Lines[0].Quote {
					t.Errorf("%q admitted=%v maps=%v: %q, want %q (with list marker inside quote)", tc.text, admitted, maps, got, want)
				}
			}
		}
	}
}

func TestDefinitionOnlyQuoteInsideListKeepsMarker(t *testing.T) {
	links := func(dest string) Action { return Action{Kind: IntentURL, Value: dest} }
	for _, tc := range []struct{ text, want string }{
		{"1. > [d]: https://example.org\n\nRead [d].", "1.\n\nRead d."},
		{"- > [d]: https://example.org\n\nRead [d].", "•\n\nRead d."},
	} {
		for _, maps := range []bool{false, true} {
			doc := Parse(tc.text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, MapSource: maps})
			if got := RenderText(doc); got != tc.want || doc.Lines[0].List.Content == 0 || !doc.Lines[0].Quote {
				t.Errorf("%q maps=%v: %q, want %q (with list marker inside quote)", tc.text, maps, got, tc.want)
			}
		}
	}
}
