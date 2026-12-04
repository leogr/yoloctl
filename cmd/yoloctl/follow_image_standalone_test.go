package main

import (
	"context"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
)

// fileRequest is a linked picture's request as Follow and chat send it.
func fileRequest(t *testing.T, request uint64, path string) standalonePreviewMsg {
	t.Helper()
	msg := standalonePreviewRequest(chatstream.Header{}, chatui.PreviewRequest{Request: request, Generation: 1, Path: path, Chip: "▣ flow.png", Cols: 60, Rows: 30})
	if msg.err != nil || msg.frame.Source != chatimage.SourceFile {
		t.Fatalf("frame %+v: %v", msg.frame, msg.err)
	}
	return msg
}

// answerNow runs one answer and, when it started a job, its finish.
func answerNow(t *testing.T, img *standaloneImages, sent chan tea.Msg, msg standalonePreviewMsg) []tea.Msg {
	t.Helper()
	cmd, _ := img.update(msg)
	if cmd == nil {
		select {
		case done := <-sent:
			cmd, _ = img.update(done)
		case <-time.After(10 * time.Second):
			t.Fatal("job never finished")
		}
	}
	_, msgs := runStandalone(cmd)
	return msgs
}

// A linked picture is read inside the pinned navigation context, afresh at
// each Show (never from the cache), and never joins another read; a view
// without posted files makes no reader call for an artifact.
func TestStandaloneLinkedPicture(t *testing.T) {
	img, sent := probedImages(t, nil)
	pinned := filelink.Context{Mode: "vm", Space: "dev", Base: "/w/docs", Root: "/w"}
	img.nav = &pinned
	var mu sync.Mutex
	var reads []string
	gate := make(chan struct{}, 4)
	gate <- struct{}{}
	gate <- struct{}{}
	img.readFile = func(_ context.Context, c filelink.Context, path string) ([]byte, error) {
		mu.Lock()
		reads = append(reads, c.Root+"|"+c.Base+"|"+path)
		mu.Unlock()
		<-gate
		return standalonePNG(t), nil
	}
	var shown chatui.PreviewReadyMsg
	for n := uint64(1); n <= 2; n++ {
		msgs := answerNow(t, img, sent, fileRequest(t, n, "/w/docs/img/flow.png"))
		if n == 2 {
			want := chatui.PreviewErrorMsg{Request: shown.Request, Code: "evicted", Token: shown.Token}
			if len(msgs) != 2 || msgs[0] != want {
				t.Fatalf("second Show did not report eviction of the first: %v", msgs)
			}
			msgs = msgs[1:]
		}
		if len(msgs) != 1 {
			t.Fatalf("replies %v", msgs)
		}
		ready, ok := msgs[0].(chatui.PreviewReadyMsg)
		if !ok || ready.Request != n {
			t.Fatalf("reply %#v", msgs[0])
		}
		shown = ready
	}
	// Its pixels are not kept: they would take an artifact preview's place.
	if _, cached := img.cache.Get(chatimage.CacheKey(fileRequest(t, 1, "/w/docs/img/flow.png").frame, img.cellW, img.cellH)); cached {
		t.Fatal("a linked picture was cached")
	}
	mu.Lock()
	if len(reads) != 2 || reads[0] != "/w|/w/docs|/w/docs/img/flow.png" || reads[1] != reads[0] {
		t.Fatalf("reads %v", reads)
	}
	mu.Unlock()
	// No join: a second Show of the same file while it is read is busy.
	if cmd, _ := img.update(fileRequest(t, 3, "/w/docs/img/flow.png")); cmd != nil {
		t.Fatalf("the first read answered at once: %v", cmd)
	}
	cmd, _ := img.update(fileRequest(t, 4, "/w/docs/img/flow.png"))
	if _, msgs := runStandalone(cmd); len(msgs) != 1 || msgs[0] != (chatui.PreviewErrorMsg{Request: 4, Code: "busy"}) {
		t.Fatalf("joined: %v", msgs)
	}
	gate <- struct{}{}
	select {
	case done := <-sent:
		img.update(done)
	case <-time.After(10 * time.Second):
		t.Fatal("job never finished")
	}
	// An artifact request makes no reader call where no reader is set.
	cmd, _ = img.update(standaloneRequest(5))
	if _, msgs := runStandalone(cmd); len(msgs) != 1 || msgs[0] != (chatui.PreviewErrorMsg{Request: 5, Code: "unavailable"}) {
		t.Fatalf("artifact in Follow: %v", msgs)
	}
	// Without a pinned context nothing is read.
	img.nav = nil
	cmd, _ = img.update(fileRequest(t, 6, "/w/docs/img/flow.png"))
	if _, msgs := runStandalone(cmd); len(msgs) != 1 || msgs[0] != (chatui.PreviewErrorMsg{Request: 6, Code: "unavailable"}) {
		t.Fatalf("no context: %v", msgs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reads) != 3 {
		t.Fatalf("reads %v", reads)
	}
}

// Standalone Follow asks the host with a file frame, and the host's replies
// reach Follow as its own picture messages.
func TestStandaloneFollowPictures(t *testing.T) {
	img := newFollowImages(t.Context(), filelink.Context{Mode: "host", Base: "/h", Root: "/h"}, 2)
	var opts followview.Options
	img.configureFollow(&opts)
	if img.nav == nil || img.nav.Mode != "host" || img.limit != 2 || img.read != nil || opts.Wrap == nil || opts.Relay == nil {
		t.Fatalf("host %+v", img)
	}
	msg, ok := opts.PreviewImage(followview.PictureRequest{Request: 3, Generation: 1, Path: "/h/img/a.png", Caption: "▣ a.png", Cols: 40, Rows: 10})().(standalonePreviewMsg)
	if !ok || msg.err != nil || msg.frame.Source != chatimage.SourceFile || msg.frame.Path != "/h/img/a.png" || msg.frame.Chip != "▣ a.png" || msg.frame.MaxCols != 40 || msg.frame.Artifact != "" {
		t.Fatalf("request %+v", msg)
	}
	for in, want := range map[tea.Msg]tea.Msg{
		chatui.PreviewCapabilityMsg{Supported: true, Generation: 2, MaxCols: 9, MaxRows: 8, Pixels: chatimage.CellPixels{Width: 12, Height: 24}}: followview.PictureCapabilityMsg{Supported: true, Generation: 2, MaxCols: 9, MaxRows: 8, Pixels: chatimage.CellPixels{Width: 12, Height: 24}},
		chatui.PreviewReadyMsg{Request: 3, Generation: 2, Token: "t", ID: 7, Cols: 4, Rows: 2, Format: "gif", Animated: true}:                    followview.PictureReadyMsg{Request: 3, Generation: 2, Token: "t", ID: 7, Cols: 4, Rows: 2, Format: "gif", Animated: true},
		chatui.PreviewErrorMsg{Request: 3, Code: "busy"}: followview.PictureErrorMsg{Request: 3, Code: "busy"},
	} {
		if got := followPictureMsg(in); got != want {
			t.Errorf("%#v became %#v", in, got)
		}
	}
	// The wrapper hands Follow its own messages and keeps the host's.
	inner := &standaloneInner{}
	c := opts.Wrap(inner)
	c.Update(chatui.PreviewErrorMsg{Request: 3, Code: "busy"})
	c.Update(standaloneReleaseMsg("t"))
	if len(inner.got) != 1 || inner.got[0] != (followview.PictureErrorMsg{Request: 3, Code: "busy"}) {
		t.Fatalf("Follow saw %#v", inner.got)
	}
}

// In a TUI pane the channel's frames reach Follow as its own messages, a
// GIF's format and animation included.
func TestFollowChannelFrames(t *testing.T) {
	for in, want := range map[*chatimage.Frame]tea.Msg{
		{Op: chatimage.OpCapability, Supported: true, Generation: 2, MaxCols: 9, MaxRows: 8, Pixels: chatimage.CellPixels{Width: 12, Height: 24}}: followview.PictureCapabilityMsg{Supported: true, Generation: 2, MaxCols: 9, MaxRows: 8, Pixels: chatimage.CellPixels{Width: 12, Height: 24}},
		{Op: chatimage.OpReady, Request: 3, Generation: 2, Token: "t", ID: 7, Cols: 4, Rows: 2, Format: "gif", Animated: true}:                    followview.PictureReadyMsg{Request: 3, Generation: 2, Token: "t", ID: 7, Cols: 4, Rows: 2, Format: "gif", Animated: true},
		{Op: chatimage.OpError, Request: 3, Code: "too_large"}:                                                                                    followview.PictureErrorMsg{Request: 3, Code: "too_large"},
		{Op: chatimage.OpShown}: nil,
	} {
		if got := followFrameMsg(*in); got != want {
			t.Errorf("%+v became %#v", *in, got)
		}
	}
}

func TestStandaloneDiagramRoutingAndFallback(t *testing.T) {
	img := newFollowImages(t.Context(), filelink.Context{}, 2)
	var follow followview.Options
	var chat chatui.Options
	img.configureFollow(&follow)
	img.configure(nil, &chat)
	request := chatimage.DiagramFrame(1, 7, 40, 10, "", "flowchart LR\nA-->B", chatimage.DiagramView{})
	for _, control := range []func(chatimage.Frame) tea.Cmd{follow.DiagramControl, chat.DiagramControl} {
		message, ok := control(request)().(standaloneDiagramMsg)
		if !ok || chatimage.Frame(message).Diagram.Text != request.Diagram.Text {
			t.Fatal("the view did not route its typed request to the standalone owner")
		}
	}
	cmd, consumed := img.update(standaloneDiagramMsg(request))
	_, messages := runStandalone(cmd)
	if !consumed || len(messages) != 1 || messages[0] != (chatui.PreviewErrorMsg{Request: 7, Code: "stale"}) || img.job != nil {
		t.Fatalf("an unqualified host started a tile: %+v", messages)
	}
	var nestedChat chatui.Options
	var nestedFollow followview.Options
	(&chatPreviews{}).configure(nil, &nestedChat)
	(&followPictures{}).configure(&nestedFollow)
	if nestedChat.DiagramControl != nil || nestedFollow.DiagramControl != nil {
		t.Fatal("nested view without image channel can request graphics")
	}
}
