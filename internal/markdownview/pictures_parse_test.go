package markdownview

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// A picture inside strong text is read in that style (review case).
func TestPictureInsideStrongText(t *testing.T) {
	line := "**See ![Flow](img/flow.png)**"
	got, spans := inlineMarkdownMap(line, spaceview.Style{}, spaceview.Theme{}, nil, nil, pictures)
	if act, ok := showOf(spans); !ok || act.Value != "img/flow.png" || !strings.Contains(got, "▣ Flow") {
		t.Fatalf("got %q, actions %v", got, spans)
	}
}

// An unfinished ![draft] never takes a later link's destination.
func TestUnfinishedPictureLeavesTheNextLink(t *testing.T) {
	line := "![draft] then [Open the file](img/flow.png)"
	got, spans := inlineMarkdownMap(line, spaceview.Style{}, spaceview.Theme{}, nil, nil, pictures)
	if act, ok := showOf(spans); ok {
		t.Fatalf("plain link became image %v in %q", act, got)
	}
}
