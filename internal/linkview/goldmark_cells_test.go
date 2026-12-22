package linkview

import (
	"strings"
	"testing"
)

// A hidden tag and a tab before the link must not lift the raw-control denial.
// Uses acting from goldmark_test.go.
func TestCellTabKeepsRawControlDenial(t *testing.T) {
	for _, cell := range []string{
		"<b></b>\t[x](docs/\x1bevil.md)", "<b>\t[x](https://evil.example/\x1bb)</b>",
		"<!--c -->\t[x](https://evil.example/\x1bb)", "<b></b>\t[m:DzwqTpsdTI6n9hI0VniQqw](m:Dzwq\x1bTpsdTI6n9hI0VniQqw)",
	} {
		if _, acts := acting("| h |\n|---|\n| " + cell + " |"); len(acts) != 0 {
			t.Errorf("%q acts: %q", cell, acts)
		}
	}
}

// A cell keeps its text when a hidden tag or breaks leave it indented.
func TestIndentedCellKeepsItsText(t *testing.T) {
	for _, cell := range []string{"<b></b>    text", "<code>    text</code>", "<!-- note -->    text", "<br><br><br><br>text", "<br> <br> text"} {
		if shown, _ := acting("| h |\n|---|\n| " + cell + " |"); !strings.Contains(shown, "text") {
			t.Errorf("%q shows %q", cell, shown)
		}
	}
}

func TestWebAddressAfterPunctuation(t *testing.T) {
	for _, pair := range [][2]string{{"\"", "\""}, {"'", "'"}, {"=", ""}, {":", ""}, {",", ""}, {"[", "]"}} {
		address := "https://example.org/a"
		for _, suffix := range []string{"", pair[1]} {
			text := "before " + pair[0] + address + suffix
			for _, raw := range []string{text, "| h |\n|---|\n| " + text + " |"} {
				shown, acts := acting(raw)
				if len(acts) != 1 || acts[0] != ([2]string{address, address}) {
					t.Errorf("%q shows %q acts %v", raw, shown, acts)
				}
			}
		}
		for _, suffix := range []string{"<b></b>m/login", "\\.uk/login"} {
			raw := "before " + pair[0] + "https://good.co" + suffix + pair[1]
			if shown, acts := acting(raw); len(acts) != 0 {
				t.Errorf("%q shows %q acts %v", raw, shown, acts)
			}
		}
	}
}

func TestPunctuationAddressKeepsRawControlDenial(t *testing.T) {
	for _, prefix := range []string{"\"", "'", "=", ":", ",", "["} {
		for _, raw := range []string{"before " + prefix + "https://evil.example/\x1bb", "| h |\n|---|\n| before " + prefix + "https://evil.example/\x1bb |"} {
			if shown, acts := acting(raw); len(acts) != 0 {
				t.Errorf("%q shows %q acts %v", raw, shown, acts)
			}
		}
	}
}
