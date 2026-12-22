package followview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/filelink"
)

func TestFollowRechecksShownPictureAfterUnrelatedEdit(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		visible, slow, refuse bool
	}{
		{name: "visible", visible: true},
		{name: "off screen"},
		{name: "late success", slow: true},
		{name: "late refusal", slow: true, refuse: true},
		{name: "visible late refusal", visible: true, slow: true, refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const dest = "img/flow.png"
				text := "![flow](" + dest + ")\n\n" + strings.Repeat("text\n\n", 50)
				m, path := fileModel(t, text, Markdown)
				var asked []PictureRequest
				var released []string
				m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
				m.opts.ReleasePreview = func(token string) tea.Cmd { released = append(released, token); return nil }
				edited := false
				m.opts.Navigation = &filelink.Navigator{
					Context: filelink.Context{Mode: "host", Root: "/p", Base: "/p"},
					Probe: func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
						if edited && tc.slow {
							time.Sleep(drawBudget + time.Second)
						}
						out := map[filelink.Target]error{}
						for _, target := range targets {
							out[target] = nil
							if edited && tc.refuse {
								out[target] = errors.New("unavailable")
							}
						}
						return out
					},
				}
				_, cmd := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
				drive(t, m, cmd)
				applyWork(t, m, key(m, tea.KeyHome, 0))
				shows := m.commandChips()
				if len(shows) != 1 {
					t.Fatalf("want one Show, got %v", shows)
				}
				drive(t, m, m.togglePicture(shows[0]))
				if len(asked) != 1 {
					t.Fatalf("asked for %d pictures", len(asked))
				}
				_, cmd = m.Update(PictureReadyMsg{Request: asked[0].Request, Generation: 1, Token: "shown", ID: 7, Cols: 4, Rows: 2})
				drive(t, m, cmd)
				if !tc.visible {
					applyWork(t, m, key(m, tea.KeyEnd, 0))
				}
				drawn := func() bool { return strings.Contains(strings.Join(viewRows(m), "\n"), "\U0010EEEE") }
				if !drawn() || (m.top == 0) != tc.visible {
					t.Fatalf("missing frame or wrong viewport before edit at row %d", m.top)
				}

				edited = true
				writeFixture(t, path, []byte(text+"appended\n"))
				refresh := m.work(true, false)().(resultMsg)
				if !slices.Equal(refresh.linkBatch, []string{dest}) || (refresh.admitting != nil) != tc.slow {
					t.Fatalf("checks %q, pending %v", refresh.linkBatch, refresh.admitting != nil)
				}
				_, next := m.Update(refresh)
				if tc.slow && (drawn() || len(m.pics.byKey) != 1 || len(released) != 0) {
					t.Fatal("pending check must hide the frame and retain its token")
				}
				drive(t, m, next)
				if tc.refuse {
					if drawn() || len(m.pics.byKey) != 0 || !slices.Equal(released, []string{"shown"}) {
						t.Fatalf("refused picture was drawn or retained, releases %q", released)
					}
				} else if !drawn() || len(m.pics.byKey) != 1 || len(released) != 0 || len(asked) != 1 {
					t.Fatalf("lost or reloaded admitted picture, requests %d, releases %q", len(asked), released)
				}
			})
		})
	}
}
