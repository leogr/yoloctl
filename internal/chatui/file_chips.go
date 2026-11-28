package chatui

import (
	"path"
	"strings"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A file chip shows what can be done with a posted file here: a type mark, the
// name, its size and kind, and buttons (Show on image chips; Save comes later).
// Whether a file is an image is decided by the host decoding its verified
// bytes; the name and size only say which chips offer Show (and, later, show
// by themselves).

// fileKind is how a chip shows a file.
type fileKind int

const (
	fileOther     fileKind = iota // ≡: anything else, a document
	fileImage                     // ▣: a PNG or JPEG name the host may preview
	fileAnimation                 // ▶: a GIF name
)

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

// chipParts are a chip's styled pieces after its token: the mark, the name,
// the size and kind, and its buttons. show offers the preview button.
type chipPart struct {
	text  string
	style spaceview.Style
	act   action
}

func chipParts(t spaceview.Theme, a ArtifactRef, previewID string, k int, show, notImage bool) []chipPart {
	kind := chipKind(a)
	meta := sizeLabel(int(a.Bytes))
	if label := fileTypeLabel(a.Name); label != "" {
		meta += " · " + label
	}
	if notImage {
		// The host refused its bytes: a plain file chip, no preview.
		kind, show = fileOther, false
		meta += " · not an image"
	}
	// Every chip's name toggles its own preview while one can be shown, as
	// the chip did before: it is also where a preview opened from the
	// message's actions is placed, under its own chip.
	var nameAct action
	if previewID != "" && show {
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
	return parts
}
