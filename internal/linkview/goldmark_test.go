package linkview

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/msgref"
)

// acting lists text -> value for every part of raw that acts, read with the
// policy Chat and Follow use (Chat also admits message references).
func acting(raw string) (shown string, acts [][2]string) {
	files := Policy(filelink.Admissions{"docs/evil.md": {}}, raw)
	doc := markdownview.Parse(markdownview.Plain(raw), markdownview.ParseOptions{Links: func(dest string) markdownview.Action {
		if id, ok := msgref.Decode(dest); ok && files(dest).Value != "" {
			return markdownview.Action{Kind: markdownview.IntentMessage, Value: id}
		}
		return files(dest)
	}})
	for _, line := range doc.Lines {
		for i, p := range line.Pieces {
			switch {
			case p.Act.Kind == markdownview.IntentNone:
			case i > 0 && line.Pieces[i-1].Act == p.Act: // one link drawn in several pieces
				acts[len(acts)-1][0] += line.Text[p.Start:p.End]
			default:
				acts = append(acts, [2]string{line.Text[p.Start:p.End], p.Act.Value})
			}
		}
	}
	return markdownview.RenderText(doc), acts
}

// F1: a tag in a cell's destination must not lift the raw-control denial.
func TestCellTagKeepsRawControlDenial(t *testing.T) {
	for _, dest := range []string{"docs/\x1b<b></b>evil.md", "docs/<b\x1b></b>evil.md", "https://evil.example/\x1b<b></b>b", "https://evil.example/\x1b<!-- -->b", "m:Dzwq\x1b<b></b>TpsdTI6n9hI0VniQqw"} {
		if _, acts := acting("| h |\n|---|\n| [x](" + dest + ") |"); len(acts) != 0 {
			t.Errorf("%q acts: %q", dest, acts)
		}
	}
}

// F2: a label drawn as another message's reference never fronts a target.
func TestHiddenMarkupInReferenceLabelStaysInert(t *testing.T) {
	for _, label := range []string{"m<!-- -->:fR6fIDxLSl2Ob6vN7wEjRQ", "m<b></b>:fR6fIDxLSl2Ob6vN7wEjRQ"} {
		if shown, acts := acting("[" + label + "](m:DzwqTpsdTI6n9hI0VniQqw)"); len(acts) != 0 {
			t.Errorf("shown %q acts: %q", shown, acts)
		}
	}
}

// F3: an address opens what the reader sees, or nothing.
func TestBareAddressOpensWhatIsDrawn(t *testing.T) {
	for _, raw := range []string{"https://good.co<!-- -->m/login", "https://good.co<b></b>m/login", "https://good.co\\.uk/login", "https://e.example/a\\_b", "| h |\n|---|\n| https://good.co\\.uk/login |", "| h |\n|---|\n| https://e.example/a\\|b |"} {
		shown, acts := acting(raw)
		for _, a := range acts {
			at := strings.Index(shown, a[0]) + len(a[0])
			if a[0] != a[1] || at < len(shown) && !strings.ContainsAny(shown[at:at+1], " \n") {
				t.Errorf("shown %q, but a click opens %q", shown, a[1])
			}
		}
	}
}

func TestBareAddressKeepsNormalBoundaries(t *testing.T) {
	for _, raw := range []string{
		"https://example.org/a.", "(https://example.org/a)",
		"https://example.org/a<br>next", "https://example.org/a and https://example.org/b",
	} {
		_, actions := acting(raw)
		if len(actions) == 0 || actions[0] != ([2]string{"https://example.org/a", "https://example.org/a"}) {
			t.Errorf("%q: actions %v", raw, actions)
		}
	}
}
