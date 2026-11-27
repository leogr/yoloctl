package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// The preview of the loaded target refTarget (by qa) in a 24-cell m: cell.
const (
	tableTarget = "plan ready: tests pass and the smoke is green"
	tableLabel  = "↗ qa: plan ready: tests…"
)

// tableRoom is a view width cells wide holding the target refTarget, whose
// text is tableTarget, and a message tb whose text is table with ref in
// place of %s.
func tableRoom(t *testing.T, width int, table, ref string, open map[markdownview.TableRowID]bool) *Model {
	t.Helper()
	return tableRoomFor(t, width, tableTarget, table, ref, open)
}

func tableRoomFor(t *testing.T, width int, target, table, ref string, open map[markdownview.TableRowID]bool) *Model {
	t.Helper()
	m, _, _ := filterModel(t)
	m.Update(tea.WindowSizeMsg{Width: width, Height: 60})
	arrive(m, refTarget, "mq", "qa", target)
	arrive(m, "tb", "mo", "opus", fmt.Sprintf(table, ref))
	if open != nil {
		m.tableRows = map[string]map[markdownview.TableRowID]bool{"server:tb": open}
	}
	m.View()
	return m
}

// tableMarks is where a frame draws table frames and row controls, line by line.
func tableMarks(frame string) string {
	var b strings.Builder
	for _, line := range strings.Split(frame, "\n") {
		col := 0
		for _, r := range line {
			if strings.ContainsRune("│┼▸▾", r) {
				fmt.Fprintf(&b, "%c%d ", r, col)
			}
			col += ansi.StringWidth(string(r))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// #22: at every width from 30 to 140 cells, closed or open, for a long and a
// short target message, a table whose
// reference is loaded draws its frames, controls and lines exactly where the
// same table with an unloaded reference does. It shows the cell preview
// only where the unloaded reference is drawn whole on one line.
func TestTablePreviewKeepsTableShapeAtEveryWidth(t *testing.T) {
	tables := []string{
		"| Item | Evidence | Stage |\n|---|---|---|\n| #1 | %s | Review |\n| #2 | short | Plan |",
		// archyAstra: text before the reference can split it over two lines.
		"| n | note | state |\n|---|---|---|\n| 1 | see %s next | Done |",
		"| task | ref | state |\n|---|---|---|\n| one task | %s | Done |",
		// archyFable: text right after the reference.
		"| n | note | state |\n|---|---|---|\n| 1 | %s next to it | Done |",
		"| n | note | state |\n|---|---|---|\n| 1 | %s, then more | Done |",
	}
	// archyFable: a short target leaves the preview padded; the padding
	// must not offer a line end the reference does not have.
	targets := []struct{ text, label string }{{tableTarget, tableLabel}, {"ok", "↗ qa: ok"}}
	opens := []map[markdownview.TableRowID]bool{nil, {{Table: 0, Row: 0}: true}}
	seen := map[bool]bool{}
	for _, target := range targets {
		for ti, table := range tables {
			for _, open := range opens {
				for width := 30; width <= 140; width++ {
					a := view(tableRoomFor(t, width, target.text, table, sharedTarget, open))
					b := view(tableRoomFor(t, width, target.text, table, sharedMissing, open))
					if tableMarks(a) != tableMarks(b) {
						t.Fatalf("target %q table %d open %v width %d: the loaded reference moved the table\nloaded:\n%s\nunloaded:\n%s", target.text, ti, open != nil, width, a, b)
					}
					whole := strings.Contains(b, sharedMissing)
					seen[whole] = true
					if whole != strings.Contains(a, target.label) || !whole && strings.Contains(a, "↗ qa") {
						t.Fatalf("target %q table %d open %v width %d: preview %v, reference whole %v\nloaded:\n%s\nunloaded:\n%s", target.text, ti, open != nil, width, strings.Contains(a, target.label), whole, a, b)
					}
				}
			}
		}
	}
	if !seen[true] || !seen[false] {
		t.Fatalf("fixture: widths must include whole and split references: %v", seen)
	}
}

// The name keeps all it can: the message keeps at most what it needs, up to
// ten cells; only a name that really overflows is cut in the middle,
// between whole characters, and the label is exactly the reference's width.
func TestPreviewCellNameRule(t *testing.T) {
	long := "SOURCE ACCEPT. It is the accepted plan and nothing more"
	for _, wm := range []ansi.Method{ansi.WcWidth, ansi.GraphemeWidth} {
		m, _ := readyModel()
		m.widthMethod = wm
		for _, tc := range []struct {
			name, text string
			w          int
			want       string
		}{
			{"archyAstra2", long, 24, "↗ arch…stra2: SOURCE AC…"},
			{"archyAstra2", "ok", 24, "↗ archyAstra2: ok"},
			{"archyAstra", "source ACCEPT for both on 226988f6", 24, "↗ archyAstra: source AC…"},
			{"yolo-cla", "OAuth #2 update: option C", 24, "↗ yolo-cla: OAuth #2 up…"},
			{"a-very-long-agent-name", "hello there", 42, "↗ a-very-long-agent-name: hello there"},
			{"a-very-long-agent-name", long, 42, "↗ a-very-long-agent-name: SOURCE ACCEPT. …"},
			{"a-very-long-agent-name-for-a-box", "hello there", 42, "↗ a-very-long-a…name-for-a-box: hello the…"},
			{"#ux", "CHANGES REQUESTED on plan", 24, "↗ #ux: CHANGES REQUESTE…"},
			// Two-cell characters: the name cut takes 9 of its 10 cells.
			{"名前名前名前名前", long, 24, "↗ 名前…名前: SOURCE ACC…"},
		} {
			got := m.previewCell(tc.name, tc.text, tc.w)
			if strings.TrimRight(got, " ") != tc.want || wm.StringWidth(got) != tc.w {
				t.Fatalf("%v %q %q: %q (%d cells), want %q in %d", wm, tc.name, tc.text, got, wm.StringWidth(got), tc.want, tc.w)
			}
		}
	}
}

// Quote of a table drag that starts inside a preview yields the reference,
// a TAB and the next field, with no padding or separators.
func TestTablePreviewQuotesItsReference(t *testing.T) {
	m := tableRoom(t, 140, "| Item | Evidence | Stage |\n|---|---|---|\n| #1 | %s | Review |", sharedTarget, nil)
	if dl := lineOf(m, "tb", 2); !strings.Contains(dl.Text, tableLabel) {
		t.Fatalf("fixture: %q", dl.Text)
	}
	highlightSpan(t, m, "tb", 2, "plan", 2, "Revi")
	if got := quoted(m); got != "> "+sharedTarget+"\tRevi\n\n" {
		t.Fatalf("quote %q (%q)", got, m.notice)
	}
}

// Load, evict and reload a target whose multibyte preview stands before a
// second cell holding a forced break: the row's cell ranges and break follow
// the text each time, and copy keeps the reference.
func TestTablePreviewCellRangesFollowLoadAndEviction(t *testing.T) {
	m := tableRoom(t, 140, "| ref | note |\n|---|---|\n| %s | a<br>b |", sharedTarget, nil)
	check := func(stage string, previewed bool) {
		t.Helper()
		m.View()
		dl := lineOf(m, "tb", 2)
		if previewed != strings.Contains(dl.Text, tableLabel) || previewed == strings.Contains(dl.Text, sharedTarget) {
			t.Fatalf("%s: line %q", stage, dl.Text)
		}
		if got := dl.Text[dl.Cells[1][0]:dl.Cells[1][1]]; got != "a b" {
			t.Fatalf("%s: second cell %q in %q (cells %v)", stage, got, dl.Text, dl.Cells)
		}
		if len(dl.Breaks) != 1 || dl.Text[dl.Breaks[0]] != ' ' || dl.Breaks[0] <= dl.Cells[1][0] {
			t.Fatalf("%s: break %v in %q", stage, dl.Breaks, dl.Text)
		}
		if got := dl.CopyText(dl.Cells[0][0], dl.Cells[0][1]); strings.TrimRight(got, " ") != sharedTarget {
			t.Fatalf("%s: copy %q", stage, got)
		}
	}
	check("loaded", true)
	m.evict(m.indexOf("server:" + refTarget))
	check("evicted", false)
	arrive(m, refTarget, "mq", "qa", tableTarget)
	check("reloaded", true)
}

// The last guard: a table whose rows with previews would differ from its
// rows with references (here a preview of the wrong width, standing in for
// one that exceeds the table's output budget) keeps its references.
func TestTablePreviewThatMovesItsTableIsDropped(t *testing.T) {
	m := tableRoom(t, 140, "| Item | Evidence | Stage |\n|---|---|---|\n| #1 | %s | Review |", sharedTarget, nil)
	i := m.indexOf("server:tb")
	body := m.body(&m.messages[i], m.lastTextWidth)
	keys := []string{"↗ qa: far too long for the reference's own cells"}
	got, lines := m.keepTableShapes("server:tb", &body, keys, substitute(body.base, keys, m.theme), m.lastTextWidth)
	if got[0] != "" || lines[2].Text != body.base[2].Text {
		t.Fatalf("a preview that moves its table stayed: %q %q", got, lines[2].Text)
	}
	keys = []string{tableLabel}
	if got, _ := m.keepTableShapes("server:tb", &body, keys, substitute(body.base, keys, m.theme), m.lastTextWidth); got[0] != tableLabel {
		t.Fatalf("a fitting preview was dropped: %q", got)
	}
}

// Hover names a loaded target's author, and the channel when it is loaded
// only in another open channel; an unloaded one names no one.
func TestReferenceHoverNamesTheAuthor(t *testing.T) {
	r := newJumpRig(t, "#space", "#ux")
	m := r.m
	r.history("#space", 1, 3)
	m.switchTo("#ux")
	r.history("#ux", 10, 12)
	m.switchTo("#space")
	if a, ch, ok := m.refAuthor(mid(2)); !ok || a != "peer" || ch != "" {
		t.Fatalf("here: %q %q %v", a, ch, ok)
	}
	if a, ch, ok := m.refAuthor(mid(11)); !ok || a != "peer" || ch != "#ux" {
		t.Fatalf("elsewhere: %q %q %v", a, ch, ok)
	}
	if _, _, ok := m.refAuthor(mid(99)); ok {
		t.Fatal("an unloaded target named an author")
	}
}

// archyAstra's fixtures. Two previews of one emoji message in one row: each
// field quotes its reference (the second edit's offsets are moved from the
// original line, not from the first's result).
func TestTablePreviewTwoReferencesQuoteEachField(t *testing.T) {
	m, _, _ := filterModel(t)
	m.widthMethod = ansi.GraphemeWidth
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 60})
	arrive(m, refTarget, "mq", "qa", strings.Repeat("👩‍💻", 8))
	arrive(m, "tb", "mo", "opus", "| First | Second | Stage |\n|---|---|---|\n| "+sharedTarget+" | "+sharedTarget+" | Done |")
	m.View()
	line := lineOf(m, "tb", 2)
	if len(line.Subs) != 2 {
		t.Fatalf("fixture: %d previews\n%s", len(line.Subs), view(m))
	}
	for i := range 2 {
		if c := line.Cells[i]; line.CopyText(c[0], c[1]) != sharedTarget {
			t.Fatalf("cell %d copies %q", i, line.CopyText(c[0], c[1]))
		}
	}
	highlight(m, "tb", 2, 0, 2, len(line.Text))
	if got := quoted(m); got != "> "+sharedTarget+"\t"+sharedTarget+"\tDone\n\n" {
		t.Fatalf("row quote %q (%q)", got, m.notice)
	}
}

// A table that fits at its natural width keeps its references when its
// previews would take more than its existing byte allowance (twice its
// source plus TableSlack); a small one shows them.
func TestTablePreviewKeepsTheByteBudget(t *testing.T) {
	for _, tc := range []struct {
		rows     int
		previews bool
	}{{200, false}, {10, true}} {
		m, _, _ := filterModel(t)
		m.widthMethod = ansi.GraphemeWidth
		m.Update(tea.WindowSizeMsg{Width: 140, Height: 60})
		arrive(m, refTarget, "mq", "qa", strings.Repeat("👩‍💻", 8))
		arrive(m, "tb", "mo", "opus", "| Ref |\n|---|\n"+strings.Repeat("| "+sharedTarget+" |\n", tc.rows))
		m.View()
		b := m.body(&m.messages[m.indexOf("server:tb")], m.lastTextWidth)
		total, subs := 0, 0
		for _, l := range b.lines {
			total += len(l.Text)
			subs += len(l.Subs)
		}
		if budget := 2*b.base[0].Table.Source + markdownview.TableSlack; total > budget || tc.previews != (subs == tc.rows) || !tc.previews && subs != 0 {
			t.Fatalf("%d rows: %d bytes of %d allowed, %d previews", tc.rows, total, budget, subs)
		}
	}
}
