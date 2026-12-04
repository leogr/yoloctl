package main

import (
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestStandaloneRefitsDiagramAfterCellSizeChange(t *testing.T) {
	img, sent := probedImages(t, nil)
	img.limit = 2
	png := standalonePNG(t)
	img.prepareDiagram = func(_ context.Context, f chatimage.Frame, cellW, cellH int) (chatimage.Prepared, error) {
		view := f.Diagram.View
		if view.Scale == 0 {
			view.Scale = 1
		}
		return chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &chatimage.DiagramTile{View: view, Width: f.MaxCols * cellW, Height: f.MaxRows * cellH}}, nil
	}
	var request chatimage.Frame
	var released string
	d := markdownview.DiagramImages{
		Send:    func(f chatimage.Frame) tea.Cmd { request = f; return nil },
		Release: func(token string) tea.Cmd { released = token; return nil },
	}
	const occurrence = "diagram"
	image := func(f chatui.PreviewReadyMsg) markdownview.DiagramImage {
		return markdownview.DiagramImage{ID: f.ID, Cols: f.Cols, Rows: f.Rows, Tile: f.Tile}
	}
	finish := func(f chatimage.Frame) chatui.PreviewReadyMsg {
		t.Helper()
		if cmd, _ := img.update(standaloneDiagramMsg(f)); cmd != nil {
			t.Fatal("raster request did not start")
		}
		select {
		case done := <-sent:
			cmd, _ := img.update(done)
			_, messages := runStandalone(cmd)
			if len(messages) != 1 {
				t.Fatalf("raster replies: %+v", messages)
			}
			reply, ok := messages[0].(chatui.PreviewReadyMsg)
			if !ok || reply.Tile == nil {
				t.Fatalf("did not receive a tile: %+v", messages)
			}
			if id, _ := d.Ready(reply.Request, reply.Generation, reply.Token, image(reply)); id != occurrence {
				t.Fatal("pane did not accept the current tile")
			}
			return reply
		case <-time.After(2 * time.Minute):
			t.Fatal("raster job did not finish")
			return chatui.PreviewReadyMsg{}
		}
	}
	d.Capability(true, 1, 256, 256, chatimage.CellPixels{Width: 10, Height: 20})
	d.Open(occurrence, "flowchart LR\nA-->B", 20, 10, false)
	first := finish(request)
	picture, err := chatimage.Prepare(png, 10, 20, 20, 10)
	if err != nil {
		t.Fatal(err)
	}
	runStandalone(img.show(chatui.PreviewRequest{Request: 47, Generation: 1}, picture))
	d.Zoom(occurrence, "zoom-in", .5, .5)
	oldRequest := request
	zoomed := finish(request)

	cmd, _ := img.update(uv.CellSizeEvent{Width: 12, Height: 24})
	_, messages := runStandalone(cmd)
	capability := messages[0].(chatui.PreviewCapabilityMsg)
	if !capability.Supported || capability.Generation == zoomed.Generation ||
		capability.Pixels != (chatimage.CellPixels{Width: 12, Height: 24}) || len(img.active) != 2 {
		t.Fatalf("bad cell-size announcement or lost slot: %+v %+v", capability, img.active)
	}
	if cmd, _ := img.update(standaloneDiagramMsg(oldRequest)); cmd != nil || img.job != nil {
		t.Fatal("standalone owner acted on a diagram request from the old measurement")
	}
	d.Capability(capability.Supported, capability.Generation, capability.MaxCols, capability.MaxRows, capability.Pixels)
	d.Reconcile(map[string]bool{occurrence: true}, 20, 10, false)
	if request.Request == oldRequest.Request || request.Token != first.Token || request.Diagram.View != zoomed.Tile.View {
		t.Fatalf("remeasurement lost zoom or source placement: %+v", request)
	}
	if id, _ := d.Ready(zoomed.Request, zoomed.Generation, zoomed.Token, image(zoomed)); id != "" || released != "" {
		t.Fatal("pane accepted an old tile or released the retained placement")
	}
	current := finish(request)
	if current.Tile.Width != 240 || current.Tile.Height != 240 || current.ID == zoomed.ID ||
		current.Order != first.Order || current.Token != first.Token || len(img.active) != 2 || img.active[1].Request != 47 {
		t.Fatalf("wrong replacement or neighboring slot: %+v %+v", current, img.active)
	}
	_, messages = runStandalone(img.show(chatui.PreviewRequest{Request: 48, Generation: capability.Generation}, picture))
	gone := messages[0].(chatui.PreviewErrorMsg)
	if gone.Code != "evicted" || gone.Token != first.Token {
		t.Fatalf("third preview should evict the refitted diagram first: %+v", gone)
	}
	d.Fail(gone.Request, gone.Token)
	if d.HasTile(occurrence) {
		t.Fatal("true eviction did not restore text")
	}
}

func TestStandaloneDiagramRefitWaitsForPreview(t *testing.T) {
	unblock := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	})
	png := standalonePNG(t)
	img, sent := probedImages(t, func(ctx context.Context, _ string, _ chatimage.Frame) ([]byte, error) {
		select {
		case <-unblock:
			return png, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	img.limit = 2
	view := chatimage.DiagramView{Scale: 1}
	const source = "flowchart LR\nA-->B"
	first := chatimage.DiagramFrame(1, 1, 12, 4, "", source, view)
	tile := chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: 12, Rows: 4,
		Tile: &chatimage.DiagramTile{View: view, Width: 120, Height: 80}}
	_, messages := runStandalone(img.showDiagram(first, tile))
	placement := messages[0].(chatui.PreviewReadyMsg)
	if cmd, _ := img.update(standaloneRequest(17)); cmd != nil || img.job == nil {
		t.Fatal("ordinary preview did not start")
	}
	worker := img.job
	prepared := make(chan chatimage.Frame, 2)
	img.prepareDiagram = func(_ context.Context, f chatimage.Frame, w, h int) (chatimage.Prepared, error) {
		prepared <- f
		return chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &chatimage.DiagramTile{View: f.Diagram.View, Width: f.MaxCols * w, Height: f.MaxRows * h}}, nil
	}
	for i, wanted := range []chatimage.DiagramView{{X: 3, Scale: 2}, {X: 7, Scale: 3}} {
		frame := chatimage.DiagramFrame(1, uint64(i+2), 12, 4, placement.Token, source, wanted)
		if cmd, _ := img.update(standaloneDiagramMsg(frame)); cmd != nil || img.job != worker {
			t.Fatal("refit did not wait for the ordinary preview")
		}
	}
	done := func() tea.Cmd {
		t.Helper()
		select {
		case msg := <-sent:
			cmd, _ := img.update(msg)
			return cmd
		case <-time.After(2 * time.Minute):
			t.Fatal("preview did not finish")
			return nil
		}
	}
	close(unblock)
	_, messages = runStandalone(done())
	if len(messages) != 1 || messages[0].(chatui.PreviewReadyMsg).Request != 17 {
		t.Fatalf("ordinary preview lost its reply: %+v", messages)
	}
	_, messages = runStandalone(done())
	if len(messages) != 1 {
		t.Fatalf("refit replies: %+v", messages)
	}
	refit := messages[0].(chatui.PreviewReadyMsg)
	rendered := <-prepared
	if refit.Request != 3 || rendered.Request != 3 || refit.Tile.View != (chatimage.DiagramView{X: 7, Scale: 3}) ||
		refit.Token != placement.Token || refit.Order != placement.Order || refit.ID == placement.ID ||
		len(img.active) != 2 || img.active[1].Request != 17 {
		t.Fatalf("latest refit lost its crop, slot, or neighbor: %+v %+v", refit, img.active)
	}
}
