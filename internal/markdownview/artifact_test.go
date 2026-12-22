package markdownview

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestArtifactLocator(t *testing.T) {
	want := ArtifactLocator{
		Room: "a123456789abcdef0123456789abcdef", Channel: "b123456789abcdef0123456789abcdef",
		Message: "00000000-0000-4000-8000-000000000001", Artifact: "00000000-0000-4000-8000-000000000002",
	}
	loc := want.String()
	if got, ok := ParseArtifactLocator(loc); !ok || got != want {
		t.Fatalf("round trip got %+v, %v", got, ok)
	}
	// A space after the destination is not part of it (CommonMark 0.31.2,
	// Links): "![test](LOC )" names the valid locator itself.
	if _, ok := ParseArtifactLocator(loc + " "); ok {
		t.Error("accepted a locator with a space")
	}
	for _, raw := range []string{
		loc + "?foo=1", loc + "#f", loc + "/", loc + "/extra", strings.Replace(loc, "artifact/", "user@artifact/", 1),
		strings.Replace(loc, "/b", "/%62", 1), strings.Replace(loc, "/b", "//b", 1), strings.Replace(loc, "/a", "/A", 1),
		strings.Replace(loc, want.Message, "m:2222222222222222222222", 1), strings.ToUpper(loc),
	} {
		if got, ok := ParseArtifactLocator(raw); ok {
			t.Errorf("accepted %q as %+v", raw, got)
		}
		line := "![test](" + raw + ")"
		got, spans := inlineMarkdownMap(line, spaceview.Style{}, spaceview.Theme{}, nil, nil, func(Picture) (Action, bool) {
			t.Fatalf("malformed locator called policy: %q", line)
			return Action{}, false
		})
		if got != line {
			t.Errorf("malformed locator display %q, want %q", got, line)
		}
		for _, span := range spans {
			if span.Act.Kind != IntentNone {
				t.Errorf("malformed locator got action: %+v", span)
			}
		}
	}
}
