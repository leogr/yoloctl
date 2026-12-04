package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestDiagramFitsVisibleTranscriptWithDraft(t *testing.T) {
	const longDraft = "line one\nline two\nline three\nline four\nline five"
	for _, tc := range []struct {
		name, draft string
	}{{"empty", ""}, {"multiline", longDraft}} {
		t.Run(tc.name, func(t *testing.T) {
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
			if err := m.SetDraft(tc.draft); err != nil {
				t.Fatal(err)
			}
			settle(t, m, nil)
			act("image")
			initial := requested
			settle(t, m, nil)
			t.Logf("body=%d steady=%d initial=%d reconciled=%d", m.lastBodyHeight, m.steadyBodyHeight(), initial.MaxRows, requested.MaxRows)
			if requested.Request != initial.Request || requested.MaxRows != markdownview.DiagramImageRows(m.lastBodyHeight) {
				t.Fatal("opening and reconciling used different draft heights")
			}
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
			d := m.bodyCache[key].outcomes[0]
			filtered := 0
			for _, line := range strings.Split(m.View().Content, "\n") {
				got := chatimage.FilterLine(line, []chatimage.Placement{{ID: 9, Rows: requested.MaxRows, Cols: requested.MaxCols}})
				filtered += strings.Count(got, string(chatimage.Placeholder))
			}
			t.Logf("display ID=%d, drawing rows=%d, placement=%d×%d, host-visible placeholders=%d, last release=%q", d.Image.ID, len(d.Lines), requested.MaxCols, requested.MaxRows, filtered, released)
			if d.Image.ID != 9 || filtered != requested.MaxRows*requested.MaxCols {
				t.Fatal("accepted tile missing cells in the visible card")
			}
			if tc.draft == "" {
				before := requested
				if err := m.SetDraft(longDraft); err != nil {
					t.Fatal(err)
				}
				// Reconcile before View has published the new body height.
				m.Update(diagramSettleMsg{})
				if requested.Request == before.Request || requested.Token != "token" || requested.MaxRows >= before.MaxRows {
					t.Fatal("editing the composer did not refit the open diagram")
				}
				respond(10, 1)
				if got := m.bodyCache[key].outcomes[0].Image.ID; got != 10 {
					t.Fatalf("refit did not paint after editing the draft: image %d", got)
				}
			}
		})
	}
}
