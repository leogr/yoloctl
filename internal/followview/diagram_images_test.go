package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestFollowDiagramGraphicsCapabilityAndRelease(t *testing.T) {
	m := mermaidModel(t, fence(1), &fakeRenderer{rows: 30})
	m.opts.PreviewImage = func(PictureRequest) tea.Cmd { return nil }
	var requested chatimage.Frame
	var released string
	m.opts.DiagramControl = func(f chatimage.Frame) tea.Cmd { requested = f; return nil }
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = token; return nil }
	if m.view.drawn.diagrams[0].Controls.OfferImage {
		t.Fatal("unqualified Follow offered Image")
	}
	_, cmd := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 256, MaxRows: 256})
	applyWork(t, m, cmd)
	initial := m.view.drawn.diagrams[0]
	if !initial.Controls.OfferImage || initial.Image.ID != 0 {
		t.Fatal("Follow did not offer qualified graphics next to the text")
	}
	act := func(extra string) {
		applyWork(t, m, m.diagramAction(markdownview.Action{Kind: markdownview.IntentDiagram, Value: initial.Controls.ID, Extra: extra}))
	}
	act("image")
	f := requested
	if f.Op != chatimage.OpDiagram || f.Diagram.View.Scale != 0 || !strings.Contains(f.Diagram.Text, "n1") {
		t.Fatalf("unexpected fit request: %+v", f)
	}
	_, cmd = m.Update(PictureReadyMsg{Request: f.Request, Generation: 1, ID: 11, Token: "follow-token", Cols: f.MaxCols, Rows: f.MaxRows,
		Tile: &chatimage.DiagramTile{View: chatimage.DiagramView{Scale: .75, Dark: m.dark}, Width: f.MaxCols * 8, Height: f.MaxRows * 16}})
	applyWork(t, m, cmd)
	d := m.view.drawn.diagrams[0]
	if !d.Controls.Image || d.Image.ID != 11 || !strings.ContainsRune(d.Lines[0], chatimage.Placeholder) {
		t.Fatal("Follow did not render the host's tile")
	}
	saveMermaidByRename(t, m, fence(1)+"\nnew paragraph\n")
	if got := m.view.drawn.diagrams[0]; !got.Controls.Image || got.Image.ID != 11 || released != "" {
		t.Fatal("saving prose closed the unchanged diagram's image")
	}
	act("source")
	if released != "follow-token" || !m.view.drawn.diagrams[0].Controls.Source || m.view.drawn.diagrams[0].Image.ID != 0 {
		t.Fatal("Source did not release the tile and restore the fence")
	}
	act("text")
	if got := m.view.drawn.diagrams[0]; got.Controls.Source || got.Image.ID != 0 || !strings.HasPrefix(got.Lines[0], "drawn") {
		t.Fatal("Text did not restore the previous crop")
	}
}
