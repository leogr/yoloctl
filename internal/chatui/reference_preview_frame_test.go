package chatui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFetchedReferenceUsesRestoredPaneHeight(t *testing.T) {
	for _, tc := range []struct {
		name          string
		before, after int
		visible       bool
	}{
		{"short on reveal", 40, 12, false},
		{"tall on reveal", 12, 40, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			m.opts.FetchReference = m.opts.LookupReference
			resize := func(w, h int) string {
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				return view(m)
			}
			resize(100, tc.before)
			resize(19, 12)
			arrive(m, "source", "writer", "writer", sharedTarget)
			r.arrive("#space", 1, 3)
			if len(r.calls) != 0 || strings.Contains(view(m), sharedTarget) {
				t.Fatal("fixture exposed the reference while compact")
			}
			frame := resize(100, tc.after)
			shown := strings.Contains(frame, sharedTarget)
			if shown != tc.visible {
				t.Fatalf("bad fixture: visible=%v, remaining body height %d\n%s", shown, m.lastBodyHeight, frame)
			}
			if (len(r.calls) == 1) != shown {
				t.Fatalf("reference visible=%v, automatic requests=%d, transcript height=%d\n%s", shown, len(r.calls), m.lastBodyHeight, frame)
			}
		})
	}
}

func TestFetchedReferenceStartsOnGrow(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.FetchReference = m.opts.LookupReference
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 12})
	view(m)
	arrive(m, "source", "writer", "writer", sharedTarget+strings.Repeat("\n\nordinary text", 8))
	if len(r.calls) != 0 || strings.Contains(view(m), sharedTarget) {
		t.Fatal("expected no visible reference in short pane")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	if !strings.Contains(view(m), sharedTarget) {
		t.Fatal("reference missing after enlarge")
	}
	before := len(r.calls)
	m.Update(tea.MouseMotionMsg{})
	if len(r.calls) != 1 || r.calls[0].Lookup != refTarget {
		t.Fatalf("control: expected a single read, got %v", r.calls)
	}
	if before != 1 {
		t.Fatal("enlarging exposed the token but the lookup waited for unrelated mouse motion")
	}
}

func TestFetchedReferenceUsesUncoveredParticipantsCells(t *testing.T) {
	for _, width := range []int{30, 65, 74, 100} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, calls := referenceLookupModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 18})
			// Ctrl+P opens the overlay on narrow screens. At 100 the participant sidebar is already open.
			if width < 80 {
				press(m, 'p', tea.ModCtrl)
			}
			m.opts.FetchReference = m.opts.LookupReference
			m.Update(IncomingMsg{Message: Message{ID: "source", Channel: m.name, Nick: "reader", Text: sharedTarget}})
			frame := view(m)
			visible := strings.Contains(frame, sharedTarget)
			// The narrow panel opens over the left of the messages, where
			// the reference is; from 80 columns it sits beside them.
			if !strings.Contains(frame, "PARTICIPANTS") || visible != (width >= 80) {
				t.Fatalf("fixture layout\n%s", frame)
			}
			if len(*calls) == 0 && visible {
				t.Fatalf("entire token is visible with Participants open, lookup count=0\n%s", frame)
			}
			if !visible && len(*calls) != 0 {
				t.Fatal("hidden token fetched")
			}
			if visible {
				q := (*calls)[0]
				m.Update(ReferenceLookupMsg{Channel: q.Channel, ID: q.ID, Message: Message{Channel: q.Channel, ID: refTarget, Nick: "qa", Text: "release"}})
				if !strings.Contains(view(m), "↗ qa: release") {
					t.Fatalf("missing preview\n%s", view(m))
				}
			}
		})
	}
}

func TestFetchedReferenceUsesCurrentHeightAfterCompactMiss(t *testing.T) {
	for n := 1; n <= 6; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			r := newJumpRig(t, "#space", "#work")
			m := r.m
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})
			view(m)
			m.opts.FetchReference = m.opts.LookupReference
			arrive(m, "source", "writer", "writer", sharedTarget)
			if len(r.calls) != 1 {
				t.Fatal("no visible lookup")
			}
			r.arrive("#space", 1, n)
			if !strings.Contains(view(m), sharedTarget) {
				t.Fatal("not visible on tall frame")
			}
			m.Update(tea.WindowSizeMsg{Width: 19, Height: 12})
			if strings.Contains(view(m), sharedTarget) {
				t.Fatal("source visible in compact frame")
			}
			q := r.calls[0]
			m.Update(ReferenceLookupMsg{Channel: q.Channel, ID: q.ID})
			view(m)
			if len(r.calls) != 1 {
				t.Fatal("compact frame did not drain lookup")
			}
			m.Update(tea.WindowSizeMsg{Width: 100, Height: 9})
			visible := strings.Contains(view(m), sharedTarget)
			if !visible && len(r.calls) > 1 {
				t.Fatalf("new size hid token, yet lookup continued for %s", r.calls[1].Channel)
			}
			if visible && len(r.calls) != 2 {
				t.Fatal("visible token did not continue")
			}
		})
	}
}
