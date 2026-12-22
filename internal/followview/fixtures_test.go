package followview

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const mdFixtureDir = "../markdownview/testdata/fixtures"

// mdFixtureSurface is what one view shows of a fixture (see the README there).
type mdFixtureSurface struct {
	Text   *string   `json:"text"`
	Acts   *[]string `json:"acts"`
	Fences []string  `json:"fences"`
}

type mdFixtureCase struct {
	File    string `json:"file"`
	Grammar bool   `json:"grammar"`
	mdFixtureSurface
	Tables       []int            `json:"tables"`
	Prose        []string         `json:"prose"`
	Follow       mdFixtureSurface `json:"follow"`
	Source       mdFixtureSurface `json:"source"`
	SourceDefect *mdFixtureDefect `json:"sourceDefect"`
	CopyHas      []string         `json:"copyHas"`
}

// mdFixtureDefect is what source mode shows today where it differs from
// the expectation, and why; the check holds it until it is corrected.
type mdFixtureDefect struct {
	Acts   []string `json:"acts"`
	Reason string   `json:"reason"`
}

// mdFixtureLines summarizes display lines as the expectations name them.
func mdFixtureLines(lines []markdownview.DisplayLine) (text string, acts, fences []string, tables []int, prose map[string]bool) {
	var shown []string
	prose = map[string]bool{}
	inTable := false
	for n, dl := range lines {
		if dl.Table != nil {
			if !inTable {
				tables = append(tables, -1) // the header row is not a data row
			}
			inTable = true
			if dl.Cells != nil {
				tables[len(tables)-1]++
			}
			continue
		}
		inTable = false
		if dl.Fence == markdownview.FenceOpen {
			body := 0
			for _, next := range lines[n+1:] {
				if next.Fence != markdownview.FenceNone {
					break
				}
				body++
			}
			fences = append(fences, dl.Text+":"+strconv.Itoa(body))
		}
		if dl.Decor || dl.Hidden {
			continue
		}
		shown = append(shown, dl.Text)
		prose[dl.Text] = true
		for k := 0; k < len(dl.Pieces); k++ {
			p := dl.Pieces[k]
			if p.Act.Kind == markdownview.IntentNone && p.Act.Value == "" {
				continue
			}
			end := k
			for end+1 < len(dl.Pieces) && dl.Pieces[end+1].Act == p.Act && dl.Pieces[end+1].Start == dl.Pieces[end].End {
				end++
			}
			acts = append(acts, dl.Text[p.Start:dl.Pieces[end].End]+"|"+strconv.Itoa(int(p.Act.Kind))+"|"+p.Act.Value)
			k = end
		}
	}
	return strings.TrimRight(strings.Join(shown, "\n"), "\n"), acts, fences, tables, prose
}

// The Follow surface of each real-message shape (plan §6), and its copy of
// the whole file, in rendered and source mode, in both themes, with both
// width methods, at 20, 80 and 120 cells (the README there gives the rules
// that need no field).
func TestFixturesInFollow(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(mdFixtureDir, "expect.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []mdFixtureCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.File, func(t *testing.T) {
			if c.Grammar {
				t.Skip("needs the shared grammar (plan §3)")
			}
			raw, err := os.ReadFile(filepath.Join(mdFixtureDir, c.File))
			if err != nil {
				t.Fatal(err)
			}
			text := strings.TrimSuffix(string(raw), "\n")
			want := c.mdFixtureSurface
			if c.Follow.Text != nil {
				want.Text = c.Follow.Text
			}
			if c.Follow.Acts != nil {
				want.Acts = c.Follow.Acts
			}
			if c.Follow.Fences != nil {
				want.Fences = c.Follow.Fences
			}
			sourceActs := []string{}
			if c.Source.Acts != nil {
				sourceActs = *c.Source.Acts
			}
			for _, mode := range mdFixtureMatrix() {
				v := renderFileTables(raw, false, mode.source, Markdown, mode.width, mode.wm, mode.theme, drawing{}, nil, nil, picturesView{}, linkview.Policy(nil, string(raw)))
				shown, acts, fences, tables, prose := mdFixtureLines(v.doc.Lines)
				wantText, wantActs := want.Text, want.Acts
				if mode.source {
					wantText, wantActs = &text, &sourceActs
					if d := c.SourceDefect; d != nil {
						if slices.Equal(acts, sourceActs) {
							t.Errorf("%s: source acts now match the expectation; remove sourceDefect (%s)", mode, d.Reason)
						}
						wantActs = &d.Acts
					}
				}
				if wantText != nil && shown != *wantText {
					t.Errorf("%s text:\n%s\nwant:\n%s", mode, shown, *wantText)
				}
				if wantActs != nil && strings.Join(acts, "\n") != strings.Join(*wantActs, "\n") {
					t.Errorf("%s acts %q, want %q", mode, acts, *wantActs)
				}
				if !mode.source {
					if want.Fences != nil && strings.Join(fences, " ") != strings.Join(want.Fences, " ") {
						t.Errorf("%s fences %q, want %q", mode, fences, want.Fences)
					}
					if c.Tables != nil && mdInts(tables) != mdInts(c.Tables) {
						t.Errorf("%s tables %v, want %v", mode, tables, c.Tables)
					}
					for _, line := range c.Prose {
						if !prose[line] {
							t.Errorf("%s: %q is not a line outside the tables", mode, line)
						}
					}
				}
				// Wrapping keeps each action on its whole text.
				if wantActs != nil {
					wrapped := map[string]string{}
					for _, row := range v.rows {
						for _, r := range row.Runs {
							if r.Act.Kind != markdownview.IntentNone {
								wrapped[strconv.Itoa(int(r.Act.Kind))+"|"+r.Act.Value] += strings.ReplaceAll(r.Text, " ", "")
							}
						}
					}
					expected := map[string]string{}
					for _, a := range *wantActs {
						parts := strings.SplitN(a, "|", 2)
						if !strings.HasPrefix(parts[1], "0|") {
							expected[parts[1]] += strings.ReplaceAll(parts[0], " ", "")
						}
					}
					for k, w := range expected {
						if wrapped[k] != w {
							t.Errorf("%s: action %s covers %q, want %q", mode, k, wrapped[k], w)
						}
					}
				}
				// The whole file, highlighted as a finished drag leaves it.
				last := len(v.doc.Lines) - 1
				m := &Model{view: v, selection: &selection{focus: point{line: last, offset: len(v.doc.Lines[last].Text)}}}
				// A file's final line break leaves an empty last line; like
				// text, the copy is compared without trailing line breaks.
				copied := strings.TrimRight(m.selectedText(), "\n")
				switch {
				case mode.source:
					if copied != text {
						t.Errorf("%s copy:\n%s\nwant the source", mode, copied)
					}
				case c.CopyHas != nil:
					if missing := mdInOrder(strings.Split(copied, "\n"), c.CopyHas); missing != "" {
						t.Errorf("%s copy lacks %q in order:\n%s", mode, missing, copied)
					}
				case want.Text != nil && copied != *want.Text:
					t.Errorf("%s copy:\n%s\nwant:\n%s", mode, copied, *want.Text)
				}
			}
		})
	}
}

// mdFixtureMode is one cell of the fixture matrix.
type mdFixtureMode struct {
	dark, source bool
	method       string
	wm           ansi.Method
	theme        spaceview.Theme
	width        int
}

func (m mdFixtureMode) String() string {
	return fmt.Sprintf("dark=%v/%s/source=%v/width=%d", m.dark, m.method, m.source, m.width)
}

// mdFixtureMatrix is plan §6.1's matrix: rendered and source mode, both
// themes, both width methods, 20, 80 and 120 cells.
func mdFixtureMatrix() []mdFixtureMode {
	var out []mdFixtureMode
	for _, dark := range []bool{false, true} {
		for _, method := range []struct {
			name string
			wm   ansi.Method
		}{{"wc", ansi.WcWidth}, {"grapheme", ansi.GraphemeWidth}} {
			for _, source := range []bool{false, true} {
				for _, width := range []int{20, 80, 120} {
					out = append(out, mdFixtureMode{dark: dark, source: source, method: method.name, wm: method.wm, theme: spaceview.NewTheme(dark, nil, nil), width: width})
				}
			}
		}
	}
	return out
}

// mdInOrder returns the first of want not found in lines after the
// previous one, or "".
func mdInOrder(lines, want []string) string {
	at := 0
	for _, w := range want {
		i := slices.Index(lines[at:], w)
		if i < 0 {
			return w
		}
		at += i + 1
	}
	return ""
}

func mdInts(ns []int) string {
	var out []string
	for _, n := range ns {
		out = append(out, strconv.Itoa(n))
	}
	return strings.Join(out, " ")
}
