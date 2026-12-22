package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/termio"
)

// The post-attach reset fires exactly when an interactive attach ended on a
// screen the agent painted: every message printed next (Cobra's "Error:",
// the detach notice) must land on a fresh bottom line, not inside the dead
// frame. Embedded in a TUI tab it must stay on the screen the agent died on
// (switching would blank the tab and hide the final frame); standalone it
// must also return the host terminal to the main screen, with the park
// preceding ?1049l so an alt-screen death restores the saved main-screen
// cursor instead of gapping to the terminal bottom. Regression: box stop
// under an attached agent spliced "Error: session: …" into the agent's
// input box.
func TestPostAttachReset(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		err                    error
		tty, painted, embedded bool
		want                   bool
	}{
		{"holder loss in a TUI tab", session.ErrSessionClosed, true, true, true, true},
		{"holder loss standalone", session.ErrSessionClosed, true, true, false, true},
		{"agent nonzero exit", &session.ExitError{Status: 7}, true, true, false, true},
		{"detach", context.Canceled, true, true, false, true},
		{"clean exit prints nothing", nil, true, true, false, false},
		{"redirected stdout stays escape-free", session.ErrSessionClosed, false, true, false, false},
		{"pre-paint failure leaves the cursor alone", session.ErrSessionClosed, true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := postAttachReset(tc.err, tc.tty, tc.painted, tc.embedded)
			if (got != "") != tc.want {
				t.Fatalf("postAttachReset(%v, tty=%v, painted=%v, embedded=%v) = %q, want emit=%v",
					tc.err, tc.tty, tc.painted, tc.embedded, got, tc.want)
			}
			if !tc.want {
				return
			}
			if !strings.HasPrefix(got, termio.SessionEndResetInPlace) {
				t.Error("reset payload must come first so the park precedes the fresh-line scroll")
			}
			if !strings.HasSuffix(got, "\r\n\r\n") {
				t.Error("missing the blank-line separator before the next printed message")
			}
			if leavesAlt := strings.Contains(got, "\x1b[?1049l"); leavesAlt == tc.embedded {
				t.Errorf("leaves alt screen = %v, want %v — embedded resets stay on the agent's final screen",
					leavesAlt, !tc.embedded)
			}
		})
	}
	// The park-before-restore ordering is what the host variant exists for.
	park, leave := strings.Index(termio.SessionEndResetHost, "\x1b[999;1H"), strings.Index(termio.SessionEndResetHost, "\x1b[?1049l")
	if park == -1 || leave == -1 || park > leave {
		t.Errorf("host reset must park (index %d) before leaving the alt screen (index %d)", park, leave)
	}
}

func TestPaintedWriterTracksFirstByte(t *testing.T) {
	var sink strings.Builder
	p := &paintedWriter{w: &sink}
	if p.painted() {
		t.Fatal("painted before any write")
	}
	if _, err := p.Write(nil); err != nil {
		t.Fatalf("empty write: %v", err)
	}
	if p.painted() {
		t.Error("zero-byte write must not count as painting")
	}
	if _, err := p.Write([]byte("frame")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !p.painted() {
		t.Error("write did not mark the terminal painted")
	}
	if sink.String() != "frame" {
		t.Errorf("passthrough mangled: %q", sink.String())
	}
}

// The plain-shell info line names the box and how to stop it.
func TestPlainShellInfoNamesTheStop(t *testing.T) {
	got := plainShellInfo("work", "dev")
	if !strings.Contains(got, "box dev has no session process") || !strings.Contains(got, "yoloctl box stop dev --space work") {
		t.Fatal(got)
	}
}

// The summary's commands name the space: another one can have the same box.
func TestSessionSummaryNamesTheSpace(t *testing.T) {
	for state, want := range map[string]string{
		"running": "yoloctl box attach dev --space work)",
		"lost":    "yoloctl box recreate dev --space work)",
		"none":    "yoloctl box attach dev --space work)",
	} {
		if got := sessionSummaryLine(sessionStatus{State: state}, "work", "dev"); !strings.HasSuffix(got, want) {
			t.Errorf("%s: %s", state, got)
		}
	}
}
