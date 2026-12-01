package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestManualDuringAutomaticReplacement(t *testing.T) {
	const limit = 5
	m, h := autoModel(t, limit)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 100})
	next := imageMsg("a9eb4b77-cfbd-4b90-aec6-538014c4108d", "manual.png", strings.Repeat("9", 64))
	noAutoPreviews(m, &next)
	m.Update(IncomingMsg{Message: next})
	m.togglePreview(&m.messages[0], 0)
	ready(m, h.requests[0], "oldest")
	for i := 1; i < limit; i++ {
		id := fmt.Sprintf("a%deb4b77-cfbd-4b90-aec6-538014c4108d", i)
		m.Update(IncomingMsg{Message: imageMsg(id, "fill.png", strings.Repeat(fmt.Sprint(i), 64))})
		if len(h.requests) != i+1 {
			t.Fatal(h.requests)
		}
		ready(m, h.requests[i], fmt.Sprint(i))
	}
	m.Update(IncomingMsg{Message: imageMsg("a8eb4b77-cfbd-4b90-aec6-538014c4108d", "pending.png", strings.Repeat("8", 64))})
	if len(h.requests) != limit+1 || !h.requests[limit].Auto {
		t.Fatal(h.requests)
	}
	m.View()
	cells := targetCells(m, actPreview, next.ID)
	if len(cells) == 0 {
		t.Fatal("no manual target")
	}
	clickCell(m, cells[0])
	if len(h.requests) != limit+2 || h.requests[limit+1].Auto || h.requests[limit+1].Artifact.Name != "manual.png" {
		t.Fatal(h.requests)
	}
	// A person's request for a different file ends the outstanding auto job.
	m.Update(PreviewErrorMsg{Request: h.requests[limit].Request, Code: "busy"})
	ready(m, h.requests[limit+1], "manual")
	if !slices.Equal(h.released, []string{"oldest"}) || len(m.previews) != limit {
		t.Fatalf("with room for %d, released %v and retained %d entries", limit, h.released, len(m.previews))
	}
}

func TestAutoEvictsOldestActuallyShown(t *testing.T) {
	m, h := autoModel(t, 2)
	second := imageMsg("a9eb4b77-cfbd-4b90-aec6-538014c4108d", "cached.png", strings.Repeat("9", 64))
	noAutoPreviews(m, &second)
	m.Update(IncomingMsg{Message: second})
	for _, id := range []string{previewMsgID, second.ID} {
		m.View()
		cells := targetCells(m, actPreview, id)
		if len(cells) == 0 {
			t.Fatalf("no click for %s", id)
		}
		clickCell(m, cells[0])
	}
	if len(h.requests) != 2 || h.requests[0].Auto || h.requests[1].Auto {
		t.Fatal(h.requests)
	}
	// A cache hit for the second file can paint before the first file finishes reading.
	host := chatimage.NewRegistry(nil)
	show := func(r PreviewRequest, token string, order uint64) (PreviewReadyMsg, []chatimage.Placement) {
		evicted, ok := host.Activate(m, chatimage.Placement{Token: token, ID: uint32(r.Request), Cols: 2, Rows: 1, Order: order, Request: r.Request}, r.Chip, 2)
		if !ok {
			t.Fatal("failed host activation")
		}
		return PreviewReadyMsg{Request: r.Request, Generation: r.Generation, Token: token, ID: uint32(r.Request), Cols: 2, Rows: 1, Order: order}, evicted
	}
	first, _ := show(h.requests[1], "first-on-screen", 1)
	secondReady, _ := show(h.requests[0], "second-on-screen", 2)
	// Delivery order can also differ from the host's activation order.
	m.Update(secondReady)
	m.Update(first)
	m.Update(IncomingMsg{Message: imageMsg("a8eb4b77-cfbd-4b90-aec6-538014c4108d", "auto.png", strings.Repeat("8", 64))})
	if len(h.requests) != 3 || !h.requests[2].Auto {
		t.Fatal(h.requests)
	}
	newReady, removed := show(h.requests[2], "new", 3)
	m.Update(newReady)
	deliverImageEvictions(m, removed)
	if len(removed) != 1 || removed[0].Token != "first-on-screen" {
		t.Fatal(removed)
	}
	for _, tok := range h.released {
		host.ReleaseToken(m, tok)
	}
	if len(host.Active(m)) != 2 {
		t.Errorf("host has %d pictures instead of two", len(host.Active(m)))
	}
	if len(h.released) != 0 || len(m.previews) != 2 || m.previews[0].token != "second-on-screen" {
		t.Fatalf("host evicts first-on-screen; chat previews %v, released %v", m.previews, h.released)
	}
}

func TestRefitKeepsOpeningOrder(t *testing.T) {
	for _, resize := range []bool{false, true} {
		t.Run(fmt.Sprint(resize), func(t *testing.T) {
			m, h := autoModel(t, 5)
			host := chatimage.NewRegistry(nil)
			m.opts.ReleasePreview = func(token string) tea.Cmd {
				h.released = append(h.released, token)
				host.ReleaseToken(m, token)
				return nil
			}
			show := func(r PreviewRequest, token string, cols int, order uint64) []chatimage.Placement {
				placed := chatimage.Placement{Token: token, ID: uint32(r.Request), Cols: cols, Rows: 1, Order: order, Request: r.Request}
				evicted, ok := host.Activate(m, placed, r.Chip, 5)
				if !ok {
					t.Fatal("failed host activation")
				}
				deliverImageEvictions(m, evicted)
				m.Update(PreviewReadyMsg{Request: r.Request, Generation: r.Generation, Token: token, ID: placed.ID, Cols: cols, Rows: 1, Order: order})
				return evicted
			}
			m.Update(tea.WindowSizeMsg{Width: 70, Height: 90})
			for i := 1; i <= 5; i++ {
				msg := imageMsg(fmt.Sprintf("a%deb4b77-1111-4111-8111-%012d", i, i), fmt.Sprintf("file-%d.png", i), strings.Repeat(fmt.Sprint(i), 64))
				m.markAutoTried(notImageKey(msg.Attachments[0].ArtifactRef))
				m.Update(IncomingMsg{Message: msg})
				x, y := screenCell(t, m, msg.Attachments[0].Name)
				click(m, x, y)
				r := h.requests[i-1]
				cols := 2
				if i == 1 {
					cols = r.Cols
				}
				show(r, fmt.Sprintf("old-%d", i), cols, uint64(i))
			}
			first := "old-1"
			if resize {
				m.Update(tea.WindowSizeMsg{Width: 40, Height: 90})
				if len(h.requests) != 6 || h.requests[5].Artifact.Name != "file-1.png" {
					t.Fatalf("unexpected refit: %+v", h.requests)
				}
				first = "old-1-refitted"
				refit := h.requests[5]
				if refit.Order != 1 {
					t.Fatalf("refit placement order %d, want 1", refit.Order)
				}
				show(refit, first, 2, refit.Order)
			}
			m.Update(IncomingMsg{Message: imageMsg("a6eb4b77-1111-4111-8111-000000000006", "new.png", strings.Repeat("6", 64))})
			r := h.requests[len(h.requests)-1]
			if !r.Auto || r.Artifact.Name != "new.png" {
				t.Fatalf("unexpected request %+v", r)
			}
			evicted := show(r, "new", 2, 7)
			if len(evicted) != 1 || evicted[0].Token != first {
				t.Fatalf("host evicted %v, want %s", evicted, first)
			}
			var shown []string
			for _, p := range m.previews {
				shown = append(shown, p.token)
			}
			t.Logf("after new ready: shown %v; released %v", shown, h.released)
			if len(shown) != 5 || slices.Contains(shown, first) || !slices.Contains(shown, "old-2") {
				t.Error("the second image opened was evicted in place of the first")
			}
			if len(host.Active(m)) != 5 {
				t.Fatalf("host lost an extra preview: %+v", host.Active(m))
			}
		})
	}
}

// Both files have already been placed when chat sees the second one's Ready.
func TestNewestManualPictureSurvivesOlderReady(t *testing.T) {
	for _, mode := range []string{"placement order", "reverse delivery", "old placement evicted"} {
		t.Run(mode, func(t *testing.T) {
			m, h := autoModel(t, 1)
			old := imageMsg("a1eb4b77-cfbd-4b90-aec6-538014c4108d", "auto.png", strings.Repeat("1", 64))
			m.Update(IncomingMsg{Message: old})
			if len(h.requests) != 1 || !h.requests[0].Auto {
				t.Fatal(h.requests)
			}
			m.View()
			cells := targetCells(m, actPreview, previewMsgID)
			if len(cells) == 0 {
				t.Fatal("missing manual Show")
			}
			clickCell(m, cells[0])
			if len(h.requests) != 2 || h.requests[1].Auto {
				t.Fatal(h.requests)
			}
			registry := chatimage.NewRegistry(nil)
			place := func(r PreviewRequest, token string, order uint64) (PreviewReadyMsg, []chatimage.Placement) {
				p := chatimage.Placement{Token: token, ID: uint32(r.Request), Rows: 1, Cols: 2, Order: order, Request: r.Request}
				evicted, ok := registry.Activate(m, p, r.Chip, 1)
				if !ok {
					t.Fatal("could not place image")
				}
				return PreviewReadyMsg{Token: token, ID: p.ID, Request: r.Request, Generation: r.Generation, Rows: 1, Cols: 2, Order: order}, evicted
			}
			a, _ := place(h.requests[0], "auto", 1)
			b, evicted := place(h.requests[1], "manual", 2)
			if mode == "placement order" {
				m.Update(a)
			}
			m.Update(b)
			switch mode {
			case "reverse delivery":
				m.Update(a)
			}
			deliverImageEvictions(m, evicted)
			if len(m.previews) != 1 || m.previews[0].token != "manual" {
				t.Fatal("chat did not retain only the manual image")
			}
			for _, tok := range h.released {
				registry.ReleaseToken(m, tok)
			}
			shown := registry.Active(m)
			if len(shown) != 1 || shown[0].Token != "manual" {
				t.Errorf("after Ready, host active=%v, pane released=%v; want manual", shown, h.released)
			}
			next := imageMsg("a2eb4b77-cfbd-4b90-aec6-538014c4108d", "next.png", strings.Repeat("2", 64))
			m.Update(IncomingMsg{Message: next})
			if len(h.requests) != 3 || !h.requests[2].Auto || h.requests[2].Artifact.Name != "next.png" {
				t.Errorf("next automatic picture issued %d new requests; want 1", len(h.requests)-2)
			}
		})
	}
}

func TestCloseOtherDuringAutoPlacement(t *testing.T) {
	for _, placedBeforeClose := range []bool{false, true} {
		t.Run(fmt.Sprintf("placed-before-close-%v", placedBeforeClose), func(t *testing.T) {
			const limit = 2
			m, h := autoModel(t, limit)
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 90})
			host := chatimage.NewRegistry(nil)
			m.opts.ReleasePreview = func(token string) tea.Cmd { host.ReleaseToken(m, token); return nil }
			var evicted []chatimage.Placement
			place := func(req PreviewRequest, token string, order uint64) PreviewReadyMsg {
				p := chatimage.Placement{ID: uint32(req.Request), Token: token, Cols: 2, Rows: 1, Order: order, Request: req.Request}
				var ok bool
				evicted, ok = host.Activate(m, p, req.Chip, limit)
				if !ok {
					t.Fatal("host activation failed")
				}
				return PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: token, ID: p.ID, Cols: 2, Rows: 1, Order: order}
			}
			var secondID string
			for i, name := range []string{"A", "B"} {
				msg := imageMsg(fmt.Sprintf("a%deb4b77-1111-4111-8111-%012d", i+1, i+1), name+".png", strings.Repeat(fmt.Sprint(i+1), 64))
				noAutoPreviews(m, &msg)
				m.Update(IncomingMsg{Message: msg})
				m.View()
				cells := targetCells(m, actPreview, msg.ID)
				if len(cells) == 0 {
					t.Fatal("missing Show for " + name)
				}
				clickCell(m, cells[0])
				if len(h.requests) != i+1 {
					t.Fatal(h.requests)
				}
				m.Update(place(h.requests[i], name, uint64(i+1)))
				secondID = msg.ID
			}
			m.Update(IncomingMsg{Message: imageMsg("a3eb4b77-1111-4111-8111-000000000003", "C.png", strings.Repeat("3", 64))})
			if len(h.requests) != 3 || !h.requests[2].Auto {
				t.Fatal(h.requests)
			}
			var reply PreviewReadyMsg
			if placedBeforeClose {
				reply = place(h.requests[2], "C", 3)
			}
			acted := false
			for y, line := range strings.Split(view(m), "\n") {
				i := strings.Index(line, "✕")
				if i < 0 {
					continue
				}
				x := m.widthMethod.StringWidth(line[:i])
				row, _ := m.rowAt(y)
				if m.transcriptAction(row, m.transcriptCol(x)).Value != secondID {
					continue
				}
				click(m, x, y)
				acted = true
				break
			}
			if !acted {
				t.Fatal("B's close control was not drawn")
			}
			for _, p := range m.previews {
				if p.token == "B" {
					t.Fatal("B stayed open after clicking its close control")
				}
			}

			if !placedBeforeClose {
				reply = place(h.requests[2], "C", 3)
			}
			m.Update(reply)
			deliverImageEvictions(m, evicted)
			active, drawn := []string{}, []string{}
			for _, p := range host.Active(m) {
				active = append(active, p.Token)
			}
			for _, p := range m.previews {
				if p.token != "" {
					drawn = append(drawn, p.token)
				}
			}
			t.Logf("host %v chat %v", active, drawn)
			if !slices.Equal(active, drawn) {
				t.Fatal("chat still draws a placement the host has removed")
			}
		})
	}
}

func deliverImageEvictions(m *Model, evicted []chatimage.Placement) {
	for _, p := range evicted {
		m.Update(PreviewErrorMsg{Request: p.Request, Code: "evicted", Token: p.Token})
	}
}
