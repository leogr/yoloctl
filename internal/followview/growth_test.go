package followview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// pollRead runs one scheduled refresh to completion, without its next tick.
func pollRead(t *testing.T, m *Model) {
	t.Helper()
	_, cmd := m.Update(pollMsg{})
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) < 2 {
		t.Fatal("poll did not schedule a read")
	}
	for _, work := range batch[1:] {
		applyWork(t, m, work)
	}
}

func appendFixture(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// replaceFixture saves as editors and log rotation do: a new file renamed
// over the pinned name.
func replaceFixture(t *testing.T, path, text string) {
	t.Helper()
	next := filepath.Join(filepath.Dir(path), "next")
	writeFixture(t, next, []byte(text))
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
}

func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "line %03d\n", i)
	}
	return b.String()
}

func topRow(m *Model) string {
	return m.view.doc.Lines[m.view.rows[m.top].Line].Text
}

func footer(m *Model) string {
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	return lines[len(lines)-1]
}

func TestFollowOpensReadingAtTheTop(t *testing.T) {
	m, _ := fileModel(t, numbered(0, 60), Text)
	if m.following || m.top != 0 || topRow(m) != "line 000" || !strings.Contains(footer(m), "reading") {
		t.Fatalf("did not open reading at the top: top=%d following=%v %q", m.top, m.following, footer(m))
	}
	empty, _ := fileModel(t, "", Text)
	if empty.following || empty.top != 0 {
		t.Fatal("empty file did not open reading")
	}
}

func TestFollowOpensALargeFileAtItsFirstWindow(t *testing.T) {
	m, _ := fileModel(t, strings.Repeat("0123456789 abcdefghijklmnopqrstuvwxyz\n", WholeBytes/36+10000), Text)
	if !m.snapshot.Large || m.snapshot.Start != 0 || m.following || m.top != 0 {
		t.Fatalf("large file did not open at its first window: %+v following=%v", m.snapshot, m.following)
	}
}

// A build log grows on each of the first two polls: first page, first
// page, then the live end.
func TestFollowFollowsAppendsOnBothOpeningPolls(t *testing.T) {
	m, path := fileModel(t, numbered(0, 60), Text)
	appendFixture(t, path, numbered(60, 61))
	pollRead(t, m)
	if m.following || m.top != 0 {
		t.Fatal("one append moved the view")
	}
	appendFixture(t, path, numbered(61, 62))
	pollRead(t, m)
	if !m.following || !m.growth.auto || m.top != m.maxTop() || !strings.Contains(ansi.Strip(m.View().Content), "line 061") {
		t.Fatalf("two opening appends did not follow: top=%d max=%d", m.top, m.maxTop())
	}
	// Following holds across quiet polls and shows later appends.
	pollRead(t, m)
	appendFixture(t, path, numbered(62, 63))
	pollRead(t, m)
	if !m.following || m.top != m.maxTop() || !strings.Contains(ansi.Strip(m.View().Content), "line 062") {
		t.Fatal("following stopped across a quiet poll")
	}
}

func TestFollowLargeLogFollowsIntoItsTailWindow(t *testing.T) {
	line := "0123456789 abcdefghijklmnopqrstuvwxyz\n"
	m, path := fileModel(t, strings.Repeat(line, WholeBytes/36+10000), Text)
	for range 2 {
		appendFixture(t, path, "appended "+line)
		pollRead(t, m)
	}
	if !m.following || m.snapshot.Start == 0 || m.snapshot.End != m.snapshot.Size || m.top != m.maxTop() {
		t.Fatalf("large log did not follow its tail: %d–%d/%d", m.snapshot.Start, m.snapshot.End, m.snapshot.Size)
	}
}

func TestFollowReadingChoiceBetweenPollsPreventsTheJump(t *testing.T) {
	choices := map[string]func(m *Model){
		"home":   func(m *Model) { applyWork(t, m, key(m, tea.KeyHome, 0)) },
		"scroll": func(m *Model) { key(m, tea.KeyDown, 0) },
		"select": func(m *Model) { m.Update(tea.MouseClickMsg{X: 2, Y: 1, Button: tea.MouseLeft}) },
	}
	for name, choose := range choices {
		t.Run(name, func(t *testing.T) {
			m, path := fileModel(t, numbered(0, 60), Text)
			appendFixture(t, path, numbered(60, 61))
			pollRead(t, m)
			choose(m)
			top := m.top
			appendFixture(t, path, numbered(61, 62))
			pollRead(t, m)
			if m.following || m.top != top {
				t.Fatalf("a reading choice did not hold: following=%v top=%d want %d", m.following, m.top, top)
			}
		})
	}
}

// Scrolling to the bottom alone leaves following off.
func TestFollowScrollingToTheBottomDoesNotFollow(t *testing.T) {
	m, path := fileModel(t, numbered(0, 60), Text)
	for m.top < m.maxTop() {
		key(m, tea.KeyPgDown, 0)
	}
	for i := range 3 {
		appendFixture(t, path, numbered(60+i, 61+i))
		pollRead(t, m)
	}
	if m.following {
		t.Fatal("scrolling to the bottom started following")
	}
}

func TestFollowLaterGrowthFollowsOnlyFromAVisibleEnd(t *testing.T) {
	// The whole file fits: the last line is visible before the first append.
	short, path := fileModel(t, numbered(0, 3), Text)
	pollRead(t, short)
	appendFixture(t, path, numbered(3, 30))
	pollRead(t, short)
	if short.following {
		t.Fatal("one later append followed")
	}
	appendFixture(t, path, numbered(30, 31))
	pollRead(t, short)
	if !short.following || short.top != short.maxTop() {
		t.Fatal("later growth from a visible end did not follow")
	}

	// The first page of a long file does not show its end.
	long, path := fileModel(t, numbered(0, 60), Text)
	pollRead(t, long)
	for i := range 3 {
		appendFixture(t, path, numbered(60+i, 61+i))
		pollRead(t, long)
	}
	if long.following || long.top != 0 {
		t.Fatal("later growth moved a reader whose end was not visible")
	}
}

func TestFollowOneAppendOrABrokenSequenceDoesNotFollow(t *testing.T) {
	m, path := fileModel(t, numbered(0, 60), Text)
	appendFixture(t, path, numbered(60, 61))
	pollRead(t, m)
	pollRead(t, m) // unchanged: breaks the sequence
	appendFixture(t, path, numbered(61, 62))
	pollRead(t, m)
	if m.following {
		t.Fatal("an unchanged poll did not break the sequence")
	}
}

func TestFollowManualRefreshNeverCountsAsGrowth(t *testing.T) {
	m, path := fileModel(t, numbered(0, 3), Text)
	for i := range 3 {
		appendFixture(t, path, numbered(3+i, 4+i))
		applyWork(t, m, key(m, 'r', 0))
	}
	if m.following || m.growth.streak != 0 || m.growth.polls != 0 {
		t.Fatalf("manual refresh counted as growth: %+v", m.growth)
	}
}

func TestFollowRewriteResetsGrowthEvidence(t *testing.T) {
	// Changed earlier bytes in place, though the file grew.
	m, path := fileModel(t, numbered(0, 60), Text)
	appendFixture(t, path, numbered(60, 61))
	pollRead(t, m)
	writeFixture(t, path, []byte("EDITED\n"+numbered(1, 62)))
	pollRead(t, m)
	appendFixture(t, path, numbered(62, 63))
	pollRead(t, m)
	if m.following {
		t.Fatal("a rewrite counted as an append")
	}
	// A shrink, and a replaced file of the same content.
	for name, change := range map[string]func(){
		"shrink":  func() { writeFixture(t, path, []byte(numbered(0, 40))) },
		"replace": func() { replaceFixture(t, path, numbered(0, 70)) },
	} {
		m, path = fileModel(t, numbered(0, 60), Text)
		appendFixture(t, path, numbered(60, 70))
		pollRead(t, m)
		change()
		pollRead(t, m)
		if m.growth.streak != 0 || m.following {
			t.Fatalf("%s did not reset growth evidence: %+v", name, m.growth)
		}
	}
}

// Automatic following restarts detection at the top after a rewrite;
// explicit following stays at the end through rotation.
func TestFollowRotationRestartsAutomaticButKeepsExplicitFollowing(t *testing.T) {
	m, path := fileModel(t, numbered(0, 60), Text)
	for i := range 2 {
		appendFixture(t, path, numbered(60+i, 61+i))
		pollRead(t, m)
	}
	if !m.growth.auto {
		t.Fatal("fixture did not follow automatically")
	}
	replaceFixture(t, path, numbered(100, 160))
	pollRead(t, m)
	if m.following || m.top != 0 || topRow(m) != "line 100" {
		t.Fatalf("automatic following did not restart at the top: top=%d following=%v", m.top, m.following)
	}
	for i := range 2 {
		appendFixture(t, path, numbered(160+i, 161+i))
		pollRead(t, m)
	}
	if !m.following || !m.growth.auto {
		t.Fatal("detection did not restart as a fresh opening")
	}

	explicit, path := fileModel(t, numbered(0, 60), Text)
	applyWork(t, explicit, key(explicit, tea.KeyEnd, 0))
	replaceFixture(t, path, numbered(200, 260))
	pollRead(t, explicit)
	if !explicit.following || explicit.top != explicit.maxTop() || !strings.Contains(ansi.Strip(explicit.View().Content), "line 259") {
		t.Fatal("explicit following left the end through rotation")
	}
}

func TestFollowFAndEndFollowImmediatelyUntilPaused(t *testing.T) {
	for _, press := range []rune{'f', tea.KeyEnd} {
		m, path := fileModel(t, numbered(0, 60), Text)
		applyWork(t, m, key(m, press, 0))
		if !m.following || m.growth.auto || m.top != m.maxTop() || !strings.Contains(footer(m), "following") {
			t.Fatalf("%q did not jump to the end and follow", press)
		}
		appendFixture(t, path, numbered(60, 61))
		pollRead(t, m)
		if !m.following || m.top != m.maxTop() {
			t.Fatal("explicit following did not keep the end")
		}
		key(m, tea.KeyUp, 0)
		if m.following {
			t.Fatal("scroll did not pause explicit following")
		}
	}
}

type flakyReader struct {
	Reader
	fail atomic.Bool
}

func (r *flakyReader) Read(ctx context.Context, q Query) (Snapshot, error) {
	if r.fail.Load() {
		return Snapshot{}, errors.New("read refused")
	}
	return r.Reader.Read(ctx, q)
}

// A failed read keeps the view marked unavailable, breaks the sequence, and
// the next successful read is the new baseline.
func TestFollowReadFailureBreaksTheSequence(t *testing.T) {
	m, path := fileModel(t, numbered(0, 3), Text)
	reader := &flakyReader{Reader: m.opts.Reader}
	m.opts.Reader = reader
	appendFixture(t, path, numbered(3, 4))
	pollRead(t, m)
	reader.fail.Store(true)
	pollRead(t, m)
	if m.stale == "" || m.view == nil {
		t.Fatal("failure did not keep the last view marked unavailable")
	}
	reader.fail.Store(false)
	appendFixture(t, path, numbered(4, 5))
	pollRead(t, m) // baseline again
	appendFixture(t, path, numbered(5, 6))
	pollRead(t, m)
	if m.following {
		t.Fatal("a failure did not break the sequence")
	}
	appendFixture(t, path, numbered(6, 7))
	pollRead(t, m)
	if !m.following {
		t.Fatal("comparison did not resume after the failure")
	}
}

// Chat opens PLAN.md and the editor saves two longer replacements: the
// title stays visible; a reader on page three keeps the nearest position.
func TestFollowEditorSavesKeepTheReaderPlace(t *testing.T) {
	plan := "# Plan\n\n" + numbered(0, 60)
	m, path := fileModel(t, plan, Markdown)
	replaceFixture(t, path, plan+numbered(60, 70))
	pollRead(t, m)
	replaceFixture(t, path, plan+numbered(60, 80))
	pollRead(t, m)
	if m.following || m.top != 0 || !strings.Contains(ansi.Strip(m.View().Content), "Plan") {
		t.Fatal("the title left the view")
	}

	reader, path := fileModel(t, plan, Markdown)
	key(reader, tea.KeyPgDown, 0)
	key(reader, tea.KeyPgDown, 0)
	want := topRow(reader)
	replaceFixture(t, path, plan+numbered(60, 70))
	pollRead(t, reader)
	replaceFixture(t, path, plan+numbered(60, 80))
	pollRead(t, reader)
	if reader.following || topRow(reader) != want {
		t.Fatalf("page three moved: %q, want %q", topRow(reader), want)
	}
}

// An archived log beside a continuously appended Markdown file: each pane
// keeps its own mode.
func TestFollowPanesKeepTheirOwnMode(t *testing.T) {
	archive, _ := fileModel(t, numbered(0, 60), Text)
	live, path := fileModel(t, "# Notes\n\n"+numbered(0, 60), Markdown)
	for i := range 2 {
		appendFixture(t, path, numbered(60+i, 61+i))
		pollRead(t, live)
		pollRead(t, archive)
	}
	if archive.following || archive.top != 0 || !live.following || live.top != live.maxTop() {
		t.Fatalf("panes shared a mode: archive=%v live=%v", archive.following, live.following)
	}
}

func paragraphs(from, to int) string {
	var b strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&b, "para %03d\n\n", i)
	}
	return b.String()
}

func chipVisible(m *Model) bool {
	r, _ := chipRow(m)
	return r >= m.top && r < m.top+m.bodyHeight()
}

// Tab on a control pauses explicit following too, when the control is
// already visible, and keeps it on screen through an edit above it and 50
// appended lines. Esc clears the focus and stays paused.
func TestFollowTabOnAControlPausesExplicitFollowing(t *testing.T) {
	text := "# Steps\n\n" + paragraphs(0, 30) + "```yoloctl\nfollow -- notes.md\n```\n\n" + paragraphs(30, 32)
	m, _ := commandModel(t, text)
	path := m.opts.Path
	applyWork(t, m, key(m, tea.KeyEnd, 0))
	if !m.following || !chipVisible(m) {
		t.Fatal("fixture does not show the control at the end")
	}
	key(m, tea.KeyTab, 0)
	if m.chipFocus.Value != "notes.md" || m.following || !m.growth.held || !strings.Contains(footer(m), "reading") || !chipVisible(m) {
		t.Fatalf("Tab did not pause on the visible control: following=%v focus=%+v", m.following, m.chipFocus)
	}
	writeFixture(t, path, []byte("# Steps\n\nedited above\n\n"+strings.TrimPrefix(text, "# Steps\n\n")))
	pollRead(t, m)
	if !chipVisible(m) {
		t.Fatalf("an edit above moved the focused control away: top=%d", m.top)
	}
	appendFixture(t, path, paragraphs(32, 82))
	pollRead(t, m)
	if m.following || !chipVisible(m) {
		t.Fatalf("appends moved the focused control away: following=%v top=%d", m.following, m.top)
	}
	key(m, tea.KeyEscape, 0)
	if m.chipFocus.Value != "" || m.following {
		t.Fatal("Esc did not clear the focus and stay paused")
	}

	// Tab with no control to reach changes nothing.
	plain, _ := fileModel(t, numbered(0, 60), Text)
	applyWork(t, plain, key(plain, tea.KeyEnd, 0))
	key(plain, tea.KeyTab, 0)
	if !plain.following || plain.growth.held {
		t.Fatal("Tab without a control paused following")
	}
}

func TestFollowFAndEndClearTheControlFocus(t *testing.T) {
	for _, press := range []rune{'f', tea.KeyEnd} {
		m, _ := commandModel(t, stepsFile)
		key(m, tea.KeyTab, 0)
		if m.chipFocus.Value == "" {
			t.Fatal("fixture has no focused control")
		}
		applyWork(t, m, key(m, press, 0))
		if m.chipFocus.Value != "" || !m.following {
			t.Fatalf("%q kept the control focus: %+v", press, m.chipFocus)
		}
	}
}

// sharedRead makes r and the one-second poll ask for one read: both arrive
// while a redraw runs.
func sharedRead(t *testing.T, m *Model) {
	t.Helper()
	m.gen++
	redraw := m.work(false, true)
	m.Update(pollMsg{}) // its next tick is not run
	if cmd := key(m, 'r', 0); cmd != nil {
		t.Fatal("r did not wait for the running redraw")
	}
	applyWork(t, m, redraw)
}

// Open → append poll → shared read → append poll: the shared read is
// manual. It moves the comparison bytes without counting a poll, and the
// pair still qualifies as the opening.
func TestFollowReadSharedWithRefreshIsManual(t *testing.T) {
	m, path := fileModel(t, numbered(0, 60), Text)
	appendFixture(t, path, numbered(60, 61))
	pollRead(t, m)
	appendFixture(t, path, numbered(61, 62))
	sharedRead(t, m)
	if m.following || m.growth.polls != 1 || m.growth.streak != 1 || !strings.Contains(string(m.raw), "line 061") {
		t.Fatalf("the shared read counted, or did not read: following=%v %+v", m.following, m.growth)
	}
	appendFixture(t, path, numbered(62, 63))
	pollRead(t, m)
	if !m.following || !m.growth.auto {
		t.Fatalf("the opening pair did not follow: %+v", m.growth)
	}
}

// A rotation across a failed read is still a rewrite: the next success,
// scheduled or manual, is compared with the last good read. Automatic
// following goes back to the top and restarts detection; explicit
// following stays at the end; a reader keeps the place and the pause.
func TestFollowRotationAcrossAFailedReadIsARewrite(t *testing.T) {
	rotate := func(t *testing.T, m *Model, path string, recover func()) {
		t.Helper()
		if err := os.Rename(path, path+".1"); err != nil {
			t.Fatal(err)
		}
		pollRead(t, m) // the name is missing for a moment
		if m.stale == "" {
			t.Fatal("the missing file did not mark the page unavailable")
		}
		writeFixture(t, path, []byte(numbered(100, 160)))
		recover()
	}
	recoveries := map[string]func(t *testing.T, m *Model) func(){
		"poll": func(t *testing.T, m *Model) func() { return func() { pollRead(t, m) } },
		"r":    func(t *testing.T, m *Model) func() { return func() { applyWork(t, m, key(m, 'r', 0)) } },
	}
	for name, recovery := range recoveries {
		t.Run(name, func(t *testing.T) {
			auto, path := fileModel(t, numbered(0, 60), Text)
			for i := range 2 {
				appendFixture(t, path, numbered(60+i, 61+i))
				pollRead(t, auto)
			}
			if !auto.growth.auto {
				t.Fatal("fixture did not follow automatically")
			}
			rotate(t, auto, path, recovery(t, auto))
			if auto.following || auto.top != 0 || topRow(auto) != "line 100" || auto.growth != (growth{}) {
				t.Fatalf("automatic following did not restart at the top: following=%v top=%d %+v", auto.following, auto.top, auto.growth)
			}
			for i := range 2 {
				appendFixture(t, path, numbered(160+i, 161+i))
				pollRead(t, auto)
			}
			if !auto.growth.auto {
				t.Fatal("detection did not restart as a fresh opening")
			}

			explicit, path := fileModel(t, numbered(0, 60), Text)
			applyWork(t, explicit, key(explicit, tea.KeyEnd, 0))
			rotate(t, explicit, path, recovery(t, explicit))
			if !explicit.following || !lastVisible(explicit, "line 159") {
				t.Fatal("explicit following left the end")
			}

			reader, path := fileModel(t, numbered(0, 60), Text)
			key(reader, tea.KeyPgDown, 0)
			top := reader.top
			rotate(t, reader, path, recovery(t, reader))
			if reader.following || !reader.growth.held || reader.top != top {
				t.Fatalf("the reader lost the place or the pause: top=%d want %d", reader.top, top)
			}
		})
	}
}
