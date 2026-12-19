package chatui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

var launchA = LaunchIdentity{BoxID: "box-sol5", Generation: 3, Holder: "41@2026-11-28T10:00:00Z"}
var launchB = LaunchIdentity{BoxID: "box-sol5", Generation: 4, Holder: "77@2026-11-28T11:00:00Z"}

func terminalModel(t *testing.T) (*Model, *[]AttachTarget, *[]string) {
	t.Helper()
	m, _ := yourCallModel(t)
	m.opts.Identities = map[string]Identity{"msol5": {Name: "sol5", Nick: "sol5", Box: true, Agent: "codex"}}
	var attached []AttachTarget
	var resolved []string
	m.opts.Attach = func(t AttachTarget) tea.Cmd { attached = append(attached, t); return nil }
	m.opts.ResolveAttach = func(account string) tea.Cmd {
		resolved = append(resolved, account)
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Account: account, Box: "sol5", BoxID: "box-sol5", State: "running", RoomID: "r", MemberID: "mm", Running: launchA}}
		}
	}
	return m, &attached, &resolved
}

func reportIdentityFixture(l LaunchIdentity) ReportIdentity {
	return ReportIdentity{BoxID: l.BoxID, Box: l.Box, Holder: l.Holder}
}

func waiting(l LaunchIdentity, kind string, at time.Time) AgentRuntime {
	state := RuntimeState{Kind: kind, Source: "hook", At: at}
	return AgentRuntime{Launch: l, State: state, WaitState: state, ReportIdentity: reportIdentityFixture(l)}
}

func TestTerminalWaitIsListedForItsProvenLaunch(t *testing.T) {
	m, _, _ := terminalModel(t)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	rows, _ := m.yourCallRows()
	if len(rows) != 1 || rows[0].wait == nil || rows[0].wait.launch != launchA {
		t.Fatalf("one wait for launch A: %+v", rows)
	}
	m.openYourCall()
	if out := view(m); strings.Contains(out, "terminal") || !strings.Contains(out, "⏳ sol5") || !strings.Contains(out, "needs permission") || !strings.Contains(out, "Attach to this session") {
		t.Fatalf("terminal row:\n%s", out)
	}
	// A display-only wait, unproven launch, activity or a non-wait
	// state supplies no attach action.
	displayOnly := waiting(launchA, StateWaitingPermission, now)
	displayOnly.WaitState = RuntimeState{}
	for _, rt := range []AgentRuntime{displayOnly, waiting(LaunchIdentity{}, StateWaitingPermission, now), waiting(launchA, StateWorking, now),
		{Launch: launchA, State: RuntimeState{Kind: StateWaitingInput, Source: SourceActivity, At: now}}} {
		m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": rt}, At: now})
		if rows, _ := m.yourCallRows(); len(rows) != 0 {
			t.Fatalf("%+v listed", rt)
		}
	}
}

// A missed read keeps the same launch's values with their age; a missed
// read on a replacement drops them at once.
func TestMissedReadKeepsOnlyTheSameLaunch(t *testing.T) {
	m, _, _ := terminalModel(t)
	first := time.Now().Add(-time.Minute)
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, first)}, At: first})
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": {Launch: launchA, ReportIdentity: reportIdentityFixture(launchA), Unread: true}}, At: time.Now()})
	if rt := m.runtime["msol5"]; rt.State.Kind != StateWaitingPermission || !rt.at.Equal(first) {
		t.Fatalf("same launch kept with its age: %+v", rt)
	}
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": {Launch: launchB, ReportIdentity: reportIdentityFixture(launchB), Unread: true}}, At: time.Now()})
	if rt := m.runtime["msol5"]; rt.State.Kind != "" {
		t.Fatalf("replacement launch drops A's wait: %+v", rt)
	}
	if rows, _ := m.yourCallRows(); len(rows) != 0 {
		t.Fatal("no row for an unreported replacement")
	}
}

func TestTerminalAttachCarriesTheObservedSession(t *testing.T) {
	m, attached, resolved := terminalModel(t)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingInput, now)}, At: now})
	m.openYourCall()
	view(m)
	cmd := m.runYourCallSelected()
	for cmd != nil {
		msg := cmd()
		_, cmd = m.Update(msg)
	}
	if len(*resolved) != 1 || len(*attached) != 1 {
		t.Fatalf("one lookup, one attach: %v %v", *resolved, *attached)
	}
	if a := (*attached)[0]; a.Generation != launchA.Generation || a.Holder != launchA.Holder || a.BoxID != launchA.BoxID {
		t.Fatalf("attach carries launch A: %+v", a)
	}
	// The host now resolves another box, or a stopped one: refused.
	for _, target := range []AttachTarget{{Account: "msol5", Box: "sol5", BoxID: "box-other", State: "running"}, {Account: "msol5", Box: "sol5", BoxID: "box-sol5", State: "stopped"}} {
		*attached = nil
		m.opts.ResolveAttach = func(string) tea.Cmd { return func() tea.Msg { return AttachTargetMsg{Target: target} } }
		cmd := m.runYourCallSelected()
		for cmd != nil {
			_, cmd = m.Update(cmd())
		}
		if len(*attached) != 0 || !strings.Contains(m.notice, sessionChangedText) {
			t.Fatalf("%+v: attached %v notice %q", target, *attached, m.notice)
		}
	}
}

// The empty view never offers to discard: Esc closes it.
func TestEmptyViewHintSaysClose(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "b", "sol", "sol", question("human", "Build?"), t0)
	m.openYourCall()
	view(m)
	press(m, tea.KeyEnter, 0)
	m.Update(IncomingMsg{Message: Message{ID: "a", Channel: "#build", Account: "sol", Nick: "sol", ReplyTo: "b", Text: doneFor("b")}})
	if out := view(m); strings.Contains(out, "discard") || !strings.Contains(out, "No requests in loaded chat") {
		t.Fatalf("empty view hint:\n%s", out)
	}
	press(m, tea.KeyUp, 0) // a key clears the notice from the footer
	if out := view(m); strings.Contains(out, "discard") || !strings.Contains(out, "Esc close") {
		t.Fatalf("empty view footer:\n%s", out)
	}
}

// A failed read or a stale report keeps the wait visible, with no action.
func TestUnprovenWaitShowsStatusUnavailable(t *testing.T) {
	m, attached, _ := terminalModel(t)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	m.Update(AgentsMsg{Err: errors.New("inventory unavailable")})
	m.openYourCall()
	out := view(m)
	if !strings.Contains(out, "status unavailable") || strings.Contains(out, "Attach to this session") {
		t.Fatalf("failed read:\n%s", out)
	}
	if cmd := m.runYourCallSelected(); cmd != nil || len(*attached) != 0 {
		t.Fatal("no action while the launch is unproven")
	}
	m2, _, _ := terminalModel(t)
	old := time.Now().Add(-10 * time.Minute)
	m2.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, old)}, At: old})
	m2.openYourCall()
	if out := view(m2); !strings.Contains(out, "status unavailable") || strings.Contains(out, "Attach to this session") {
		t.Fatalf("stale report:\n%s", out)
	}
}

// A lookup for launch A that answers after B replaced it opens nothing.
func TestLateLookupForAReplacedLaunchOpensNothing(t *testing.T) {
	m, attached, _ := terminalModel(t)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingInput, now)}, At: now})
	m.openYourCall()
	view(m)
	lookup := m.runYourCallSelected() // the lookup for A, held
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": {Launch: launchB, ReportIdentity: reportIdentityFixture(launchB), Unread: true}}, At: time.Now()})
	for cmd := lookup; cmd != nil; {
		_, cmd = m.Update(cmd())
	}
	if len(*attached) != 0 || !strings.Contains(m.notice, sessionChangedText) {
		t.Fatalf("late answer: attached %v notice %q", *attached, m.notice)
	}
}

func TestHintsForARowWithoutAction(t *testing.T) {
	m, _, _ := terminalModel(t)
	old := time.Now().Add(-10 * time.Minute)
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, old)}, At: old})
	m.openYourCall()
	out := view(m)
	if strings.Contains(out, "Enter run") || !strings.Contains(out, "status unavailable") || !strings.Contains(out, "Esc close") {
		t.Fatalf("hints:\n%s", out)
	}
}

// The holder changed before the view's next runtime read: the host's lookup
// names the new session, so the old wait opens and focuses nothing.
func TestOldWaitAfterAHolderChangeOpensNothing(t *testing.T) {
	m, attached, _ := terminalModel(t)
	m.opts.ResolveAttach = func(account string) tea.Cmd {
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Account: account, Box: "sol5", BoxID: "box-sol5", State: "running", RoomID: "r", MemberID: "mm", Running: launchB}}
		}
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	m.openYourCall()
	m.yourCall.action = 0
	if cmd := press(m, tea.KeyEnter, 0); cmd != nil {
		m.Update(cmd())
	}
	if len(*attached) != 0 || !strings.Contains(view(m), sessionChangedText) {
		t.Fatalf("attached %v\n%s", *attached, view(m))
	}
}

// Only the exact-session action asks the lookup to prove the launch; an
// ordinary attach keeps the quick lookup.
func TestOnlyTheExactActionProvesTheLaunch(t *testing.T) {
	m, _, resolved := terminalModel(t)
	var proved []string
	m.opts.ResolveSession = func(account string) tea.Cmd {
		proved = append(proved, account)
		return func() tea.Msg {
			return AttachTargetMsg{Target: AttachTarget{Account: account, Box: "sol5", BoxID: "box-sol5", State: "running", RoomID: "r", MemberID: "mm", Running: launchA}}
		}
	}
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	m.openYourCall()
	m.yourCall.action = 0
	if cmd := press(m, tea.KeyEnter, 0); cmd != nil {
		m.Update(cmd())
	}
	if len(proved) != 1 || len(*resolved) != 0 {
		t.Fatalf("exact action: proved %v, quick %v", proved, *resolved)
	}
	m.closeYourCall()
	m.attaching = nil
	m.requestAttach("sol5", "msol5")
	if len(proved) != 1 || len(*resolved) != 1 {
		t.Fatalf("ordinary attach: proved %v, quick %v", proved, *resolved)
	}
}

// An exact action while an ordinary lookup of the same box is pending says
// "Still checking" and leaves that lookup as it was: the ordinary attach
// goes ahead, without exact-session guards (archyAstra2's case).
func TestExactActionDuringAPendingLookupChangesNothing(t *testing.T) {
	m, attached, _ := terminalModel(t)
	now := time.Now()
	m.Update(AgentsMsg{Runtime: map[string]AgentRuntime{"msol5": waiting(launchA, StateWaitingPermission, now)}, At: now})
	pending := m.requestAttach("sol5", "msol5")
	if pending == nil || m.attaching == nil {
		t.Fatal("no pending lookup")
	}
	m.openYourCall()
	m.yourCall.action = 0
	if cmd := press(m, tea.KeyEnter, 0); cmd != nil {
		t.Fatal("the exact action started a second lookup")
	}
	if m.attaching.expect != nil {
		t.Fatalf("the pending lookup now expects %+v", *m.attaching.expect)
	}
	m.Update(pending())
	if len(*attached) != 1 || (*attached)[0].Generation != 0 || (*attached)[0].Holder != "" {
		t.Fatalf("ordinary attach: %+v", *attached)
	}
}

// Waits reported at the same instant keep their order from one build of
// the list to the next: by account, whatever order the runtime map walks.
func TestEqualTimeWaitsKeepTheirOrder(t *testing.T) {
	m, _, _ := terminalModel(t)
	names := []string{"msol5", "msol6", "mopus2", "magy"}
	m.opts.Identities = map[string]Identity{}
	runtime := map[string]AgentRuntime{}
	now := time.Now()
	for i, a := range names {
		m.opts.Identities[a] = Identity{Name: a[1:], Nick: a[1:], Box: true, Agent: "codex"}
		runtime[a] = waiting(LaunchIdentity{BoxID: "box-" + a, Generation: uint64(i + 1), Holder: a + "@h"}, StateWaitingInput, now)
	}
	m.Update(AgentsMsg{Runtime: runtime, At: now})
	want := []string{"magy", "mopus2", "msol5", "msol6"}
	for range 200 {
		rows, _ := m.yourCallRows()
		var got []string
		for _, r := range rows {
			if r.wait != nil {
				got = append(got, r.wait.account)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("equal-time waits in order %v, want %v", got, want)
		}
	}
}
