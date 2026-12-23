package session

import (
	"bytes"
	"io"
	"sync"
	"testing"
)

type agentInput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (a *agentInput) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.b.Write(p)
}

func (a *agentInput) Close() error { return nil }

func (a *agentInput) String() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.b.String()
}

var _ io.WriteCloser = (*agentInput)(nil)

// Two views of one session each report their own focus. The agent has one
// terminal: it is focused while any view is, whichever report arrives last.
func TestFocusMovingBetweenViewsKeepsTheAgentFocused(t *testing.T) {
	type report struct {
		view int
		data string
	}
	for _, tc := range []struct {
		name    string
		reports []report
		want    string
	}{
		{"the new view reports first", []report{{0, "\x1b[I"}, {1, "\x1b[I"}, {0, "\x1b[O"}, {1, "x"}}, "\x1b[I\x1b[Ix"},
		{"the old view reports first", []report{{0, "\x1b[I"}, {0, "\x1b[O"}, {1, "\x1b[I"}, {1, "x"}}, "\x1b[I\x1b[O\x1b[Ix"},
		{"first reports of both views", []report{{0, "\x1b[I"}, {1, "\x1b[O"}, {0, "x"}}, "\x1b[Ix"},
		{"both views lose focus", []report{{0, "\x1b[I"}, {1, "\x1b[I"}, {0, "\x1b[O"}, {1, "\x1b[O"}, {1, "x"}}, "\x1b[I\x1b[I\x1b[Ox"},
		{"no view was focused", []report{{0, "\x1b[O"}, {1, "\x1b[O"}, {1, "x"}}, "\x1b[O\x1b[Ox"},
		{"typing and lost focus together, then the other view loses it", []report{{0, "\x1b[I"}, {0, "x\x1b[O"}, {1, "\x1b[I"}, {1, "\x1b[O"}, {1, "x"}}, "\x1b[Ix\x1b[O\x1b[I\x1b[Ox"},
		{"typing and gained focus together, then the other view loses it", []report{{1, "\x1b[I"}, {0, "\x1b[Iy"}, {1, "\x1b[O"}, {0, "x"}}, "\x1b[I\x1b[Iyx"},
		{"lost and gained together while the other view has focus", []report{{1, "\x1b[I"}, {0, "\x1b[O\x1b[I"}, {1, "\x1b[O"}, {0, "x"}}, "\x1b[I\x1b[O\x1b[Ix"},
		{"gained and lost together while the other view has focus", []report{{1, "\x1b[I"}, {0, "\x1b[I\x1b[O"}, {1, "x"}}, "\x1b[Ix"},
		{"other input is never held back", []report{{0, "\x1b[I"}, {1, "a\x1b[O"}, {1, "x"}}, "\x1b[Ia\x1b[Ox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ln := fanoutHolder(t)
			agent := &agentInput{}
			h.stdin = agent
			views := []*screenClient{attachScreen(t, ln), attachScreen(t, ln)}
			for i, r := range tc.reports {
				if _, err := views[r.view].input.Write([]byte(r.data)); err != nil {
					t.Fatal(err)
				}
				// Every report still counts as accepted input of its view.
				waitFor(t, "accepted input", func() bool {
					h.mu.Lock()
					defer h.mu.Unlock()
					return h.activity == uint64(i+1)
				})
			}
			waitFor(t, "agent input", func() bool { s := agent.String(); return len(s) > 0 && s[len(s)-1] == 'x' })
			if got := agent.String(); got != tc.want {
				t.Errorf("agent input = %q, want %q", got, tc.want)
			}
		})
	}
}

// A view that is gone no longer keeps the agent focused.
func TestFocusOfADetachedViewIsForgotten(t *testing.T) {
	h, ln := fanoutHolder(t)
	agent := &agentInput{}
	h.stdin = agent
	gone, left := attachScreen(t, ln), attachScreen(t, ln)
	if _, err := gone.input.Write([]byte("\x1b[I")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "focus of the first view", func() bool { return agent.String() == "\x1b[I" })
	gone.detach()
	waitFor(t, "detach", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.clients) == 1 })
	if _, err := left.input.Write([]byte("\x1b[O")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "focus report of the remaining view", func() bool { return agent.String() == "\x1b[I\x1b[O" })
}
