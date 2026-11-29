package followview

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const runLine = "box exec review --space dev -- git status --short"

// runModel shows stepsFile with a ▶ Run card whose chip names target; runs
// collects each chip the view asks to run.
func runModel(t *testing.T, target *string) (*Model, *[]markdownview.Action) {
	t.Helper()
	m, _ := fileModel(t, stepsFile, Markdown)
	var disks []string
	m.opts.CommandsAt = func(disk string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		disks = append(disks, disk)
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: runLine, Label: "▶ Run · " + *target, Watch: "box:review",
				Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: runLine, Extra: markdownview.RunExtra(*target, "d1", *target)}}, true
		}
	}
	var runs []markdownview.Action
	m.opts.Run = func(a markdownview.Action) tea.Cmd {
		return func() tea.Msg { runs = append(runs, a); return nil }
	}
	m.gen++
	applyWork(t, m, m.work(false, true))
	if len(disks) == 0 {
		t.Fatal("the cards were not asked with the snapshot's disk")
	}
	return m, &runs
}

func TestFollowRunChipAsksOncePerClick(t *testing.T) {
	target := "dev/review · 4f2a91c0"
	m, runs := runModel(t, &target)
	r, x := chipRow(m)
	if r < 0 {
		t.Fatal("no chip row")
	}
	y := r - m.top
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
	if len(*runs) != 1 || (*runs)[0].Value != runLine {
		t.Fatalf("click ran %+v", *runs)
	}
	// Keyboard: the hint names the whole command and where it runs; Enter
	// runs once, a held Enter adds nothing.
	key(m, tea.KeyTab, 0)
	view := squeeze(m.View().Content)
	if !strings.Contains(view, squeeze("▶ "+runLine+" · runs in dev/review · 4f2a91c0")) || !strings.Contains(m.View().Content, "Enter runs · Esc") {
		t.Fatalf("hint missing: %q", m.View().Content)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	run(t, m, cmd)
	if _, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true})); cmd != nil {
		t.Fatal("a held Enter ran again")
	}
	if len(*runs) != 2 {
		t.Fatalf("Enter ran %d", len(*runs))
	}
}

// The box the chip shows changes between press and release (its target was
// read again): the release runs nothing. An identical redraw keeps it.
func TestFollowRunChangedBetweenPressAndRelease(t *testing.T) {
	for _, tc := range []struct {
		name, next string
		runs       int
	}{
		{"same box", "dev/review · 4f2a91c0", 1},
		{"another box", "dev/review · 7c1e0b55", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := "dev/review · 4f2a91c0"
			m, runs := runModel(t, &target)
			r, x := chipRow(m)
			y := r - m.top
			m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
			target = tc.next
			changed := make(chan struct{}, 1)
			changed <- struct{}{}
			m.opts.CommandsChanged = changed
			msg := m.watchCommands()()
			m.opts.CommandsChanged = nil // the watch is not re-armed here
			_, cmd := m.Update(msg)
			applyWork(t, m, cmd)
			run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
			if len(*runs) != tc.runs {
				t.Fatalf("ran %d, want %d", len(*runs), tc.runs)
			}
		})
	}
}

// Editing the fence between press and release opens nothing.
func TestFollowRunFenceEditedBetweenPressAndRelease(t *testing.T) {
	target := "dev/review · 4f2a91c0"
	m, runs := runModel(t, &target)
	r, x := chipRow(m)
	y := r - m.top
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	m.gen++ // a new file revision arrived
	applyWork(t, m, m.work(false, true))
	run(t, m, m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft})))
	if len(*runs) != 0 {
		t.Fatal("a release after an edit ran the chip")
	}
}

// diskReader is a reader whose reads are routed to disk; fail makes it
// fail like a stopped space.
type diskReader struct {
	inner Reader
	disk  string
	fail  bool
}

func (r *diskReader) Read(ctx context.Context, q Query) (Snapshot, error) {
	if r.fail {
		return Snapshot{}, errors.New("space unreachable")
	}
	s, err := r.inner.Read(ctx, q)
	s.Disk = r.disk
	return s, err
}

// The cards are asked with the disk of the snapshot on screen, which a
// failed refresh keeps.
func TestFollowCardsBindToTheShownSnapshotsDisk(t *testing.T) {
	m, _ := fileModel(t, stepsFile, Markdown)
	reader := &diskReader{inner: m.opts.Reader, disk: "d1"}
	m.opts.Reader = reader
	var disks []string
	m.opts.CommandsAt = func(disk string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		disks = append(disks, disk)
		return func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
			return markdownview.CommandCard{Line: runLine}, true
		}
	}
	applyWork(t, m, key(m, 'r', 0))
	reader.fail, reader.disk = true, "d2"
	applyWork(t, m, key(m, 'r', 0))
	m.gen++
	applyWork(t, m, m.work(false, true))
	if len(disks) == 0 || disks[len(disks)-1] != "d1" {
		t.Fatalf("cards asked with %v", disks)
	}
	for _, d := range disks {
		if d != "d1" {
			t.Fatalf("a card was asked with %q", d)
		}
	}
}
