package tui

import (
	"context"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestTabRefitsDiagramAfterCellSizeChange(t *testing.T) {
	m, s := supportedBroker(t, nil)
	limit := 2
	if m.cfg == nil {
		m.cfg = &config.TUI{}
	}
	m.cfg.Seams.ImagePreviews = &limit
	originalPNG := smallPNG(t)
	attached, err := chatimage.Prepare(originalPNG, 10, 20, 20, 10)
	if err != nil {
		t.Fatal(err)
	}
	capability := m.capabilityFrame()
	replies := map[uint64]chatimage.Frame{}
	m.images.queue = func(_ *term.Session, f chatimage.Frame) bool {
		if f.Op == chatimage.OpCapability {
			capability = f
		} else {
			replies[f.Request] = f
		}
		return true
	}

	var request chatimage.Frame
	var released string
	d := markdownview.DiagramImages{}
	d.Send = func(f chatimage.Frame) tea.Cmd { request = f; return nil }
	d.Release = func(token string) tea.Cmd { released = token; return nil }
	rawOutput(m.syncImages(), m)
	d.Capability(capability.Supported, capability.Generation, capability.MaxCols, capability.MaxRows, capability.Pixels)
	d.Open("diagram", "flowchart LR\nA-->B", 20, 10, false)

	// A raster job that has already started must be cancelled by the new
	// measurement rather than finishing at the old pixel dimensions.
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	var blocked uint64
	m.images.prepareDiagram = func(ctx context.Context, f chatimage.Frame, cellW, cellH int) (chatimage.Prepared, error) {
		if f.Request == blocked {
			close(entered)
			<-ctx.Done()
			close(cancelled)
			return chatimage.Prepared{}, ctx.Err()
		}
		view := f.Diagram.View
		if view.Scale == 0 {
			view.Scale = 1
		}
		return chatimage.Prepared{PNG: originalPNG, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &chatimage.DiagramTile{View: view, Width: f.MaxCols * cellW, Height: f.MaxRows * cellH}}, nil
	}
	const occurrence = "diagram"
	image := func(f chatimage.Frame) markdownview.DiagramImage {
		return markdownview.DiagramImage{ID: f.ID, Cols: f.Cols, Rows: f.Rows, Tile: f.Tile}
	}
	finish := func(f chatimage.Frame) chatimage.Frame {
		t.Helper()
		m.answerDiagram(imageMsg{session: s, frame: f})
		deadline := time.Now().Add(2 * time.Minute)
		for replies[f.Request].Op == "" && time.Now().Before(deadline) {
			rawOutput(m.syncImages(), m)
			time.Sleep(time.Millisecond)
		}
		reply := replies[f.Request]
		if reply.Op != chatimage.OpReady || reply.Tile == nil {
			t.Fatalf("raster request did not produce a tile: %+v", reply)
		}
		if id, _ := d.Ready(reply.Request, reply.Generation, reply.Token, image(reply)); id != occurrence {
			t.Fatal("pane did not accept the current tile")
		}
		return reply
	}
	first := finish(request)
	rawOutput(m.showPrepared(s, previewFrame(44), capability.Generation, attached), m)
	d.Zoom(occurrence, "zoom-in", .5, .5)
	zoomed := finish(request)
	if zoomed.Order != first.Order || zoomed.Token != first.Token || zoomed.Tile.View.X <= 0 {
		t.Fatal("zoom did not preserve the placement and set a nonzero crop")
	}
	d.Pan(occurrence, 1, 1)
	old := request
	blocked = old.Request
	m.answerDiagram(imageMsg{session: s, frame: old})
	select {
	case <-entered:
	case <-time.After(2 * time.Minute):
		t.Fatal("old-size raster did not start")
	}
	m.acceptHostCellSize(12, 24)
	rawOutput(m.syncImages(), m)
	select {
	case <-cancelled:
	case <-time.After(2 * time.Minute):
		t.Fatal("new measurement did not cancel the old raster")
	}
	if capability.Pixels != (chatimage.CellPixels{Width: 12, Height: 24}) || len(m.imageRegistry.Active(s)) != 2 {
		t.Fatalf("new measurement lost a placement or went unadvertised: %+v", capability)
	}
	d.Capability(capability.Supported, capability.Generation, capability.MaxCols, capability.MaxRows, capability.Pixels)
	d.Reconcile(map[string]bool{occurrence: true}, 20, 10, false)
	if request.Request == old.Request || request.Token != first.Token || request.Diagram.View != old.Diagram.View {
		t.Fatalf("remeasurement lost the pending crop: %+v", request)
	}
	if id, _ := d.Ready(old.Request, old.Generation, zoomed.Token, image(zoomed)); id != "" || released != "" {
		t.Fatal("pane accepted an old reply or released the retained tile")
	}
	if id, _ := d.Ready(request.Request, request.Generation, zoomed.Token, image(zoomed)); id != "" || released != "" {
		t.Fatal("pane accepted pixels from the previous measurement")
	}
	replacement := finish(request)
	if replacement.Tile.Width != 240 || replacement.Tile.Height != 240 || replacement.ID == zoomed.ID ||
		replacement.Order != first.Order || replacement.Token != first.Token || replacement.Tile.View != old.Diagram.View {
		t.Fatalf("wrong replacement: %+v, tile %+v", replacement, replacement.Tile)
	}
	rawOutput(m.showPrepared(s, previewFrame(45), capability.Generation, attached), m)
	evicted := replies[replacement.Request]
	if evicted.Code != "evicted" || !slices.ContainsFunc(m.imageRegistry.Active(s), func(p chatimage.Placement) bool { return p.Request == 44 }) {
		t.Fatal("the third preview did not evict the oldest diagram while retaining its neighbor")
	}
	d.Fail(evicted.Request, evicted.Token)
	if d.HasTile(occurrence) {
		t.Fatal("true eviction did not restore text")
	}
}
