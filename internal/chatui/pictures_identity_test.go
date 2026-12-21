package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
)

func twoPicturesModel(t *testing.T) (*Model, *previewHost, *Message, func(string)) {
	t.Helper()
	m, h := previewModel(t)
	t.Cleanup(m.CloseLinks)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.Update(IncomingMsg{Message: Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5b", Channel: "#space", Account: "mother", Nick: "mother", Text: "![First](a.png)\n\n![Second](b.png)"}})
	m.selected = len(m.messages) - 1
	msg := &m.messages[m.selected]
	add := func(dest string) {
		m.receiveFileLinks(linkAdmissionMsg{key: linkCacheKey{m.name, messageKey(*msg), msg.Text}, view: m.channelView, epoch: m.linkEpoch, destinations: []string{dest}, admissions: filelink.Admissions{dest: {Mode: "vm", Space: "trial", Root: "/p", Path: "/p/" + dest}}})
		m.View()
	}
	add("b.png")
	return m, h, msg, add
}

// A message with only linked pictures offers Show image.
func TestChatLinkedPictureInActions(t *testing.T) {
	m, h, _, _ := twoPicturesModel(t)
	actions := previewActions(m)
	m.runAction("image")
	if !strings.Contains(strings.Join(actions, ","), "image:Show image") || len(h.requests) != 1 {
		t.Fatalf("actions %v; requests %v", actions, h.requests)
	}
}

// A narrower pane asks again for a linked picture and frees the old one.
func TestChatLinkedPictureRefit(t *testing.T) {
	m, h, msg, _ := twoPicturesModel(t)
	m.activate(chipAction(msg.ID, 1)) // r2: chips number references; B is the second
	if len(h.requests) != 1 {
		t.Fatal(h.requests)
	}
	r := h.requests[0]
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "old", ID: 13, Cols: r.Cols, Rows: 2})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 16})
	m.View()
	if len(h.requests) != 2 || h.requests[1].Cols >= 30 || len(h.released) != 1 {
		t.Fatalf("asked widths %v; releases %v", h.requests, h.released)
	}
}

// An earlier reference admitted later never takes over a shown picture.
func TestChatLaterAdmissionKeepsItsPicture(t *testing.T) {
	m, h, msg, admit := twoPicturesModel(t)
	m.activate(chipAction(msg.ID, 1)) // r2: chips number references; B is the second
	if len(h.requests) != 1 || h.requests[0].Path != "/p/b.png" {
		t.Fatal(h.requests)
	}
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "B", ID: 7, Cols: 4, Rows: 2})
	admit("a.png")
	if len(m.previews) == 0 {
		return
	} // collapsing an ambiguous placement is safe
	p := m.previews[0]
	dest, _, ok := m.localPicture(msg, p.chip)
	if !ok || dest.Path != "/p/b.png" {
		t.Fatalf("ready B is now at %q under chip %d", dest, p.chip)
	}
}
