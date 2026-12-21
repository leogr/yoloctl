package chatui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
)

// A picture a message links to, in the workdir, reads "▣ alt [Show]" once
// admitted; Show asks the host for the admitted file (no artifact), and the
// ready picture is placed under the line holding its Show.
func TestChatLocalPicture(t *testing.T) {
	m, h := previewModel(t)
	t.Cleanup(m.CloseLinks)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, t := range ts {
			out[t] = nil
		}
		return out
	}}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.Update(IncomingMsg{Message: Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5b", Channel: "#space", Account: "mother", Nick: "mother", Text: "see ![Build flow](docs/img/flow.png) and ![Chart](https://example.com/c.png)"}})
	m.View()
	if cmd := m.settleFileLinks(); cmd != nil {
		m.receiveFileLinks(cmd().(linkAdmissionMsg))
	}
	msg := &m.messages[len(m.messages)-1]
	body := m.body(msg, 80)
	text := ""
	for _, l := range body.lines {
		text += l.Text + "\n"
	}
	// A web picture stays chat's label-only link.
	if !strings.Contains(text, "▣ Build flow [Show]") || !strings.Contains(text, "and !Chart") {
		t.Fatalf("message:\n%s", text)
	}
	// The action drawn on [Show] is what a click runs.
	var show action
	for _, l := range body.lines {
		for _, p := range l.Pieces {
			if strings.Contains(l.Text[p.Start:p.End], "Show") {
				show = p.Act
			}
		}
	}
	if show != chipAction(msg.ID, 0) {
		t.Fatalf("Show is %+v, not the message's picture chip", show)
	}
	x, y := screenCell(t, m, "[Show]")
	move(m, x, y)
	if !underlined(m.View().Content, "[Show]") {
		t.Fatal("the hovered underline must start at the opening bracket")
	}
	m.activate(show)
	if len(h.requests) == 0 {
		t.Fatal("Show asked for nothing")
	}
	r := h.requests[len(h.requests)-1]
	if r.Path != "/p/docs/img/flow.png" || r.Artifact.ID != "" || r.Chip != "▣ flow.png" {
		t.Fatalf("request %+v", r)
	}
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "tok", ID: 0x010203, Cols: 4, Rows: 2})
	if !m.previewShown(msg) {
		t.Fatal("not shown")
	}
	out := m.View().Content
	at := strings.Index(out, "Build flow")
	if at < 0 || !strings.Contains(out[at:], "\U0010EEEE") {
		t.Fatalf("the picture is not under its line:\n%s", out)
	}
	// While shown the caption still locates the picture, without Show.
	body = m.body(msg, 80)
	shown := ""
	for _, l := range body.lines {
		shown += l.Text + "\n"
		for _, p := range l.Pieces {
			if strings.Contains(l.Text[p.Start:p.End], "Build flow") && p.Act != show {
				t.Fatalf("the shown caption acts %+v, not %+v", p.Act, show)
			}
		}
	}
	if strings.Contains(shown, "[Show]") {
		t.Fatalf("Show while shown:\n%s", shown)
	}
	m.activate(show)
	if len(h.released) == 0 || h.released[len(h.released)-1] != "tok" {
		t.Fatalf("released %v", h.released)
	}
}

// The message's Show image action steps through its linked pictures too,
// counting only the ones that offer Show; a later admission of an earlier
// reference keeps the shown picture where it was.
func TestChatLocalPictureActions(t *testing.T) {
	m, h := previewModel(t)
	t.Cleanup(m.CloseLinks)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.Update(IncomingMsg{Message: Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5c", Channel: "#space", Account: "mother", Nick: "mother", Text: "![X](x.png) ![A](a.png) ![B](b.png)"}})
	m.selected = len(m.messages) - 1
	msg := &m.messages[m.selected]
	admit := func(dests ...string) {
		a := filelink.Admissions{}
		for _, d := range dests {
			a[d] = filelink.Target{Mode: "vm", Space: "trial", Root: "/p", Path: "/p/" + d}
		}
		m.receiveFileLinks(linkAdmissionMsg{key: linkCacheKey{m.name, messageKey(*msg), msg.Text}, view: m.channelView, epoch: m.linkEpoch, destinations: dests, admissions: a})
		m.View()
	}
	admit("a.png", "b.png")
	label := func() string {
		for _, a := range m.messageActions() {
			if a.id == "image" {
				return a.label
			}
		}
		return ""
	}
	if got := label(); got != "Show image 1 of 2" {
		t.Fatalf("label %q", got)
	}
	m.runAction("image")
	if len(h.requests) != 1 || h.requests[0].Path != "/p/a.png" {
		t.Fatalf("first step %+v", h.requests)
	}
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "a", ID: 7, Cols: 4, Rows: 2})
	if got := label(); got != "Show image 2 of 2" {
		t.Fatalf("label after one %q", got)
	}
	// X is admitted later: A stays A.
	admit("x.png", "a.png", "b.png")
	if file, _, ok := m.localPicture(msg, m.previews[0].chip); !ok || file.Path != "/p/a.png" {
		t.Fatalf("the shown picture is now %q", file)
	}
}

func TestChatPictureChoosesDeclaredWorkdirEvenStandalone(t *testing.T) {
	m, h := previewModel(t)
	t.Cleanup(m.CloseLinks)
	c := filelink.Context{Mode: "vm", Space: "trial", Root: "/p", Base: "/p"}
	files := map[string]bool{"/p/a/.hidden/flow.png": true}
	m.opts.Navigation = &filelink.Navigator{Context: c}
	m.opts.StandaloneFiles = true
	m.opts.FileSearch = &filelink.Search{
		Default:  c,
		Grants:   func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Workdirs: func(context.Context) ([]string, error) { return []string{"/p/a", "/p/b"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				if files[target.Path] {
					out[target] = nil
				} else {
					out[target] = errors.New("missing")
				}
			}
			return out, nil
		},
	}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.Update(IncomingMsg{Message: Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5b", Channel: "#space", Account: "mother", Nick: "mother", Text: "![Flow](.hidden/flow.png)"}})
	m.View()
	observeChatFiles(t, m)
	msg := &m.messages[len(m.messages)-1]
	files["/p/b/.hidden/flow.png"] = true
	drain(m, m.showPreview(msg, 0, false))
	if m.overlay == nil || len(h.requests) != 0 {
		t.Fatal("picture did not offer new tie before read")
	}
	m.View()
	m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	m.View()
	drain(m, m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})))
	if len(h.requests) != 1 || h.requests[0].Target.Path != "/p/b/.hidden/flow.png" || h.requests[0].Target.Origin != filelink.WorkdirOrigin {
		t.Fatalf("wrong picture origin: %+v", h.requests)
	}
}
