package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// The chip's kind comes from the name and the host's fetch bound; only
// image names offer a Show button.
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
		{"empty.png", 0, fileOther},
	} {
		if got := chipKind(ArtifactRef{Name: c.name, Bytes: c.bytes}); got != c.want {
			t.Errorf("%s (%d B): kind %d, want %d", c.name, c.bytes, got, c.want)
		}
	}
}

func chipLine(m *Model, name string) string {
	for _, l := range strings.Split(view(m), "\n") {
		if strings.Contains(l, name) {
			return l
		}
	}
	return ""
}

// A document chip has no Show button; its name still toggles a preview,
// as the chip did before, and copying the message keeps the plain label.
func TestDocumentChipHasNoShowButton(t *testing.T) {
	m, _ := previewModel(t)
	const id = "bbeb4b77-cfbd-4b90-aec6-538014c4108d"
	m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here", "notes.pdf")})
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	line := chipLine(m, "notes.pdf")
	if !strings.Contains(line, "≡  notes.pdf  2048 B · PDF") || strings.Contains(line, "Show") || strings.Contains(line, "download") {
		t.Fatalf("document chip: %q", line)
	}
	if got := chipActions(m)[id]; got != " notes.pdf " {
		t.Fatalf("the document's name is its preview anchor: %q", got)
	}
	msg := &m.messages[len(m.messages)-1]
	lines := m.body(msg, 100).lines
	if got := lines[0].CopyText(0, len(lines[0].Text)); got != "see [file notes.pdf · 2048 B] here" {
		t.Fatalf("copy %q", got)
	}
}

// Copying a line with a file chip and a loaded message reference keeps the
// chip's label and the reference token (archyAstra, slice 1 review 1).
func TestChipLabelSurvivesAReferenceOnItsLine(t *testing.T) {
	text := "file [Image #1] and msgid:" + refTarget + " now"
	m := previewRoom(t, "unused")
	m.Update(IncomingMsg{Message: Message{ID: "t2", Channel: "#space", Account: "mo", Nick: "opus", Text: text,
		Attachments: []AttachmentRef{{ArtifactRef: ArtifactRef{ID: "00000000-0000-4000-8000-000000000002", Name: "notes.pdf", Bytes: 2048}, At: strings.Index(text, "[Image #1]")}}}})
	m.View()
	dl := lineOf(m, "t2", 0)
	if !strings.Contains(dl.Text, "↗ qa: plan ready") {
		t.Fatalf("reference not expanded: %q", dl.Text)
	}
	if got := dl.CopyText(0, len(dl.Text)); got != "file [file notes.pdf · 2048 B] and msgid:"+refTarget+" now" {
		t.Fatalf("copy %q", got)
	}
}

// Show image from the actions places a document's preview right under its
// chip, before the next paragraph (archyAstra, slice 1 review 2).
func TestActionPreviewStaysUnderItsChip(t *testing.T) {
	m, h := previewModel(t)
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	const id = "eeeb4b77-cfbd-4b90-aec6-538014c4108d"
	m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here\n\nthe next paragraph", "picture.dat")})
	msg := &m.messages[len(m.messages)-1]
	runCmd(m.stepPreview(msg))
	if len(h.requests) == 0 {
		t.Fatal("no preview request")
	}
	r := h.requests[len(h.requests)-1]
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t1", ID: 7, Cols: 2, Rows: 1})
	rows := shownRows(m, "server:"+id)
	at := -1
	for i, row := range rows {
		if row == "image" {
			at = i
		}
	}
	if at < 1 || !strings.Contains(rows[at-1], "picture.dat") || !strings.Contains(strings.Join(rows[at:], " "), "the next paragraph") {
		t.Fatalf("rows %q", rows)
	}
}

// A change in preview support redraws at once: Show appears on the first
// frame after support arrives and goes on the first after it is withdrawn
// (archyAstra, slice 1 review 3).
func TestShowButtonFollowsPreviewSupport(t *testing.T) {
	m, _ := previewModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	m.Update(IncomingMsg{Message: attachmentMessage("ffeb4b77-cfbd-4b90-aec6-538014c4108d", "see [Image #1] here", "shot.png")})
	if line := chipLine(m, "shot.png"); strings.Contains(line, "Show") {
		t.Fatalf("Show before support: %q", line)
	}
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	if line := chipLine(m, "shot.png"); !strings.Contains(line, "Show") {
		t.Fatalf("Show missing on the first frame with support: %q", line)
	}
	m.Update(PreviewCapabilityMsg{Supported: false, Generation: 2})
	if line := chipLine(m, "shot.png"); strings.Contains(line, "Show") {
		t.Fatalf("Show left after support went: %q", line)
	}
}

// A drag over any part of a chip copies its plain label once, also when it
// starts on the name and continues past the chip (archyAstra, slice 1 r2).
func TestDragOverAChipCopiesItsLabel(t *testing.T) {
	m, _ := previewModel(t)
	const id = "abeb4b77-cfbd-4b90-aec6-538014c4108d"
	m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] tail", "notes.pdf")})
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	dl := m.body(&m.messages[len(m.messages)-1], 100).lines[0]
	name := strings.Index(dl.Text, "notes.pdf")
	tail := strings.Index(dl.Text, "tail")
	if name < 0 || tail < 0 {
		t.Fatalf("line %q", dl.Text)
	}
	for _, c := range []struct {
		lo, hi int
		want   string
	}{
		{name, name + len("notes.pdf"), "[file notes.pdf · 2048 B]"},
		{name + 2, tail + len("tail"), "[file notes.pdf · 2048 B] tail"},
		{0, len(dl.Text), "see [file notes.pdf · 2048 B] tail"},
	} {
		lo, hi := markdownview.ReplacementBounds(dl, c.lo, c.hi)
		if got := dl.CopyText(lo, hi); got != c.want {
			t.Errorf("drag %d..%d: copy %q, want %q", c.lo, c.hi, got, c.want)
		}
	}
	if subs := len(dl.Subs); subs != 1 {
		t.Errorf("the chip is %d copy ranges, want 1", subs)
	}
}

// A GIF preview is its first frame, and says so under the picture; other
// formats show no such line.
func TestGIFPreviewSaysFirstFrame(t *testing.T) {
	for _, format := range []string{"gif", "png", ""} {
		m, h := previewModel(t)
		m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
		const id = "acec4b77-cfbd-4b90-aec6-538014c4108d"
		m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here", "loop.gif")})
		runCmd(m.activate(chipAction(id, 0)))
		r := h.requests[len(h.requests)-1]
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t1", ID: 7, Cols: 2, Rows: 1, Format: format})
		labelled := false
		for _, row := range m.transcript(100) {
			for _, r := range row.runs {
				if row.key == "server:"+id && strings.Contains(r.Text, "GIF · first frame") && row.line > linePreview && row.line < lineSpacer {
					labelled = true // under the one preview row
				}
			}
		}
		if labelled != (format == "gif") {
			t.Errorf("format %q: labelled %v", format, labelled)
		}
	}
}
