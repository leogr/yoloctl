package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

// A chat picture a message links to is asked for as a file inside the
// pane's navigation context: no room, channel or artifact identities.
func TestChatPreviewFrameForALinkedPicture(t *testing.T) {
	f, err := chatPreviewFrame(chatstream.Header{}, chatui.PreviewRequest{Request: 3, Generation: 1, Path: "/workdir/docs/img/flow.png", Chip: "▣ flow.png", Cols: 40, Rows: 10})
	if err != nil {
		t.Fatal(err)
	}
	f.V = chatimage.ProtocolVersion
	if f.Source != chatimage.SourceFile || f.Path != "/workdir/docs/img/flow.png" || f.RoomID != "" || f.Artifact != "" || f.Validate() != nil {
		t.Fatalf("frame %+v: %v", f, f.Validate())
	}
}
