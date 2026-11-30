package followview

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// A refit asks for one picture at a time. When the one being read again is
// abandoned (Esc, or hidden), the refit goes on with the next as soon as the
// abandoned request is answered, so no shown picture keeps a size the view
// has left.
func TestFollowRefitGoesOnAfterAnAbandonedPicture(t *testing.T) {
	const src = "![A](img/a.png)\n\n![B](img/b.png)\n"
	for name, abandon := range map[string]func(*Model, markdownview.Action){
		"Esc":  func(m *Model, a markdownview.Action) { m.cancelPicture(a.Extra) },
		"hide": func(m *Model, a markdownview.Action) { m.togglePicture(a) },
	} {
		for _, reply := range []string{"ready", "error"} {
			m, asked, _ := pictureModel(t, 80, 24, src)
			m.opts.PictureLimit = 2
			shows := drawnShows(m)
			for i, show := range shows {
				m.togglePicture(show)
				m.picturesUpdate(PictureReadyMsg{Request: (*asked)[i].Request, Generation: 1, Token: []string{"ta", "tb"}[i], ID: uint32(7 + i), Cols: 60, Rows: 2})
			}
			m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
			if len(*asked) != 3 || (*asked)[2].Path != "/w/img/a.png" {
				t.Fatalf("%s: the resize asked %+v", name, *asked)
			}
			pending := (*asked)[2]
			abandon(m, shows[0])
			if reply == "ready" {
				m.picturesUpdate(PictureReadyMsg{Request: pending.Request, Generation: 1, Token: "late", ID: 9, Cols: pending.Cols, Rows: 2})
			} else {
				m.picturesUpdate(PictureErrorMsg{Request: pending.Request, Code: "failed"})
			}
			if len(*asked) != 4 || (*asked)[3].Path != "/w/img/b.png" || (*asked)[3].Cols != 36 {
				t.Fatalf("%s, %s: after the abandoned request was answered: asked %+v", name, reply, *asked)
			}
		}
	}
}

// A busy answer to the picture being read again drops it with the notice,
// and the refit goes on with the next.
func TestFollowRefitGoesOnAfterABusyAnswer(t *testing.T) {
	const src = "![A](img/a.png)\n\n![B](img/b.png)\n"
	m, asked, _ := pictureModel(t, 80, 24, src)
	m.opts.PictureLimit = 2
	for i, show := range drawnShows(m) {
		m.togglePicture(show)
		m.picturesUpdate(PictureReadyMsg{Request: (*asked)[i].Request, Generation: 1, Token: []string{"ta", "tb"}[i], ID: uint32(7 + i), Cols: 60, Rows: 2})
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	m.picturesUpdate(PictureErrorMsg{Request: (*asked)[2].Request, Code: "busy"})
	if len(*asked) != 4 || (*asked)[3].Path != "/w/img/b.png" || (*asked)[3].Cols != 36 {
		t.Fatalf("after a busy answer: asked %+v", *asked)
	}
}
