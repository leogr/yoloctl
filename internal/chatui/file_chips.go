package chatui

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A file chip shows what can be done with a posted file here: a type mark, the
// name, its size and kind, and buttons. Whether a file is an image is decided
// by the host decoding its verified bytes; the name and size only say which
// chips offer Show (and, later, show by themselves).

// fileKind is how a chip shows a file.
type fileKind int

const (
	fileOther     fileKind = iota // ≡: anything else, a document
	fileImage                     // ▣: a PNG or JPEG name the host may preview
	fileAnimation                 // ▶: a GIF name
)

// actDownload copies a box-shell download command for one chip (value: the
// message's server ID, extra: the chip's index).
const actDownload actionKind = 17

// chipKind is the file's kind by its name and size: an image name up to the
// host's fetch bound (chatimage.MaxArtifactBytes) is an image chip.
func chipKind(a ArtifactRef) fileKind {
	if a.Bytes < 1 || a.Bytes > chatimage.MaxArtifactBytes {
		return fileOther
	}
	switch strings.ToLower(path.Ext(a.Name)) {
	case ".png", ".jpg", ".jpeg":
		return fileImage
	case ".gif":
		return fileAnimation
	}
	return fileOther
}

func chipMark(k fileKind) string {
	switch k {
	case fileImage:
		return "▣"
	case fileAnimation:
		return "▶"
	}
	return "≡"
}

// fileTypeLabel is the name's extension as a kind, "PDF"; empty without one.
func fileTypeLabel(name string) string {
	ext := strings.TrimPrefix(path.Ext(name), ".")
	if ext == "" || len(ext) > 8 {
		return ""
	}
	return strings.ToUpper(ext)
}

// downloadName is the file name a copied command writes: leading dots and
// dashes removed (no start-up file, never read as an option), "file" when
// nothing is left. A posted name has only letters, digits, ".", "_" and "-".
func downloadName(name string) string {
	n := strings.TrimLeft(name, ".-")
	if n == "" {
		return "file"
	}
	return n
}

// downloadCommand downloads one posted file in a box enrolled in the chat,
// into that box's current directory, by its ID.
func downloadCommand(a ArtifactRef) string {
	return "airc artifact download --config /run/yoloctl/chat/member/client.toml " + a.ID + " ./" + downloadName(a.Name)
}

// chipParts are a chip's styled pieces after its token: the mark, the name,
// the size and kind, and its buttons. show offers the preview button.
type chipPart struct {
	text  string
	style spaceview.Style
	act   action
}

func chipParts(t spaceview.Theme, a ArtifactRef, previewID string, k int, show bool) []chipPart {
	kind := chipKind(a)
	meta := sizeLabel(int(a.Bytes))
	if label := fileTypeLabel(a.Name); label != "" {
		meta += " · " + label
	}
	var nameAct action
	if previewID != "" && kind != fileOther && show {
		nameAct = chipAction(previewID, k)
	}
	parts := []chipPart{
		{text: " " + chipMark(kind) + " ", style: spaceview.Style{FG: t.Bright, BG: t.Frame, Bold: true}},
		{text: " " + oneLine(a.Name) + " ", style: spaceview.Style{FG: t.Bright, BG: t.Raised, Bold: true}, act: nameAct},
		{text: " " + meta + " ", style: spaceview.Style{FG: t.Dim, BG: t.Raised}},
	}
	button := func(label string, act action) chipPart {
		return chipPart{text: " " + label + " ", style: spaceview.Style{FG: t.Label, BG: t.Surface, Bold: true}, act: act}
	}
	if previewID != "" && kind != fileOther && show {
		parts = append(parts, chipPart{text: " "}, button("Show", chipAction(previewID, k)))
	}
	if previewID != "" && kind == fileOther {
		parts = append(parts, chipPart{text: " "}, button("Copy download command", action{Kind: actDownload, Value: previewID, Extra: strconv.Itoa(k)}))
	}
	return parts
}

// messageFiles are a message's posted files, in chip order.
func messageFiles(msg *Message) []ArtifactRef {
	var out []ArtifactRef
	if msg.Artifact != nil {
		out = append(out, *msg.Artifact)
	}
	for _, a := range msg.Attachments {
		out = append(out, a.ArtifactRef)
	}
	return out
}

// copyDownload copies the box-shell download command of chip k of msg, or of
// every file (one per line) when k is -1, through the clipboard policy.
func (m *Model) copyDownload(msg *Message, k int) tea.Cmd {
	refs := messageFiles(msg)
	if k >= 0 {
		if k >= len(refs) {
			return nil
		}
		refs = refs[k : k+1]
	}
	target := m.messageName(msg)
	switch {
	case len(refs) == 0:
		m.say(levelWarn, "No file in "+target)
		return nil
	case m.opts.Copy == nil || m.opts.Clipboard == "off":
		m.say(levelWarn, "Host clipboard is off (seams.clipboard); nothing was copied")
		return nil
	}
	lines := make([]string, len(refs))
	for i, a := range refs {
		lines[i] = downloadCommand(a)
	}
	if len(lines) > 1 {
		m.say(levelOK, fmt.Sprintf("Copied %d download commands for a box shell, one per line", len(lines)))
	} else {
		m.say(levelOK, "Copied the download command for "+oneLine(refs[0].Name)+": paste it in a box's shell")
	}
	return m.opts.Copy(strings.Join(lines, "\n"))
}
