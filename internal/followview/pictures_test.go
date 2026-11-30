package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// links admits img/*, leaves pending/* unchecked and refuses the rest.
func testLinks(dest string) markdownview.Action {
	switch {
	case strings.HasPrefix(dest, "img/"):
		return markdownview.Action{Kind: markdownview.IntentLocalFile, Value: dest}
	case strings.HasPrefix(dest, "pending/"):
		return markdownview.Action{Kind: markdownview.IntentNone, Value: dest}
	}
	return markdownview.Action{}
}

func pictureRows(t *testing.T, src string, pics picturesView) []string {
	t.Helper()
	v := renderFileTables([]byte(src), false, false, Markdown, 80, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, pics, testLinks)
	var out []string
	for _, row := range v.rows {
		var b strings.Builder
		for _, r := range row.Runs {
			b.WriteString(r.Text)
		}
		out = append(out, b.String())
	}
	return out
}

// A Markdown picture reads "▣ alt [Show]" once admitted and pictures are
// supported; otherwise its caption alone; a web address stays a link.
func TestFollowPictureReferences(t *testing.T) {
	src := "A ![Build flow](img/flow.png)\n\nB ![Wait](pending/a.png)\n\nC ![Chart](https://example.com/c.png)\n"
	got := strings.Join(pictureRows(t, src, picturesView{supported: true}), "\n")
	for _, want := range []string{"A ▣ Build flow [Show]", "B ▣ Wait", "C !Chart"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing:\n%s", want, got)
		}
	}
	if off := strings.Join(pictureRows(t, src, picturesView{}), "\n"); strings.Contains(off, "[Show]") || !strings.Contains(off, "A ▣ Build flow") {
		t.Fatalf("unsupported terminal:\n%s", off)
	}
}

// A shown picture's frame sits under its line, whose caption stays without
// Show; a failed one says so.
func TestFollowPicturePlacement(t *testing.T) {
	src := "A ![Build flow](img/flow.png)\nnext line\n"
	key := pictureKey("img/flow.png", "Build flow", 0)
	rows := pictureRows(t, src, picturesView{supported: true, shown: map[string]picture{key: {token: "t", id: 0x010203, cols: 4, rows: 2, total: 1}}})
	i := -1
	for k, r := range rows {
		if strings.Contains(r, "A ▣ Build flow") {
			i = k
		}
	}
	if i < 0 || len(rows) < i+5 || !strings.HasPrefix(rows[i+1], "╭") || strings.Contains(rows[i], "[Show]") || strings.Count(rows[i+2], "\U0010EEEE") != 4 || !strings.HasPrefix(rows[i+4], "╰") || !strings.Contains(rows[i+5], "next line") {
		t.Fatalf("frame under its line:\n%s", strings.Join(rows, "\n"))
	}
	failed := pictureRows(t, src, picturesView{supported: true, failed: map[string]bool{key: true}})
	if !strings.Contains(strings.Join(failed, "\n"), "[Show] · cannot show this image") {
		t.Fatalf("failure:\n%s", strings.Join(failed, "\n"))
	}
}

// Show asks for the admitted file at its absolute path; ready places it;
// Show again releases it; a reply for a hidden request is released at
// once; a new capability generation collapses everything; an error stays.
func TestFollowPictureLifecycle(t *testing.T) {
	var asked []PictureRequest
	var released []string
	m := &Model{width: 80, height: 24}
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = append(released, token); return nil }
	m.admissions = filelink.Admissions{"img/flow.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/flow.png"}}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	show := markdownview.Action{Kind: markdownview.IntentImage, Value: "img/flow.png", Extra: pictureKey("img/flow.png", "", 0)}
	m.togglePicture(show)
	if len(asked) != 1 || asked[0].Path != "/w/img/flow.png" || asked[0].Generation != 1 || asked[0].Cols < 1 || asked[0].Rows < 1 {
		t.Fatalf("asked %+v", asked)
	}
	m.picturesUpdate(PictureReadyMsg{Request: asked[0].Request, Generation: 1, Token: "t1", ID: 7, Cols: 4, Rows: 2})
	if v := m.pics.view(); len(v.shown) != 1 {
		t.Fatalf("not shown: %+v", v)
	}
	m.togglePicture(show)
	if len(released) != 1 || released[0] != "t1" || len(m.pics.byKey) != 0 {
		t.Fatalf("hide: released %v left %v", released, m.pics.byKey)
	}
	// Hidden while pending: the late picture is released at once.
	m.togglePicture(show)
	m.togglePicture(show)
	m.picturesUpdate(PictureReadyMsg{Request: asked[1].Request, Generation: 1, Token: "t2", ID: 8, Cols: 4, Rows: 2})
	if len(released) != 2 || released[1] != "t2" {
		t.Fatalf("late reply: %v", released)
	}
	// An error stays as the occurrence's note; the next Show asks again.
	m.togglePicture(show)
	m.picturesUpdate(PictureErrorMsg{Request: asked[2].Request, Code: "not_png"})
	if v := m.pics.view(); !v.failed[show.Extra] {
		t.Fatalf("failure not kept: %+v", v)
	}
	m.togglePicture(show)
	if len(asked) != 4 || m.pics.view().failed[show.Extra] {
		t.Fatalf("Show after a failure: asked %d, %+v", len(asked), m.pics.view())
	}
	// A new generation collapses a shown picture.
	m.picturesUpdate(PictureReadyMsg{Request: asked[3].Request, Generation: 1, Token: "t3", ID: 9, Cols: 4, Rows: 2})
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 2, MaxCols: 60, MaxRows: 30})
	if len(m.pics.byKey) != 0 || released[len(released)-1] != "t3" {
		t.Fatalf("generation change: %v %v", m.pics.byKey, released)
	}
	// Not admitted: nothing is asked.
	n := len(asked)
	m.togglePicture(markdownview.Action{Kind: markdownview.IntentImage, Value: "other.png", Extra: pictureKey("other.png", "", 0)})
	if len(asked) != n {
		t.Fatal("an unadmitted picture was asked for")
	}
}

// A picture whose reference left the document is released after the next
// render; one whose reference stays keeps its placement.
func TestFollowPictureLeavesWithItsReference(t *testing.T) {
	var released []string
	m := &Model{width: 80, height: 24}
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = append(released, token); return nil }
	key := pictureKey("img/flow.png", "x", 0)
	m.pics.byKey = map[string]*picture{key: {request: 1, token: "t", id: 1, cols: 2, rows: 1, total: 1}}
	m.view = renderFileTables([]byte("A ![x](img/flow.png)\n"), false, false, Markdown, 80, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, picturesView{supported: true}, testLinks)
	m.keepDrawnPictures()
	if len(released) != 0 || len(m.pics.byKey) != 1 {
		t.Fatalf("an unchanged reference lost its picture: %v", released)
	}
	m.view = renderFileTables([]byte("A line without it\n"), false, false, Markdown, 80, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, picturesView{supported: true}, testLinks)
	m.keepDrawnPictures()
	if len(released) != 1 || released[0] != "t" || len(m.pics.byKey) != 0 {
		t.Fatalf("a removed reference kept its picture: %v", released)
	}
}

// Tab focuses a picture's Show and Enter asks for it, as for a Show chip.
func TestFollowPictureByKeyboard(t *testing.T) {
	var asked []PictureRequest
	m := &Model{width: 80, height: 24}
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
	m.admissions = filelink.Admissions{"img/flow.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/flow.png"}}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	m.view = renderFileTables([]byte("A ![x](img/flow.png)\n"), false, false, Markdown, 80, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, m.pics.view(), testLinks)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if m.chipFocus.Kind != markdownview.IntentImage {
		t.Fatalf("Tab focus: %+v", m.chipFocus)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(asked) != 1 || asked[0].Path != "/w/img/flow.png" {
		t.Fatalf("Enter: %+v", asked)
	}
}

// At the picture limit Show first releases the oldest asked or shown
// picture, as chat does, so the host never drops one whose frame stays.
func TestFollowPictureLimit(t *testing.T) {
	var asked []PictureRequest
	var released []string
	m := &Model{width: 80, height: 24}
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = append(released, token); return nil }
	m.admissions = filelink.Admissions{
		"img/a.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/a.png"},
		"img/b.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/b.png"},
		"img/c.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/c.png"},
	}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	show := func(dest string) markdownview.Action {
		return markdownview.Action{Kind: markdownview.IntentImage, Value: dest, Extra: pictureKey(dest, "", 0)}
	}
	ready := func(n int, token string) {
		m.picturesUpdate(PictureReadyMsg{Request: asked[n].Request, Generation: 1, Token: token, ID: 7, Cols: 4, Rows: 2})
	}
	// The default limit is one.
	m.togglePicture(show("img/a.png"))
	ready(0, "ta")
	m.togglePicture(show("img/b.png"))
	if len(released) != 1 || released[0] != "ta" || m.pics.byKey[pictureKey("img/a.png", "", 0)] != nil || len(m.pics.byKey) != 1 {
		t.Fatalf("limit 1: released %v, left %v", released, sortedKeys(m.pics.byKey))
	}
	ready(1, "tb")
	// With two, the third releases the oldest: b, not the newer c.
	m.opts.PictureLimit = 2
	m.togglePicture(show("img/c.png"))
	if len(released) != 1 || len(m.pics.byKey) != 2 {
		t.Fatalf("limit 2, second: released %v", released)
	}
	ready(2, "tc")
	m.togglePicture(show("img/a.png"))
	if len(released) != 2 || released[1] != "tb" || m.pics.byKey[pictureKey("img/c.png", "", 0)] == nil {
		t.Fatalf("limit 2, third: released %v, left %v", released, sortedKeys(m.pics.byKey))
	}
}

// pictureModel is a Follow view at width×height with img/*.png admitted
// and pictures supported, rendering src.
func pictureModel(t *testing.T, width, height int, src string) (*Model, *[]PictureRequest, *[]string) {
	t.Helper()
	var asked []PictureRequest
	var released []string
	m := &Model{width: width, height: height}
	m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
	m.opts.ReleasePreview = func(token string) tea.Cmd { released = append(released, token); return nil }
	m.admissions = filelink.Admissions{}
	for _, f := range []string{"a", "b", "flow"} {
		m.admissions["img/"+f+".png"] = filelink.Target{Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/" + f + ".png"}
	}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	renderPictures(m, src)
	return m, &asked, &released
}

func renderPictures(m *Model, src string) {
	m.view = renderFileTables([]byte(src), false, false, Markdown, m.width, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, m.pics.view(), testLinks)
	m.keepDrawnPictures()
}

// drawnShows are the picture actions the view draws, in order.
func drawnShows(m *Model) []markdownview.Action {
	var out []markdownview.Action
	for _, a := range m.commandChips() {
		if a.Kind == markdownview.IntentImage {
			out = append(out, a)
		}
	}
	return out
}

func TestFollowPictureShowUnderlinesOnlyTheLabel(t *testing.T) {
	m, _, _ := pictureModel(t, 80, 8, "![Build flow](img/flow.png)\n")
	frame := m.View().Content
	if !strings.Contains(frame, "\x1b[4m[Show]\x1b[0m") {
		t.Fatalf("expected the underline to begin at the bracket in %q", strings.SplitN(frame, "\n", 2)[0])
	}
}

func TestShownFollowPictureClosesFromItsCloseButton(t *testing.T) {
	const src = "![Build flow](img/flow.png)\n"
	m, requests, released := pictureModel(t, 80, 12, src)
	click := func(label string) {
		t.Helper()
		for y, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if at := strings.Index(row, label); at >= 0 {
				x := m.method.StringWidth(row[:at])
				m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("%q missing from the rendered picture", label)
	}
	click("[Show]")
	if len(*requests) != 1 {
		t.Fatalf("Show requested %d pictures", len(*requests))
	}
	m.Update(PictureReadyMsg{Request: (*requests)[0].Request, Generation: 1, Token: "tok", ID: 7, Cols: 4, Rows: 2})
	renderPictures(m, src)
	for _, label := range []string{string(kitty.Placeholder), "Build flow"} {
		click(label)
		if len(m.pics.view().shown) != 1 || len(*released) != 0 {
			t.Fatalf("clicking %q hid the picture: released %v", label, *released)
		}
	}
	click("✕")
	if len(m.pics.view().shown) != 0 || strings.Join(*released, ",") != "tok" {
		t.Fatalf("the close button did not hide the picture: released %v", *released)
	}
}

func TestFollowHostEvictionReturnsShow(t *testing.T) {
	const src = "![Build flow](img/flow.png)\n"
	m, requests, released := pictureModel(t, 80, 12, src)
	m.togglePicture(drawnShows(m)[0])
	req := (*requests)[0].Request
	m.Update(PictureReadyMsg{Request: req, Generation: 1, Token: "shown", ID: 7, Cols: 4, Rows: 2})
	m.Update(PictureErrorMsg{Request: req, Code: "evicted", Token: "another"})
	if len(m.pics.view().shown) != 1 {
		t.Fatal("an unmatched eviction removed the picture")
	}
	m.Update(PictureErrorMsg{Request: req, Code: "evicted", Token: "shown"})
	renderPictures(m, src)
	if len(m.pics.view().shown) != 0 || len(*released) != 0 || len(drawnShows(m)) != 1 {
		t.Fatalf("eviction left a frame or sent another release, releases %v", *released)
	}
}

func viewRows(m *Model) []string {
	var out []string
	for _, row := range m.view.rows {
		var b strings.Builder
		for _, r := range row.Runs {
			b.WriteString(r.Text)
		}
		out = append(out, b.String())
	}
	return out
}

// A narrower view asks again for a picture that no longer fits and frees
// the old one; a reply asked for an area the view has left is asked again
// too; a picture smaller than the area stays. The new frame fits the view,
// so its ✕ can be reached.
func TestFollowPictureRefit(t *testing.T) {
	m, asked, released := pictureModel(t, 80, 24, "![A](img/a.png)\n")
	m.togglePicture(drawnShows(m)[0])
	r := (*asked)[0]
	if r.Cols != 60 {
		t.Fatalf("asked %+v", r)
	}
	m.picturesUpdate(PictureReadyMsg{Request: r.Request, Generation: 1, Token: "wide", ID: 7, Cols: 60, Rows: 2})
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 24})
	if len(*released) != 1 || (*released)[0] != "wide" || len(*asked) != 2 || (*asked)[1].Cols != 26 {
		t.Fatalf("resize: released %v asked %+v", *released, *asked)
	}
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[1].Request, Generation: 1, Token: "narrow", ID: 8, Cols: 26, Rows: 2})
	renderPictures(m, "![A](img/a.png)\n")
	for _, row := range viewRows(m) {
		if w := ansi.StringWidth(row); w > 30 {
			t.Fatalf("a row is %d wide in 30: %q", w, row)
		}
	}
	if !strings.Contains(strings.Join(viewRows(m), "\n"), "✕") {
		t.Fatalf("no ✕:\n%s", strings.Join(viewRows(m), "\n"))
	}
	// A late reply for an area the view left meanwhile.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	n := len(*asked)
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 24})
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[n-1].Request, Generation: 1, Token: "late", ID: 9, Cols: 60, Rows: 2})
	if (*released)[len(*released)-1] != "late" || (*asked)[len(*asked)-1].Cols != 26 {
		t.Fatalf("late reply: released %v asked %+v", *released, *asked)
	}
	// One narrower than its area that no longer fits is asked again too.
	m3, asked3, released3 := pictureModel(t, 80, 24, "![B](img/b.png)\n")
	m3.togglePicture(drawnShows(m3)[0])
	m3.picturesUpdate(PictureReadyMsg{Request: (*asked3)[0].Request, Generation: 1, Token: "fifty", ID: 7, Cols: 50, Rows: 2})
	m3.Update(tea.WindowSizeMsg{Width: 30, Height: 24})
	if len(*released3) != 1 || len(*asked3) != 2 || (*asked3)[1].Cols != 26 {
		t.Fatalf("a 50-column picture in 30: released %v asked %+v", *released3, *asked3)
	}
	// A picture smaller than the area keeps its cells.
	m2, asked2, released2 := pictureModel(t, 80, 24, "![B](img/b.png)\n")
	m2.togglePicture(drawnShows(m2)[0])
	m2.picturesUpdate(PictureReadyMsg{Request: (*asked2)[0].Request, Generation: 1, Token: "small", ID: 7, Cols: 10, Rows: 2})
	m2.Update(tea.WindowSizeMsg{Width: 30, Height: 24})
	if len(*released2) != 0 || len(*asked2) != 1 {
		t.Fatalf("a fitting picture was asked again: %v %+v", *released2, *asked2)
	}
}

// A picture belongs to the reference that was opened: removing another
// reference to the same file with another caption keeps it; adding or
// removing a reference that has the same caption and file makes the opened
// one ambiguous, and it collapses instead of moving.
func TestFollowPictureIdentity(t *testing.T) {
	src := "![First](img/flow.png)\n\n![Second](img/flow.png)\n"
	m, asked, released := pictureModel(t, 80, 24, src)
	m.togglePicture(drawnShows(m)[1]) // Second
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[0].Request, Generation: 1, Token: "second", ID: 7, Cols: 4, Rows: 2})
	renderPictures(m, "![Second](img/flow.png)\n")
	if len(*released) != 0 || len(m.pics.view().shown) != 1 || !strings.Contains(strings.Join(viewRows(m), "\n"), "╭") {
		t.Fatalf("removing First moved or lost Second: %v\n%s", *released, strings.Join(viewRows(m), "\n"))
	}
	// The first of two equal references stays first when the second goes,
	// but which one went is unknown: it must not stay under the other.
	same := "![Flow](img/flow.png)\n\n![Flow](img/flow.png)\n"
	m, asked, released = pictureModel(t, 80, 24, same)
	m.togglePicture(drawnShows(m)[0])
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[0].Request, Generation: 1, Token: "dup", ID: 7, Cols: 4, Rows: 2})
	renderPictures(m, same)
	if len(*released) != 0 {
		t.Fatal("an unchanged poll released the picture")
	}
	renderPictures(m, "![Flow](img/flow.png)\n")
	if len(*released) != 1 || len(m.pics.byKey) != 0 || strings.Contains(strings.Join(viewRows(m), "\n"), "╭") {
		t.Fatalf("an ambiguous edit kept a picture: %v\n%s", *released, strings.Join(viewRows(m), "\n"))
	}
}

// A busy or stale host read nothing: Follow says why on the notice line,
// leaves no note on the reference, and the next Show asks again. Another
// failure stays as the reference's note, said on the notice line too.
func TestFollowPictureBusy(t *testing.T) {
	m, asked, _ := pictureModel(t, 80, 24, "![A](img/a.png)\n")
	show := drawnShows(m)[0]
	m.togglePicture(show)
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[0].Request, Code: "busy"})
	renderPictures(m, "![A](img/a.png)\n")
	if m.notice != "Picture unavailable: another image is loading; try again" || strings.Contains(strings.Join(viewRows(m), "\n"), failedPicture) {
		t.Fatalf("busy: notice %q\n%s", m.notice, strings.Join(viewRows(m), "\n"))
	}
	m.togglePicture(show)
	if len(*asked) != 2 {
		t.Fatalf("Show after busy asked %d", len(*asked))
	}
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[1].Request, Code: "too_large"})
	renderPictures(m, "![A](img/a.png)\n")
	if m.notice != "Picture unavailable: the image is too large" || !strings.Contains(strings.Join(viewRows(m), "\n"), failedPicture) {
		t.Fatalf("too large: notice %q\n%s", m.notice, strings.Join(viewRows(m), "\n"))
	}
}

// An animated GIF says it shows its first frame on the frame's border, as
// chat does; where that does not fit, or for one frame, it says GIF.
func TestFollowPictureGIFCaption(t *testing.T) {
	for _, c := range []struct {
		width    int
		animated bool
		want     string
	}{{80, true, chatimage.GIFCaption}, {20, true, "─ GIF ─"}, {80, false, "─ GIF ─"}} {
		m, asked, _ := pictureModel(t, c.width, 24, "![A](img/a.png)\n")
		m.togglePicture(drawnShows(m)[0])
		m.picturesUpdate(PictureReadyMsg{Request: (*asked)[0].Request, Generation: 1, Token: "g", ID: 7, Cols: 4, Rows: 2, Format: chatimage.FormatGIF, Animated: c.animated})
		renderPictures(m, "![A](img/a.png)\n")
		bottom := ""
		for _, row := range viewRows(m) {
			if strings.HasPrefix(row, "╰") {
				bottom = row
			}
		}
		if !strings.Contains(bottom, c.want) {
			t.Errorf("width %d animated %v: %q", c.width, c.animated, bottom)
		}
	}
}

// A refused seams.image_previews turns pictures off and is said once.
func TestFollowPictureRefusalSaidOnce(t *testing.T) {
	m := &Model{width: 80, height: 24}
	m.opts.PicturesRefused = "seams.image_previews must be at least 1"
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	if m.notice != "Pictures are off: seams.image_previews must be at least 1" {
		t.Fatalf("notice %q", m.notice)
	}
	m.notice = ""
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 2, MaxCols: 60, MaxRows: 30})
	if m.notice != "" {
		t.Fatalf("said again: %q", m.notice)
	}
}

// With two pictures shown, a narrower view asks again for one at a time, as
// the host reads one at a time: the second when the first is answered, so
// neither is answered busy.
func TestFollowPictureRefitOneAtATime(t *testing.T) {
	m, asked, released := pictureModel(t, 80, 24, "![A](img/a.png)\n\n![B](img/b.png)\n")
	m.opts.PictureLimit = 2
	for i, show := range drawnShows(m) {
		m.togglePicture(show)
		m.picturesUpdate(PictureReadyMsg{Request: (*asked)[i].Request, Generation: 1, Token: []string{"ta", "tb"}[i], ID: uint32(7 + i), Cols: 60, Rows: 2})
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	if len(*asked) != 3 || len(*released) != 1 {
		t.Fatalf("resize: asked %d released %v", len(*asked), *released)
	}
	// Another resize while that read is under way asks for nothing more.
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 22})
	if len(*asked) != 3 || len(*released) != 1 {
		t.Fatalf("a resize during the refit: asked %d released %v", len(*asked), *released)
	}
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[2].Request, Generation: 1, Token: "ta2", ID: 9, Cols: 36, Rows: 2})
	if len(*asked) != 4 || len(*released) != 2 || (*asked)[3].Cols != 36 {
		t.Fatalf("after the first: asked %+v released %v", *asked, *released)
	}
	m.picturesUpdate(PictureReadyMsg{Request: (*asked)[3].Request, Generation: 1, Token: "tb2", ID: 10, Cols: 36, Rows: 2})
	if len(m.pics.view().shown) != 2 || len(*asked) != 4 {
		t.Fatalf("both refitted: shown %d asked %d", len(m.pics.view().shown), len(*asked))
	}
	// A first refit that fails still lets the second be asked.
	m, asked, _ = pictureModel(t, 80, 24, "![A](img/a.png)\n\n![B](img/b.png)\n")
	m.opts.PictureLimit = 2
	for i, show := range drawnShows(m) {
		m.togglePicture(show)
		m.picturesUpdate(PictureReadyMsg{Request: (*asked)[i].Request, Generation: 1, Token: []string{"ta", "tb"}[i], ID: uint32(7 + i), Cols: 60, Rows: 2})
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[2].Request, Code: "failed"})
	if len(*asked) != 4 || (*asked)[3].Path != "/w/img/b.png" {
		t.Fatalf("after a failed refit: asked %+v", *asked)
	}
}
