package chatui

import (
	"strings"
	"testing"
)

// A message whose reference shows a preview is laid out again when the
// server goes away (the pictures it may show change). Counting its
// references for that re-layout looks up no message, so the chat keeps
// running and the preview stays; it is the same after the server is back.
func TestAReferencePreviewSurvivesTheServerGoingAway(t *testing.T) {
	for name, m := range map[string]*Model{
		"line":  previewRoom(t, "see "+sharedTarget+" and msgid:"+refTarget+" now"),
		"table": tableRoom(t, 140, "| Item | Evidence | Stage |\n|---|---|---|\n| #1 | %s | Review |", sharedTarget, nil),
	} {
		t.Run(name, func(t *testing.T) {
			if out := view(m); !strings.Contains(out, "↗ qa: plan") {
				t.Fatalf("fixture: no preview\n%s", out)
			}
			for _, connected := range []bool{false, true} {
				m.Update(ConnectionMsg{Connected: connected})
				if out := view(m); !strings.Contains(out, "↗ qa: plan") {
					t.Fatalf("connected %v: the preview went\n%s", connected, out)
				}
			}
		})
	}
}

// The count used for that re-layout is the number of entries previewKeys
// lists: one per reference token, also for a token split across pieces in
// a table cell.
func TestRefTokenCountMatchesPreviewKeys(t *testing.T) {
	for name, tc := range map[string]struct {
		m  *Model
		id string
	}{
		"line":  {previewRoom(t, "see "+sharedTarget+" and msgid:"+refTarget+" now"), "t1"},
		"table": {tableRoom(t, 140, "| Item | Evidence | Stage |\n|---|---|---|\n| #1 | %s | Review |", sharedTarget, nil), "tb"},
	} {
		t.Run(name, func(t *testing.T) {
			m := tc.m
			i := m.indexOf("server:" + tc.id)
			body := m.body(&m.messages[i], max(m.lastTextWidth, 1))
			want := len(m.previewKeys(i, body.base, map[string]int{}, nil))
			if got := refTokenCount(body.base); got != want || got == 0 {
				t.Fatalf("count %d, previewKeys %d", got, want)
			}
		})
	}
}
