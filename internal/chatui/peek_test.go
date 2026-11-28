package chatui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

type peekLog struct {
	started []PeekRequest
	stopped int
}

func peekModel(t *testing.T) (*Model, *peekLog) {
	t.Helper()
	m, _, _ := terminalModel(t)
	log := &peekLog{}
	m.opts.Peek = func(req PeekRequest) func() {
		log.started = append(log.started, req)
		return func() { log.stopped++ }
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	return m, log
}

// One peek runs, for the selected terminal row and its exact launch, only
// while the view shows it.
func TestPeekFollowsTheSelectedTerminalRow(t *testing.T) {
	m, log := peekModel(t)
	if len(log.started) != 0 {
		t.Fatal("no peek while the view is closed")
	}
	m.Update(tea.KeyPressMsg(tea.Key{})) // any update syncs
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if len(log.started) != 1 || log.started[0].Launch != launchA || log.started[0].Account != "msol5" {
		t.Fatalf("one peek for launch A: %+v", log.started)
	}
	key := log.started[0].Key
	m.Update(PeekFrameMsg{Key: key, Lines: []string{"Wrote the release draft.", "Allow writing the generated file?", "1. Allow once    2. Deny"}, Rows: 24, CursorRow: 2, CursorVisible: true})
	out := view(m)
	for _, want := range []string{"Read-only screen · current session", "Allow writing the generated file?", "Attach to this session"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	// A replacement launch: the old peek stops, its late frame is dropped,
	// and a new one starts for B.
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchB, StateWaitingPermission, now)}, At: now})
	if log.stopped != 1 || len(log.started) != 2 || log.started[1].Launch != launchB {
		t.Fatalf("replacement: started %+v stopped %d", log.started, log.stopped)
	}
	m.Update(PeekFrameMsg{Key: key, Lines: []string{"STALE"}})
	if strings.Contains(view(m), "STALE") {
		t.Fatal("a late frame of the stopped peek is dropped")
	}
	press(m, tea.KeyEscape, 0)
	if log.stopped != 2 || m.peekKey != "" {
		t.Fatalf("closing the view stops the peek: %d", log.stopped)
	}
}

func TestPeekShowsLoadingAndUnavailable(t *testing.T) {
	m, log := peekModel(t)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if !strings.Contains(view(m), "loading") {
		t.Fatalf("loading:\n%s", view(m))
	}
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "no screen within a minute"})
	if out := view(m); !strings.Contains(out, "Preview unavailable: no screen within a minute") || !strings.Contains(out, "Attach to this session") {
		t.Fatalf("unavailable keeps Attach:\n%s", out)
	}
}

func TestNoPreviewForAnUnprovenWait(t *testing.T) {
	m, log := peekModel(t)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	m.Update(AgentsMsg{Err: errors.New("inventory unavailable")})
	if log.stopped != 1 || m.peekKey != "" {
		t.Fatalf("a failed read stops the preview: stopped %d key %q", log.stopped, m.peekKey)
	}
}

// Screen text is cleaned as message text is: no image placeholder cell, CR,
// tab or C1 control reaches the host terminal; an empty screen says so.
func TestPeekLinesAreCleaned(t *testing.T) {
	m, log := peekModel(t)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	dirty := "a\U0010EEEEb\rc\td\u0085e"
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Lines: []string{dirty}, Rows: 24})
	out := m.View().Content
	for _, bad := range []string{"\U0010EEEE", "\r", "\t", "\u0085"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q reached the frame", bad)
		}
	}
	if !strings.Contains(view(m), "a bc de") {
		t.Fatalf("cleaned text:\n%s", view(m))
	}
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Rows: 24})
	if out := view(m); !strings.Contains(out, "Read-only screen · empty") || strings.Contains(out, "rows 1–0") {
		t.Fatalf("empty screen:\n%s", out)
	}
}

// A wait reopened later starts a new run: a late frame of the earlier run
// of the same launch is dropped.
func TestReopenedWaitIgnoresTheEarlierRun(t *testing.T) {
	m, log := peekModel(t)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	first := log.started[0].Key
	press(m, tea.KeyEscape, 0)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if len(log.started) != 2 || log.started[1].Key == first {
		t.Fatalf("a new run with its own key: %+v", log.started)
	}
	m.Update(PeekFrameMsg{Key: first, Err: "late error of the old run"})
	if strings.Contains(view(m), "late error") {
		t.Fatal("the earlier run's frame is dropped")
	}
}

// At 40×12 the preview fits: the label and the cursor's row stay visible.
func TestPeekFitsASmallPane(t *testing.T) {
	m, log := peekModel(t)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	lines := make([]string, 24)
	lines[23] = "Allow writing?"
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Lines: lines, Rows: 24, CursorRow: 23, CursorVisible: true})
	view(m)
	out := view(m)
	if !strings.Contains(out, "Allow writing?") || !strings.Contains(out, "Read-only screen") {
		t.Fatalf("40×12:\n%s", out)
	}
}

// A reason is shown as one clean line.
func TestPeekReasonIsOneCleanLine(t *testing.T) {
	m, log := peekModel(t)
	m.openOnYou()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "holder\trefused\r\nthe\U0010EEEEsession\u0085"})
	out := m.View().Content
	for _, bad := range []string{"\t", "\r", "\U0010EEEE", "\u0085"} {
		if strings.Contains(out, bad) {
			t.Fatalf("%q reached the frame", bad)
		}
	}
	if !strings.Contains(view(m), "Preview unavailable: holder refused the session") {
		t.Fatalf("reason:\n%s", view(m))
	}
}
