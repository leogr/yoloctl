package chatui

import (
	"path"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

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
		return "▣" // as an image: a GIF shows still (no Play)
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

// chipState is what a chip shows besides its file: refused by the host,
// shown in a frame below, or why the chat's own preview of it failed.
type chipState struct {
	refused bool
	shown   bool
	failed  string
}

// mark is chipState in the body cache key.
func (c chipState) mark() string {
	switch {
	case c.refused:
		return "r"
	case c.shown:
		return "s"
	case c.failed != "":
		return "f" + c.failed
	}
	return "-"
}

// chipParts are a chip's styled pieces after its token: the mark, the name,
// the size and kind, and its button. show offers the preview button; a
// shown chip has none (its ✕ is in the frame) and its name takes the
// frame's colour. The pieces are joined by non-breaking spaces, so a chip
// never breaks across lines; one wider than maxW shows a shortened name.
type chipPart struct {
	text  string
	style spaceview.Style
	act   action
}

func chipParts(t spaceview.Theme, wm ansi.Method, a ArtifactRef, previewID string, k int, show bool, st chipState, maxW int, save bool) []chipPart {
	kind := chipKind(a)
	meta := sizeLabel(int(a.Bytes))
	if label := fileTypeLabel(a.Name); label != "" {
		meta += " · " + label
	}
	switch {
	case st.refused:
		// The host refused its bytes: a plain file chip, no preview.
		kind, show = fileOther, false
		meta += " · not an image"
	case st.failed != "" && !st.shown:
		meta += " · " + st.failed
	}
	// Every chip's name toggles its own preview while one can be shown, as
	// the chip did before: it is also where a preview opened from the
	// message's actions is placed, under its own chip.
	var nameAct action
	if previewID != "" && show {
		nameAct = chipAction(previewID, k)
	}
	nameStyle := spaceview.Style{FG: t.Bright, BG: t.Raised, Bold: true}
	if st.shown {
		nameStyle.FG = t.Frame // reads as one with the frame below
	}
	name := oneLine(a.Name)
	parts := []chipPart{
		{text: " " + chipMark(kind) + " ", style: spaceview.Style{FG: t.Bright, BG: t.Frame, Bold: true}},
		{text: " " + name + " ", style: nameStyle, act: nameAct},
		{text: " " + meta + " ", style: spaceview.Style{FG: t.Dim, BG: t.Raised}},
	}
	if previewID != "" && kind != fileOther && show && !st.shown {
		parts = append(parts, chipPart{text: " "},
			chipPart{text: " Show ", style: spaceview.Style{FG: t.Label, BG: t.Surface, Bold: true}, act: chipAction(previewID, k)})
	}
	if previewID != "" && save {
		parts = append(parts, chipPart{text: " "},
			chipPart{text: " Save ", style: spaceview.Style{FG: t.Label, BG: t.Surface, Bold: true},
				act: action{Kind: actSave, Value: previewID, Extra: strconv.Itoa(k)}})
	}
	// Too wide for the line: the name gives way first (to one letter and
	// …), then the kind, then the size; the mark and the button stay. Only
	// a pane narrower than that still breaks the chip.
	if over := chipWidth(wm, parts) - maxW; maxW > 0 && over > 0 {
		keep := max(wm.StringWidth(name)-over-1, 1)
		parts[1].text = " " + ansi.Truncate(name, keep, "") + "… "
	}
	if maxW > 0 && chipWidth(wm, parts) > maxW {
		parts[2].text = " " + sizeLabel(int(a.Bytes)) + " "
	}
	if maxW > 0 && chipWidth(wm, parts) > maxW {
		parts = append(parts[:2:2], parts[3:]...)
	}
	for i := range parts {
		parts[i].text = strings.ReplaceAll(parts[i].text, " ", "\u00a0")
	}
	return parts
}

// chipWidth is the cells a chip's pieces take.
func chipWidth(wm ansi.Method, parts []chipPart) int {
	n := 0
	for _, p := range parts {
		n += wm.StringWidth(p.text)
	}
	return n
}
