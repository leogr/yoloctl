package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatdownload"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

func TestStandaloneChatDownloadConfirmation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "yoloctl")
	frame := chatimage.Frame{Name: "notes.pdf", Poster: "opus4", Channel: "#ux", Bytes: 1, SHA256: chatImageHash([]byte("x"))}
	for _, policy := range []string{"off", "ask", "on"} {
		t.Run(policy, func(t *testing.T) {
			n := 0
			m := &standaloneChatDownloads{Model: chatui.New(chatui.Options{}), ctx: t.Context(), policy: policy,
				read: func(_ context.Context, _ string, _ chatimage.Frame, w io.Writer) error {
					n++
					_, err := io.WriteString(w, "x")
					return err
				}}
			_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
			req := standaloneDownloadRequest{request: chatdownload.Request{Frame: frame, Dir: dir}}
			_, cmd := m.Update(req)
			switch policy {
			case "off":
				if cmd != nil || m.prompt != nil || n != 0 {
					t.Fatal("off prompted or saved")
				}
				return
			case "ask":
				if cmd != nil || n != 0 {
					t.Fatal("ask read before confirmation")
				}
				_, cmd = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
				if cmd != nil {
					t.Fatal("accepted before drawing the prompt")
				}
				if !strings.Contains(m.View().Content, `Save "notes.pdf" (1 B) posted by @opus4 in #ux`) {
					t.Fatal("the terminal did not show the save scope")
				}
				_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if cmd != nil || n != 0 || m.prompt != nil {
					t.Fatal("Enter should decline")
				}
				_, _ = m.Update(req)
				_ = m.View()
				_, cmd = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
			}
			if cmd == nil {
				t.Fatal("Save never started")
			}
			got := cmd().(chatui.DownloadResultMsg)
			if got.Err != nil || n != 1 || !strings.Contains(got.Text, "Saved notes.pdf") {
				t.Fatal(fmt.Sprint(got, " reads ", n))
			}
		})
	}
}

func TestStandaloneChatDownloadReportsLimitBeforeApproval(t *testing.T) {
	_, ids, room := readFixture(t)
	header, err := chatstream.RoomHeader(room)
	if err != nil {
		t.Fatal(err)
	}
	s := &chatSession{header: header, target: controllerTarget{Space: "work"}}
	opts := chatui.Options{}
	configureStandaloneDownloads(s, &opts)
	req := chatui.SaveRequest{RoomID: ids.RoomID, ChannelID: ids.ChannelID, Channel: ids.Channel,
		MessageID: ids.MessageID, Poster: "opus4", Artifact: chatui.ArtifactRef{
			ID: ids.Artifact, Name: "notes.pdf", Bytes: chatimage.MaxArtifactBytes + 1, SHA256: ids.SHA256,
		}}
	for _, policy := range []string{"ask", "on"} {
		t.Run(policy, func(t *testing.T) {
			m := &standaloneChatDownloads{Model: chatui.New(chatui.Options{}), ctx: t.Context(), policy: policy,
				read: func(context.Context, string, chatimage.Frame, io.Writer) error {
					t.Fatal("an over-limit Save started a download")
					return nil
				}}
			_, cmd := m.Update(opts.SaveArtifact(req)())
			if m.prompt != nil || cmd == nil {
				t.Fatal("expected an over-limit notice without a prompt")
			}
			got := cmd().(chatui.DownloadResultMsg)
			if got.Err == nil || got.Err.Error() != "Chat saves files up to 4 MiB. Ask the sender to repost this file in parts of 4 MiB or less." {
				t.Fatalf("got %+v", got)
			}
		})
	}
}
