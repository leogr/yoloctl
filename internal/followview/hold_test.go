package followview

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
)

// A file above 2 MiB keeps the page it shows, and that page's byte range,
// until the window a move needs arrives; then it jumps once.

// logLines is a log of fixed-width lines: "line 0000000".
func logLines(prefix string, from, to int) string {
	var b strings.Builder
	b.Grow((to - from) * (len(prefix) + 9))
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "%s %07d\n", prefix, i)
	}
	return b.String()
}

// pollStep applies one scheduled read and returns the work it asks for next,
// unrun: the pane as it stands between that read and the next one.
func pollStep(t *testing.T, m *Model) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(pollMsg{})
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("poll did not schedule one read")
	}
	_, next := m.Update(batch[1]())
	return next
}

// window names the bytes a pane holds, not the bytes themselves.
func window(m *Model) string {
	return fmt.Sprintf("bytes %d–%d/%d", m.snapshot.Start, m.snapshot.End, m.snapshot.Size)
}

// shows checks the page on screen, and the byte range and mode the footer
// reports in that order.
func shows(t *testing.T, m *Model, when, top string, start int64, mode string) {
	t.Helper()
	if got := topRow(m); got != top {
		t.Fatalf("%s: top row %q, want %q", when, got, top)
	}
	if m.snapshot.Start != start || !strings.HasPrefix(footer(m), window(m)+" · "+mode+" · ") {
		t.Fatalf("%s: %s, want start %d and %q; footer %q", when, window(m), start, mode, footer(m))
	}
}

// reports checks the mode the footer gives right after the byte range.
func reports(t *testing.T, m *Model, when, mode string) {
	t.Helper()
	if !strings.HasPrefix(footer(m), window(m)+" · "+mode+" · ") {
		t.Fatalf("%s: footer %q, want %q after the range", when, footer(m), mode)
	}
}

// exactFooter checks the whole footer of the 80-column pane.
func exactFooter(t *testing.T, m *Model, when, want string) {
	t.Helper()
	if got := strings.TrimRight(footer(m), " "); got != want {
		t.Fatalf("%s: footer %q, want %q", when, got, want)
	}
}

func lastVisible(m *Model, want string) bool {
	return m.top == m.maxTop() && strings.Contains(ansi.Strip(m.View().Content), want)
}

// On an 8 MiB log, End keeps the first page until the true last page
// arrives; Home reverses that. The footer says "loading end" or "loading
// start" after the range it shows, within 80 columns; a failed read takes
// that place and the move still lands on the next read.
func TestFollowLargeFileEndAndHomeHoldThePageUntilTheirWindow(t *testing.T) {
	const lines = 650000
	m, _ := fileModel(t, logLines("line", 0, lines), Text)
	reader := &flakyReader{Reader: m.opts.Reader}
	m.opts.Reader = reader
	shows(t, m, "open", "line 0000000", 0, "reading")
	exactFooter(t, m, "open", "bytes 0–1048576/8450000 · reading · f/End follow · plain 1 MiB window · q quit")

	end := key(m, tea.KeyEnd, 0)
	shows(t, m, "End on its way", "line 0000000", 0, "loading end")
	if !m.following {
		t.Fatalf("End did not take effect: %q", footer(m))
	}
	applyWork(t, m, end)
	if m.snapshot.End != m.snapshot.Size || !lastVisible(m, fmt.Sprintf("line %07d", lines-1)) {
		t.Fatalf("End did not show the last page: %s top=%d", window(m), m.top)
	}
	reports(t, m, "End", "following")
	exactFooter(t, m, "End", "bytes 7401424–8450000/8450000 · following · plain 1 MiB window · q quit · y copy")
	last, tail := topRow(m), m.snapshot.Start

	home := key(m, tea.KeyHome, 0)
	shows(t, m, "Home on its way", last, tail, "loading start")
	reader.fail.Store(true)
	applyWork(t, m, home)
	if !strings.HasPrefix(footer(m), "Unavailable") || topRow(m) != last {
		t.Fatalf("a failed read on the way: footer %q, top %q", footer(m), topRow(m))
	}
	reader.fail.Store(false)
	pollRead(t, m)
	shows(t, m, "Home", "line 0000000", 0, "reading")
	if m.following || m.top != 0 {
		t.Fatal("Home did not read from the first line")
	}

	// Within the loaded window, Home moves at once.
	key(m, tea.KeyPgDown, 0)
	key(m, tea.KeyHome, 0)
	if m.top != 0 {
		t.Fatal("Home inside the loaded window did not move at once")
	}
}

// A redraw while End's window is on its way keeps the current page.
func TestFollowLargeFileRedrawKeepsThePageWhileEndIsOnItsWay(t *testing.T) {
	m, _ := fileModel(t, logLines("line", 0, 650000), Text)
	end := key(m, tea.KeyEnd, 0)
	_, resize := m.Update(tea.WindowSizeMsg{Width: 70, Height: 14})
	applyWork(t, m, end) // the resize dropped this read; its redraw runs
	if resize != nil {
		drive(t, m, resize)
	}
	shows(t, m, "redraw", "line 0000000", 0, "loading end")
	pollRead(t, m)
	if m.snapshot.End != m.snapshot.Size || !lastVisible(m, "line 0649999") {
		t.Fatal("the next read did not land at the end")
	}
	reports(t, m, "landed", "following")
}

// A reading choice made before the window arrives cancels the jump.
func TestFollowLargeFileReadingChoiceCancelsTheJump(t *testing.T) {
	m, _ := fileModel(t, logLines("line", 0, 650000), Text)
	end := key(m, tea.KeyEnd, 0)
	key(m, tea.KeyDown, 0)
	applyWork(t, m, end)
	if m.following || m.snapshot.Start != 0 || topRow(m) != "line 0000001" {
		t.Fatalf("scroll did not cancel End: following=%v %s top %q", m.following, window(m), topRow(m))
	}
	reports(t, m, "End cancelled", "reading")
	applyWork(t, m, key(m, tea.KeyEnd, 0))
	tail := m.snapshot.Start
	home := key(m, tea.KeyHome, 0)
	key(m, tea.KeyUp, 0)
	if home != nil {
		applyWork(t, m, home)
	}
	if m.snapshot.Start != tail || m.top != m.maxTop()-1 {
		t.Fatalf("scroll did not cancel Home: %s top=%d of %d", window(m), m.top, m.maxTop())
	}
	reports(t, m, "Home cancelled", "reading")
}

// Automatic following on a large file shows the first page until the tail
// arrives: in the poll that crosses 2 MiB, and when every read redraws
// (Markdown with navigation).
func TestFollowLargeFileAutomaticStartHoldsTheFirstPage(t *testing.T) {
	for name, open := range map[string]func(t *testing.T) (*Model, string, string){
		"crossing 2 MiB": func(t *testing.T) (*Model, string, string) {
			m, path := fileModel(t, logLines("line", 0, WholeBytes/13-300), Text)
			return m, path, logLines("line", 0, 400)
		},
		"Markdown with navigation": func(t *testing.T) (*Model, string, string) {
			m, path := fileModel(t, logLines("line", 0, 250000), Markdown)
			m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(context.Context, []filelink.Target) map[filelink.Target]error { return nil }}
			return m, path, logLines("line", 0, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, path, more := open(t)
			appendFixture(t, path, "line 0000000\n")
			pollRead(t, m)
			appendFixture(t, path, more)
			next := pollStep(t, m)
			if !m.following || !m.snapshot.Large || next == nil {
				t.Fatalf("fixture did not start following: following=%v large=%v", m.following, m.snapshot.Large)
			}
			shows(t, m, "tail on its way", "line 0000000", 0, "loading end")
			if m.top != 0 {
				t.Fatalf("moved to row %d before the tail arrived", m.top)
			}
			applyWork(t, m, next)
			if m.snapshot.End != m.snapshot.Size || m.top != m.maxTop() {
				t.Fatalf("automatic following did not land at the end: %s top=%d", window(m), m.top)
			}
			reports(t, m, "landed", "following")
		})
	}
}

// After a rotation, automatic following keeps the old last page until the
// new file's first page arrives; the rewritten tail is never shown, also
// when a redraw drops that read and the next poll brings it. The first page
// is the new opening's baseline.
func TestFollowLargeFileRotationWithholdsTheRewrittenTail(t *testing.T) {
	for _, redraw := range []bool{false, true} {
		t.Run(fmt.Sprintf("redraw=%v", redraw), func(t *testing.T) {
			m, path := fileModel(t, logLines("line", 0, 250000), Text)
			for range 2 {
				appendFixture(t, path, "line 0000000\n")
				pollRead(t, m)
			}
			if !m.growth.auto || m.snapshot.End != m.snapshot.Size {
				t.Fatal("fixture did not follow its tail automatically")
			}
			last, tail := topRow(m), m.snapshot.Start
			replaceFixture(t, path, logLines("new", 0, 250000))
			next := pollStep(t, m)
			if next == nil {
				t.Fatal("the rotation did not read the first window")
			}
			shows(t, m, "first window on its way", last, tail, "loading start")
			if redraw {
				_, resize := m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
				applyWork(t, m, next) // dropped; the redraw runs
				if resize != nil {
					drive(t, m, resize)
				}
				shows(t, m, "redraw", last, tail, "loading start")
				pollRead(t, m)
			} else {
				applyWork(t, m, next)
			}
			shows(t, m, "rotated", "new 0000000", 0, "reading")
			if m.following || m.top != 0 || m.growth != (growth{}) {
				t.Fatalf("detection did not restart from the top: following=%v %+v", m.following, m.growth)
			}
			for range 2 {
				appendFixture(t, path, "new 0000000\n")
				pollRead(t, m)
			}
			if !m.growth.auto || m.snapshot.End != m.snapshot.Size {
				t.Fatal("the restarted opening did not follow")
			}
		})
	}
}

// A rotation between the automatic start and its tail read: the first page
// stays until the new file's first page arrives.
func TestFollowLargeFileRotationBeforeTheTailArrives(t *testing.T) {
	m, path := fileModel(t, logLines("line", 0, 250000), Text)
	appendFixture(t, path, "line 0000000\n")
	pollRead(t, m)
	appendFixture(t, path, "line 0000000\n")
	tailRead := pollStep(t, m)
	if !m.growth.auto || tailRead == nil {
		t.Fatal("fixture did not start following")
	}
	replaceFixture(t, path, logLines("new", 0, 250000))
	_, next := m.Update(tailRead())
	shows(t, m, "first window on its way", "line 0000000", 0, "loading start")
	applyWork(t, m, next)
	shows(t, m, "rotated", "new 0000000", 0, "reading")
	if m.following || m.top != 0 {
		t.Fatal("automatic following did not restart at the top")
	}
}

// The same rotation from a file small enough to be shown whole: the old last
// page stays, and one read brings the new file's first window, which ends
// before the old reading position.
func TestFollowSmallFileRotationIntoALargeOneOpensAtItsTop(t *testing.T) {
	m, path := fileModel(t, logLines("line", 0, 100000), Text)
	for range 2 {
		appendFixture(t, path, "line 0000000\n")
		pollRead(t, m)
	}
	if !m.growth.auto || m.snapshot.Large || m.top == 0 || m.snapshot.Size <= WindowBytes {
		t.Fatal("fixture did not follow a small file automatically")
	}
	last := topRow(m)
	replaceFixture(t, path, logLines("new", 0, 250000))
	next := pollStep(t, m)
	if next == nil {
		t.Fatal("the rotation did not read the first window")
	}
	shows(t, m, "first window on its way", last, 0, "loading start")
	m.Update(next())
	shows(t, m, "rotated", "new 0000000", 0, "reading")
	if !m.snapshot.Large || m.following || m.top != 0 {
		t.Fatal("the new file did not open at its top")
	}
}
