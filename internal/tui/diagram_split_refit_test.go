package tui

import (
	"context"
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestSplitPaneDiagramRefits(t *testing.T) {
	for _, tc := range []struct {
		name            string
		reverse, serial bool
	}{
		{"separate", false, true},
		{"left-first", false, false},
		{"right-first", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) { checkSplitPaneRefits(t, tc.reverse, tc.serial) })
	}
}
func checkSplitPaneRefits(t *testing.T, reverse, serial bool) {
	m, left := supportedBroker(t, nil)
	right, err := term.Start(term.Options{Rows: m.viewRows(), Cols: m.width,
		Argv: []string{"sleep", "30"}, OnImage: m.imageHandler()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(right.Close)
	layout := m.tabs.Current().Layout
	layout.Resize(200, 40)
	if err := layout.Split(false, &panes.Pane{Session: right, Command: "follow"}); err != nil {
		t.Fatal(err)
	}
	sessions := []*term.Session{left, right}
	if !m.paneShown(left) || !m.paneShown(right) {
		t.Fatal("two visible panes required")
	}
	caps := map[*term.Session]chatimage.Frame{}
	replies := map[*term.Session]chatimage.Frame{}
	m.images.queue = func(s *term.Session, f chatimage.Frame) bool {
		switch f.Op {
		case chatimage.OpCapability:
			caps[s] = f
		case chatimage.OpReady, chatimage.OpError:
			replies[s] = f
		}
		return true
	}
	source := "flowchart LR\nA-->B"
	png := smallPNG(t)
	prepare := func(_ context.Context, f chatimage.Frame, w, h int) (chatimage.Prepared, error) {
		v := f.Diagram.View
		if v.Scale == 0 {
			v.Scale = 1
		}
		return chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows, Tile: &chatimage.DiagramTile{
			View: v, Width: f.MaxCols * w, Height: f.MaxRows * h}}, nil
	}
	m.images.prepareDiagram = prepare
	images := map[*term.Session]*markdownview.DiagramImages{}
	requests := map[*term.Session]chatimage.Frame{}
	initial := map[*term.Session]chatimage.Frame{}
	deliver := func(s *term.Session, f chatimage.Frame) {
		switch f.Op {
		case chatimage.OpReady:
			id, _ := images[s].Ready(f.Request, f.Generation, f.Token, markdownview.DiagramImage{ID: f.ID, Cols: f.Cols, Rows: f.Rows, Tile: f.Tile})
			if id != "fence" {
				t.Fatal("current tile was refused")
			}
		case chatimage.OpError:
			images[s].Fail(f.Request, f.Token)
		default:
			t.Fatal("missing response")
		}
	}
	for _, s := range sessions {
		d := &markdownview.DiagramImages{
			Send: func(f chatimage.Frame) tea.Cmd { requests[s] = f; return nil },
			Release: func(token string) tea.Cmd {
				m.imageHandler()(s, chatimage.Frame{Op: chatimage.OpRelease, Token: token})
				return nil
			},
		}
		images[s] = d
		c := m.capabilityFrame()
		d.Capability(c.Supported, c.Generation, c.MaxCols, c.MaxRows, c.Pixels)
		d.Open("fence", source, 12, 4, false)
		for i := 0; i < 2; i++ {
			f := requests[s]
			p, _ := prepare(context.Background(), f, 10, 20)
			rawOutput(m.showDiagram(s, f, c.Generation, p), m)
			deliver(s, replies[s])
			if i == 0 {
				d.Zoom("fence", "zoom-in", .5, .5)
			}
		}
		if len(m.imageRegistry.Active(s)) != 1 || replies[s].Tile.View.Scale != 1.25 {
			t.Fatal("missing zoomed placement")
		}
		initial[s] = replies[s]
	}
	clear(replies)
	if reverse {
		sessions[0], sessions[1] = sessions[1], sessions[0]
	}
	m.acceptHostCellSize(12, 24)
	runSplitImageCommands(m, m.syncImages())
	for _, s := range sessions {
		c := caps[s]
		if c.Pixels != (chatimage.CellPixels{Width: 12, Height: 24}) {
			t.Fatal("missing cell measurement")
		}
		d := images[s]
		d.Capability(c.Supported, c.Generation, c.MaxCols, c.MaxRows, c.Pixels)
		d.Reconcile(map[string]bool{"fence": true}, 12, 4, false)
		f := requests[s]
		if f.Token == "" || f.Diagram.View.Scale != 1.25 {
			t.Fatal("expected refit of existing image")
		}
		m.imageHandler()(s, f)
		if serial {
			until := time.Now().Add(5 * time.Second)
			for replies[s].Op == "" && time.Now().Before(until) {
				runSplitImageCommands(m, m.syncImages())
				time.Sleep(time.Millisecond)
			}
		}
	}
	until := time.Now().Add(5 * time.Second)
	for len(replies) < 2 && time.Now().Before(until) {
		runSplitImageCommands(m, m.syncImages())
		time.Sleep(time.Millisecond)
	}
	for _, s := range sessions {
		deliver(s, replies[s])
	}
	runSplitImageCommands(m, m.syncImages())
	for _, s := range sessions {
		side := "left"
		if s == right {
			side = "right"
		}
		f := replies[s]
		t.Logf("pane %s: %s %s, retained image=%t, host placements=%d", side, f.Op, f.Code, images[s].HasTile("fence"), len(m.imageRegistry.Active(s)))
		old := initial[s]
		if f.Op != chatimage.OpReady || f.Tile.Width != 144 || f.Tile.Height != 96 || f.Tile.View != old.Tile.View ||
			f.Token != old.Token || f.Order != old.Order || f.ID == old.ID || !images[s].HasTile("fence") {
			t.Errorf("pane %s lost its refit", side)
		}
	}
}

// The fixture pumps the broker explicitly. Deliver ready here so a full
// Update cannot also drain another finished raster and lose its returned
// transmit command.
func runSplitImageCommands(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if ready, ok := msg.(imageReadyMsg); ok {
		m.imageReady(ready)
		return
	}
	if v := reflect.ValueOf(msg); v.IsValid() && v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeOf(tea.Cmd(nil)) {
		for i := range v.Len() {
			runSplitImageCommands(m, v.Index(i).Interface().(tea.Cmd))
		}
	}
}

func TestQueuedDiagramRefitKeepsLatestVisibleRequest(t *testing.T) {
	for _, end := range []string{"finish", "remeasure", "hide", "cancel", "release"} {
		t.Run(end, func(t *testing.T) {
			m, s := supportedBroker(t, nil)
			png := smallPNG(t)
			var reply chatimage.Frame
			m.images.queue = func(_ *term.Session, f chatimage.Frame) bool {
				if f.Op == chatimage.OpReady || f.Op == chatimage.OpError {
					reply = f
				}
				return true
			}
			const source = "flowchart LR\nA-->B"
			first := chatimage.DiagramFrame(1, 1, 12, 4, "", source, chatimage.DiagramView{Scale: 1})
			tile := chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: 12, Rows: 4,
				Tile: &chatimage.DiagramTile{View: first.Diagram.View, Width: 120, Height: 80}}
			rawOutput(m.showDiagram(s, first, 1, tile), m)
			placement := reply
			reply = chatimage.Frame{}

			// While the worker is occupied by a picture, queue a refit.
			// A second update supplies a newer crop, even with a full
			// ordinary control inbox.
			blocking := &imageJob{generation: 1, cellW: 10, cellH: 20, prepared: tile}
			m.images.job = blocking
			handler := m.imageHandler()
			handler(s, chatimage.DiagramFrame(1, 2, 12, 4, placement.Token, source, chatimage.DiagramView{X: 5, Scale: 2}))
			runSplitImageCommands(m, m.syncImages())
			for range imageInboxCap {
				handler(s, chatimage.Frame{Op: chatimage.OpRelease, Token: "another"})
			}
			wanted := chatimage.DiagramView{X: 10, Scale: 3}
			handler(s, chatimage.DiagramFrame(1, 3, 12, 4, placement.Token, source, wanted))
			handler(s, chatimage.DiagramFrame(1, 2, 12, 4, placement.Token, source, chatimage.DiagramView{X: 5, Scale: 2}))
			runSplitImageCommands(m, m.syncImages())
			if reply.Op != "" || len(m.images.diagramRefits) != 1 || m.images.diagramRefits[0].frame.Request != 3 {
				t.Fatalf("latest refit did not wait: reply=%+v queue=%+v", reply, m.images.diagramRefits)
			}

			prepared := make(chan chatimage.Frame, 2)
			m.images.prepareDiagram = func(_ context.Context, f chatimage.Frame, w, h int) (chatimage.Prepared, error) {
				prepared <- f
				return chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
					Tile: &chatimage.DiagramTile{View: f.Diagram.View, Width: f.MaxCols * w, Height: f.MaxRows * h}}, nil
			}
			switch end {
			case "remeasure":
				m.acceptHostCellSize(12, 24)
			case "hide":
				other, err := term.Start(term.Options{Rows: m.viewRows(), Cols: m.width, Argv: []string{"sleep", "30"}})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(other.Close)
				m.tabs.Add(testTab(other, "shell", false))
				if m.paneShown(s) {
					t.Fatal("new tab should hide the waiting pane")
				}
			case "cancel":
				handler(s, chatimage.Frame{Op: chatimage.OpDiagramCancel, Request: 3})
			case "release":
				handler(s, chatimage.Frame{Op: chatimage.OpRelease, Token: placement.Token})
			}
			blocking.done = true
			runSplitImageCommands(m, m.syncImages())
			if end != "finish" {
				if len(m.images.diagramRefits) != 0 || m.images.job != nil {
					t.Fatal("superseded refit was retained or started")
				}
				if end == "hide" && reply.Code != "hidden" {
					t.Fatalf("waiting pane did not receive hidden: %+v", reply)
				}
				if end == "remeasure" && reply.Op != "" {
					t.Fatalf("remeasurement reported a failure for the old refit: %+v", reply)
				}
				return
			}
			select {
			case f := <-prepared:
				if f.Request != 3 || f.Diagram.View != wanted {
					t.Fatalf("broker rendered a superseded crop: %+v", f)
				}
			case <-time.After(hostFailSafe):
				t.Fatal("latest refit did not start")
			}
			until := time.Now().Add(hostFailSafe)
			for reply.Op == "" && time.Now().Before(until) {
				runSplitImageCommands(m, m.syncImages())
				time.Sleep(time.Millisecond)
			}
			if reply.Op != chatimage.OpReady || reply.Token != placement.Token || reply.Order != placement.Order ||
				reply.ID == placement.ID || reply.Tile.View != wanted {
				t.Fatalf("latest refit did not replace its placement: %+v", reply)
			}
		})
	}
}
