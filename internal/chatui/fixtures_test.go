package chatui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const mdFixtureDir = "../markdownview/testdata/fixtures"

// mdFixtureSurface is what one view shows of a fixture (see the README there).
type mdFixtureSurface struct {
	Text    *string   `json:"text"`
	Acts    *[]string `json:"acts"`
	Choices *bool     `json:"choices"`
	Summary *string   `json:"summary"`
}

type mdFixtureCase struct {
	File    string `json:"file"`
	Grammar bool   `json:"grammar"`
	mdFixtureSurface
	Tables       []int            `json:"tables"`
	Prose        []string         `json:"prose"`
	Chat         mdFixtureSurface `json:"chat"`
	Source       mdFixtureSurface `json:"source"`
	SourceDefect *mdFixtureDefect `json:"sourceDefect"`
	CopyHas      []string         `json:"copyHas"`
	QuoteHas     []string         `json:"quoteHas"`
}

// mdFixtureDefect is what source mode shows today where it differs from
// the expectation, and why; the check holds it until it is corrected.
type mdFixtureDefect struct {
	Acts   []string `json:"acts"`
	Reason string   `json:"reason"`
}

// mdFixtureLines summarizes display lines as the expectations name them.
func mdFixtureLines(lines []displayLine) (text string, acts []string, tables []int, prose map[string]bool) {
	var shown []string
	prose = map[string]bool{}
	inTable := false
	for _, dl := range lines {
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
	return strings.TrimRight(strings.Join(shown, "\n"), "\n"), acts, tables, prose
}

func mdInts(ns []int) string {
	var out []string
	for _, n := range ns {
		out = append(out, strconv.Itoa(n))
	}
	return strings.Join(out, " ")
}

// The Chat surface of each real-message shape (plan §6): the body as the
// transcript draws it, its question, its one-line summary, and the whole
// message's copy and Quote, in rendered and source mode, in both themes,
// with both width methods, at 20, 80 and 120 cells (the README there gives
// the rules that need no field).
func TestFixturesInChat(t *testing.T) {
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
			if c.Chat.Text != nil {
				want.Text = c.Chat.Text
			}
			if c.Chat.Acts != nil {
				want.Acts = c.Chat.Acts
			}
			if c.Chat.Summary != nil {
				want.Summary = c.Chat.Summary
			}
			want.Choices = c.Chat.Choices
			// Quote of the whole rendered message is its source unless a
			// table or a question shows something else.
			rawQuote := want.Text != nil && c.Tables == nil && (want.Choices == nil || !*want.Choices)
			sourceActs := []string{}
			if c.Source.Acts != nil {
				sourceActs = *c.Source.Acts
			}
			for _, mode := range mdFixtureMatrix() {
				m, _, _ := filterModel(t)
				m.opts.LinkActions = true
				m.theme, m.widthMethod, m.source = mode.theme, mode.wm, mode.source
				m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
				arrive(m, "f", "mo", "opus", text)
				m.View()
				m.lastTextWidth = mode.width
				msg := &m.messages[m.indexOf("server:f")]
				body := m.body(msg, mode.width)
				shown, acts, tables, prose := mdFixtureLines(body.lines)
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
				if wantActs != nil {
					for _, problem := range mdFixtureWholeActions(body.rows, *wantActs) {
						t.Errorf("%s: %s", mode, problem)
					}
				}
				if !mode.source {
					if c.Tables != nil && mdInts(tables) != mdInts(c.Tables) {
						t.Errorf("%s tables %v, want %v", mode, tables, c.Tables)
					}
					for _, line := range c.Prose {
						if !prose[line] {
							t.Errorf("%s: %q is not a line outside the tables", mode, line)
						}
					}
					if want.Choices != nil {
						if _, ok := m.messageChoices(msg); ok != *want.Choices {
							t.Errorf("%s: question %v, want %v", mode, ok, *want.Choices)
						}
					}
					if want.Summary != nil {
						if got := m.messageSummary(msg); got != *want.Summary {
							t.Errorf("%s summary %q, want %q", mode, got, *want.Summary)
						}
					}
				}
				// The whole message, highlighted as a finished drag leaves it.
				last := len(body.lines) - 1
				highlight(m, "f", 0, 0, last, len(body.lines[last].Text))
				var copied string
				if parts := m.selectedParts(*m.sel); len(parts) == 1 {
					copied = parts[0].text
				}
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
				m.focus = focusMessages
				press(m, 'q', tea.ModAlt)
				draft := m.Draft()
				switch {
				case mode.source || rawQuote:
					if want := mdQuoted(text); draft != want {
						t.Errorf("%s Quote:\n%q\nwant:\n%q", mode, draft, want)
					}
				case c.QuoteHas != nil:
					if missing := mdInOrder(strings.Split(draft, "\n"), c.QuoteHas); missing != "" {
						t.Errorf("%s Quote lacks %q in order:\n%s", mode, missing, draft)
					}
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

// mdFixtureWholeActions reports each expected action whose painted runs do
// not hold its whole text (spaces aside: wrapping may drop them).
func mdFixtureWholeActions(rows []bodyRow, acts []string) []string {
	painted := map[string]string{}
	for _, row := range rows {
		for _, r := range row.Runs {
			if r.Act.Kind != actNone {
				painted[strconv.Itoa(int(r.Act.Kind))+"|"+r.Act.Value] += strings.ReplaceAll(r.Text, " ", "")
			}
		}
	}
	expected := map[string]string{}
	for _, a := range acts {
		parts := strings.SplitN(a, "|", 2)
		if !strings.HasPrefix(parts[1], "0|") {
			expected[parts[1]] += strings.ReplaceAll(parts[0], " ", "")
		}
	}
	var problems []string
	for k, w := range expected {
		if painted[k] != w {
			problems = append(problems, fmt.Sprintf("action %s covers %q, want %q", k, painted[k], w))
		}
	}
	slices.Sort(problems)
	return problems
}

// mdQuoted is what Quote inserts for the whole of text in an empty draft.
func mdQuoted(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = "> " + l
		if l == "" {
			lines[i] = ">"
		}
	}
	return strings.Join(lines, "\n") + "\n\n"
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
