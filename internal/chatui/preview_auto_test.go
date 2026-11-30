package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// autoModel is a preview pane at limit n with support, before any image
// of the test arrives.
func autoModel(t *testing.T, n int) (*Model, *previewHost) {
	t.Helper()
	m, h := previewModel(t)
	m.opts.PreviewLimit = n
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	m.View()
	return m, h
}

func imageMsg(id, name, sha string) Message {
	msg := attachmentMessage(id, "look: [Image #1] ok?", name)
	msg.Attachments[0].ID = "00000000-0000-4000-8000-" + id[len(id)-12:]
	msg.Attachments[0].SHA256 = sha
	return msg
}

func ready(m *Model, r PreviewRequest, token string) {
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: token, ID: uint32(r.Request), Cols: 2, Rows: 1})
}

// The newest image in view shows by itself, once per file: not again after
// the person hides it, and never for a ≡ chip or a refused file.
func TestNewestImageInViewShowsByItselfOnce(t *testing.T) {
	m, h := autoModel(t, 1)
	m.Update(IncomingMsg{Message: imageMsg("a1eb4b77-cfbd-4b90-aec6-538014c4108d", "one.png", strings.Repeat("1", 64))})
	if len(h.requests) != 1 || !h.requests[0].Auto || h.requests[0].Artifact.Name != "one.png" {
		t.Fatalf("requests %+v", h.requests)
	}
	ready(m, h.requests[0], "t1")
	// Hidden by the person: never shown by itself again here.
	runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0))
	m.Update(tea.WindowSizeMsg{Width: 101, Height: 30})
	m.View()
	if len(h.requests) != 1 {
		t.Fatalf("a hidden file came back: %+v", h.requests)
	}
	// A document chip is never shown by itself.
	m.Update(IncomingMsg{Message: imageMsg("a2eb4b77-cfbd-4b90-aec6-538014c4108d", "notes.pdf", strings.Repeat("2", 64))})
	if len(h.requests) != 1 {
		t.Fatalf("a ≡ chip was shown by itself: %+v", h.requests)
	}
}

func TestAutomaticPreviewReplacesOldestShown(t *testing.T) {
	for _, limit := range []int{1, 5} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			m, h := autoModel(t, limit)
			runCmd(m.togglePreview(&m.messages[0], 0))
			if len(h.requests) != 1 || h.requests[0].Auto {
				t.Fatalf("manual request: %+v", h.requests)
			}
			ready(m, h.requests[0], "mine")
			for i := 1; i < limit; i++ {
				id := fmt.Sprintf("a%deb4b77-cfbd-4b90-aec6-538014c4108d", i)
				m.Update(IncomingMsg{Message: imageMsg(id, "fill.png", strings.Repeat(fmt.Sprint(i), 64))})
				if len(h.requests) != i+1 || !h.requests[i].Auto || len(h.released) != 0 {
					t.Fatalf("filling request %d: %+v, released %v", i, h.requests, h.released)
				}
				ready(m, h.requests[i], fmt.Sprint(i))
			}
			m.Update(IncomingMsg{Message: imageMsg("a5eb4b77-cfbd-4b90-aec6-538014c4108d", "fails.png", strings.Repeat("5", 64))})
			if len(h.requests) != limit+1 || !h.requests[limit].Auto {
				t.Fatalf("automatic read at capacity: %+v", h.requests)
			}
			m.Update(PreviewErrorMsg{Request: h.requests[limit].Request, Code: "too_large"})
			if len(h.released) != 0 || len(m.previews) != limit {
				t.Fatalf("failed read released %v, previews %d", h.released, len(m.previews))
			}
			m.Update(IncomingMsg{Message: imageMsg("a8eb4b77-cfbd-4b90-aec6-538014c4108d", "new.png", strings.Repeat("8", 64))})
			if len(h.requests) != limit+2 || !h.requests[limit+1].Auto || len(h.released) != 0 {
				t.Fatalf("replacement read: %+v, released %v", h.requests, h.released)
			}
			ready(m, h.requests[limit+1], "new")
			if !slices.Equal(h.released, []string{"mine"}) || len(m.previews) != limit || m.onlyPreview().token != "new" {
				t.Fatalf("releases %v, previews %+v", h.released, m.previews)
			}
		})
	}
}

// What the chat asked for by itself fails quietly: the chip says why,
// nothing goes to the status line, and nothing is asked again until a click
// (archyFable point 2).
func TestAutomaticFailureIsQuiet(t *testing.T) {
	m, h := autoModel(t, 1)
	msg := imageMsg("a5eb4b77-cfbd-4b90-aec6-538014c4108d", "big.png", strings.Repeat("5", 64))
	m.Update(IncomingMsg{Message: msg})
	notice := m.notice
	m.Update(PreviewErrorMsg{Request: h.requests[0].Request, Code: "too_large"})
	if m.notice != notice {
		t.Fatalf("an automatic failure spoke: %q", m.notice)
	}
	if line := chipLine(m, "big.png"); !strings.Contains(line, "too large to preview") {
		t.Fatalf("the chip does not say why: %q", line)
	}
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 30})
	m.View()
	if len(h.requests) != 1 {
		t.Fatalf("asked again by itself: %+v", h.requests)
	}
	runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0))
	if len(h.requests) != 2 || h.requests[1].Auto {
		t.Fatalf("a click did not ask: %+v", h.requests)
	}
}

// In view means on screen while reading the latest messages: someone
// reading older messages gets no automatic preview, and a chip scrolled out
// of view costs nothing (archyFable point 3, archyAstra control 2).
func TestOnlyAnImageInViewShowsByItself(t *testing.T) {
	m, h := autoModel(t, 1)
	m.follow = false // reading older messages
	m.Update(IncomingMsg{Message: imageMsg("a6eb4b77-cfbd-4b90-aec6-538014c4108d", "one.png", strings.Repeat("6", 64))})
	if len(h.requests) != 0 {
		t.Fatalf("reading older messages, an image showed by itself: %+v", h.requests)
	}
	m, h = autoModel(t, 1)
	noAutoPreviews(m)
	m.Update(IncomingMsg{Message: imageMsg("a7eb4b77-cfbd-4b90-aec6-538014c4108d", "two.png", strings.Repeat("7", 64))})
	// Hide that one, then push its chip out of view with plain messages.
	if len(h.requests) == 1 {
		runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0))
	}
	for i := range 40 {
		m.Update(IncomingMsg{Message: Message{ID: "p" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Channel: "#space", Account: "mother", Nick: "other", Text: "plain line"}})
	}
	m.View()
	before := len(h.requests)
	m.autoTried = nil // as if never asked: only being out of view keeps it quiet
	m.Update(IncomingMsg{Message: Message{ID: "last-plain", Channel: "#space", Account: "mother", Nick: "other", Text: "one more"}})
	m.View()
	if len(h.requests) != before {
		t.Fatalf("a chip out of view was asked for: %+v", h.requests[before:])
	}
}

// At limit 2 the same file twice in one message is two previews, each
// closed by its own ✕ alone; a late reply for a closed one never brings it
// back (archyAstra control 1; the host makes one read of it).
func TestSameImageTwiceIsTwoPreviews(t *testing.T) {
	m, h := autoModel(t, 2)
	noAutoPreviews(m)
	text := "first [Image #1] and again [Image #2]"
	ref := ArtifactRef{ID: "00000000-0000-4000-8000-0000000000a8", Name: "same.png", SHA256: strings.Repeat("8", 64), Bytes: 2048}
	msg := Message{ID: "a8eb4b77-cfbd-4b90-aec6-538014c4108d", Channel: "#space", Account: "mother", Nick: "other", Text: text,
		Attachments: []AttachmentRef{{ArtifactRef: ref, At: strings.Index(text, "[Image #1]")}, {ArtifactRef: ref, At: strings.Index(text, "[Image #2]")}}}
	noAutoPreviews(m, &msg)
	m.Update(IncomingMsg{Message: msg})
	last := &m.messages[len(m.messages)-1]
	runCmd(m.togglePreview(last, 0))
	runCmd(m.togglePreview(last, 1))
	if len(h.requests) != 2 || len(m.previews) != 2 {
		t.Fatalf("requests %d previews %d", len(h.requests), len(m.previews))
	}
	ready(m, h.requests[0], "first")
	ready(m, h.requests[1], "second")
	// The second ✕ closes only the second.
	runCmd(m.togglePreview(last, 1))
	if !slices.Equal(h.released, []string{"second"}) || m.previewOf(messageKey(*last), 0) == nil {
		t.Fatalf("released %v previews %d", h.released, len(m.previews))
	}
	// A late ready for it is freed at once and drawn nowhere.
	m.Update(PreviewReadyMsg{Request: h.requests[1].Request, Generation: 1, Token: "late", ID: 99, Cols: 2, Rows: 1})
	if !slices.Contains(h.released, "late") || m.previewOf(messageKey(*last), 1) != nil {
		t.Fatalf("a late reply came back: released %v", h.released)
	}
	// A third at limit 2 closes the oldest.
	three := imageMsg("a9eb4b77-cfbd-4b90-aec6-538014c4108d", "three.png", strings.Repeat("9", 64))
	noAutoPreviews(m, &three)
	m.Update(IncomingMsg{Message: three})
	runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0))
	ready(m, h.requests[len(h.requests)-1], "third")
	runCmd(m.togglePreview(&m.messages[m.indexOf("server:"+previewMsgID)], 0))
	if !slices.Contains(h.released, "first") {
		t.Fatalf("the oldest was not closed at the limit: %v", h.released)
	}
}

// Leaving the channel or losing the connection releases every preview.
func TestAccessLossReleasesEveryPreview(t *testing.T) {
	m, h := autoModel(t, 2)
	noAutoPreviews(m)
	m.Update(IncomingMsg{Message: twoImages()})
	last := &m.messages[len(m.messages)-1]
	runCmd(m.togglePreview(last, 0))
	runCmd(m.togglePreview(last, 1))
	ready(m, h.requests[0], "a")
	ready(m, h.requests[1], "b")
	_, cmd := m.Update(MembershipMsg{Channel: "#space", State: "left"})
	runCmd(cmd)
	if len(m.previews) != 0 || !slices.Contains(h.released, "a") || !slices.Contains(h.released, "b") {
		t.Fatalf("left the channel: previews %d released %v", len(m.previews), h.released)
	}
}

// A shown image is drawn in its frame with ✕ in the top border, its chip on
// a line of its own; at 20 and 24 columns nothing is wider than the pane,
// the chip is one row, and the ✕ is drawn and hides it. The keyboard's Hide
// image stays (archyFable point 6).
func TestFrameAtNarrowWidths(t *testing.T) {
	for _, width := range []int{20, 24, 44, 100} {
		m, h := autoModel(t, 1)
		noAutoPreviews(m)
		msg := imageMsg("b1eb4b77-cfbd-4b90-aec6-538014c4108d", "a-very-long-screenshot-file-name-from-today.png", strings.Repeat("b", 64))
		noAutoPreviews(m, &msg)
		m.Update(IncomingMsg{Message: msg})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		last := &m.messages[len(m.messages)-1]
		runCmd(m.togglePreview(last, 0))
		r := h.requests[len(h.requests)-1]
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t", ID: 5, Cols: min(r.Cols, 6), Rows: 2})
		m.View()
		tw := m.transcriptWidth()
		var xRow, chipRows int
		for _, row := range m.lastTranscript {
			if row.key != messageKey(*last) {
				continue
			}
			if w := runsWidth(m.widthMethod, row.runs); w > tw {
				t.Fatalf("width %d: a row of %d cells", width, w)
			}
			for _, run := range row.runs {
				if strings.Contains(nbsp.Replace(run.Text), "✕") && run.Act.Kind == actPreview {
					xRow++
				}
				if strings.Contains(run.Text, "…") || strings.Contains(nbsp.Replace(run.Text), ".png") {
					chipRows++
					break
				}
			}
		}
		if xRow != 1 || chipRows != 1 {
			t.Fatalf("width %d: ✕ rows %d, chip rows %d", width, xRow, chipRows)
		}
		// Copy keeps the message as written: the whole label, and the
		// spaces around the chip, however it is shown (archyAstra r1 5).
		if got := m.body(last, m.textWidth()).lines[0]; got.CopyText(0, len(got.Text)) != "look: [file "+msg.Attachments[0].Name+" · 2048 B] ok?" {
			t.Fatalf("width %d: copy %q", width, got.CopyText(0, len(got.Text)))
		}
		// The keyboard hides it too.
		m.selected = len(m.messages) - 1
		if label := m.imageActionLabel(last); label != "Hide image" {
			t.Fatalf("width %d: action %q", width, label)
		}
		runCmd(m.stepPreview(last))
		if len(m.previews) != 0 {
			t.Fatalf("width %d: Hide image left a preview", width)
		}
	}
}

// A refused seams.image_previews turns previews off and says so once.
func TestRefusedLimitIsSaidOnce(t *testing.T) {
	m, _ := previewModel(t)
	m.opts.PreviewImage, m.opts.PreviewsRefused = nil, "seams.image_previews must be at least 1; to turn image previews off, set seams.images: false"
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
	if !strings.Contains(m.notice, "seams.images: false") {
		t.Fatalf("notice %q", m.notice)
	}
	m.notice = ""
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 2, MaxCols: 60, MaxRows: 12})
	if m.notice != "" {
		t.Fatalf("said twice: %q", m.notice)
	}
}

// Showing a chip that sits in a Markdown table, through Actions, keeps the
// table: its cells stay cells and its copy is unchanged (archyAstra r1 5).
func TestShowingAChipInATableKeepsTheTable(t *testing.T) {
	m, h := autoModel(t, 1)
	text := "| file | note |\n|---|---|\n| [Image #1] | the new one |"
	msg := Message{ID: "c1eb4b77-cfbd-4b90-aec6-538014c4108d", Channel: "#space", Account: "mother", Nick: "other", Text: text,
		Attachments: []AttachmentRef{{ArtifactRef: ArtifactRef{ID: "00000000-0000-4000-8000-0000000000c1", Name: "cell.png", SHA256: strings.Repeat("c", 64), Bytes: 2048}, At: strings.Index(text, "[Image #1]")}}}
	noAutoPreviews(m, &msg)
	m.Update(IncomingMsg{Message: msg})
	last := &m.messages[len(m.messages)-1]
	before := view(m)
	copyBefore := m.body(last, m.textWidth()).lines
	runCmd(m.stepPreview(last))
	ready(m, h.requests[len(h.requests)-1], "cell")
	after := view(m)
	if strings.Count(before, "|") != strings.Count(after, "|") && strings.Contains(after, "| [") {
		t.Fatalf("the table broke into text:\n%s", after)
	}
	lines := m.body(last, m.textWidth()).lines
	if len(lines) != len(copyBefore) {
		t.Fatalf("display lines %d, were %d", len(lines), len(copyBefore))
	}
	for i := range lines {
		if lines[i].CopyText(0, len(lines[i].Text)) != copyBefore[i].CopyText(0, len(copyBefore[i].Text)) {
			t.Fatalf("line %d copy changed", i)
		}
	}
}

// At limit 1 with two images in view, only the newest opens by itself; a
// redraw never reaches back to the older one (archyAstra r1 1).
func TestOnlyTheNewestImageOpensAcrossRedraws(t *testing.T) {
	m, h := autoModel(t, 1)
	older := imageMsg("d1eb4b77-cfbd-4b90-aec6-538014c4108d", "older.png", strings.Repeat("d", 64))
	noAutoPreviews(m, &older)
	m.Update(IncomingMsg{Message: older})
	m.autoTried = nil // both in view and never asked
	newer := imageMsg("d2eb4b77-cfbd-4b90-aec6-538014c4108d", "newer.png", strings.Repeat("e", 64))
	m.Update(IncomingMsg{Message: newer})
	if len(h.requests) != 1 || h.requests[0].Artifact.Name != "newer.png" {
		t.Fatalf("requests %+v", h.requests)
	}
	ready(m, h.requests[0], "newer")
	for range 3 {
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m.View()
	}
	if len(h.requests) != 1 || len(h.released) != 0 {
		t.Fatalf("a redraw fetched the older image: requests %d released %v", len(h.requests), h.released)
	}
}

// An open window over the messages (Help) hides them: no automatic request
// until it closes (archyAstra r1 2).
func TestNoAutomaticPreviewUnderAWindow(t *testing.T) {
	m, h := autoModel(t, 1)
	m.openOverlay(overlayState{kind: overlayHelp})
	m.Update(IncomingMsg{Message: imageMsg("d3eb4b77-cfbd-4b90-aec6-538014c4108d", "under.png", strings.Repeat("f", 64))})
	if len(h.requests) != 0 {
		t.Fatalf("asked under a window: %+v", h.requests)
	}
	m.overlay = nil
	m.touch()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if len(h.requests) != 1 || !h.requests[0].Auto {
		t.Fatalf("not asked once the window closed: %+v", h.requests)
	}
}

// hidden and busy answers do not count as asked: hidden waits until the
// host says the pane is shown, busy until the chat's next change; neither
// asks in a loop (the coordinator's ruling C).
func TestHiddenAndBusyAreAskedAgain(t *testing.T) {
	m, h := autoModel(t, 1)
	m.Update(IncomingMsg{Message: imageMsg("d4eb4b77-cfbd-4b90-aec6-538014c4108d", "later.png", strings.Repeat("a", 64))})
	m.Update(PreviewErrorMsg{Request: h.requests[0].Request, Code: "hidden"})
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 30})
	if len(h.requests) != 1 {
		t.Fatalf("asked again while hidden: %+v", h.requests)
	}
	m.Update(PreviewShownMsg{})
	if len(h.requests) != 2 || !h.requests[1].Auto {
		t.Fatalf("not asked once shown: %+v", h.requests)
	}
	m.Update(PreviewErrorMsg{Request: h.requests[1].Request, Code: "busy"})
	if len(h.requests) != 2 {
		t.Fatalf("a busy answer was asked again at once: %+v", h.requests)
	}
	// Twenty updates that change nothing ask nothing: busy never loops.
	type idle struct{}
	for range 20 {
		_, cmd := m.Update(idle{})
		runCmd(cmd)
		m.View()
	}
	if len(h.requests) != 2 {
		t.Fatalf("idle updates asked again after busy: %d requests", len(h.requests))
	}
	m.Update(tea.WindowSizeMsg{Width: 98, Height: 30}) // a real change
	if len(h.requests) != 3 {
		t.Fatalf("not asked at the next change after busy: %+v", h.requests)
	}
}

// Switching to another joined channel releases every preview of the old
// one (archyAstra r1 4).
func TestChannelSwitchReleasesPreviews(t *testing.T) {
	m, h := autoModel(t, 2)
	noAutoPreviews(m)
	m.Update(IncomingMsg{Message: twoImages()})
	last := &m.messages[len(m.messages)-1]
	runCmd(m.togglePreview(last, 0))
	runCmd(m.togglePreview(last, 1))
	ready(m, h.requests[0], "a")
	ready(m, h.requests[1], "b")
	m.switchTo("#build")
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	runCmd(cmd)
	if len(m.previews) != 0 || !slices.Contains(h.released, "a") || !slices.Contains(h.released, "b") {
		t.Fatalf("switched channel: previews %d released %v", len(m.previews), h.released)
	}
}

// A message with text after the image on its line: the request and the fit
// check count the same rows, so a shown image is never asked for again, at
// any height (archyFable r1 1).
func TestTextAfterTheImageAsksOnce(t *testing.T) {
	for height := 11; height <= 60; height++ {
		m, h := autoModel(t, 1)
		noAutoPreviews(m)
		msg := attachmentMessage("d5eb4b77-cfbd-4b90-aec6-538014c4108d", "look: [Image #1] and the text after the image stays", "tall.png")
		msg.Attachments[0].SHA256 = strings.Repeat("9", 64)
		noAutoPreviews(m, &msg)
		m.Update(IncomingMsg{Message: msg})
		m.Update(tea.WindowSizeMsg{Width: 100, Height: height})
		runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0))
		r := h.requests[len(h.requests)-1]
		// The host fills the rows it was given (a tall picture).
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t", ID: 4, Cols: 3, Rows: r.Rows})
		for range 3 {
			_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: height})
			runCmd(cmd)
			m.View()
		}
		if len(h.requests) != 1 {
			t.Fatalf("height %d: asked %d times", height, len(h.requests))
		}
	}
}

// On a shown chip's line, every copyable piece of every row points at its
// own text in the line, so a drag over "tail" copies "tail" (archyAstra r2 1).
func TestRowsAfterAShownChipCopyTheirOwnText(t *testing.T) {
	m, h := autoModel(t, 1)
	msg := attachmentMessage("e1eb4b77-cfbd-4b90-aec6-538014c4108d", "front [Image #1] tail", "shot.png")
	msg.Attachments[0].SHA256 = strings.Repeat("e", 64)
	noAutoPreviews(m, &msg)
	m.Update(IncomingMsg{Message: msg})
	last := &m.messages[len(m.messages)-1]
	runCmd(m.togglePreview(last, 0))
	ready(m, h.requests[len(h.requests)-1], "t")
	m.View()
	body := m.body(last, m.textWidth())
	tailRow := false
	for _, r := range body.rows {
		line := body.lines[r.Line].Text
		for _, run := range r.Runs {
			if !run.Copy {
				continue
			}
			if run.Start < 0 || run.Start+len(run.Text) > len(line) || line[run.Start:run.Start+len(run.Text)] != run.Text {
				t.Fatalf("run %q at %d does not match line %q", run.Text, run.Start, line)
			}
			tailRow = tailRow || run.Text == "tail"
		}
	}
	if !tailRow {
		t.Fatal("no row copies tail")
	}
	// The drag itself: from the start of "tail" to its end.
	dl := body.lines[0]
	lo := strings.Index(dl.Text, "tail")
	if got := dl.CopyText(lo, lo+len("tail")); got != "tail" {
		t.Fatalf("copy %q", got)
	}
}
