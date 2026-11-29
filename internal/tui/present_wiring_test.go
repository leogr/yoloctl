package tui

import (
	"sync/atomic"
	"testing"

	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
)

// A present
// request as the event loop receives it from a view's channel (Update), not
// by calling the handler. From chat and Follow it opens one Run tab; from
// space view it opens nothing. Without the "present" case in Update the
// first part fails.
func TestPresentRequestThroughUpdate(t *testing.T) {
	for _, tc := range []struct {
		view string
		args []string
		tabs int
	}{
		{"yoloctl chat --space dev", []string{"chat", "--space", "dev"}, 2},
		{"yoloctl follow --space dev --link-root=/p /p/steps.md", []string{"follow", "--space", "dev", "--link-root=/p", "/p/steps.md"}, 2},
		{"yoloctl space view dev", []string{"space", "view", "dev"}, 1},
	} {
		f := newPresentFixture(t, tc.view)
		var self atomic.Pointer[term.Session]
		self.Store(f.source)
		req := termio.TabRequest{Op: "present", PresentLine: "box exec review --space dev -- git status --short", PresentDisk: presentDisk, PresentBoxID: presentBox, PresentGesture: 1}
		// The launch-bound filter of the pane's channel, then the event loop.
		if handler := f.m.tabRequestHandler(tc.args, &self, nil); handler == nil {
			t.Fatalf("%s: no request handler", tc.view)
		}
		f.m.Update(tabRequestMsg{req: req, chat: isChatView(tc.args), from: f.source, generation: f.m.spaceGeneration, source: &self})
		if got := len(f.m.tabs.Tabs); got != tc.tabs {
			t.Fatalf("%s: %d tabs after a present request through Update, want %d (notice %q)", tc.view, got, tc.tabs, f.lastNotice())
		}
		if tc.tabs == 2 {
			f.m.tabs.Focused().Session.Close()
		}
	}
}
