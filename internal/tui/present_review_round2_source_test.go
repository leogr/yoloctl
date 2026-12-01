// archyAstra's and archyAstra2's review fixtures for B2b-2b e129fa71, kept as
// regression tests.

package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/termio"
)

// A valid read-only list request from a VM Follow pane. All three spaces
// are available. Record which host records the click actually consults.
func TestPresenterReviewRound2CrossSpaceListChecksBothRecords(t *testing.T) {
	f := newPresentFixture(t, "yoloctl follow --space trial --link-root=/p /p/steps.md")
	old := spaceDiskID
	t.Cleanup(func() { spaceDiskID = old })
	records := map[string]string{"trial": strings.Repeat("a", 32), "prod": strings.Repeat("b", 32)}
	var visited []string
	spaceDiskID = func(space string) (string, error) {
		visited = append(visited, space)
		if id, ok := records[space]; ok {
			return id, nil
		}
		return "", fmt.Errorf("unknown fixture space %s", space)
	}
	PresentRun = func(line, space, disk, box, class string, warning []string) (PresentDecision, error) {
		if space != "trial" {
			t.Fatalf("source space %q", space)
		}
		return PresentDecision{Argv: strings.Fields(line), Space: "prod", Env: "YOLOCTL_PRESENT=fixture"}, nil
	}
	r := termio.TabRequest{Op: "present", PresentLine: "box list --space prod", PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "other-space", PresentDisk: records["prod"], PresentSourceDisk: records["trial"]}
	f.m.handlePresentRequest(r, f.source)
	if f.m.browserDialog == nil || f.m.browserDialog.present == nil {
		t.Fatalf("expected a confirmation: %s", f.lastNotice())
	}
	t.Logf("the valid trial-to-prod list popup consulted host records %v", visited)
	if !slices.Contains(visited, "trial") || !slices.Contains(visited, "prod") {
		t.Error("both the file's source and the list's destination should be checked")
	}
}
