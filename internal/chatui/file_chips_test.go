package chatui

import (
	"fmt"
	"slices"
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
		{"full.png", 8 << 20, fileImage},
		{"huge.png", (8 << 20) + 1, fileOther},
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
	at := slices.Index(rows, "image")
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

// A GIF preview is captioned under the picture: an animated one "GIF · first
// frame", a one-frame one or one in a narrow pane "GIF"; other formats have no
// caption (archyFable, slice 2 review).
func TestGIFPreviewCaption(t *testing.T) {
	for _, c := range []struct {
		format   string
		animated bool
		width    int
		want     string
	}{
		{"gif", true, 100, "GIF · first frame"},
		{"gif", false, 100, "GIF"},
		{"gif", true, 20, "GIF"},
		{"png", false, 100, ""},
		{"", false, 100, ""},
	} {
		m, h := previewModel(t)
		m.Update(tea.WindowSizeMsg{Width: c.width, Height: 30})
		m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
		const id = "acec4b77-cfbd-4b90-aec6-538014c4108d"
		m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here", "loop.gif")})
		runCmd(m.activate(chipAction(id, 0)))
		r := h.requests[len(h.requests)-1]
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t1", ID: 7, Cols: 2, Rows: 1, Format: c.format, Animated: c.animated})
		got := ""
		for _, row := range m.transcript(c.width) {
			if row.key != "server:"+id || row.line <= linePreview || row.line >= lineSpacer {
				continue
			}
			for _, r := range row.runs {
				if t := strings.TrimSpace(r.Text); strings.HasPrefix(t, "GIF") {
					got = t
				}
			}
		}
		if got != c.want {
			t.Errorf("%s animated=%v width %d: caption %q, want %q", c.format, c.animated, c.width, got, c.want)
		}
		if c.want != "" && !strings.Contains(view(m), c.want) {
			t.Errorf("%s width %d: caption cut on screen:\n%s", c.format, c.width, view(m))
		}
	}
}

// After the host refuses a file's bytes as no image, its chip drops Show,
// says "not an image", and neither the chip nor Actions requests it again;
// the same name under another file (another ID or digest) is still offered
// (archyAstra, slice 2 review 1).
func TestRefusedFileOffersNoPreviewAgain(t *testing.T) {
	m, h := previewModel(t)
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	const id = "adec4b77-cfbd-4b90-aec6-538014c4108d"
	msg := attachmentMessage(id, "see [Image #1] here", "kitten.png")
	msg.Attachments[0].SHA256 = strings.Repeat("a", 64)
	m.Update(IncomingMsg{Message: msg})
	runCmd(m.activate(chipAction(id, 0)))
	before := len(h.requests)
	m.Update(PreviewErrorMsg{Request: h.requests[len(h.requests)-1].Request, Code: "not_png"})
	line := chipLine(m, "kitten.png")
	if strings.Contains(line, "Show") || !strings.Contains(line, "not an image") {
		t.Fatalf("refused chip: %q", line)
	}
	runCmd(m.activate(chipAction(id, 0)))
	shown := &m.messages[len(m.messages)-1]
	runCmd(m.stepPreview(shown))
	for _, a := range m.messageActions() {
		if a.id == "image" {
			t.Errorf("Actions still offer %q", a.label)
		}
	}
	if len(h.requests) != before {
		t.Fatalf("a refused file was requested again: %d requests", len(h.requests))
	}
	// Another file with the same name is not refused.
	other := attachmentMessage("aeec4b77-cfbd-4b90-aec6-538014c4108d", "and [Image #1] too", "kitten.png")
	other.Attachments[0].SHA256 = strings.Repeat("b", 64)
	m.Update(IncomingMsg{Message: other})
	// It is the newest image in view, so it is shown by itself.
	if len(h.requests) != before+1 || !h.requests[before].Auto || h.requests[before].Artifact.SHA256 != other.Attachments[0].SHA256 {
		t.Fatalf("another file was not requested: %+v", h.requests[before:])
	}
}

// The caption row follows the decoded format, not the name: a GIF named
// .dat or .png is refitted to leave its caption a row, a PNG named .gif gets
// every row back, and the caption counts against pane space, apart from the
// host's image cap (archyAstra, slice 2 reviews 2 and r2).
func TestGIFLeavesARowForItsCaption(t *testing.T) {
	for _, c := range []struct {
		name, format string
		height       int // window rows
		maxRows      int // the host's image cap
	}{
		{"tall.gif", "gif", 12, 30},
		{"tall.dat", "gif", 12, 30},
		{"tall.png", "gif", 12, 30},
		{"still.gif", "png", 12, 30},
		{"tall.png", "png", 12, 30},
		{"tall.dat", "gif", 30, 3},
		{"tall.gif", "gif", 30, 3},
	} {
		m, h := previewModel(t)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: c.height})
		m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: c.maxRows})
		const id = "afec4b77-cfbd-4b90-aec6-538014c4108d"
		m.Update(IncomingMsg{Message: attachmentMessage(id, "see [Image #1] here", c.name)})
		runCmd(m.activate(chipAction(id, 0)))
		// The host fills every row it is given, as for a tall picture, and
		// answers each request (a refit asks again).
		answered := 0
		for answered < len(h.requests) && answered < 4 {
			r := h.requests[len(h.requests)-1]
			answered = len(h.requests)
			_, cmd := m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: fmt.Sprintf("t%d", answered), ID: uint32(answered),
				Cols: 2, Rows: r.Rows, Format: c.format, Animated: c.format == "gif"})
			runCmd(cmd)
		}
		// The caption is in the frame's bottom border: a GIF has every row
		// a PNG has (archyFable's point 5 replaces slice 2's row fewer).
		want := m.imageRowsFor(&m.messages[len(m.messages)-1], 0)
		if m.onlyPreview() == nil || m.onlyPreview().rows != want {
			t.Fatalf("%s (%s) %d rows, cap %d: picture %v rows, want %d", c.name, c.format, c.height, c.maxRows, m.onlyPreview(), want)
		}
		view := m.View().Content
		if !strings.Contains(view, c.name) {
			t.Errorf("%s (%s): chip pushed off screen:\n%s", c.name, c.format, view)
		}
		if got := strings.Contains(view, "GIF · first frame"); got != (c.format == "gif") {
			t.Errorf("%s (%s) %d rows, cap %d: caption shown %v:\n%s", c.name, c.format, c.height, c.maxRows, got, view)
		}
	}
}

func TestSaveChipWithoutImageSupportUsesOnlyPostedAttachment(t *testing.T) {
	m, _ := previewModel(t)
	var got SaveRequest
	m.opts.SaveArtifact = func(r SaveRequest) tea.Cmd { got = r; return nil }
	const id = "bbeb4b77-cfbd-4b90-aec6-538014c4108d"
	msg := attachmentMessage(id, "see [Image #1] here", "notes.pdf")
	msg.RoomID, msg.ChannelID = "room", "channel"
	m.Update(IncomingMsg{Message: msg})
	for _, canSave := range []bool{false, true, false} {
		m.Update(PreviewCapabilityMsg{Generation: 1, Downloads: canSave})
		line := chipLine(m, "notes.pdf")
		if hasSave := strings.Contains(line, "Save"); hasSave != canSave || strings.Contains(line, "Show") {
			t.Fatalf("save %v: %q", canSave, line)
		}
		if canSave {
			_ = m.activate(action{Kind: actSave, Value: id, Extra: "0"})
			if got.Channel != "#space" || got.Poster != msg.Nick || got.RoomID != msg.RoomID ||
				got.ChannelID != msg.ChannelID || got.MessageID != id || got.Artifact != msg.Attachments[0].ArtifactRef {
				t.Fatal(got)
			}
		}
	}
	m.opts.StandaloneSave = true
	m.touch()
	if line := chipLine(m, "notes.pdf"); !strings.Contains(line, "Save") {
		t.Fatal(line)
	}
}
