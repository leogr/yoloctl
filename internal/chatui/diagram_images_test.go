package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestChatDiagramImageAndTextFallback(t *testing.T) {
	m := diagramChat(t, &fakeDiagrams{}, 120, 27)
	m.opts.PreviewImage = func(PreviewRequest) tea.Cmd { return nil }
	var requested chatimage.Frame
	var released string
	m.opts.DiagramControl = func(f chatimage.Frame) tea.Cmd { requested = f; return nil }
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = token; return nil }
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	const key = "server:a"
	if m.bodyCache[key].outcomes[0].Controls.OfferImage {
		t.Fatal("an unqualified host offered Image")
	}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 256, MaxRows: 256})
	settle(t, m, nil)
	view := m.bodyCache[key].outcomes[0]
	if !view.Controls.OfferImage || view.Image.ID != 0 {
		t.Fatalf("no opt-in Image for fitting drawing: %+v", view.Controls)
	}
	act := func(extra string) {
		m.diagramAction(fenceRef{key, 0}, action{Kind: markdownview.IntentDiagram, Value: view.Controls.ID, Extra: extra})
	}
	act("image")
	if requested.Op != chatimage.OpDiagram || requested.Diagram.View.Scale != 0 || !strings.Contains(requested.Diagram.Text, "n1") {
		t.Fatalf("did not request the fitted source: %+v", requested)
	}
	respond := func(id uint32, scale float64) {
		f := requested
		m.Update(PreviewReadyMsg{Request: f.Request, Generation: 1, ID: id, Token: "token", Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &chatimage.DiagramTile{View: chatimage.DiagramView{Scale: scale, Dark: m.theme.Dark}, Width: f.MaxCols * 8, Height: f.MaxRows * 16}})
		settle(t, m, nil)
	}
	respond(9, 1)
	drawing := m.bodyCache[key].outcomes[0]
	if !drawing.Controls.Image || drawing.Image.ID != 9 || !strings.ContainsRune(drawing.Lines[0], chatimage.Placeholder) {
		t.Fatalf("ready image did not replace the text: %+v", drawing.Controls)
	}
	act("zoom-in")
	if requested.Token != "token" || requested.Diagram.View.Scale <= 1 {
		t.Fatalf("zoom lost the tile's placement: %+v", requested)
	}
	respond(10, requested.Diagram.View.Scale)
	m.Update(PreviewErrorMsg{Request: requested.Request, Token: "token", Code: "evicted"})
	settle(t, m, nil)
	if released != "token" || m.bodyCache[key].outcomes[0].Image.ID != 0 ||
		m.bodyCache[key].outcomes[0].Lines[0] != "drawn n1" {
		t.Fatal("eviction did not restore the ordinary drawing")
	}
}
