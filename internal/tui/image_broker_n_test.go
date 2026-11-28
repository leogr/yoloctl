package tui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
)

// A person's request never waits for an automatic one: the automatic read
// ends and is answered busy, and the person's starts at once (archyFable,
// #9e slice 3 point 1).
func TestBrokerPersonsRequestEndsAnAutomaticRead(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	m, s := supportedBroker(t, func(ctx context.Context, _ string, f chatimage.Frame) ([]byte, error) {
		if f.Request == 1 {
			select { // the automatic read: held until it is ended
			case <-block:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return smallPNG(t), nil
	})
	auto := previewFrame(1)
	auto.Auto = true
	m.imageHandler()(s, auto)
	_ = m.syncImages()
	person := previewFrame(2)
	person.Artifact = "11111111-89ab-cdef-0123-456789abcdef"
	m.imageHandler()(s, person)
	// Drive the host by hand and run every command it returns: the ready
	// frame follows the transmit as a command, which pump's Update would
	// drop (it ran this test's finish half the time under load).
	runImages(t, m, s, func() bool {
		g := s.GridText()
		return strings.Contains(g, `"request":1,"code":"busy"`) && strings.Contains(g, `"op":"ready"`) && strings.Contains(g, `"request":2`)
	})
}

// runImages syncs the host's images and runs every command they return
// until done, never through Update (whose own sync result a caller drops).
func runImages(t *testing.T, m *model, s *term.Session, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out; child shows %q", s.GridText())
		}
		rawOutput(m.syncImages(), m)
		time.Sleep(5 * time.Millisecond)
	}
}

// The same file at the same size asked twice while it is read is one read
// and two placements, each with its own token (archyAstra control 1), kept
// together at limit 2.
func TestBrokerSameFileIsOneReadTwoPlacements(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		reads.Add(1)
		<-release
		return smallPNG(t), nil
	})
	two := 2
	m.cfg.Seams.ImagePreviews = &two
	m.imageHandler()(s, previewFrame(1))
	_ = m.syncImages()
	m.imageHandler()(s, previewFrame(2))
	_ = m.syncImages()
	close(release)
	pump(t, m, s, func() bool { rawOutput(m.syncImages(), m); return len(m.imageRegistry.Active(s)) == 2 })
	ps := m.imageRegistry.Active(s)
	if reads.Load() != 1 || ps[0].Token == ps[1].Token || ps[0].ID == ps[1].ID {
		t.Fatalf("reads %d placements %+v", reads.Load(), ps)
	}
}

// A chat in a background tab costs no automatic read: its request is
// answered hidden (archyAstra control 2). A person's request from it is
// served.
func TestBrokerHiddenPaneGetsNoAutomaticRead(t *testing.T) {
	var reads atomic.Int32
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		reads.Add(1)
		return smallPNG(t), nil
	})
	other, err := term.Start(term.Options{Rows: m.viewRows(), Cols: m.width, Argv: []string{"sleep", "30"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	m.tabs.Add(testTab(other, "shell", false)) // now the current tab
	if m.paneShown(s) {
		t.Skip("the new tab did not become the current one")
	}
	auto := previewFrame(1)
	auto.Auto = true
	m.imageHandler()(s, auto)
	pump(t, m, s, func() bool {
		rawOutput(m.syncImages(), m)
		return strings.Contains(s.GridText(), `"request":1,"code":"hidden"`)
	})
	if reads.Load() != 0 {
		t.Fatalf("a hidden pane's automatic request read %d times", reads.Load())
	}
}

// A pane under a zoomed sibling is not shown: its automatic request gets
// hidden, and once the zoom ends it is told shown, to ask again
// (archyAstra r1 2, the coordinator's ruling C).
func TestBrokerZoomedSiblingHidesAndShownFollows(t *testing.T) {
	var reads atomic.Int32
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		reads.Add(1)
		return smallPNG(t), nil
	})
	other, err := term.Start(term.Options{Rows: m.viewRows(), Cols: m.width, Argv: []string{"sleep", "30"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	cur := m.tabs.Current()
	sibling := &panes.Pane{Session: other, Command: "shell"}
	cur.Layout.Resize(200, 40)
	if err := cur.Layout.Split(false, sibling); err != nil {
		t.Fatal(err)
	}
	cur.Layout.SetFocus(sibling)
	cur.Layout.ToggleZoom()
	if cur.Layout.Zoomed() != sibling {
		t.Fatal("the sibling did not zoom (test setup)")
	}
	if m.paneShown(s) {
		t.Fatal("a pane under a zoomed sibling counts as shown")
	}
	auto := previewFrame(1)
	auto.Auto = true
	m.imageHandler()(s, auto)
	pump(t, m, s, func() bool { rawOutput(m.syncImages(), m); return strings.Contains(s.GridText(), `"code":"hidden"`) })
	cur.Layout.ToggleZoom()
	pump(t, m, s, func() bool { rawOutput(m.syncImages(), m); return strings.Contains(s.GridText(), `"op":"shown"`) })
	if reads.Load() != 0 {
		t.Fatalf("a hidden pane read %d times", reads.Load())
	}
}

// A person's request the cache answers still ends an automatic read in
// flight, so its late result never replaces the person's image (archyAstra
// r1 3).
func TestBrokerCachedRequestEndsAnAutomaticRead(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	m, s := supportedBroker(t, func(ctx context.Context, _ string, f chatimage.Frame) ([]byte, error) {
		if f.Request == 2 { // the automatic read of A
			select {
			case <-hold:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return smallPNG(t), nil
	})
	// B is read once by the person, so the cache holds it.
	b := previewFrame(1)
	b.Artifact = "33333333-89ab-cdef-0123-456789abcdef"
	m.imageHandler()(s, b)
	pump(t, m, s, func() bool { rawOutput(m.syncImages(), m); return len(m.imageRegistry.Active(s)) == 1 })
	auto := previewFrame(2)
	auto.Auto = true
	m.imageHandler()(s, auto)
	_ = m.syncImages()
	b2 := b
	b2.Request = 3
	m.imageHandler()(s, b2)
	pump(t, m, s, func() bool {
		rawOutput(m.syncImages(), m)
		return strings.Contains(s.GridText(), `"request":2,"code":"busy"`)
	})
	if m.images.job != nil {
		t.Fatal("the automatic read still runs")
	}
}

// A shown notice the pane's queue refuses is sent again on a later update,
// as the capability is (archyAstra r2 2).
func TestBrokerShownIsSentAgainWhenRefused(t *testing.T) {
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) { return smallPNG(t), nil })
	refused, sent := 0, 0
	queue := m.images.queue
	m.images.queue = func(to *term.Session, f chatimage.Frame) bool {
		if f.Op == chatimage.OpShown {
			if refused == 0 {
				refused++
				return false
			}
			sent++
		}
		if queue != nil {
			return queue(to, f)
		}
		return to.QueueImage(f)
	}
	if m.images.hidden == nil {
		m.images.hidden = map[*term.Session]bool{}
	}
	m.images.hidden[s] = true // answered hidden earlier; the pane is shown now
	rawOutput(m.syncImages(), m)
	rawOutput(m.syncImages(), m)
	if refused != 1 || sent != 1 || m.images.hidden[s] {
		t.Fatalf("refused %d sent %d still pending %v", refused, sent, m.images.hidden[s])
	}
}
