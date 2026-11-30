package followview

// Follow as cmd/yoloctl/follow.go sets it up when seams.image_previews is
// refused (PreviewImage nil, PicturesRefused set), once the host says the
// terminal can show pictures: said once, and no Show (review case).

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// showOccurrence is a picture's Show for the occurrence dest, alt, 0.
func showOccurrence(dest, alt string) markdownview.Action {
	return markdownview.Action{Kind: markdownview.IntentImage, Value: dest, Extra: pictureKey(dest, alt, 0)}
}

func TestFollowPictureRefusedSettingOffersNoShow(t *testing.T) {
	m := &Model{width: 80, height: 24}
	m.opts.PicturesRefused = "seams.image_previews must be at least 1; to turn image previews off, set seams.images: false"
	m.admissions = filelink.Admissions{"img/flow.png": {Mode: "vm", Space: "dev", Root: "/w", Path: "/w/img/flow.png"}}
	m.picturesUpdate(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 30})
	said := m.notice
	v := renderFileTables([]byte("A ![Build flow](img/flow.png)\n"), false, false, Markdown, 80, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, m.pics.view(), testLinks)
	var line string
	for _, row := range v.rows {
		var b strings.Builder
		for _, r := range row.Runs {
			b.WriteString(r.Text)
		}
		if strings.Contains(b.String(), "Build flow") {
			line = b.String()
		}
	}
	if !strings.HasPrefix(said, "Pictures are off:") {
		t.Errorf("not said: %q", said)
	}
	if strings.Contains(line, "[Show]") {
		t.Errorf("Show is offered although pictures are off, and it does nothing: %q", line)
	}
	if cmd := m.togglePicture(showOccurrence("img/flow.png", "Build flow")); cmd != nil {
		t.Errorf("Show asked for a picture with pictures off")
	}
}
