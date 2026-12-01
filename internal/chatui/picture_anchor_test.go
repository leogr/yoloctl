package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/filelink"
)

func tallMarkdownPictureText(destination string) string {
	return "Before the image\n![Build flow](" + destination + ")\nafter one\n\n```choices\nPick one?\n- Alpha\n- Beta\n```"
}

func prepareTallMarkdownPicture(m *Model) {
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 256, MaxRows: 256})
	for i := range 8 {
		m.Update(IncomingMsg{Message: Message{
			ID: fmt.Sprintf("d2eb4b77-cfbd-4b90-aec6-5380%08d", i), Nick: "peer", Channel: "#space", Text: fmt.Sprintf("older message %d", i),
		}})
	}
}

// moveDuringTallPicture changes the reader's position before the preview is
// ready. A newer message leaves the live tail selected.
func moveDuringTallPicture(t *testing.T, m *Model, move string) *viewAnchor {
	t.Helper()
	switch move {
	case "scroll":
		m.Update(tea.MouseWheelMsg{X: m.layout.transcriptX + 10, Y: 4, Button: tea.MouseWheelUp})
		view(m)
		m.captureAnchor()
		if m.follow || m.anchor == nil {
			t.Fatal("wheel did not move the reader off the live tail")
		}
		anchor := *m.anchor
		return &anchor
	case "newer":
		m.Update(IncomingMsg{Message: Message{
			ID: "e1eb4b77-cfbd-4b90-aec6-538014c4108d", Nick: "peer", Channel: "#space", Text: "newest message",
		}})
	}
	return nil
}

func assertTallMarkdownPicture(t *testing.T, m *Model, req PreviewRequest, move string, anchor *viewAnchor) {
	t.Helper()
	m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: "tall", ID: 7, Cols: 10, Rows: req.Rows})
	out := view(m)
	switch move {
	case "scroll":
		if m.follow || m.anchor == nil || *m.anchor != *anchor {
			t.Fatalf("the read moved the paused reader from %+v to %+v\n%s", anchor, m.anchor, out)
		}
	case "newer":
		if !m.follow || !strings.Contains(out, "newest message") {
			t.Fatalf("the read moved the view away from the newest message\n%s", out)
		}
	default:
		if !strings.Contains(out, "Build flow") || !strings.Contains(out, "✕") || m.follow {
			t.Fatalf("the caption or close control left the pane after the %d-row image arrived\n%s", req.Rows, out)
		}
	}
}

func TestTallLinkedPictureKeepsItsChip(t *testing.T) {
	for _, move := range []string{"show", "scroll", "newer"} {
		t.Run(move, func(t *testing.T) {
			m, h := previewModel(t)
			t.Cleanup(m.CloseLinks)
			m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}}
			prepareTallMarkdownPicture(m)
			text := tallMarkdownPictureText("flow.png")
			m.Update(IncomingMsg{Message: Message{
				ID: "b1eb4b77-cfbd-4b90-aec6-538014c4108d", Nick: "human", Channel: "#space", Text: text,
			}})
			msg := &m.messages[len(m.messages)-1]
			m.Update(linkAdmissionMsg{
				key: linkCacheKey{m.name, messageKey(*msg), text}, view: m.channelView, epoch: m.linkEpoch,
				destinations: []string{"flow.png"},
				admissions:   filelink.Admissions{"flow.png": {Mode: "vm", Space: "trial", Root: "/p", Path: "/p/flow.png"}},
			})
			x, y := screenCell(t, m, "[Show]")
			click(m, x, y)
			if len(h.requests) != 1 || h.requests[0].Path != "/p/flow.png" {
				t.Fatalf("clicked Show, got %+v", h.requests)
			}
			anchor := moveDuringTallPicture(t, m, move)
			assertTallMarkdownPicture(t, m, h.requests[0], move, anchor)
		})
	}
}
