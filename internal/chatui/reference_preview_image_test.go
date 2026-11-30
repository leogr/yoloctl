package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFetchedReferenceRestartsWhenPictureIsEvicted(t *testing.T) {
	m, host := autoModel(t, 1)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 16})
	var reads []HistoryRequest
	m.opts.FetchReference = func(q HistoryRequest) tea.Cmd { reads = append(reads, q); return nil }
	arrive(m, "source", "writer", "writer", sharedTarget)
	if len(reads) != 1 {
		t.Fatalf("initial read %v", reads)
	}
	m.Update(IncomingMsg{Message: imageMsg("a1eb4b77-cfbd-4b90-aec6-538014c4108d", "new.png", strings.Repeat("1", 64))})
	if len(host.requests) != 1 {
		t.Fatalf("image requests %v", host.requests)
	}
	r := host.requests[0]
	m.Update(PreviewReadyMsg{Request: r.Request, Generation: 1, Token: "image", ID: 7, Cols: 2, Rows: r.Rows})
	if frame := view(m); strings.Contains(frame, sharedTarget) {
		t.Fatalf("fixture still shows source with %d-row image\n%s", r.Rows, frame)
	}
	m.Update(ReferenceLookupMsg{Channel: "#space", ID: reads[0].ID})
	if len(reads) != 1 {
		t.Fatalf("hidden source fetched %v", reads)
	}
	m.Update(PreviewErrorMsg{Request: r.Request, Code: "evicted", Token: "image"})
	if frame := view(m); !strings.Contains(frame, sharedTarget) {
		t.Fatalf("fixture still hides source after eviction\n%s", frame)
	}
	atReveal := len(reads)
	m.Update(tea.MouseMotionMsg{})
	if len(reads) != 2 || reads[1].Lookup != refTarget {
		t.Fatalf("control did not find exact source %v", reads)
	}
	if atReveal != 2 {
		t.Fatalf("reference visible after image eviction; %d new reads at reveal, %d after mouse motion", atReveal-1, len(reads)-1)
	}
}
