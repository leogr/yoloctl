package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// tallFixture is the newest message: an image chip with more rows after it
// than a short pane has room for beside the image.
func tallFixture(t *testing.T, height int) (*Model, *previewHost) {
	t.Helper()
	return tallFixtureAfter(t, height, 0)
}

// tallFixtureAfter is tallFixture with before plain messages ahead of it.
func tallFixtureAfter(t *testing.T, height, before int) (*Model, *previewHost) {
	t.Helper()
	m, h := previewModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: height})
	for i := range before {
		m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("d2eb4b77-cfbd-4b90-aec6-5380%08d", i), Account: "msol", Nick: "sol", Channel: "#space", Text: fmt.Sprintf("older %d", i)}})
	}
	ref := ArtifactRef{ID: "00000000-0000-4000-8000-0000000000aa", Name: "tall.png", SHA256: strings.Repeat("a", 64), Bytes: 2048}
	text := "Before the image\n[Image #1]\nafter one\n\n```choices\nPick one?\n- Alpha\n- Beta\n```"
	msg := Message{ID: "b1eb4b77-cfbd-4b90-aec6-538014c4108d", Account: "mother", Nick: "human", Channel: "#space", Text: text,
		Attachments: []AttachmentRef{{ArtifactRef: ref, At: strings.Index(text, "[Image #1]")}}}
	noAutoPreviews(m, &msg)
	m.Update(IncomingMsg{Message: msg})
	m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 256, MaxRows: 256})
	return m, h
}

// When the rows after a chip fill the pane by themselves, a person's Show
// puts the chip line at the top with the whole image under it; in a pane
// with room for both, nothing moves and the text stays beside the image.
func TestTallPreviewKeepsTheChipLineInView(t *testing.T) {
	for _, tc := range []struct {
		height int
		moved  bool
	}{{14, true}, {16, true}, {30, false}} {
		m, h := tallFixture(t, tc.height)
		x, y := screenCell(t, m, "tall.png")
		click(m, x, y)
		if len(h.requests) != 1 {
			t.Fatalf("h=%d: requests %+v", tc.height, h.requests)
		}
		r := h.requests[0]
		space := m.previewSpace()
		if tc.moved && r.Rows != space {
			t.Fatalf("h=%d: asked for %d rows, the space is %d", tc.height, r.Rows, space)
		}
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: r.Rows})
		out := view(m)
		if !strings.Contains(out, "tall.png") || !strings.Contains(out, "╭") || !strings.Contains(out, "╰") || m.follow == tc.moved {
			t.Fatalf("h=%d: chip %v, frame %v %v, follow %v\n%s", tc.height, strings.Contains(out, "tall.png"),
				strings.Contains(out, "╭"), strings.Contains(out, "╰"), m.follow, out)
		}
		if !tc.moved && !strings.Contains(out, "Alpha") {
			t.Fatalf("h=%d: the text after the chip left the screen\n%s", tc.height, out)
		}
	}
}

// A preview the chat shows by itself never moves the view, however tall the
// text after its chip.
func TestTallAutomaticPreviewKeepsFollowing(t *testing.T) {
	m, _ := tallFixture(t, 14)
	runCmd(m.showPreview(&m.messages[len(m.messages)-1], 0, true))
	view(m)
	if !m.follow || m.anchor != nil {
		t.Fatalf("an automatic preview moved the view: follow %v anchor %+v", m.follow, m.anchor)
	}
}

// Opened in a tall pane, where everything fits, then the pane shrinks while
// the view follows: the refit keeps the chip line in view, whether the
// shrink comes before the host's first answer or after the image showed. A
// reader who scrolled away before the shrink is left where they are.
func TestTallPreviewKeepsTheChipLineAcrossAShrink(t *testing.T) {
	for _, tc := range []struct {
		name          string
		beforeReady   bool
		scrolledAway  bool
		wantChipShown bool
	}{
		{"shrink after the image", false, false, true},
		{"shrink before the answer", true, false, true},
		{"scrolled away first", false, true, false},
	} {
		m, h := tallFixture(t, 30)
		x, y := screenCell(t, m, "tall.png")
		click(m, x, y)
		if !tc.beforeReady {
			r := h.requests[len(h.requests)-1]
			m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t30", ID: 7, Cols: 10, Rows: r.Rows})
			view(m)
		}
		if !m.follow {
			t.Fatalf("%s: a click in a pane with room moved the view", tc.name)
		}
		if tc.scrolledAway {
			m.Update(tea.MouseWheelMsg{X: m.layout.transcriptX + 10, Y: 10, Button: tea.MouseWheelUp})
			view(m)
		}
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
		if tc.beforeReady {
			r := h.requests[0]
			m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t30", ID: 7, Cols: 10, Rows: r.Rows})
		}
		r := h.requests[len(h.requests)-1]
		if r.Rows != m.previewSpace() {
			t.Fatalf("%s: refit asked for %d rows, the space is %d", tc.name, r.Rows, m.previewSpace())
		}
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "t14", ID: 8, Cols: 10, Rows: r.Rows})
		out := view(m)
		shown := strings.Contains(out, "tall.png") && strings.Contains(out, "╭") && strings.Contains(out, "╰")
		if tc.wantChipShown && !shown {
			t.Fatalf("%s: the chip or the frame left the screen\n%s", tc.name, out)
		}
		last := &m.messages[len(m.messages)-1]
		n, lo, _, _ := chipSpan(last, m.body(last, m.textWidth()).lines, 0)
		chip := viewAnchor{key: messageKey(*last), line: n, offset: lo}
		if tc.scrolledAway && m.anchor != nil && *m.anchor == chip {
			t.Fatalf("%s: the refit moved a reader who scrolled away to the chip", tc.name)
		}
	}
}

// A picture placed smaller than asked needs no new read when the pane
// shrinks, yet its chip line, opened by the person, stays in view, whether
// the shrink comes before or after the host's answer (archyAstra's case).
func TestTallSmallPictureKeepsItsChipAcrossAShrink(t *testing.T) {
	for _, before := range []bool{false, true} {
		m, h := tallFixture(t, 30)
		x, y := screenCell(t, m, "tall.png")
		click(m, x, y)
		view(m)
		answer := func() {
			m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tiny", ID: 7, Cols: 3, Rows: 2})
			view(m)
		}
		if !before {
			answer()
		}
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
		view(m)
		if before {
			answer()
		}
		out := view(m)
		if len(h.requests) != 1 || !strings.Contains(out, "tall.png") || !strings.Contains(out, "✕") {
			t.Fatalf("before %v: requests %d, chip %v, ✕ %v\n%s", before, len(h.requests), strings.Contains(out, "tall.png"), strings.Contains(out, "✕"), out)
		}
	}
}

// Once newer messages have scrolled the opened picture away, a smaller pane
// keeps the conversation where it is (archyFable's and archyAstra's case).
func TestTallShrinkAfterNewerMessagesKeepsFollowing(t *testing.T) {
	for _, later := range []int{3, 30} {
		m, h := tallFixture(t, 30)
		x, y := screenCell(t, m, "tall.png")
		click(m, x, y)
		m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: h.requests[0].Rows})
		view(m)
		for i := range later {
			m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("c2eb4b77-cfbd-4b90-aec6-5380%08d", i), Account: "msol", Nick: "sol", Channel: "#space", Text: fmt.Sprintf("later message %d", i+1)}})
			view(m)
		}
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
		view(m)
		for _, r := range h.requests[1:] {
			m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "re", ID: 8, Cols: 10, Rows: r.Rows})
		}
		out := view(m)
		if !m.follow || !strings.Contains(out, fmt.Sprintf("later message %d", later)) {
			t.Fatalf("%d later: the shrink left the latest (follow %v)\n%s", later, m.follow, out)
		}
	}
}

// The boundary: the rows after the chip exactly fill the preview space.
// They cannot share the pane with an image, so the image takes the space
// and the chip line goes to the top.
func TestTallPreviewAtTheExactBoundary(t *testing.T) {
	for height := 10; height <= 40; height++ {
		m, h := tallFixture(t, height)
		msg := &m.messages[len(m.messages)-1]
		m.View()
		if m.rowsAfterChip(msg, 0) != m.previewSpace() {
			continue
		}
		x, y := screenCell(t, m, "tall.png")
		click(m, x, y)
		r := h.requests[0]
		if r.Rows != m.previewSpace() {
			t.Fatalf("h=%d: asked for %d rows, the space is %d", height, r.Rows, m.previewSpace())
		}
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: r.Rows})
		out := view(m)
		if !strings.Contains(out, "tall.png") || !strings.Contains(out, "╭") || !strings.Contains(out, "╰") {
			t.Fatalf("h=%d: chip or frame off screen\n%s", height, out)
		}
		return
	}
	t.Fatal("no height puts the rows after the chip exactly at the preview space")
}

// A newer message ends the keeping, but a picture still on screen when the
// pane shrinks keeps its chip line in view.
func TestTallShrinkWithThePictureStillOnScreen(t *testing.T) {
	m, h := tallFixture(t, 30)
	x, y := screenCell(t, m, "tall.png")
	click(m, x, y)
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: 3})
	view(m)
	m.Update(IncomingMsg{Message: Message{ID: "c2eb4b77-cfbd-4b90-aec6-538000000001", Account: "msol", Nick: "sol", Channel: "#space", Text: "one more"}})
	if before := view(m); !strings.Contains(before, "tall.png") || m.keepChip != nil {
		t.Fatalf("control: the chip is off screen or still kept (%v)\n%s", m.keepChip, before)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
	view(m)
	for _, r := range h.requests[1:] {
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "re", ID: 8, Cols: 10, Rows: r.Rows})
	}
	if out := view(m); !strings.Contains(out, "tall.png") || !strings.Contains(out, "╭") {
		t.Fatalf("the chip on screen before the shrink left it\n%s", out)
	}
}

// A reader who scrolled the opened picture's chip off screen keeps their
// place when the pane shrinks.
func TestTallShrinkAfterScrollingThePictureAway(t *testing.T) {
	m, h := tallFixtureAfter(t, 30, 20)
	view(m)
	x, y := screenCell(t, m, "tall.png")
	click(m, x, y)
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: 3})
	view(m)
	last := &m.messages[len(m.messages)-1]
	chip, _ := m.chipAnchor(last, 0)
	for range 40 {
		if !strings.Contains(view(m), "tall.png") {
			break
		}
		m.Update(tea.MouseWheelMsg{X: m.layout.transcriptX + 10, Y: 10, Button: tea.MouseWheelUp})
		if view(m); m.anchor != nil && *m.anchor == chip {
			t.Fatal("scrolling away was pulled back to the chip")
		}
	}
	if strings.Contains(view(m), "tall.png") || m.follow {
		t.Fatal("control: the chip is still on screen or the view follows")
	}
	anchor := m.anchor
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
	view(m)
	for _, r := range h.requests[1:] {
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "re", ID: 8, Cols: 10, Rows: r.Rows})
	}
	if out := view(m); strings.Contains(out, "tall.png") {
		t.Fatalf("the shrink moved a reader who scrolled away (anchor %+v → %+v)\n%s", anchor, m.anchor, out)
	}
}

// A preview the chat shows by itself never moves the view: not when its
// picture arrives in a short pane, nor when a pane it showed in shrinks
// (archyFable's r3 review test).
func TestTallAutomaticPictureNeverMoves(t *testing.T) {
	m, h := tallFixture(t, 14)
	runCmd(m.showPreview(&m.messages[len(m.messages)-1], 0, true))
	view(m)
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: h.requests[0].Rows})
	view(m)
	if !m.follow || m.anchor != nil {
		t.Fatal("an automatic preview moved the view when its picture arrived")
	}
	m, h = tallFixtureAfter(t, 30, 0)
	runCmd(m.showPreview(&m.messages[len(m.messages)-1], 0, true))
	view(m)
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: 3})
	if !strings.Contains(view(m), "tall.png") {
		t.Fatal("control: the automatic picture's chip is not on screen")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 14})
	view(m)
	for _, r := range h.requests[1:] {
		m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "re", ID: 8, Cols: 10, Rows: r.Rows})
	}
	view(m)
	if !m.follow || m.anchor != nil {
		t.Fatal("an automatic preview moved the view at a smaller pane")
	}
}

// A picture the person opened and then hid is no longer kept: the view goes
// on following however tall the text after its chip.
func TestTallHiddenPictureIsNotKept(t *testing.T) {
	m, h := tallFixture(t, 30)
	x, y := screenCell(t, m, "tall.png")
	click(m, x, y)
	m.Update(PreviewReadyMsg{Request: h.requests[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 10, Rows: 3})
	view(m)
	runCmd(m.togglePreview(&m.messages[len(m.messages)-1], 0)) // hide it
	view(m)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 9})
	view(m)
	if !m.follow || m.anchor != nil {
		t.Fatalf("a hidden picture moved the view (follow %v, anchor %+v)", m.follow, m.anchor)
	}
}
