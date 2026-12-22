package markdownview

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestHiddenDefinitionsKeepEachListLevel(t *testing.T) {
	links := func(dest string) Action { return Action{Kind: IntentURL, Value: dest} }
	for _, tc := range []struct{ text, want string }{
		{"- [a]: https://e.org/a\n  - [b]: https://e.org/b\n    Inner [a] [b].\n- Next", "•\n  • Inner a b.\n• Next"},
		{"1. [a]: https://e.org/a\n   - [b]: https://e.org/b\n     Inner [a] [b].\n   - Second\n2. Next", "1.\n   • Inner a b.\n   • Second\n2. Next"},
	} {
		doc := Parse(tc.text, ParseOptions{Method: ansi.GraphemeWidth, Links: links, MapSource: true})
		if got := RenderText(doc); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.text, got, tc.want)
		}
	}
}
