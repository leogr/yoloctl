package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The chip's kind comes from the name and the host's fetch bound; only
// image names offer Show.
func TestChipKindsByNameAndSize(t *testing.T) {
	for _, c := range []struct {
		name  string
		bytes int64
		want  fileKind
	}{
		{"shot.PNG", 10, fileImage},
		{"photo.jpeg", 10, fileImage},
		{"photo.jpg", 10, fileImage},
		{"loop.gif", 10, fileAnimation},
		{"notes.pdf", 10, fileOther},
		{"noext", 10, fileOther},
		{"huge.png", 5 << 20, fileOther},
	} {
		if got := chipKind(ArtifactRef{Name: c.name, Bytes: c.bytes}); got != c.want {
			t.Errorf("%s (%d B): kind %d, want %d", c.name, c.bytes, got, c.want)
		}
	}
}

// The copied command writes ./NAME with leading dots and dashes removed.
func TestDownloadCommandNames(t *testing.T) {
	for name, want := range map[string]string{"notes.pdf": "./notes.pdf", "..profile": "./profile", ".bashrc": "./bashrc", "-rf": "./rf", "...": "./file", "--": "./file"} {
		got := downloadCommand(ArtifactRef{ID: "0f3c4b77-cfbd-4b90-aec6-538014c4108d", Name: name})
		if !strings.HasSuffix(got, " 0f3c4b77-cfbd-4b90-aec6-538014c4108d "+want) || !strings.HasPrefix(got, "airc artifact download --config /run/yoloctl/chat/member/client.toml ") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// A document's chip has Copy download command and no Show; the button and
// the message's action copy that command through the clipboard policy;
// copying the message keeps the plain label.
func TestDocumentChipCopiesItsDownloadCommand(t *testing.T) {
	m, _ := previewModel(t)
	var copied []string
	m.opts.Copy = func(s string) tea.Cmd { copied = append(copied, s); return nil }
	m.opts.Clipboard = "on"
	const id = "bbeb4b77-cfbd-4b90-aec6-538014c4108d"
	m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here", "notes.pdf")})
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	line := ""
	for _, l := range strings.Split(view(m), "\n") {
		if strings.Contains(l, "notes.pdf") {
			line = l
		}
	}
	if !strings.Contains(line, "≡  notes.pdf  2048 B · PDF   Copy download command") || strings.Contains(line, "Show") {
		t.Fatalf("document chip: %q", line)
	}
	if got := chipActions(m)[id]; got != "" {
		t.Fatalf("a document chip toggles a preview: %q", got)
	}
	var download action
	for _, row := range m.transcript(100) {
		for _, r := range row.runs {
			if r.Act.Kind == actDownload {
				download = r.Act
			}
		}
	}
	if download.Value != id || download.Extra != "0" {
		t.Fatalf("download button %+v", download)
	}
	runCmd(m.activate(download))
	msg := &m.messages[len(m.messages)-1]
	want := downloadCommand(msg.Attachments[0].ArtifactRef)
	if len(copied) != 1 || copied[0] != want || !strings.Contains(m.notice, "paste it in a box's shell") {
		t.Fatalf("copied %q (notice %q), want %q", copied, m.notice, want)
	}
	runCmd(m.copyDownload(msg, -1)) // the message action's path
	if len(copied) != 2 || copied[1] != want {
		t.Fatalf("message action copied %q", copied)
	}
	lines := m.body(msg, 100).lines
	if got := lines[0].CopyText(0, len(lines[0].Text)); got != "see [file notes.pdf · 2048 B] here" {
		t.Fatalf("copy %q", got)
	}
	m.opts.Clipboard = "off"
	runCmd(m.activate(download))
	if len(copied) != 2 || !strings.Contains(m.notice, "seams.clipboard") {
		t.Fatalf("clipboard off: copied %q, notice %q", copied, m.notice)
	}
}
