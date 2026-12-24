package chatui

import (
	"bytes"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/terminal"
)

func styledGraphemeMessage(t testing.TB) string {
	t.Helper()
	body, err := os.ReadFile("../markdownview/testdata/styled-grapheme-message.md")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(body), "\n")
}

func graphemeTestRenderer(out *bytes.Buffer, method ansi.Method, profile colorprofile.Profile) *uv.TerminalRenderer {
	r := uv.NewTerminalRenderer(out, []string{"TERM=xterm-256color"})
	r.SetFullscreen(true)
	r.SetColorProfile(profile)
	r.SetWidthMethod(method)
	r.SetGraphemeWidth(method == ansi.GraphemeWidth)
	return r
}

func graphemeTestScreen(text string, width int, method ansi.Method) *uv.RenderBuffer {
	screen := uv.NewRenderBuffer(width, 1)
	screen.Buffer = bufferRow(text, width, method).Buffer
	return screen
}

func graphemeTestGrid(t *testing.T, width int, method ansi.Method) *terminal.Terminal {
	t.Helper()
	vt, err := terminal.New(1, width, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vt.Close() })
	mode := ansi.ResetMode(ansi.ModeUnicodeCore)
	if method == ansi.GraphemeWidth {
		mode = ansi.SetMode(ansi.ModeUnicodeCore)
	}
	writeGraphemeGrid(t, vt, []byte(mode))
	return vt
}

func writeGraphemeGrid(t *testing.T, vt *terminal.Terminal, output []byte) {
	t.Helper()
	if _, err := vt.Write(output); err != nil {
		t.Fatal(err)
	}
}

func graphemeGridRow(t *testing.T, vt *terminal.Terminal, plain bool) string {
	t.Helper()
	lines, err := vt.Lines(false, plain, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	return lines[0]
}

// Probe a real cell address in the Ghostty grid. Width measurement of the
// exported text could repeat the same error as measuring a stripped row.
func assertGraphemeGridColumn(t *testing.T, vt *terminal.Terminal, x int, glyph string) {
	t.Helper()
	row := graphemeGridRow(t, vt, true)
	writeGraphemeGrid(t, vt, []byte(ansi.CursorPosition(x+1, 1)+"#"))
	if strings.Count(graphemeGridRow(t, vt, true), glyph) != strings.Count(row, glyph)-1 {
		t.Fatalf("%q did not occupy column %d in %q", glyph, x, row)
	}
}

func paintGraphemeGrid(t *testing.T, r *uv.TerminalRenderer, out *bytes.Buffer, vt *terminal.Terminal, screen *uv.RenderBuffer) {
	t.Helper()
	r.Render(screen)
	if err := r.Flush(); err != nil {
		t.Fatal(err)
	}
	writeGraphemeGrid(t, vt, out.Bytes())
	out.Reset()
}

func TestStyledGraphemeRepaintPreservesInk(t *testing.T) {
	for _, tc := range []struct {
		name, row, ink, glyph string
		width, column         int
	}{
		{"short gap", "\u0601١\u0601٢ X│§", "\u0601١\u0601٢X│§", "X", 32, 5},
		{"sufficient gap", "\u0601١\u0601٢  X│§", "\u0601١\u0601٢X│§", "X", 32, 4},
		{"accent at lower right", "abcde\u0301", "abcde\u0301", "e\u0301", 5, 4},
		{"accent after guarded prefix", "\u0601١ abce\u0301", "\u0601١abce\u0301", "e\u0301", 6, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := graphemeTestRenderer(&out, ansi.WcWidth, colorprofile.Ascii)
			vt := graphemeTestGrid(t, tc.width, ansi.WcWidth)
			screen := graphemeTestScreen(tc.row, tc.width, ansi.WcWidth)
			r.Erase()
			paintGraphemeGrid(t, r, &out, vt, screen)
			if got := graphemeGridRow(t, vt, true); strings.ReplaceAll(got, " ", "") != tc.ink {
				t.Fatalf("grid %q, want nonblank glyphs %q", got, tc.ink)
			}
			assertGraphemeGridColumn(t, vt, tc.column, tc.glyph)
		})
	}
}

// The full message from m:URW9bG5kRnehX5DPuM1sAA, with the roster open.
// These rows include the bold header, rule and both body rows.
func TestStyledGraphemeMessageColumns(t *testing.T) {
	message := styledGraphemeMessage(t)
	for _, mode := range []struct {
		name   string
		report ansi.ModeSetting
	}{{"wcwidth", ansi.ModePermanentlyReset}, {"grapheme", ansi.ModeReset}} {
		t.Run(mode.name, func(t *testing.T) {
			for _, profile := range []colorprofile.Profile{colorprofile.Ascii, colorprofile.TrueColor} {
				t.Run(profile.String(), func(t *testing.T) {
					m, _ := readyModel()
					m.rosterOpen = true
					reportWidth(m, mode.report)
					m.Update(IncomingMsg{Message: Message{ID: "styled-grapheme-message", Nick: "coordinator", Text: message}})

					wantRows := []string{"A table row in follow ending", "┼" + strings.Repeat("─", 20),
						"the right border sits", "the border lines up"}
					for _, want := range wantRows {
						t.Run(want, func(t *testing.T) {
							m.Update(tea.WindowSizeMsg{Width: 150, Height: 34})
							var out bytes.Buffer
							r := graphemeTestRenderer(&out, m.widthMethod, profile)
							vt := graphemeTestGrid(t, m.width+16, m.widthMethod)
							r.Resize(m.width+16, 1)

							check := func(sentinel string) {
								t.Helper()
								var row string
								for _, line := range strings.Split(m.View().Content, "\n") {
									if strings.Contains(ansi.Strip(line), want) {
										row = line
										break
									}
								}
								if row == "" {
									t.Fatal("fixture row missing")
								}
								screen := graphemeTestScreen(row+ansi.ResetStyle+sentinel, m.width+16, m.widthMethod)
								rail := m.layout.transcriptX - 1 // the panel's divider, left of the messages
								if cell := screen.CellAt(rail, 0); cell == nil || cell.Content != "│" {
									t.Fatalf("unexpected layout rail at %d: %+v", rail, cell)
								}
								if cell := screen.CellAt(m.width, 0); cell == nil || cell.Content != sentinel {
									t.Fatalf("unexpected layout sentinel at %d: %+v", m.width, cell)
								}
								screen.TouchLine(0, 0, screen.Width())
								paintGraphemeGrid(t, r, &out, vt, screen)
								ink := graphemeGridRow(t, vt, true)
								if strings.Count(ink, "│") != strings.Count(ansi.Strip(row), "│") {
									t.Fatalf("grid lost a divider: %q", ink)
								}
								if strings.Contains(want, "right border") && !strings.Contains(strings.ReplaceAll(ink, " ", ""), "│\u0601١٢│") {
									t.Fatalf("grid lost styled code glyphs: %q", ink)
								}
								if strings.Contains(want, "─") && strings.Count(ink, "─") != strings.Count(ansi.Strip(row), "─") {
									t.Fatalf("grid lost a rule cell: %q", ink)
								}
								if profile == colorprofile.TrueColor && strings.Contains(want, "right border") {
									styled := graphemeGridRow(t, vt, false)
									// The grid writes the code span's shade after its
									// color, as separate tokens.
									var codeStyle string
									for _, cell := range screen.Line(0) {
										if strings.ContainsRune(cell.Content, '١') {
											fg, bg := uv.Style{Fg: cell.Style.Fg}, uv.Style{Bg: cell.Style.Bg}
											codeStyle = fg.String() + bg.String()
											break
										}
									}
									if codeStyle == "" || codeStyle == ansi.ResetStyle+ansi.ResetStyle || !strings.Contains(styled, codeStyle+"│ \u0601١٢") {
										t.Fatalf("code span lost the style boundary: %q", styled)
									}
								}
								state, err := vt.Snapshot()
								if err != nil {
									t.Fatal(err)
								}
								probe, err := terminal.RestoreSnapshot(t.Context(), state, nil)
								if err != nil {
									t.Fatal(err)
								}
								defer func() { _ = probe.Close() }()
								if strings.ContainsRune(want, '┼') {
									for x := m.width - 1; x > rail; x-- {
										if screen.CellAt(x, 0).Content == "─" {
											assertGraphemeGridColumn(t, probe, x, "─")
											break
										}
									}
								}
								assertGraphemeGridColumn(t, probe, rail, "│")
								assertGraphemeGridColumn(t, probe, m.width, sentinel)
							}
							r.Erase()
							check("§")
							check("¶")
							m.Update(tea.WindowSizeMsg{Width: 154, Height: 34})
							if err := vt.Resize(1, m.width+16); err != nil {
								t.Fatal(err)
							}
							r.Resize(m.width+16, 1)
							check("§")
						})
					}
				})
			}
		})
	}
}

func TestStyledGraphemeMessageQuote(t *testing.T) {
	m := quoteModel(t, styledGraphemeMessage(t))
	lines := m.body(&m.messages[m.indexOf("server:q")], 100).lines
	for i, line := range lines {
		if strings.Contains(line.Text, "│ \u0601١٢ │") {
			highlightText(t, m, "q", i, "│ \u0601١٢ │")
			if got := quoted(m); got != "> │ \u0601١٢ │\n\n" {
				t.Fatalf("quote %q", got)
			}
			return
		}
	}
	t.Fatal("message code span missing in copy geometry")
}

func BenchmarkGraphemeFrame(b *testing.B) {
	m, _ := readyModel()
	m.rosterOpen = true
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 34})
	reportWidth(m, ansi.ModePermanentlyReset)
	m.Update(IncomingMsg{Message: Message{ID: "styled-grapheme-message", Nick: "coordinator", Text: styledGraphemeMessage(b)}})
	var chatRow string
	for _, row := range strings.Split(m.View().Content, "\n") {
		if strings.Contains(row, "\u0601١٢") {
			chatRow = row
			break
		}
	}
	if chatRow == "" {
		b.Fatal("missing table row")
	}
	for _, tc := range []struct {
		name, row string
		height    int
	}{
		{"ASCII", strings.Repeat("ordinary agent output ", 6), 30},
		{"chat", chatRow, 1},
		{"dense", strings.Repeat("e\u0301\u0601١界▶️   ", 15), 30},
		{"combining-only", strings.Repeat("e\u0301", 150), 30},
		{"borders", strings.Repeat("┌─┬┐│╬┴┘", 19), 30},
		{"CJK", strings.Repeat("中文資料日本語漢字한글", 7), 30},
	} {
		b.Run(tc.name, func(b *testing.B) {
			const width = 160
			var out bytes.Buffer
			screen := uv.NewRenderBuffer(width, tc.height)
			row := bufferRow(tc.row, width, ansi.WcWidth)
			for y := range tc.height {
				copy(screen.Line(y), row.Line(0))
			}
			r := graphemeTestRenderer(&out, ansi.WcWidth, colorprofile.TrueColor)
			r.Redraw(screen)
			if err := r.Flush(); err != nil {
				b.Fatal(err)
			}
			chars := [2]uv.Cell{{Content: "A", Width: 1}, {Content: "B", Width: 1}}
			frames, nbytes, repaints := 0, 0, 0
			b.ReportAllocs()
			for b.Loop() {
				out.Reset()
				screen.SetCell(width-6, frames%tc.height, &chars[(frames/tc.height)%2])
				r.Render(screen)
				if err := r.Flush(); err != nil {
					b.Fatal(err)
				}
				nbytes += out.Len()
				repaints += bytes.Count(out.Bytes(), []byte(ansi.EraseLineRight))
				frames++
			}
			b.ReportMetric(float64(nbytes)/float64(frames), "bytes/frame")
			b.ReportMetric(float64(repaints)/float64(frames), "repaints/frame")
			b.ReportMetric(1, "dirty-rows/frame")
		})
	}
}

// A cluster the terminal measures wider than the model pushes its row past the
// right edge into the next one, which has to be written again whatever it holds,
// also when it did not change.
func TestRowBelowAnOverrunIsRestored(t *testing.T) {
	const width, overrun = 8, "abcdefgनि"
	for _, below := range []string{"世界", "hello", "नमस्ते", ""} {
		for _, first := range []string{"hello", overrun} {
			t.Run(first+" above "+below, func(t *testing.T) {
				vt, err := terminal.New(3, width, 0, nil)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = vt.Close() })
				writeGraphemeGrid(t, vt, []byte(ansi.SetMode(ansi.ModeUnicodeCore)))
				var out bytes.Buffer
				r := graphemeTestRenderer(&out, ansi.GraphemeWidth, colorprofile.Ascii)
				r.Erase()
				screen := uv.NewScreenBuffer(width, 3)
				screen.Method = ansi.GraphemeWidth
				for _, above := range []string{first, overrun, overrun, "hallo"} {
					screen.Clear()
					uv.NewStyledString(above+"\n"+below).Draw(screen, screen.Bounds())
					paintGraphemeGrid(t, r, &out, vt, screen.RenderBuffer)
					lines, err := vt.Lines(false, true, 0, 3)
					if err != nil {
						t.Fatal(err)
					}
					if strings.TrimRight(lines[1], " ") != below || strings.TrimRight(lines[2], " ") != "" {
						t.Fatalf("below %q the terminal shows %q, want %q", above, lines[1:], below)
					}
				}
			})
		}
	}
}

// Without autowrap a terminal can drop a mark in the last column. A row that
// only used to hold wide characters must not be written like that, since
// Bubble Tea doesn't touch an unchanged row again in the next frame.
func TestAccentIsKeptAfterWideCharacters(t *testing.T) {
	const width, accented = 10, "hello    e\u0301"
	vt, err := terminal.New(2, width, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vt.Close() })
	writeGraphemeGrid(t, vt, []byte(ansi.ResetMode(ansi.ModeUnicodeCore)))
	var out bytes.Buffer
	r := graphemeTestRenderer(&out, ansi.WcWidth, colorprofile.Ascii)
	r.Erase()
	screen := uv.NewScreenBuffer(width, 2)
	screen.Method = ansi.WcWidth
	for _, text := range []string{"世界", accented, accented} {
		screen.Clear()
		uv.NewStyledString(text).Draw(screen, screen.Bounds())
		paintGraphemeGrid(t, r, &out, vt, screen.RenderBuffer)
		lines, err := vt.Lines(false, true, 0, 2)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimRight(lines[0], " "); got != text {
			t.Fatalf("the terminal shows %q, want %q", got, text)
		}
	}
}
