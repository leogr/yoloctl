package followview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// recordingReader records the queries a pane sends and the snapshots it gets.
type recordingReader struct {
	Reader
	mu      sync.Mutex
	queries []Query
	answers []Snapshot
}

func (r *recordingReader) Read(ctx context.Context, q Query) (Snapshot, error) {
	s, err := r.Reader.Read(ctx, q)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.queries, r.answers = append(r.queries, q), append(r.answers, s)
	return s, err
}

// last is the latest query and its answer.
func (r *recordingReader) last() (Query, Snapshot) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queries[len(r.queries)-1], r.answers[len(r.answers)-1]
}

func (r *recordingReader) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.queries) }

// restingModel opens a pane on text last modified a minute ago.
func restingModel(t *testing.T, text string, format Format) (*Model, *recordingReader) {
	t.Helper()
	path := filepath.Join(fixtureDir(t), "document")
	atRest(t, path, []byte(text))
	reader := &recordingReader{Reader: HostReader{Path: path}}
	m := New(context.Background(), Options{Reader: reader, Path: path, Format: format})
	t.Cleanup(m.Close)
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	applyWork(t, m, cmd)
	return m, reader
}

// rest sets the file's times a minute back, as after a pause.
func rest(t *testing.T, path string) {
	t.Helper()
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

// expectCheck runs a scheduled refresh and checks whether it carried the
// hint (sent) and was answered without a read (reused).
func expectCheck(t *testing.T, m *Model, r *recordingReader, sent, reused bool, when string) {
	t.Helper()
	pollRead(t, m)
	q, s := r.last()
	if (q.Reuse != nil) != sent || s.Reused != reused {
		t.Fatalf("%s: hint sent=%v reused=%v, want %v and %v", when, q.Reuse != nil, s.Reused, sent, reused)
	}
}

// Only a timer-only check carries the last stable read. The first open, r,
// a read that r shares with a tick and the first check after r read the
// bytes; once a real read answered r, checks reuse again.
func TestFollowOnlyTimerChecksReuse(t *testing.T) {
	m, r := restingModel(t, numbered(0, 40), Text)
	if q, s := r.last(); q.Reuse != nil || !q.Reusable || !s.Stable || m.reuse == nil {
		t.Fatalf("first open: hint=%v reusable=%v stable=%v armed=%v", q.Reuse != nil, q.Reusable, s.Stable, m.reuse != nil)
	}
	view := m.view
	expectCheck(t, m, r, true, true, "quiet check")
	expectCheck(t, m, r, true, true, "next quiet check")
	if m.view != view {
		t.Fatal("a quiet check laid the text out again")
	}
	applyWork(t, m, key(m, 'r', 0))
	if q, s := r.last(); q.Reuse != nil || s.Reused {
		t.Fatal("r reused the last read")
	}
	expectCheck(t, m, r, true, true, "check after r")

	// A tick and r coalesce into one job, which reads.
	_, first := m.Update(pollMsg{})
	m.Update(pollMsg{})
	key(m, 'r', 0)
	batch := first().(tea.BatchMsg)
	before := r.count()
	for _, work := range batch[1:] {
		applyWork(t, m, work)
	}
	if r.count() != before+2 {
		t.Fatalf("%d reads, want the tick's and the shared one", r.count()-before)
	}
	if q, _ := r.last(); q.Reuse != nil {
		t.Fatal("a read shared with r carried the hint")
	}
	expectCheck(t, m, r, true, true, "check after the shared read")
}

// A small file is always read whole, so reading elsewhere in it keeps the
// last stable read usable.
func TestFollowScrollInASmallFileKeepsReuse(t *testing.T) {
	m, r := restingModel(t, numbered(0, 40), Text)
	drive(t, m, key(m, tea.KeyPgDown, 0))
	if m.anchor == 0 {
		t.Fatal("fixture did not scroll")
	}
	expectCheck(t, m, r, true, true, "check after a scroll")
}

// A manual read that a resize discards still owes a real read: the next
// check reads, and the one after reuses again.
func TestFollowDiscardedRefreshStillReads(t *testing.T) {
	m, r := restingModel(t, numbered(0, 40), Text)
	refresh := key(m, 'r', 0)
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	applyWork(t, m, refresh)
	if q, _ := r.last(); q.Reuse != nil {
		t.Fatal("r carried the hint")
	}
	expectCheck(t, m, r, false, false, "check after a discarded r")
	expectCheck(t, m, r, true, true, "check after the real read")
}

// A second r queued while the first reads stays owed when the first lands:
// a resize discards the second's read, so the next check still reads.
func TestFollowRefreshQueuedBehindAnotherStaysOwed(t *testing.T) {
	m, r := restingModel(t, numbered(0, 40), Text)
	first := key(m, 'r', 0)()
	if key(m, 'r', 0) != nil {
		t.Fatal("the second r did not wait for the first")
	}
	_, second := m.Update(first)
	if second == nil {
		t.Fatal("the second r was not sent after the first")
	}
	if !m.owed {
		t.Fatal("the first read answered the second r")
	}
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	applyWork(t, m, second)
	if q, _ := r.last(); q.Reuse != nil {
		t.Fatal("the second r carried the hint")
	}
	expectCheck(t, m, r, false, false, "check after a discarded second r")
	expectCheck(t, m, r, true, true, "check after the real read")
}

// A failed read drops the hint; so does a change of a large file's window,
// even one that asks for no read of its own.
func TestFollowErrorsAndMovesReadAgain(t *testing.T) {
	m, r := restingModel(t, numbered(0, 3<<20/9), Text)
	flaky := &flakyReader{Reader: r}
	m.opts.Reader = flaky
	flaky.fail.Store(true)
	pollRead(t, m)
	flaky.fail.Store(false)
	expectCheck(t, m, r, false, false, "check after a failure")
	expectCheck(t, m, r, true, true, "check after a good read")
	applyWork(t, m, key(m, 'f', 0))
	expectCheck(t, m, r, true, true, "check while following")
	key(m, tea.KeyUp, 0) // pauses: the window asks without the tail
	expectCheck(t, m, r, false, false, "check after pausing")
	expectCheck(t, m, r, true, true, "check after the paused read")
}

// A reused check is a quiet sample: it breaks an append streak, adds no
// growth, and leaves following on.
func TestFollowReusedCheckIsAQuietPoll(t *testing.T) {
	m, r := restingModel(t, numbered(0, 40), Text)
	path := m.opts.Path
	appendFixture(t, path, numbered(40, 41))
	rest(t, path)
	expectCheck(t, m, r, true, false, "first append")
	expectCheck(t, m, r, true, true, "quiet check")
	appendFixture(t, path, numbered(41, 42))
	rest(t, path)
	expectCheck(t, m, r, true, false, "second append")
	if m.following || m.growth.streak != 1 {
		t.Fatalf("two appends around a quiet check followed: following=%v streak=%d", m.following, m.growth.streak)
	}
	applyWork(t, m, key(m, 'f', 0))
	expectCheck(t, m, r, true, true, "quiet check while following")
	if !m.following || m.top != m.maxTop() {
		t.Fatal("a quiet check stopped following")
	}
}

// A quiet check of a large file's plain window lays nothing out, even with
// Markdown selected.
func TestFollowQuietLargeWindowKeepsItsLayout(t *testing.T) {
	text := numbered(0, 3<<20/9)
	m, r := restingModel(t, text, Markdown)
	if !m.snapshot.Large {
		t.Fatal("not a large file")
	}
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}}
	view := m.view
	expectCheck(t, m, r, true, true, "quiet check")
	m.reuse = nil // an unchanged read without the shortcut
	pollRead(t, m)
	if m.view != view {
		t.Fatal("an unchanged large window was laid out again")
	}
}

// Markdown with file links: a quiet check checks only links it newly shows,
// on the shown rows, and lays out again only for an admitted one.
func TestFollowQuietMarkdownChecksLinksOnTheShownRows(t *testing.T) {
	m, r := restingModel(t, "# Notes\n\n[plan](plan.md)\n", Markdown)
	var probes int
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		probes++
		out := map[filelink.Target]error{}
		for _, v := range ts {
			out[v] = nil
		}
		return out
	}}
	m.gen++
	applyWork(t, m, m.work(false, true))
	if probes != 1 {
		t.Fatalf("%d link checks on open", probes)
	}
	view := m.view
	expectCheck(t, m, r, true, true, "quiet check")
	if m.view != view || probes != 1 {
		t.Fatalf("a quiet check with nothing new: relaid=%v probes=%d", m.view != view, probes)
	}
	m.resetLinkAdmissions() // as if the check had been forgotten
	expectCheck(t, m, r, true, true, "check with a new link")
	if probes != 2 || m.view == view || len(m.admissions) != 1 {
		t.Fatalf("a shown unchecked link: probes=%d relaid=%v admissions=%d", probes, m.view != view, len(m.admissions))
	}
	linked := false
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			linked = linked || run.Act.Kind == markdownview.IntentLocalFile && run.Act.Value == "plan.md"
		}
	}
	if !linked {
		t.Fatal("the admitted link is not active")
	}
}

// The same bytes read from another disk lay out again and forget the other
// disk's link checks.
func TestFollowSameBytesFromAnotherDiskLayOutAgain(t *testing.T) {
	m, r := restingModel(t, stepsFile, Markdown)
	disk := &diskReader{inner: r, disk: "d1"}
	m.opts.Reader = disk
	var disks []string
	m.opts.CommandsAt = func(d string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		disks = append(disks, d)
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: runLine}, true
		}
	}
	applyWork(t, m, key(m, 'r', 0))
	view, epoch := m.view, m.linkEpoch
	disk.disk = "d2"
	pollRead(t, m)
	if _, s := r.last(); s.Changed {
		t.Fatal("the bytes changed")
	}
	if m.view == view || m.linkEpoch == epoch || disks[len(disks)-1] != "d2" {
		t.Fatalf("another disk: relaid=%v epoch %d→%d cards %v", m.view != view, epoch, m.linkEpoch, disks)
	}
}

// A read of the same bytes from another disk that a resize discards keeps
// none of that disk's link checks: the page still shows the first disk, so
// its link stays inert until the other disk's next read lands.
func TestFollowDiscardedReadFromAnotherDiskAdmitsNoLink(t *testing.T) {
	m, r := restingModel(t, "# Notes\n\n[plan](plan.md)\n", Markdown)
	disk := &diskReader{inner: r, disk: "A"}
	m.opts.Reader = disk
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "dev", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, v := range ts {
			out[v] = nil // only disk B has the file
			if disk.disk == "A" {
				out[v] = os.ErrNotExist
			}
		}
		return out
	}}
	applyWork(t, m, key(m, 'r', 0))
	if m.snapshot.Disk != "A" || len(m.admissions) != 0 || !m.observed["plan.md"] {
		t.Fatalf("disk A: admissions %v, checked %v", m.admissions, m.observed)
	}
	disk.disk = "B"
	result, ok := m.request(true, false, true)().(resultMsg)
	if !ok || result.snapshot.Disk != "B" || len(result.admissions) != 1 {
		t.Fatalf("disk B's read: %+v", result.admissions)
	}
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	_, rerender := m.Update(result)
	applyWork(t, m, rerender)
	if m.snapshot.Disk != "A" || len(m.admissions) != 0 || followLinkActive(m, "plan.md") {
		t.Fatalf("after a discarded read from B: disk %s, admissions %v, active %v", m.snapshot.Disk, m.admissions, followLinkActive(m, "plan.md"))
	}
	pollRead(t, m)
	if m.snapshot.Disk != "B" || !followLinkActive(m, "plan.md") {
		t.Fatalf("B's next read: disk %s, admissions %v", m.snapshot.Disk, m.admissions)
	}
}

// followLinkActive says whether the shown rows carry target as an active
// file link.
func followLinkActive(m *Model, target string) bool {
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			if run.Act.Kind == markdownview.IntentLocalFile && run.Act.Value == target {
				return true
			}
		}
	}
	return false
}

// A layout is kept only for the generation it was made for: when a move
// discards the render a resize asked for, the next read lays out again.
func TestFollowDiscardedLayoutIsMadeAgain(t *testing.T) {
	m, _ := restingModel(t, strings.Repeat("w", 75)+"\n"+numbered(0, 40), Text)
	wide := len(m.view.rows)
	_, resize := m.Update(tea.WindowSizeMsg{Width: 60, Height: 12})
	if key(m, tea.KeyEnd, 0) != nil {
		t.Fatal("End did not wait for the resize's job")
	}
	applyWork(t, m, resize) // its result is discarded; End's read follows
	if !m.pinned() || m.busy {
		t.Fatal("End's read did not run")
	}
	if len(m.view.rows) != wide+1 {
		t.Fatalf("%d rows at 60 columns, %d at 80: the discarded layout was not made again", len(m.view.rows), wide)
	}
}

// A read too close to the file's last change arms nothing: the first check
// after it reads, however late it comes, and arms reuse once the file rests.
func TestFollowRecentReadArmsNothing(t *testing.T) {
	m, path := fileModel(t, numbered(0, 40), Text) // written just now
	r := &recordingReader{Reader: m.opts.Reader}
	m.opts.Reader = r
	if m.reuse != nil {
		t.Fatal("a read of a file changed just now armed reuse")
	}
	expectCheck(t, m, r, false, false, "check after a recent read")
	rest(t, path)
	expectCheck(t, m, r, false, false, "first check of the rested file")
	expectCheck(t, m, r, true, true, "next check")
}
