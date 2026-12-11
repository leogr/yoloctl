package tui

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestNativeChatSavePolicyWithoutImages(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "empty"))
	t.Setenv("XDG_DOWNLOAD_DIR", "")
	read := WriteChatArtifact
	t.Cleanup(func() { WriteChatArtifact = read })
	calls := 0
	WriteChatArtifact = func(_ context.Context, space string, f chatimage.Frame, out io.Writer) error {
		calls++
		if space != "work" || f.Name != "notes.pdf" || f.Channel != "#ux" {
			t.Fatalf("%s: %+v", space, f)
		}
		_, err := io.WriteString(out, "x")
		return err
	}
	m, surface := brokerModel(t)
	m.cfg.Seams.Images = new(false)
	m.cfg.Seams.Downloads = "off"
	if m.paneImageHandler([]string{"chat", "--space", "work"}, nil) != nil {
		t.Fatal("gave off chat a download channel")
	}
	id := strings.Repeat("1", 32)
	messageID := "01234567-89ab-cdef-0123-456789abcdef"
	frame := chatimage.Frame{Op: chatimage.OpSave, RoomID: id, DiskID: id, HumanID: id, ChannelID: id, Channel: "#ux",
		MessageID: messageID, Artifact: messageID, Name: "notes.pdf", Poster: "opus4", Bytes: 1,
		SHA256: "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"}
	msg := imageMsg{session: surface, space: "work", frame: frame}
	if m.approveDownload(msg) != nil || m.browserDialog != nil {
		t.Fatal("off admitted Save")
	}
	m.cfg.Seams.Downloads = ""
	if m.paneImageHandler([]string{"chat", "--space", "work"}, nil) == nil || m.paneImageHandler([]string{"follow", "/workdir"}, nil) != nil {
		t.Fatal("chat and Follow got the wrong channels")
	}
	msg.follow = true
	if m.approveDownload(msg) != nil || m.browserDialog != nil {
		t.Fatal("Follow admitted Save")
	}
	msg.follow = false
	msg.frame.Bytes = chatimage.MaxArtifactBytes + 1
	for _, policy := range []string{"ask", "on"} {
		m.cfg.Seams.Downloads = policy
		if m.approveDownload(msg) != nil || m.browserDialog != nil || len(m.images.downloads) != 0 || calls != 0 {
			t.Fatalf("%s started or prompted for an over-limit Save", policy)
		}
		if len(m.notices) == 0 || m.notices[len(m.notices)-1].text != "Chat saves files up to 4 MiB. Ask the sender to repost this file in parts of 4 MiB or less." {
			t.Fatalf("%s did not show the limit: %+v", policy, m.notices)
		}
	}
	msg.frame.Bytes = frame.Bytes
	m.cfg.Seams.Downloads = "ask"
	for _, key := range []rune{tea.KeyEnter, 'y'} {
		if m.approveDownload(msg) != nil || m.browserDialog == nil {
			t.Fatal("ask must show the prompt before reading")
		}
		if cmd, _ := m.browserKey(tea.Key{Code: 'y'}); cmd != nil || m.browserDialog == nil {
			t.Fatal("unseen prompt admitted Save")
		}
		screen := strings.Join(m.browserPopup(6), "\n")
		if !strings.Contains(screen, `Save "notes.pdf" (1 B) posted by @opus4 in #ux to ~/Downloads/yoloctl/? [y/N]`) {
			t.Fatal(screen)
		}
		cmd, _ := m.browserKey(tea.Key{Code: key})
		if key == tea.KeyEnter {
			if cmd != nil || calls != 0 {
				t.Fatal("default answer must not start a read")
			}
		} else {
			if cmd == nil {
				t.Fatal("explicit yes did not start a read")
			}
			got := cmd().(downloadFinished)
			if got.err != nil || calls != 1 || !strings.Contains(got.text, "✓ Saved notes.pdf") {
				t.Fatal(got, calls)
			}
		}
	}
	m.cfg.Seams.Downloads = "on"
	if cmd := m.approveDownload(msg); cmd == nil || cmd().(downloadFinished).err != nil || calls != 2 || m.browserDialog != nil {
		t.Fatalf("on must save without prompting, calls %d", calls)
	}
}

func TestNativeChatSaveFullInboxReportsRetry(t *testing.T) {
	read := WriteChatArtifact
	t.Cleanup(func() { WriteChatArtifact = read })
	WriteChatArtifact = func(context.Context, string, chatimage.Frame, io.Writer) error {
		t.Fatal("a refused Save started a download")
		return nil
	}
	m, surface := brokerModel(t)
	m.cfg.Seams.Images = new(false)
	m.cfg.Seams.Downloads = "on"
	handle := m.imageHandler()
	for range imageInboxCap {
		handle(surface, chatimage.Frame{Op: chatimage.OpRelease, Token: "unused"})
	}
	id := strings.Repeat("1", 32)
	messageID := "01234567-89ab-cdef-0123-456789abcdef"
	handle(surface, chatimage.Frame{Op: chatimage.OpSave, RoomID: id, DiskID: id, HumanID: id, ChannelID: id, Channel: "#ux",
		MessageID: messageID, Artifact: messageID, Name: "notes.pdf", Poster: "opus4", Bytes: 1,
		SHA256: "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881"})

	_ = m.syncImages()
	if len(m.images.downloads) != 0 || m.browserDialog != nil {
		t.Fatal("a refused Save was admitted")
	}
	if len(m.notices) != 1 || m.notices[0].text != "Chat is busy. Choose Save again." {
		t.Fatalf("expected one retry notice, got %+v", m.notices)
	}
	_ = m.syncImages()
	if m.notices[0].repeats != 1 {
		t.Fatal("the retry notice was posted again")
	}
}
