package followview

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestFollowPostedPictureIsOnlyACaption(t *testing.T) {
	ref := markdownview.ArtifactLocator{
		Room: "a123456789abcdef0123456789abcdef", Channel: "b123456789abcdef0123456789abcdef",
		Message: "00000000-0000-4000-8000-000000000001", Artifact: "00000000-0000-4000-8000-000000000002",
	}
	src := "![](" + ref.String() + ")"
	m, asked, _, _ := flowFollow(t)
	for _, supported := range []bool{false, true} {
		pics := m.pics.view()
		pics.supported = supported
		view := renderFileTables([]byte(src), false, false, Markdown, m.width, ansi.WcWidth, spaceview.Theme{}, drawing{}, nil, nil, pics, testLinks)
		var text strings.Builder
		for _, row := range view.rows {
			for _, run := range row.Runs {
				if run.Act != (markdownview.Action{}) {
					t.Fatalf("posted picture has an action: %+v", run.Act)
				}
				text.WriteString(run.Text)
			}
		}
		if got := strings.TrimSpace(text.String()); got != "▣ Posted image" || len(*asked) != 0 {
			t.Fatalf("display %q, requests %v", got, *asked)
		}
	}
}
