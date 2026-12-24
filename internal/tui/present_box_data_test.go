package tui

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/termio"
)

// The question before box destroy names every loss of the command: no point
// of the list may be empty.
func TestConfirmNamesEveryLossOfDestroy(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: "box destroy review --space dev", PresentDisk: presentDisk,
		PresentBoxID: presentBox, PresentGesture: 1, PresentClass: termio.PresentConfirm,
		PresentWarning: "container,cache,box-data,declaration"}, f.source)
	if f.m.browserDialog == nil || f.m.browserDialog.present == nil {
		t.Fatal("no popup", f.lastNotice())
	}
	for _, line := range f.m.browserDialog.present.lines {
		if strings.TrimSpace(line) == "•" {
			t.Errorf("an empty point in the question:\n%s", strings.Join(f.m.browserDialog.present.lines, "\n"))
		}
	}
}
