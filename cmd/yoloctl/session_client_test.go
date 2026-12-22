package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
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
		"lost":    "lost — its holder died; the conversation stays (recover: yoloctl box restart dev --space work)",
		"none":    "yoloctl box attach dev --space work)",
	} {
		if got := sessionSummaryLine(sessionStatus{State: state}, "work", "dev", nil); !strings.HasSuffix(got, want) {
			t.Errorf("%s: %s", state, got)
		}
	}
}

// box show sends a lost session to a restart, which keeps the container's
// files, but to a recreate exactly where box restart refuses the box.
func TestBoxShowLostSessionNamesTheRemedyThatWorks(t *testing.T) {
	const restart = "lost — its holder died; the conversation stays (recover: yoloctl box restart dev --space work)"
	const recreate = "lost — its holder died; the conversation stays (recover: yoloctl box recreate dev --space work)"
	const general = "lost — holder died, session unrecoverable (recover: yoloctl box recreate dev --space work)"
	damaged := []boxstate.Reason{{Code: boxstate.ReasonProgramSetDamaged, Message: "The damage sentence."}}
	for _, tc := range []struct {
		name string
		box  boxstate.Box
		want string
	}{
		{"in sync", boxstate.Box{Drift: boxstate.DriftInSync, DiffPlan: &agentbox.DiffPlan{}}, restart},
		{"restart drift", boxstate.Box{Drift: boxstate.DriftNeedsRestart, DiffPlan: &agentbox.DiffPlan{NeedsRestart: true}}, restart},
		{"a setting only a new container applies", boxstate.Box{Drift: boxstate.DriftNeedsRecreate, DiffPlan: &agentbox.DiffPlan{NeedsRecreate: true, RecreateReason: "image changed"}}, recreate},
		{"changed account secrets, which a restart allows", boxstate.Box{Drift: boxstate.DriftNeedsRecreate, DiffPlan: &agentbox.DiffPlan{NeedsRecreate: true, RecreateReason: "account secret mappings changed; explicit box recreate required"}}, restart},
		{"before the session launcher", boxstate.Box{Drift: boxstate.DriftInSync, DiffPlan: &agentbox.DiffPlan{}, Reasons: []boxstate.Reason{{Code: boxstate.ReasonLauncherRecreate}}}, restart},
		{"old runtime", boxstate.Box{LegacyRuntime: true}, recreate},
		{"damaged box programs, which a restart doesn't need", boxstate.Box{DiffPlan: &agentbox.DiffPlan{}, Reasons: damaged}, restart},
		{"new container on damaged box programs", boxstate.Box{DiffPlan: &agentbox.DiffPlan{NeedsRecreate: true, RecreateReason: "image changed"}, Reasons: damaged}, general},
		{"no settings", boxstate.Box{Declaration: boxstate.DeclarationMissing, Runtime: boxstate.RuntimeOrphaned}, general},
	} {
		var out bytes.Buffer
		if err := writeAgentboxShow(&out, &container.Details{Name: "dev"}, "work", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "lost"}, &tc.box); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "Session:  "+tc.want+"\n") {
			t.Errorf("%s: box show does not say %q:\n%s", tc.name, tc.want, out.String())
		}
	}
}
