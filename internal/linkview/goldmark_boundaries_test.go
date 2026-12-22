package linkview

import (
	"slices"
	"testing"
)

// A bare address opens the same page as before the parser change: what follows
// it in a sentence is not part of it, and an open bracket before it changes
// nothing. Uses acting from goldmark_test.go.
func TestBareAddressBoundariesStayAsTheyWere(t *testing.T) {
	const a, b = "https://example.org/a", "https://example.org/b"
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{"see " + a + "; then", []string{a}},
		{"see (" + a + "; macOS: x)", []string{a}},
		{"see " + a + "] then", []string{a}},
		{"see " + a + "> then", []string{a}},
		{"[see " + a + "]", []string{a}},
		{"[" + a + ", " + b + "]", []string{a, b}},
		{"[WIP see " + a + " and " + b, []string{a, b}},
	} {
		for _, raw := range []string{tc.raw, "| h |\n|---|\n| " + tc.raw + " |"} {
			var got []string
			_, acts := acting(raw)
			for _, act := range acts {
				if len(got) == 0 || got[len(got)-1] != act[1] {
					got = append(got, act[1])
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%q opens %q, want %q", raw, got, tc.want)
			}
		}
	}
}

func TestBareAddressAfterLiteralPrefix(t *testing.T) {
	const address = "https://example.org/a"
	for _, prefix := range []string{"{", "—", "/", "“", "🙂", "見よ", "-", "→", " ", "|", "letter"} {
		if shown, acts := acting("before " + prefix + address + "."); len(acts) != 1 || acts[0] != ([2]string{address, address}) {
			t.Errorf("prefix %q: showed %q, acts %v", prefix, shown, acts)
		}
	}
}

func TestVisibleDefinitionDoesNotOpenRefusedAddress(t *testing.T) {
	for _, raw := range []string{"[docs]: https://evil.example/\x1bb", "[docs]: <https://evil.example/\x1bb>", "[docs]\n\n[docs]: https://evil.example/\x1bb"} {
		shown, acts := acting(raw)
		if len(acts) != 0 {
			t.Errorf("%q shows %q acts %v", raw, shown, acts)
		}
	}
}

func TestTrimmedAddressKeepsRawControlDenial(t *testing.T) {
	for _, raw := range []string{"see https://evil.example/a\u0085b; then", "see https://evil.example/a;\u0085 then", "[docs]: https://evil.example/a\u0085b;", "[docs]: https://evil.example/a;\u0085", "| h |\n|---|\n| see https://evil.example/a\u0085b; then |"} {
		if shown, acts := acting(raw); len(acts) != 0 {
			t.Errorf("%q shows %q acts %v", raw, shown, acts)
		}
	}
}

func TestBareAddressTrailingPunctuation(t *testing.T) {
	const address = "https://example.org/a"
	for _, tc := range []struct{ suffix, retained string }{
		{"_", "_"}, {"__", "__"}, {"_.", "_"}, {"_?", "_"}, {"_!", "_"},
		{"_:", "_"}, {"_;", "_"}, {"_~", "_"}, {"_*", "_"}, {"_)", "_"},
		{"!_", "!_"}, {"*_", "*_"}, {"~_", "~_"}, {".", ""}, {",", ""},
		{"?", ""}, {"!", ""}, {":", ""}, {";", ""}, {"*", ""}, {"~", ""},
		{"'", ""}, {"\"", ""}, {")", ""}, {"]", ""}, {">", ""},
	} {
		for _, raw := range []string{"see " + address + tc.suffix, "| h |\n|---|\n| " + address + tc.suffix + " |"} {
			shown, acts := acting(raw)
			want := address + tc.retained
			if len(acts) != 1 || acts[0] != ([2]string{want, want}) {
				t.Errorf("%q shows %q, actions %v, want %q", raw, shown, acts, want)
			}
		}
	}
	for _, raw := range []string{"see https://evil.example/a\u0085b_", "see https://evil.example/a\u0085b!_", "| h |\n|---|\n| https://evil.example/a\u0085b_ |"} {
		if shown, acts := acting(raw); len(acts) != 0 {
			t.Errorf("%q shows %q, acts %v", raw, shown, acts)
		}
	}
}
