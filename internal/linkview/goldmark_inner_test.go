package linkview

import (
	"slices"
	"strings"
	"testing"
)

// An address opens as before the parser change also when it holds or ends
// with a character that Markdown uses as a mark. Uses acting from
// goldmark_test.go.
func TestBareAddressKeepsMarkdownCharacters(t *testing.T) {
	const wiki, index = "https://en.wikipedia.org/wiki/Go_(programming_language)", "https://example.org/a[1]/b"
	const tilde, end, amp = "https://example.org/~user/~x", "https://example.org/a_", "https://example.org/?a=1&amp;b=2"
	const local = "http://[::1]:8080/x"
	for _, tc := range []struct{ raw, want string }{
		{"[see " + wiki + "]", wiki},
		{"[WIP: see " + wiki + " for more", wiki},
		{`see "` + wiki + `" now`, wiki},
		{"url=" + wiki, wiki},
		{"docs—" + wiki, wiki},
		{"[see " + index + "]", index},
		{`see "` + index + `" now`, index},
		{"[see " + tilde + "]", tilde},
		{`see "` + amp + `" now`, amp},
		{"see " + local + " now", local},
		{"see " + end + " now", end},
		{"(see " + end + ")", end},
		{"see " + end + ".", end},
		{"*" + end + "*", end},
		{"[see " + end + "]", end},
		{"_https://example.org/a_", "https://example.org/a"},
	} {
		for _, raw := range []string{tc.raw, "| h |\n|---|\n| " + tc.raw + " |"} {
			var got []string
			_, acts := acting(raw)
			for _, act := range acts {
				if len(got) == 0 || got[len(got)-1] != act[1] {
					got = append(got, act[1])
				}
			}
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("%q opens %q, want %q", raw, got, tc.want)
			}
		}
	}
}

// The reparse must not turn a literal bracketed address into a shortcut
// reference whose name happens to match the parser's placeholder bytes.
func TestBareAddressDoesNotCreateReferenceLink(t *testing.T) {
	const url = "https://example.org/a[1]/b"
	raw := "[see " + url + "]\n\n[see " + strings.Repeat("a", len(url)) + "]: https://other.example/z"
	shown, acts := acting(raw)
	if !strings.Contains(shown, "[see "+url+"]") || len(acts) < 1 || acts[0] != ([2]string{url, url}) {
		t.Errorf("%q acts %v; want literal address %q", shown, acts, url)
	}
}

func TestBareAddressKeepsLiteralMarkupInside(t *testing.T) {
	for _, url := range []string{
		"https://example.org/a*b*c",
		"https://example.org/a~b~c",
		"https://example.org/a`b`/c",
		"https://example.org/a__b__/c",
	} {
		for _, raw := range []string{"[see " + url + "]", "see \"" + url + "\" now"} {
			shown, acts := acting(raw)
			if len(acts) != 1 || acts[0] != ([2]string{url, url}) {
				t.Errorf("%q shows %q acts %v; want %q", raw, shown, acts, url)
			}
		}
	}
	_, acts := acting("[https://example.org/a_](https://other.example/z)")
	if len(acts) != 1 || acts[0][1] != "https://other.example/z" {
		t.Errorf("explicit link label acted as %v", acts)
	}
}
