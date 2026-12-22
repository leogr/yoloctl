package followview

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestTwoFailedPicturesOnOneLine(t *testing.T) {
	const src = "![Alpha](img/a.png) then ![Bravo](img/b.png)\n"
	m, asked, _ := pictureModel(t, 140, 30, src)
	if len(drawnShows(m)) != 2 {
		t.Fatalf("missing actions: %v", drawnShows(m))
	}
	for i := range 2 {
		m.togglePicture(drawnShows(m)[i])
		m.picturesUpdate(PictureErrorMsg{Request: (*asked)[i].Request, Code: "too_large"})
		renderPictures(m, src)
	}
	text := strings.Join(viewRows(m), "\n")
	if !strings.Contains(text, "Alpha [Show]"+failedPicture+" then ▣ Bravo [Show]"+failedPicture) {
		t.Fatalf("rendered %q", text)
	}
	line := m.view.doc.Lines[0]
	if got := line.CopyText(0, len(line.Text)); got != "▣ Alpha [Show] then ▣ Bravo [Show]" {
		t.Fatalf("copy included a display note: %q", got)
	}
}

func TestFailedPictureKeepsNextShowVisible(t *testing.T) {
	const src = "![Alpha](img/a.png) then ![Bravo](img/b.png)\n"
	m, asked, _ := pictureModel(t, 40, 30, src)
	screen := func() string { return ansi.Strip(m.View().Content) }
	if !strings.Contains(screen(), "Bravo [Show]") {
		t.Fatalf("fixture: %s", screen())
	}
	m.togglePicture(drawnShows(m)[0])
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[0].Request, Code: "too_large"})
	renderPictures(m, src)
	if len(drawnShows(m)) != 2 || !strings.Contains(screen(), "then ▣ Bravo [Show]") {
		t.Fatalf("after failure, prose or second action disappeared:\n%s", screen())
	}
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			if strings.Contains(run.Text, "cannot") && run.Copy {
				t.Fatalf("a wrapped status note can be selected: %+v", run)
			}
		}
	}
	m.togglePicture(drawnShows(m)[1])
	if len(*asked) != 2 || (*asked)[1].Path != "/w/img/b.png" {
		t.Fatalf("second Show requested %+v", *asked)
	}
}

func TestFollowFailureNoteKeepsPausedReadingPosition(t *testing.T) {
	var text strings.Builder
	text.WriteString("![Alpha](img/a.png) ")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&text, "word%02d ", i)
	}
	text.WriteByte('\n')
	m, _ := fileModel(t, text.String(), Markdown)
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{}, false
	}
	m.admissions = filelink.Admissions{"img/a.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/a.png"}}
	var requests []PictureRequest
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { requests = append(requests, r); return nil }
	update := func(msg tea.Msg) {
		if _, cmd := m.Update(msg); cmd != nil {
			applyWork(t, m, cmd)
		}
	}
	update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 80, MaxRows: 25})
	update(tea.WindowSizeMsg{Width: 28, Height: 5})
	update(tea.KeyPressMsg(tea.Key{Code: tea.KeyHome}))
	shows := drawnShows(m)
	if len(shows) != 1 {
		t.Fatalf("expected one Show, got %v", shows)
	}
	topText := func() string { return viewRows(m)[m.top] }
	frame := topText()
	at := strings.Index(frame, "[Show]")
	if at < 0 {
		t.Fatalf("Show missing from top row: %q", frame)
	}
	mouse := tea.Mouse{Button: tea.MouseLeft, X: m.method.StringWidth(frame[:at]) + 1}
	update(tea.MouseClickMsg(mouse))
	update(tea.MouseReleaseMsg(mouse))
	if len(requests) != 1 {
		t.Fatalf("expected one pending read, got %d", len(requests))
	}
	wheel := tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown})
	for range 8 {
		update(wheel)
	}
	leadingWord := func() string {
		row := topText()
		word, _, _ := strings.Cut(row, " ")
		if !strings.HasPrefix(word, "word") {
			t.Fatalf("expected paused prose, got %q", row)
		}
		return word
	}
	before := leadingWord()
	update(PictureErrorMsg{Request: requests[0].Request, Code: "too_large"})
	if after := topText(); !strings.Contains(after, before) {
		t.Fatalf("failure note moved %q out of the top row: %q", before, after)
	}
	update(wheel) // capture a fresh anchor from a row after the note
	before = leadingWord()
	// The anchor is in file bytes. The caption replaces Markdown and the
	// failure note has no source bytes of its own.
	want := int64(strings.Index(text.String(), before))
	if m.anchor != want {
		t.Fatalf("saved offset %d includes the note, want %d", m.anchor, want)
	}
	applyWork(t, m, m.togglePicture(shows[0]))
	if after := topText(); !strings.Contains(after, before) || len(requests) != 2 {
		t.Fatalf("retry moved %q out of the top row: %q (requests %d)", before, after, len(requests))
	}
}
