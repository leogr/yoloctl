package chatui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

type peekLog struct {
	started   []PeekRequest
	stopped   int
	inputs    []PeekInput
	activated int
	refuse    bool // the session admits nothing
}

type fakePeek struct{ log *peekLog }

func (f fakePeek) Stop() { f.log.stopped++ }
func (f fakePeek) Send(in PeekInput) bool {
	if f.log.refuse {
		return false
	}
	f.log.inputs = append(f.log.inputs, in)
	return true
}
func (f fakePeek) Activate() { f.log.activated++ }

func peekModel(t *testing.T) (*Model, *peekLog) {
	t.Helper()
	m, _, _ := terminalModel(t)
	log := &peekLog{}
	m.opts.Peek = func(req PeekRequest) PeekHandle {
		log.started = append(log.started, req)
		return fakePeek{log}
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
	m.openYourCall()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if len(log.started) != 1 || log.started[0].Launch != launchA || log.started[0].Account != "msol5" {
		t.Fatalf("one peek for launch A: %+v", log.started)
	}
	key := log.started[0].Key
	m.Update(PeekFrameMsg{Key: key, Lines: []string{"Wrote the release draft.", "Allow writing the generated file?", "1. Allow once    2. Deny"}, Rows: 24, CursorRow: 2, CursorVisible: true})
	out := view(m)
	for _, want := range []string{"Read-only · sol5's screen", "Allow writing the generated file?", "Attach to this session"} {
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
	m.openYourCall()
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
	m.openYourCall()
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
	m.openYourCall()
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
	m.openYourCall()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	first := log.started[0].Key
	press(m, tea.KeyEscape, 0)
	m.openYourCall()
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
	m.openYourCall()
	openOrSelect(m)
	lines := make([]string, 24)
	lines[23] = "Allow writing?"
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Lines: lines, Rows: 24, CursorRow: 23, CursorVisible: true})
	view(m)
	out := view(m)
	if !strings.Contains(out, "Allow writing?") || !strings.Contains(out, "Read-only · sol5") || !strings.Contains(out, "–24/24") {
		t.Fatalf("40×12:\n%s", out)
	}
}

// A reason is shown as one clean line.
func TestPeekReasonIsOneCleanLine(t *testing.T) {
	m, log := peekModel(t)
	m.openYourCall()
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

func livePeekModel(t *testing.T) (*Model, *peekLog) {
	t.Helper()
	return livePeekModelAt(t, 120, 30)
}

// livePeekModelAt is livePeekModel in a pane of width×height: below the
// split the request is opened first, since the list alone reads no screen.
func livePeekModelAt(t *testing.T, width, height int) (*Model, *peekLog) {
	t.Helper()
	m, log := peekModel(t)
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.opts.TerminalPeek = "live"
	m.openYourCall()
	openOrSelect(m)
	m.Update(PeekFrameMsg{Key: lastPeekKey(t, log), Lines: []string{"Allow writing?", "> Allow once   Deny"}, Rows: 24, CursorRow: 1, CursorVisible: true})
	return m, log
}

// openOrSelect shows the selected request's detail: Enter opens it below
// the split; side by side any key syncs the selection.
func openOrSelect(m *Model) {
	if m.yourCallSplit() {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
		return
	}
	press(m, tea.KeyEnter, 0)
}

// lastPeekKey is the key of the newest peek started.
func lastPeekKey(t *testing.T, log *peekLog) string {
	t.Helper()
	if len(log.started) == 0 {
		t.Fatal("no peek started")
	}
	return log.started[len(log.started)-1].Key
}

// Act here gives the live screen the keyboard: the choosing Enter and its
// repeats are consumed, later keys go as key presses, pastes as one paste,
// Shift+arrows pan locally, Ctrl+] comes back.
func TestActHereSendsOnlyLaterKeys(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	if out := view(m); !strings.Contains(out, " Act here ") {
		t.Fatalf("live mode offers Act here:\n%s", out)
	}
	press(m, tea.KeyEnter, 0) // Act here
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	if !m.acting || len(log.inputs) != 0 {
		t.Fatalf("the choosing Enter and its repeats are consumed: acting %v inputs %v", m.acting, log.inputs)
	}
	press(m, tea.KeyEnter, 0) // a fresh press goes
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
	press(m, tea.KeyEscape, 0)
	press(m, 'c', tea.ModCtrl)
	press(m, tea.KeyRight, tea.ModShift) // local pan, never sent
	m.Update(tea.PasteMsg{Content: "a\tb"})
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'z', Text: "z"}))
	m.Update(tea.PasteEndMsg{})
	got := []string{}
	for _, in := range log.inputs {
		if in.Paste != "" {
			got = append(got, "paste:"+in.Paste)
		} else {
			got = append(got, "key:"+in.Key.String())
		}
	}
	if want := "key:enter|key:y|key:esc|key:ctrl+c|paste:a\tb|paste:x\tz"; strings.Join(got, "|") != want {
		t.Fatalf("inputs %q, want %q", strings.Join(got, "|"), want)
	}
	if log.inputs[1].Key.Text != "y" || m.peekPanX != 8 {
		t.Fatalf("a typed y is a key press with its text; Shift+→ panned: %+v pan %d", log.inputs[1].Key, m.peekPanX)
	}
	if !strings.Contains(view(m), "◉ LIVE · keys go to sol5") || m.yourCall == nil {
		t.Fatalf("live view:\n%s", view(m))
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: ']', Mod: tea.ModCtrl}))
	n := len(log.inputs)
	if m.acting {
		t.Fatal("Ctrl+] leaves the live screen")
	}
	press(m, tea.KeyRight, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	if len(log.inputs) != n {
		t.Fatalf("nothing reaches the session after Ctrl+]: %d→%d", n, len(log.inputs))
	}
}

// An input the host refuses ends Act here and holds: the screen stays, the
// reason shows, and no key acts until Ctrl+].
func TestRefusedInputHoldsTheView(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	screen := m.peek
	m.Update(PeekFrameMsg{Key: log.started[0].Key, InputErr: "input is not being taken; nothing more was sent"})
	if m.acting || m.peek != screen || !m.actHoldWarn || !strings.Contains(view(m), "Ctrl+] back · input refused") {
		t.Fatalf("refusal: acting %v screen kept %v hold %q\n%s", m.acting, m.peek == screen, m.actHold, view(m))
	}
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyRight, 0)
	press(m, tea.KeyEnter, 0)
	if m.acting || len(log.inputs) != 0 || m.actHold == "" {
		t.Fatal("held: no key acts")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: ']', Mod: tea.ModCtrl}))
	if m.actHold != "" {
		t.Fatal("Ctrl+] leaves the held state")
	}
}

// A box restart while acting: the old wait goes, the new one comes; keys
// typed meanwhile, Ctrl+C included, reach nothing and quit nothing.
func TestRestartWhileActingHolds(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, At: time.Now()}) // the old wait is gone
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchB, StateWaitingPermission, now)}, At: now})
	if m.acting || !m.actHoldWarn || !strings.Contains(m.actHold, "session replaced") {
		t.Fatalf("restart: acting %v hold %q", m.acting, m.actHold)
	}
	press(m, tea.KeyEnter, 0)
	press(m, tea.KeyEnter, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Text: "n"}))
	press(m, tea.KeyEnter, 0)
	var quit bool
	for range 2 {
		if cmd := press(m, 'c', tea.ModCtrl); cmd != nil {
			if _, ok := cmd().(tea.QuitMsg); ok {
				quit = true
			}
		}
	}
	if len(log.inputs) != 1 || quit || m.yourCall == nil {
		t.Fatalf("only the y before the restart went; nothing quit: %+v quit %v", log.inputs, quit)
	}
}

// The ordinary case: the prompt is answered and the wait ends on the same
// launch. The view says so plainly and holds; one Ctrl+] returns.
func TestAnsweredPromptHoldsPlainly(t *testing.T) {
	m, _ := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": {Launch: launchA, State: RuntimeState{Kind: StateWorking, Source: "hook", At: now}}}, At: now})
	if m.acting || m.actHoldWarn || !strings.Contains(m.actHold, "went on") {
		t.Fatalf("answered: hold %q warn %v", m.actHold, m.actHoldWarn)
	}
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 12})
	if !strings.Contains(view(m), "Ctrl+]") {
		t.Fatalf("the way back is visible at 24 columns:\n%s", view(m))
	}
}

// A wide screen at 40×12: the window follows the cursor's column, says
// which columns it shows, and Shift+arrows pan without input.
func TestLiveScreenPansToTheCursor(t *testing.T) {
	m, log := peekModel(t)
	m.opts.TerminalPeek = "live"
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.openYourCall()
	openOrSelect(m)
	row := strings.Repeat(" ", 60) + "Allow once" + strings.Repeat(" ", 10) + "\x1b[7mDeny\x1b[27m"
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Styled: true, Lines: []string{"", row}, Rows: 2, Cols: 100, CursorRow: 1, CursorCol: 80, CursorVisible: true})
	view(m)
	var shown strings.Builder
	for _, r := range m.peekView(m.width, m.yourCall.height-8, " ") {
		for _, x := range r.runs {
			shown.WriteString(x.Text)
		}
		shown.WriteString("\n")
	}
	if out := shown.String(); !strings.Contains(out, "Deny") || !strings.Contains(out, "cols 59–92/100") {
		t.Fatalf("cursor column in view:\n%s", out)
	}
	before := m.peekPanX
	press(m, tea.KeyLeft, tea.ModShift)
	if m.peekPanX >= before || len(log.inputs) != 0 {
		t.Fatalf("Shift+← pans locally: %d→%d inputs %v", before, m.peekPanX, log.inputs)
	}
}

// Inverse video stays visible: the selected cell swaps its colours.
func TestStyledRunsShowInverseVideo(t *testing.T) {
	theme := spaceview.NewTheme(true, nil, nil)
	runs := styledRuns("> \x1b[7mAllow once\x1b[27m   Deny \x1b]8;;x\x1b\\\x1b[1;38;5;196mX\x1b[0m", theme)
	var sel, plain, red *run
	for i := range runs {
		switch strings.TrimSpace(runs[i].Text) {
		case "Allow once":
			sel = &runs[i]
		case "Deny":
			plain = &runs[i]
		case "X":
			red = &runs[i]
		}
	}
	if sel == nil || plain == nil || red == nil {
		t.Fatalf("runs %+v", runs)
	}
	// The default background is the chat's own (none), the same on every
	// cell; inverse shows the text colour as the bar, legible on it.
	if plain.Style.BG != 0 || sel.Style.BG != plain.Style.FG || sel.Style.FG != theme.Surface {
		t.Fatalf("inverse swaps colours: %+v vs %+v", sel.Style, plain.Style)
	}
	if !red.Style.Bold || red.Style.FG != spaceview.PaletteColor(196) {
		t.Fatalf("SGR colours and bold: %+v", red.Style)
	}
	for _, r := range runs {
		if strings.ContainsAny(r.Text, "\x1b\x07") {
			t.Fatalf("an escape reached the text: %q", r.Text)
		}
	}
}

// Read-only mode, an unavailable screen, or a replaced launch offer no
// live input.
func TestNoActHereWithoutALiveScreen(t *testing.T) {
	m, log := livePeekModel(t)
	m.opts.TerminalPeek = "readonly"
	if strings.Contains(view(m), " Act here ") {
		t.Fatal("read-only mode offers no Act here")
	}
	m.opts.TerminalPeek = "live"
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "the session ended"})
	if strings.Contains(view(m), " Act here ") {
		t.Fatal("no Act here without a screen")
	}
	m2, log2 := livePeekModel(t)
	m2.yourCall.action = 0
	press(m2, tea.KeyEnter, 0) // acting
	now := time.Now()
	m2.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchB, StateWaitingPermission, now)}, At: now})
	press(m2, tea.KeyEnter, 0)
	if m2.acting || len(log2.inputs) != 0 {
		t.Fatalf("a replaced launch ends acting before any key: %v %v", m2.acting, log2.inputs)
	}
}

// A live screen that fails ends Act here: later keys reach nothing.
func TestFailedLiveScreenEndsActing(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "the session ended"})
	press(m, tea.KeyEnter, 0)
	if m.acting || len(log.inputs) != 0 {
		t.Fatalf("acting %v inputs %v", m.acting, log.inputs)
	}
}

// A key the session got gets its release there; the activating key's
// release stays here, and so does one whose session is gone.
func TestLiveReleasesFollowTheirPress(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here
	m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	press(m, tea.KeyRight, 0)
	m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyRight}))
	if len(log.inputs) != 2 || log.inputs[0].Release || !log.inputs[1].Release || log.inputs[1].Key.Code != tea.KeyRight || log.activated != 1 {
		t.Fatalf("inputs %+v activated %d", log.inputs, log.activated)
	}
	press(m, tea.KeyLeft, 0)
	m.Update(tea.KeyPressMsg(tea.Key{Code: ']', Mod: tea.ModCtrl})) // back before the release
	m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyLeft}))
	if len(log.inputs) != 4 || !log.inputs[3].Release {
		t.Fatalf("the release follows its press after Back: %+v", log.inputs)
	}
}

// The held Enter that chose Act here stays consumed across a pan.
func TestActivatingEnterStaysConsumedAcrossAPan(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here, held
	press(m, tea.KeyRight, tea.ModShift)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	if len(log.inputs) != 0 {
		t.Fatalf("the repeat reached the session: %+v", log.inputs)
	}
	m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyEnter}))
	press(m, tea.KeyEnter, 0)
	if len(log.inputs) != 1 {
		t.Fatalf("a fresh Enter after the release goes: %+v", log.inputs)
	}
}

// A press the session did not admit sends no release later.
func TestNoReleaseForANotAdmittedPress(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	log.refuse = true
	press(m, tea.KeyLeft, 0)
	log.refuse = false
	m.Update(tea.KeyReleaseMsg(tea.Key{Code: tea.KeyLeft}))
	if len(log.inputs) != 0 {
		t.Fatalf("release without its press: %+v", log.inputs)
	}
}

// The hold owns every key: with chat disconnected, Shift+Tab then Enter
// does not reconnect.
func TestHoldOwnsKeysOverReconnect(t *testing.T) {
	m, _ := livePeekModel(t)
	reconnects := 0
	m.opts.Reconnect = func() tea.Cmd { reconnects++; return nil }
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	m.endActing("session replaced", true)
	m.connected, m.connectionEnded = false, true
	press(m, tea.KeyTab, tea.ModShift)
	press(m, tea.KeyEnter, 0)
	if reconnects != 0 || m.actHold == "" {
		t.Fatalf("held keys reconnected: %d hold %q", reconnects, m.actHold)
	}
}

// A failed inventory read while acting: only "status unavailable", and no
// "Keys go to" left behind.
func TestFailedReadWhileActingSaysUnavailable(t *testing.T) {
	m, _ := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	m.Update(AgentsMsg{Err: errors.New("inventory unavailable")})
	out := view(m)
	if m.acting || !strings.Contains(m.actHold, "status unavailable") || strings.Contains(out, "went on") || strings.Contains(out, "Keys go to") {
		t.Fatalf("hold %q\n%s", m.actHold, out)
	}
}

// A click on another waiting row while acting is a leave, not a hold.
func TestClickElsewhereLeavesActHere(t *testing.T) {
	m, log := livePeekModel(t)
	m.opts.Identities["msol6"] = Identity{Name: "sol6", Nick: "sol6", Box: true, Agent: "codex"}
	now := time.Now()
	other := LaunchIdentity{BoxID: "box-sol6", Generation: 1, Holder: "9@2026-11-28T10:00:00Z"}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now), "msol6": waiting(other, StateWaitingInput, now.Add(time.Second))}, At: now})
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0) // Act here on sol5
	x, y := screenCell(t, m, "sol6")
	click(m, x, y)
	if m.acting || m.actHold != "" || len(log.inputs) != 0 {
		t.Fatalf("click elsewhere: acting %v hold %q inputs %v", m.acting, m.actHold, log.inputs)
	}
}

// A click on the live screen while acting keeps the keyboard on the
// session; ↓ Enter typed next still reaches it.
func TestClickOnTheLiveScreenKeepsActing(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	out := view(m)
	y := -1
	for i, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Allow once") {
			y = i
			break
		}
	}
	if y < 0 {
		t.Fatalf("no live screen line:\n%s", out)
	}
	click(m, 6, y)
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyEnter, 0)
	if !m.acting || len(log.inputs) != 2 {
		t.Fatalf("click on the screen: acting %v inputs %+v", m.acting, log.inputs)
	}
}

// Full session pressed while acting, a redraw, then the release on the
// same cell: it opens the exact attach.
func TestFullSessionClickSurvivesARedraw(t *testing.T) {
	m, _ := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	out := view(m)
	x, y := -1, -1
	for i, line := range strings.Split(out, "\n") {
		if c := strings.Index(line, "Full session"); c >= 0 {
			x, y = ansi.StringWidth(line[:c])+2, i
			break
		}
	}
	if y < 0 {
		t.Fatalf("no Full session button:\n%s", out)
	}
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	view(m) // a redraw between press and release
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.attaching == nil || m.attaching.expect == nil || *m.attaching.expect != launchA {
		t.Fatalf("Full session did not open the exact attach; acting %v\n%s", m.acting, view(m))
	}
}

// A box restart while acting, as seen live: the screen ends first, the new
// launch is listed after. The hold then says the session was replaced.
func TestScreenEndThenReplacementSaysReplaced(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "the session ended"})
	if m.actHold != "the live screen ended" {
		t.Fatalf("screen end: hold %q", m.actHold)
	}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{}, At: time.Now()})
	if m.actHold != "the live screen ended" {
		t.Fatalf("no launch listed yet: hold %q", m.actHold)
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchB, StateWaitingPermission, now)}, At: now})
	if m.actHold != "session replaced" || !m.actHoldWarn || !strings.Contains(view(m), "Ctrl+] back · session replaced") {
		t.Fatalf("replacement: hold %q warn %v\n%s", m.actHold, m.actHoldWarn, view(m))
	}
	press(m, tea.KeyEnter, 0)
	if len(log.inputs) != 0 {
		t.Fatalf("held keys reached a session: %+v", log.inputs)
	}
}

// A screen end on the same launch stays named as it was.
func TestScreenEndSameLaunchKeepsItsReason(t *testing.T) {
	m, log := livePeekModel(t)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Err: "the session ended"})
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	if m.actHold != "the live screen ended" {
		t.Fatalf("same launch: hold %q", m.actHold)
	}
}

// The screen is drawn in a rounded frame with one background: every framed
// row has the same width, no screen cell carries the old grey patch, and
// while keys go to the session the title shows the header's green LIVE.
func TestScreenIsFramedWithOneBackground(t *testing.T) {
	m, log := livePeekModel(t)
	m.Update(PeekFrameMsg{Key: log.started[0].Key, Styled: true, Lines: []string{"\x1b[1;33mAllow command?\x1b[0m", "", "\x1b[7m> 1. Yes \x1b[0m", "  2. No"}, Rows: 4, Cols: 40, CursorRow: 2, CursorVisible: true})
	check := func(acting bool) {
		t.Helper()
		rows := m.peekView(m.width, m.yourCall.height-8, " ")
		var widths []int
		for _, r := range rows {
			text := ""
			for _, x := range r.runs {
				text += x.Text
				if x.Style.BG == m.theme.Surface && !strings.Contains(x.Text, "> 1. Yes") {
					t.Fatalf("a grey patch behind %q", x.Text)
				}
			}
			if strings.Contains(text, "╭") || strings.Contains(text, "│") || strings.Contains(text, "╰") {
				widths = append(widths, m.widthMethod.StringWidth(text))
			}
		}
		if len(widths) < 3 || slices.Min(widths) != slices.Max(widths) {
			t.Fatalf("framed rows %v", widths)
		}
		top := rows[0].runs
		var live *run
		for i := range top {
			if top[i].Text == "◉ LIVE" {
				live = &top[i]
			}
		}
		if acting != (live != nil) || live != nil && (live.Style.FG != m.theme.OK || !live.Style.Bold) {
			t.Fatalf("acting %v: LIVE %+v", acting, live)
		}
	}
	check(false)
	m.yourCall.action = 0
	press(m, tea.KeyEnter, 0)
	check(true)
}
