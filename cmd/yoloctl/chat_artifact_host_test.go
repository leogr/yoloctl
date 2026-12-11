package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/tui"
)

func TestChatSaveUsesVerifiedExportFrame(t *testing.T) {
	_, req, _ := readFixture(t)
	for _, tc := range []struct {
		name        string
		size        int
		unavailable bool
		wrongHash   bool
		wantError   string
		wantReads   int
	}{
		{name: "empty", wantReads: 1},
		{name: "at the limit", size: chatimage.MaxArtifactBytes, wantReads: 1},
		{name: "over the limit", size: chatimage.MaxArtifactBytes + 1, wantError: "at most 4 MiB"},
		{name: "unavailable empty file", unavailable: true, wantError: "no longer available", wantReads: 1},
		{name: "wrong hash", size: 1, wrongHash: true, wantError: "do not match", wantReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := bytes.Repeat([]byte{'x'}, tc.size)
			digest := chatImageHash(body)
			if tc.wrongHash {
				digest = chatImageHash(nil)
			}
			frame := chatimage.Frame{RoomID: req.RoomID, DiskID: req.DiskID, HumanID: req.HumanID, ChannelID: req.ChannelID,
				Channel: req.Channel, MessageID: req.MessageID, Artifact: req.Artifact, Bytes: int64(tc.size), SHA256: digest}
			want := req
			want.Bytes, want.SHA256, want.Export = frame.Bytes, frame.SHA256, true
			reads := 0
			target := controllerTarget{Space: "work", Call: func(_ context.Context, call controller.Request, streams controller.ClientIO) error {
				reads++
				got, err := decodeChatArtifactReadRequest(call)
				if err != nil || got != want || call.Space != "work" {
					t.Fatalf("read request = %+v, %v, want %+v in work", got, err, want)
				}
				if tc.unavailable {
					return nil
				}
				length := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
				_, err = io.Copy(streams.Out, io.MultiReader(bytes.NewReader(length), bytes.NewReader(body)))
				return err
			}}
			var out bytes.Buffer
			err := writeChatArtifactFromExport(t.Context(), target, frame, &out)
			if reads != tc.wantReads {
				t.Fatalf("read count = %d, want %d", reads, tc.wantReads)
			}
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || out.Len() != 0 {
					t.Fatalf("error = %v, %d written, want %q without output", err, out.Len(), tc.wantError)
				}
			} else if err != nil || !bytes.Equal(out.Bytes(), body) {
				t.Fatalf("wrote %d bytes: %v", out.Len(), err)
			}
		})
	}
}

// The TUI's reader is this binary's controller client, and it refuses an
// invalid request before routing anywhere.
func TestPreviewReaderIsWiredAndValidatesFirst(t *testing.T) {
	if tui.ReadChatArtifact == nil {
		t.Fatal("TUI has no artifact reader")
	}
	if _, err := readChatArtifactForPreview(t.Context(), "", chatimage.Frame{Artifact: "https://example.org/x"}); err == nil {
		t.Fatal("invalid request accepted")
	}
}
