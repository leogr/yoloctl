package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const flowDest = "img/flow.png"

func flowFollow(t *testing.T) (*Model, *[]PictureRequest, *[]string, markdownview.Action) {
	t.Helper()
	var asked []PictureRequest
	var released []string
	m := &Model{width: 80, height: 24}
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
	m.opts.ReleasePreview = func(tok string) tea.Cmd { released = append(released, tok); return nil }
	m.admissions = filelink.Admissions{flowDest: {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/flow.png"}}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	return m, &asked, &released, markdownview.Action{Kind: markdownview.IntentImage, Value: flowDest, Extra: pictureKey(flowDest, "First", 0)} // r2: the key names the alt text too
}
func renderFlow(m *Model, src string) {
	m.view = renderFileTables([]byte(src), false, false, Markdown, m.width, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, m.pics.view(), testLinks)
	m.keepDrawnPictures()
}

// Removing the opened reference releases its picture, which never moves under
// another caption.
func TestFollowPictureLeavesWithTheOpenedReference(t *testing.T) {
	m, asked, released, show := flowFollow(t)
	renderFlow(m, "![First](img/flow.png)\n\n![Second](img/flow.png)")
	m.togglePicture(show)
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[0].Request, Generation: 1, Token: "first", ID: 7, Cols: 4, Rows: 2})
	renderFlow(m, "![First](img/flow.png)\n\n![Second](img/flow.png)")
	if len(*released) != 0 {
		t.Fatal("unchanged poll released picture")
	}
	renderFlow(m, "![Second](img/flow.png)")
	rows := pictureRows(t, "![Second](img/flow.png)", m.pics.view())
	if len(*released) != 1 || strings.Contains(strings.Join(rows, ""), "╭") {
		t.Fatalf("removed First; releases %v, rows %v", *released, rows)
	}
}

// After a busy answer the next Show asks again.
func TestFollowPictureNextShowRetries(t *testing.T) {
	m, asked, _, show := flowFollow(t)
	m.togglePicture(show)
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[0].Request, Code: "busy"})
	m.togglePicture(show)
	if len(*asked) != 2 {
		t.Fatalf("requests after Show following busy = %d", len(*asked))
	}
}

// Esc before the picture arrives abandons it and frees the late reply.
func TestFollowPictureEscBeforeReady(t *testing.T) {
	m, asked, released, _ := flowFollow(t)
	renderFlow(m, "![First](img/flow.png)")
	key := func(k rune) { m.Update(tea.KeyPressMsg(tea.Key{Code: k})) }
	key(tea.KeyTab)
	key(tea.KeyEnter)
	if len(*asked) != 1 {
		t.Fatal(*asked)
	}
	key(tea.KeyEsc)
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[0].Request, Generation: 1, Token: "late", ID: 7, Cols: 4, Rows: 2})
	if len(*released) != 1 || len(m.pics.view().shown) != 0 {
		t.Fatalf("ready after Esc: releases %v, shown %v", *released, m.pics.view().shown)
	}
}

// A narrower view leaves no picture wider than itself.
func TestFollowPictureNoWiderThanTheView(t *testing.T) {
	m, asked, _, show := flowFollow(t)
	renderFlow(m, "![First](img/flow.png)")
	m.togglePicture(show)
	r := (*asked)[0]
	m.picturesUpdate(PictureReadyMsg{Request: r.Request, Generation: 1, Token: "old", ID: 7, Cols: r.Cols, Rows: 2})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 16})
	renderFlow(m, "![First](img/flow.png)")
	for _, p := range m.pics.view().shown {
		if p.cols+4 > m.width {
			t.Fatalf("picture still %d columns, body width %d, requests %v", p.cols, m.width, *asked)
		}
	}
}

// Show, then f or End before the picture arrives: the picture still shows at
// its reference, and the view keeps following the end with no focus back.
func TestFollowPictureAskedBeforeEndStillShows(t *testing.T) {
	for _, press := range []rune{'f', tea.KeyEnd} {
		m, _ := fileModel(t, "![First](img/flow.png)\n\n"+numbered(0, 60), Markdown)
		var asked []PictureRequest
		m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
		m.admissions = filelink.Admissions{flowDest: {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/flow.png"}}
		_, redraw := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
		applyWork(t, m, redraw)
		key(m, tea.KeyTab, 0)
		key(m, tea.KeyEnter, 0)
		if len(asked) != 1 {
			t.Fatalf("%q: Show asked %d pictures", press, len(asked))
		}
		applyWork(t, m, key(m, press, 0))
		_, ready := m.Update(PictureReadyMsg{Request: asked[0].Request, Generation: 1, Token: "t", ID: 7, Cols: 4, Rows: 2})
		drive(t, m, ready)
		if len(m.pics.view().shown) != 1 || !m.following || m.top != m.maxTop() || m.chipFocus.Value != "" {
			t.Fatalf("%q: shown %d, following=%v top=%d of %d, focus %+v", press, len(m.pics.view().shown), m.following, m.top, m.maxTop(), m.chipFocus)
		}
	}
}
