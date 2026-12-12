package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
)

type followHostSink struct {
	t        *testing.T
	vt       *terminal.Terminal
	out      bytes.Buffer
	renderer *uv.TerminalRenderer
}

func newFollowHostSink(t *testing.T, model *model, mode string) *followHostSink {
	t.Helper()
	vt, err := terminal.New(model.height, model.width, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vt.Close() })
	sink := &followHostSink{t: t, vt: vt}
	sink.renderer = uv.NewTerminalRenderer(&sink.out, []string{"TERM=xterm-kitty"})
	sink.renderer.SetFullscreen(true)
	sink.renderer.SetColorProfile(colorprofile.TrueColor)
	sink.renderer.Resize(model.width, model.height)
	sink.renderer.Erase()
	writeVS16VT(t, vt, "\x1b[?2027"+mode)
	return sink
}

func (s *followHostSink) draw(content string, width, height int, method ansi.Method) *uv.ScreenBuffer {
	s.t.Helper()
	buf := uv.NewScreenBuffer(width, height)
	buf.Method = method
	uv.NewStyledString(content).Draw(buf, buf.Bounds())
	s.renderer.SetWidthMethod(method)
	s.renderer.SetGraphemeWidth(method == ansi.GraphemeWidth)
	s.renderer.Render(buf.RenderBuffer)
	if err := s.renderer.Flush(); err != nil {
		s.t.Fatal(err)
	}
	if bytes.IndexByte(s.out.Bytes(), 0) >= 0 {
		s.t.Fatal("width hint reached the terminal wire")
	}
	writeVS16VT(s.t, s.vt, s.out.String())
	s.out.Reset()
	return &buf
}

func writeVS16VT(t *testing.T, vt *terminal.Terminal, text string) {
	t.Helper()
	if _, err := vt.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
}

func vs16Line(t *testing.T, vt *terminal.Terminal, y int) string {
	t.Helper()
	lines, err := vt.Lines(false, true, y, 1)
	if err != nil || len(lines) != 1 {
		t.Fatalf("read physical row %d: %q, %v", y, lines, err)
	}
	return lines[0]
}

// assertCells overwrites each expected physical column in an independent
// snapshot. Re-parsing a row's text would apply a width policy of its own.
func (s *followHostSink) assertCells(y int, want map[int]string) {
	s.t.Helper()
	snapshot, err := s.vt.Snapshot()
	if err != nil {
		s.t.Fatal(err)
	}
	for x, glyph := range want {
		probe, err := terminal.RestoreSnapshot(s.t.Context(), snapshot, nil)
		if err != nil {
			s.t.Fatal(err)
		}
		before := vs16Line(s.t, probe, y)
		writeVS16VT(s.t, probe, ansi.CursorPosition(x+1, y+1)+"#")
		after := vs16Line(s.t, probe, y)
		_ = probe.Close()
		if strings.Count(before, glyph) == 0 || strings.Count(after, glyph) != strings.Count(before, glyph)-1 {
			s.t.Errorf("physical cell (%d,%d) did not contain %q: before %q, after %q", x, y, glyph, before, after)
		}
	}
}

func setVS16FollowPane(p *panes.Pane) {
	p.Args = []string{"follow", "--host", "/workdir/BOARD.md"}
	p.Command = "yoloctl follow --host /workdir/BOARD.md"
}

func writeVS16Pane(t *testing.T, s *term.Session, y int, text string) {
	t.Helper()
	if _, err := s.Write([]byte(ansi.CursorPosition(1, y+1) + ansi.EraseLineRight + text)); err != nil {
		t.Fatal(err)
	}
}

func TestHostCompatibilityFollowVS16(t *testing.T) {
	const w, h = 63, 18
	cases := []struct{ left, right string }{
		{"hi", "A⏸️Q"},
		{"▶️ dev", "A⏸️Q"},
		{"▶️", "A⏸️Q"},
		{"▶️ ▶️ dev", "A⏸️Q"},
		{"▶️ dev", "A..Q"},
		{"é▶️\x1b[7m Q\x1b[m", "A⏸️Q"},
	}
	for _, mode := range []string{"h", "l"} {
		t.Run("sink-2027-"+mode, func(t *testing.T) {
			m := newTestModel(t, w, h)
			a := paneSession(t, m.viewRows(), w, "sleep", "120")
			b := paneSession(t, m.viewRows(), w, "sleep", "120")
			tab := splitTab(t, m, a, b)
			left, right := tab.Layout.Panes()[0], tab.Layout.Panes()[1]
			setVS16FollowPane(right)
			if left.Rect().W != 31 || right.Rect().X != 32 || m.hostGraphemes {
				t.Fatalf("wrong fixture: %v %v", left.Rect(), right.Rect())
			}
			fillLeft := func(y int, text string) {
				pad := left.Rect().W - ansi.GraphemeWidth.StringWidth(text)
				writeVS16Pane(t, a, y, strings.Repeat("x", pad)+text)
			}
			for y, tc := range cases {
				fillLeft(y, tc.left)
				writeVS16Pane(t, b, y, tc.right)
			}
			sink := newFollowHostSink(t, m, mode)
			check := func(rows int) {
				t.Helper()
				content := m.View().Content
				if !strings.ContainsRune(content, 0) {
					t.Fatal("fallback View omitted its continuation hints")
				}
				buf := sink.draw(content, w, h, ansi.WcWidth)
				edge := left.Rect().W
				if rows == len(cases) && buf.CellAt(edge-2, m.tabTop()+5).Style.Attrs&uv.AttrReverse == 0 {
					t.Fatal("selected space lost reverse video at the planned column")
				}
				for y := 0; y < rows; y++ {
					if _, ok := tab.Layout.BorderAt(edge, y); !ok {
						t.Fatalf("column %d is not a border on row %d", edge, y)
					}
					for _, localX := range []int{0, 3} {
						if p, x, py := tab.Layout.At(edge+1+localX, y); p != right || x != localX || py != y {
							t.Fatalf("wrong right-pane hit: pane=%p x=%d y=%d", p, x, py)
						}
					}
					sink.assertCells(m.tabTop()+y, map[int]string{edge: "│", edge + 1: "A", edge + 4: "Q"})
				}
			}
			check(len(cases))
			fillLeft(0, "▶️ dev")
			check(1)
			if !tab.Layout.ResizeFocused(panes.Left, 3) {
				t.Fatal("could not move the divider")
			}
			m.layoutTab(tab)
			if left.Rect().W == 31 {
				t.Fatal("divider did not move")
			}
			fillLeft(0, "▶️")
			check(1)
		})
	}
}

func TestHostCompatibilityFollowBesideTitleBar(t *testing.T) {
	const w, h = 63, 24
	m := newTestModel(t, w, h)
	a := paneSession(t, m.viewRows(), w, "sleep", "120")
	b := paneSession(t, m.viewRows(), w, "sleep", "120")
	tab := splitTab(t, m, a, b)
	left, right := tab.Layout.Panes()[0], tab.Layout.Panes()[1]
	setVS16FollowPane(right)
	left.Command = "left ▶️"
	tab.Layout.SetFocus(left)
	if err := tab.Layout.Split(false, &panes.Pane{Command: "bottom"}); err != nil {
		t.Fatal(err)
	}
	tab.Layout.SetFocus(right)
	m.layoutTab(tab)
	titleRow := left.Bar().Y
	if titleRow >= right.Rect().H {
		t.Fatalf("left title row %d does not intersect right content %v", titleRow, right.Rect())
	}
	writeVS16Pane(t, b, titleRow, "A⏸️Q")
	content := m.View().Content
	row := strings.Split(content, "\n")[m.tabTop()+titleRow]
	// The zero method is the layout's default (grapheme-width) title
	// renderer. Its two allocated cells survive, just like the Follow cell.
	if !strings.Contains(row, "▶️\x00") || !strings.Contains(row, "⏸️\x00") {
		t.Fatalf("lost an allocated width on the title row: %q", row)
	}
	for _, mode := range []string{"h", "l"} {
		sink := newFollowHostSink(t, m, mode)
		buf := sink.draw(content, w, h, ansi.WcWidth)
		edge, y := right.Rect().X-1, m.tabTop()+titleRow
		border := buf.CellAt(edge, y).Content
		if border != "├" && border != "┤" && border != "┼" && border != "│" {
			t.Fatalf("unexpected divider %q at %d", border, edge)
		}
		sink.assertCells(y, map[int]string{edge: border, edge + 1: "A", edge + 4: "Q"})
	}
}

func TestHostCompatibilityFollowHintsStayOnIntersectingRows(t *testing.T) {
	const w, h = 63, 24
	m := newTestModel(t, w, h)
	a := paneSession(t, m.viewRows(), w, "sleep", "120")
	b := paneSession(t, m.viewRows(), w, "sleep", "120")
	tab := splitTab(t, m, a, b)
	right := tab.Layout.Panes()[1]
	setVS16FollowPane(right)
	if err := tab.Layout.Split(false, &panes.Pane{Command: "bottom"}); err != nil {
		t.Fatal(err)
	}
	m.layoutTab(tab)
	otherRow := right.Bar().Y + 1
	writeVS16Pane(t, a, 0, "L▶️Q")
	writeVS16Pane(t, a, otherRow, "L▶️Q")
	writeVS16Pane(t, b, 0, "ASCII only")
	rows := strings.Split(m.View().Content, "\n")
	y := m.tabTop()
	if !strings.Contains(rows[y], "▶️\x00") || strings.ContainsRune(rows[y+otherRow], 0) {
		t.Fatalf("unexpected scope: marked row=%q unrelated row=%q", rows[y], rows[y+otherRow])
	}
}

func TestHostCompatibilityUndividedFollowVS16(t *testing.T) {
	const w, h = 48, 12
	for _, mode := range []string{"h", "l"} {
		t.Run("sink-2027-"+mode, func(t *testing.T) {
			m := newTestModel(t, w, h)
			s := frameTestTab(t, m)
			setVS16FollowPane(m.tabs.Focused())
			writeVS16Pane(t, s, 0, "é▶️"+ansi.SetHyperlink("https://example.test/target")+"\x1b[7m Q\x1b[m"+ansi.ResetHyperlink()+" │ R")
			writeVS16Pane(t, s, 1, "\u0601"+"1▶️ ABC")
			writeVS16Pane(t, s, 2, strings.Repeat("x", w-3)+"▶️Z")
			writeVS16Pane(t, s, 3, strings.Repeat("x", w-1)+"▶️")
			writeVS16Pane(t, s, 4, "L▶️Q│ R")
			sink := newFollowHostSink(t, m, mode)
			content := m.View().Content
			rows := strings.Split(content, "\n")
			y := m.tabTop()
			buf := sink.draw(content, w, h, ansi.WcWidth)
			if c := buf.CellAt(4, y); c.Content != "Q" || c.Link.URL != "https://example.test/target" || c.Style.Attrs&uv.AttrReverse == 0 {
				t.Fatalf("link or selection lost: %+v", c)
			}
			sink.assertCells(y, map[int]string{4: "Q", 6: "│", 8: "R"})
			sink.assertCells(y+2, map[int]string{w - 1: "Z"})
			sink.assertCells(y+4, map[int]string{3: "Q", 4: "│", 6: "R"})
			if !strings.Contains(vs16Line(t, sink.vt, y+1), "▶") {
				t.Fatal("cursor reposition covered the arrow after a Prepend character")
			}
			if strings.ContainsRune(rows[y+3], 0) {
				t.Fatal("clipped glyph carried a continuation")
			}
			// A popup over another cell preserves the whole cluster and its
			// hyperlink, while one covering a continuation clears the cluster.
			rows[y] = spliceRow(rows[y], "!", 5, 1, w)
			if !strings.ContainsRune(rows[y], 0) {
				t.Fatal("popup dropped the surviving continuation")
			}
			buf = sink.draw(strings.Join(rows, "\n"), w, h, ansi.WcWidth)
			if buf.CellAt(4, y).Link.URL != "https://example.test/target" {
				t.Fatal("popup dropped adjacent hyperlink")
			}
			sink.assertCells(y, map[int]string{4: "Q", 5: "!", 6: "│"})
			rows[y] = spliceRow(rows[y], "!", 2, 1, w)
			if strings.ContainsRune(rows[y], 0) || strings.Contains(rows[y], "▶") {
				t.Fatal("popup kept a cut glyph or its hint")
			}
			m.Update(tea.ModeReportMsg{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet})
			grapheme := m.View().Content
			if strings.ContainsRune(grapheme, 0) {
				t.Fatal("negotiated grapheme View still marked the display")
			}
			if mode == "h" {
				sink.draw(grapheme, w, h, ansi.GraphemeWidth)
				sink.assertCells(y, map[int]string{4: "Q", 6: "│", 8: "R"})
			}
			m.tabs.Focused().Args = nil
			m.hostGraphemes = false
			if strings.ContainsRune(m.View().Content, 0) {
				t.Fatal("plain View received Follow's hints")
			}
		})
	}
}
