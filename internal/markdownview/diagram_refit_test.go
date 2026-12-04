package markdownview

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestDiagramRefitResumesAfterAnotherVisibleTileTakesTheSlot(t *testing.T) {
	var request chatimage.Frame
	d := DiagramImages{Send: func(f chatimage.Frame) tea.Cmd { request = f; return nil }}
	pixels := chatimage.CellPixels{Width: 10, Height: 20}
	d.Capability(true, 1, 120, 25, pixels)
	ready := func(id string, pixels chatimage.CellPixels) {
		t.Helper()
		view := request.Diagram.View
		if view.Scale == 0 {
			view.Scale = 1
		}
		tile := &chatimage.DiagramTile{View: view, Width: request.MaxCols * pixels.Width, Height: request.MaxRows * pixels.Height}
		if accepted, _ := d.Ready(request.Request, request.Generation, id, DiagramImage{ID: 1, Cols: request.MaxCols, Rows: request.MaxRows, Tile: tile}); accepted != id {
			t.Fatalf("ready for %s accepted as %q", id, accepted)
		}
	}
	d.Open("left", "flowchart LR\nA-->B", 12, 4, false)
	ready("left", pixels)
	d.Open("right", "flowchart LR\nC-->D", 12, 4, false)
	ready("right", pixels)

	pixels = chatimage.CellPixels{Width: 12, Height: 24}
	visible := map[string]bool{"left": true, "right": true}
	d.Capability(true, 1, 120, 25, pixels)
	d.Reconcile(visible, 12, 4, false)
	old := request
	if old.Token != "left" {
		t.Fatal("expected the first visible refit")
	}
	d.Zoom("right", "zoom-in", .5, .5)
	if request.Token != "right" {
		t.Fatal("zoom did not supersede the pending refit")
	}
	ready("right", pixels)
	d.Reconcile(visible, 12, 4, false)
	if request.Token != old.Token || request.Request == old.Request || request.Diagram.View != old.Diagram.View {
		t.Fatalf("left tile did not resume its refit: %+v", request)
	}
	ready("left", pixels)
	settled := request.Request
	d.Reconcile(visible, 12, 4, false)
	if request.Request != settled {
		t.Fatal("settled tiles kept requesting refits")
	}
}
