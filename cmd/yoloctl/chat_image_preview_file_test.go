package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatui"
)

func TestChatLinkedPictureRefitCrossesPrivateChannel(t *testing.T) {
	hostFile, paneFile, err := chatimage.ChannelPair()
	if err != nil {
		t.Fatal(err)
	}
	host := chatimage.NewConn(hostFile, true)
	t.Cleanup(func() { _ = host.Close() })
	pane := &chatPreviews{conn: chatimage.NewConn(paneFile, false)}
	t.Cleanup(pane.close)
	var opts chatui.Options
	pane.configure(&chatSession{}, &opts)

	for _, tc := range []struct {
		name    string
		cols    int
		request uint64
		order   uint64
	}{
		{name: "show", cols: 40, request: 1},
		{name: "refit", cols: 21, request: 2, order: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := chatui.PreviewRequest{
				Request: tc.request, Generation: 1, Path: "/workdir/docs/img/flow.png",
				Chip: "▣ flow.png", Cols: tc.cols, Rows: 10, Order: tc.order,
			}
			if msg := opts.PreviewImage(req)(); msg != nil {
				t.Fatalf("request returned %+v", msg)
			}
			got, err := host.Receive()
			want := chatimage.Frame{
				V: chatimage.ProtocolVersion, Op: chatimage.OpPreview, Source: chatimage.SourceFile,
				Generation: req.Generation, Request: tc.request, Path: req.Path, Chip: req.Chip,
				MaxCols: tc.cols, MaxRows: req.Rows, Order: tc.order,
			}
			if err != nil || got != want {
				t.Fatalf("received %+v, %v; want %+v", got, err, want)
			}
		})
	}
}
