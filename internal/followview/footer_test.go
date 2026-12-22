package followview

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// sized pads prefix with prose lines to exactly n bytes.
func sized(prefix string, n int) string {
	const line = "filler line of prose\n"
	pad := n - len(prefix)
	return prefix + strings.Repeat(line, pad/len(line)) + strings.Repeat("x", pad%len(line))
}

// footerAt resizes the pane to width columns, puts the pointer on hover (a
// new layout forgets it), and returns the footer without its padding.
func footerAt(t *testing.T, m *Model, width int, hover markdownview.Action) string {
	t.Helper()
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: width, Height: 12}); cmd != nil {
		drive(t, m, cmd)
	}
	m.hoverAction = hover
	return strings.TrimRight(footer(m), " ")
}

// copied copies lines with a highlight on screen (distinct ends on the first
// line, which every fixture has); SPEC r5's examples copy 12.
func copied(m *Model, lines int) {
	m.opts.Copy = func(string) tea.Cmd { return nil }
	m.selection = &selection{anchor: point{0, 0}, focus: point{0, 3}}
	m.copyText(strings.Repeat("line\n", lines-1) + "line")
}

// large puts a pane on an 8 MiB file's window, as SPEC r5's examples do,
// without reading 8 MiB: the footer reads only the snapshot's range.
func large(start int64) func(*Model) {
	return func(m *Model) {
		m.snapshot.Start, m.snapshot.End, m.snapshot.Size, m.snapshot.Large = start, start+WindowBytes, 8<<20, true
	}
}

// SPEC r5's footers and opus2's measured ones, at 80 columns and one less:
// the byte range and mode first, then whole segments up to the first that
// does not fit, with only a notice's first part cut.
func TestFollowFooterAt80And79Columns(t *testing.T) {
	markdown := sized(stepsFile, 12288) // a Show chip at the top
	text := sized("", 12288)
	for _, tc := range []struct {
		name    string
		file    string
		format  Format
		setup   func(*Model)
		hover   markdownview.Action
		at80    string
		at79    string
		cells80 int
	}{
		{
			name: "hover on a file link", file: markdown, format: Markdown,
			hover:   markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "docs/digests/follow-view.md"},
			at80:    "bytes 0–12288/12288 · reading · click opens Follow · docs/digests/follow-view.md",
			at79:    "bytes 0–12288/12288 · reading · click opens Follow",
			cells80: 80,
		},
		{
			name: "copied, then Show focused", file: markdown, format: Markdown,
			setup: func(m *Model) {
				copied(m, 12)
				key(m, tea.KeyTab, 0)
				if m.chipFocus.Kind != markdownview.IntentLocalFile {
					t.Fatal("Tab focused no Show chip")
				}
			},
			at80:    "bytes 0–12288/12288 · reading · Copied 12 lines of displayed text",
			at79:    "bytes 0–12288/12288 · reading · Copied 12 lines of displayed text",
			cells80: 65,
		},
		{
			name: "text, reading", file: text, format: Text,
			at80:    "bytes 0–12288/12288 · reading · f/End follow · text · q quit · Ctrl+S source",
			at79:    "bytes 0–12288/12288 · reading · f/End follow · text · q quit · Ctrl+S source",
			cells80: 76,
		},
		{
			name: "text, following", file: text, format: Text,
			setup:   func(m *Model) { m.following = true },
			at80:    "bytes 0–12288/12288 · following · text · q quit · Ctrl+S source · y copy",
			at79:    "bytes 0–12288/12288 · following · text · q quit · Ctrl+S source · y copy",
			cells80: 72,
		},
		{
			name: "8 MiB, open", file: text, format: Text,
			setup:   large(0),
			at80:    "bytes 0–1048576/8388608 · reading · f/End follow · plain 1 MiB window · q quit",
			at79:    "bytes 0–1048576/8388608 · reading · f/End follow · plain 1 MiB window · q quit",
			cells80: 78,
		},
		{
			name: "8 MiB, End on its way", file: text, format: Text,
			setup: func(m *Model) {
				large(0)(m)
				m.following, m.jump = true, jumpEnd
			},
			at80:    "bytes 0–1048576/8388608 · loading end · plain 1 MiB window · q quit · y copy",
			at79:    "bytes 0–1048576/8388608 · loading end · plain 1 MiB window · q quit · y copy",
			cells80: 76,
		},
		{
			name: "8 MiB, last window, following", file: text, format: Text,
			setup: func(m *Model) {
				large(7340032)(m)
				m.following = true
			},
			at80:    "bytes 7340032–8388608/8388608 · following · plain 1 MiB window · q quit · y copy",
			at79:    "bytes 7340032–8388608/8388608 · following · plain 1 MiB window · q quit",
			cells80: 80,
		},
		{
			name: "8 MiB, Home after a copy", file: text, format: Text,
			setup: func(m *Model) {
				large(7340032)(m)
				m.jump = jumpTop
				copied(m, 12)
			},
			at80:    "bytes 7340032–8388608/8388608 · loading start · Copied 12 lines of displayed te…",
			at79:    "bytes 7340032–8388608/8388608 · loading start · Copied 12 lines of displayed t…",
			cells80: 80,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ansi.StringWidth(tc.at80); got != tc.cells80 {
				t.Fatalf("the case's own footer is %d cells, not %d", got, tc.cells80)
			}
			var m *Model
			if tc.format == Markdown {
				m, _ = commandModel(t, tc.file)
			} else {
				m, _ = fileModel(t, tc.file, tc.format)
			}
			if tc.setup != nil {
				tc.setup(m)
			}
			if got := footerAt(t, m, 80, tc.hover); got != tc.at80 {
				t.Errorf("80 columns:\n got %q\nwant %q", got, tc.at80)
			}
			if got := footerAt(t, m, 79, tc.hover); got != tc.at79 {
				t.Errorf("79 columns:\n got %q\nwant %q", got, tc.at79)
			}
		})
	}
}

// Esc clears the highlight only when there is one and no focused control
// takes Esc first. A focused control's action follows the notice.
func TestFollowFooterOffersEscOnlyForAHighlight(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	copied(m, 2)
	steps := []struct {
		when, want string
		act        func()
	}{
		{"highlight", "bytes 0–43/43 · reading · Copied 2 lines of displayed text · Esc clears the highlight · f/End follow · Markdown · q quit", nil},
		{"Show focused", "bytes 0–43/43 · reading · Copied 2 lines of displayed text · Enter shows · Esc · f/End follow · Markdown · q quit", func() { key(m, tea.KeyTab, 0) }},
		{"focus cleared", "bytes 0–43/43 · reading · Copied 2 lines of displayed text · Esc clears the highlight · f/End follow · Markdown · q quit", func() { key(m, tea.KeyEscape, 0) }},
		{"no highlight", "bytes 0–43/43 · reading · Copied 2 lines of displayed text · f/End follow · Markdown · q quit · Ctrl+S source · y copy", func() { m.clearSelection() }},
		{"cleared", "bytes 0–43/43 · reading · f/End follow · Markdown · q quit · Ctrl+S source · y copy · r refresh", func() { m.selection = &selection{}; key(m, tea.KeyEscape, 0) }},
	}
	for _, s := range steps {
		if s.act != nil {
			s.act()
		}
		if got := footerAt(t, m, 120, markdownview.Action{}); got != s.want {
			t.Fatalf("%s:\n got %q\nwant %q", s.when, got, s.want)
		}
	}
	if w := ansi.StringWidth(steps[0].want); w != 120 {
		t.Fatalf("the first footer is %d cells, not an exact fit", w)
	}
}

// Outside the TUI a file link cannot open, so its hint promises nothing.
func TestFollowFooterOutsideTheTUIHasNoFileLinkHint(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	link := markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "plan.md"}
	if got := footerAt(t, m, 120, link); !strings.Contains(got, "click opens Follow · plan.md") {
		t.Fatalf("inside the TUI: %q", got)
	}
	m.opts.OpenFile = nil
	if got, want := footerAt(t, m, 120, link), footerAt(t, m, 120, markdownview.Action{}); got != want {
		t.Fatalf("outside the TUI:\n got %q\nwant %q", got, want)
	}
}

// The pointer's target wins over the focused control: its whole action, then
// its whole destination, which is never split at a " · " of its own.
func TestFollowFooterPointerWinsAndKeepsItsDestinationWhole(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	key(m, tea.KeyTab, 0)
	url := markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.com/a · b"}
	full := "bytes 0–43/43 · reading · opening links is off (seams.browser) · https://example.com/a · b"
	if got := footerAt(t, m, ansi.StringWidth(full), url); got != full {
		t.Fatalf("exact fit:\n got %q\nwant %q", got, full)
	}
	if got := footerAt(t, m, ansi.StringWidth(full)-1, url); got != "bytes 0–43/43 · reading · opening links is off (seams.browser)" {
		t.Fatalf("one cell less: %q", got)
	}
}

// The mark of a hint with no row comes right after the mode, before a
// notice, whose first part then takes the room left.
func TestFollowFooterMarkComesBeforeTheNotice(t *testing.T) {
	m, _ := commandModel(t, stepsFile)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 40, Height: 2})
	applyWork(t, m, cmd)
	key(m, tea.KeyTab, 0)
	if got := strings.TrimRight(footer(m), " "); got != "bytes 0–43/43 · reading · ▤ …" {
		t.Fatalf("mark: %q", got)
	}
	m.notice = "Copied displayed text"
	if got := strings.TrimRight(footer(m), " "); got != "bytes 0–43/43 · reading · ▤ … · Copied …" {
		t.Fatalf("mark and notice: %q", got)
	}
}

// Before the first read the footer still starts with Loading.
func TestFollowFooterWhileLoading(t *testing.T) {
	m := New(context.Background(), Options{Reader: HostReader{Path: "/nonexistent"}, Path: "/nonexistent"})
	t.Cleanup(m.Close)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	if got, want := strings.TrimRight(footer(m), " "), "Loading · bytes 0–0/0 · reading · f/End follow · text · q quit · Ctrl+S source"; got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// fitFooter at an exact fit and one cell less, with wide and joined
// graphemes measured by the pane's width method, and the notice's cut.
func TestFitFooter(t *testing.T) {
	const head = "bytes 0–1/1 · reading" // 21 cells
	seg := func(text string) footerSegment { return footerSegment{text: text} }
	cut := func(text string) footerSegment { return footerSegment{text: text, shorten: true} }
	for _, tc := range []struct {
		name  string
		wm    ansi.Method
		width int
		segs  []footerSegment
		want  string
	}{
		{"wide glyphs, exact fit", ansi.GraphemeWidth, 31, []footerSegment{seg("文書.md")}, head + " · 文書.md"},
		{"wide glyphs, one cell less", ansi.GraphemeWidth, 30, []footerSegment{seg("文書.md")}, head},
		{"joined grapheme, grapheme widths", ansi.GraphemeWidth, 26, []footerSegment{seg("👩‍💻")}, head + " · 👩‍💻"},
		{"joined grapheme, wcwidth", ansi.WcWidth, 26, []footerSegment{seg("👩‍💻")}, head},
		{"never skips ahead to a shorter key", ansi.GraphemeWidth, 30, []footerSegment{seg("f/End follow"), seg("q")}, head},
		{"no dangling separator", ansi.GraphemeWidth, 23, []footerSegment{seg("q")}, head},
		{"head alone wider than the pane", ansi.GraphemeWidth, 10, []footerSegment{seg("q")}, head},
		{"notice whole, then stop", ansi.GraphemeWidth, 39, []footerSegment{cut("Copied 12 lines"), seg("Esc clears")}, head + " · Copied 12 lines"},
		{"notice cut, nothing after", ansi.GraphemeWidth, 38, []footerSegment{cut("Copied 12 lines"), seg("q")}, head + " · Copied 12 lin…"},
		{"notice down to its ellipsis", ansi.GraphemeWidth, 25, []footerSegment{cut("Copied 12 lines"), seg("q")}, head + " · …"},
		{"no room for the ellipsis", ansi.GraphemeWidth, 24, []footerSegment{cut("Copied 12 lines"), seg("q")}, head},
		{"notice cut inside a wide glyph", ansi.GraphemeWidth, 28, []footerSegment{cut("文書文書")}, head + " · 文…"},
		{"a later part is whole or absent", ansi.GraphemeWidth, 50, []footerSegment{cut("Copied 12 lines"), seg("Esc clears the highlight")}, head + " · Copied 12 lines"},
		{"line breaks shown as spaces", ansi.GraphemeWidth, 80, []footerSegment{cut("a\nb")}, head + " · a b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := fitFooter(tc.wm, tc.width, head, tc.segs)
			if got != tc.want {
				t.Fatalf("got %q\nwant %q", got, tc.want)
			}
			if w := tc.wm.StringWidth(got); w > tc.width && got != head {
				t.Fatalf("%d cells in %d", w, tc.width)
			}
		})
	}
}

// Review F1 (r5): a click leaves both ends of the selection on one point,
// which highlights nothing. Only an actual drag offers Esc; a code Copy
// button and a plain click show their outcome without it, and so does a
// highlight while a diagram takes Esc first.
func TestFollowFooterEscHintNeedsARealHighlight(t *testing.T) {
	m, _ := fileModel(t, "alpha beta\n\n| A | B |\n|---|---|\n| x | y |\n\n```go\nfmt.Println(1)\n```", Markdown)
	footerAt(t, m, 120, markdownview.Action{})
	var copies []string
	m.opts.Copy = func(text string) tea.Cmd { copies = append(copies, text); return nil }
	drag := func(x0, y0, x1, y1 int) {
		m.Update(tea.MouseClickMsg(tea.Mouse{X: x0, Y: y0, Button: tea.MouseLeft}))
		if x1 != x0 || y1 != y0 {
			m.Update(tea.MouseMotionMsg(tea.Mouse{X: x1, Y: y1, Button: tea.MouseLeft}))
		}
		m.Update(tea.MouseReleaseMsg(tea.Mouse{X: x1, Y: y1, Button: tea.MouseLeft}))
	}
	rowOf := func(text string) int {
		for y, line := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(line, text) {
				return y
			}
		}
		t.Fatalf("no row shows %q:\n%s", text, m.View().Content)
		return 0
	}
	drag(0, rowOf("A │ B"), 6, rowOf("x │ y"))
	if len(copies) != 1 || !strings.Contains(footer(m), "Copied 2 lines of displayed text · "+escClears) {
		t.Fatalf("drag: copies %q, footer %q", copies, footer(m))
	}
	m.diagramPan.ID = "d"
	m.diagramPosition = map[string]markdownview.DiagramPosition{"d": {}}
	if strings.Contains(footer(m), escClears) {
		t.Fatalf("a diagram takes Esc first: %q", footer(m))
	}
	m.diagramPan.ID = ""
	label := rowOf("copy")
	x := strings.Index(ansi.Strip(strings.Split(m.View().Content, "\n")[label]), "copy")
	drag(x, label, x, label)
	if len(copies) != 2 || copies[1] != "fmt.Println(1)\n" {
		t.Fatalf("Copy button: %q", copies)
	}
	if got := footer(m); !strings.Contains(got, "· Copied 2 lines of displayed text · f/End follow") {
		t.Fatalf("Copy button: %q", got)
	}
	drag(2, 0, 2, 0)
	if got := footer(m); strings.Contains(got, escClears) {
		t.Fatalf("plain click: %q", got)
	}
}
