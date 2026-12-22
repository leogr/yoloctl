package chatui

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// leogr's blink: a refresh that fails, or that cannot read one box's
// reports, must not blank that participant's model line. The last good
// values stay until they are older than runtimeFreshness.
func TestRefreshKeepsLastGoodValues(t *testing.T) {
	m := presenceModel(t)
	identity := ReportIdentity{BoxID: "opus", Holder: "holder"}
	good := map[string]AgentRuntime{"mopus": {ReportIdentity: identity, Model: RuntimeValue{Value: "claude-opus-5-5", Source: SourceStatusLine}, Effort: RuntimeValue{Value: "max", Source: SourceHook}}}
	summary := func() string { return m.runtimeSummary(m.identify("", "mopus"), time.Now()) }
	m.Update(AgentsMsg{At: time.Now(), Runtime: good})
	if summary() != "Opus 5.5 (max)" {
		t.Fatal("fixture: a good read shows the model", summary())
	}

	m.Update(AgentsMsg{Err: errors.New("deadline exceeded")})
	if got := summary(); got != "Opus 5.5 (max)" {
		t.Fatalf("a failed refresh blanked the line: %q", got)
	}

	// A read that reached the controller but missed this box's reports.
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {ReportIdentity: identity, Note: "the current reports could not be read", Unread: true}}})
	if got := summary(); got != "Opus 5.5 (max)" {
		t.Fatalf("a missed box read blanked the line: %q", got)
	}
	m.openCard("opus", "mopus")
	if card := view(m); !strings.Contains(card, "the last refresh could not read its reports") || strings.Contains(card, "stale:") {
		t.Fatalf("the card says the latest read missed its reports:\n%s", card)
	}
	m.overlay = nil

	// The next good read takes over.
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {Model: RuntimeValue{Value: "claude-fable-5-1", Source: SourceStatusLine}}}})
	if got := summary(); got != "Fable 5.1" {
		t.Fatalf("a newer good read replaces the kept values: %q", got)
	}

	// Kept values still age out: read over runtimeFreshness ago, then missed.
	m.Update(AgentsMsg{At: time.Now().Add(-runtimeFreshness - time.Minute), Runtime: good})
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {ReportIdentity: identity, Unread: true}}})
	if got := summary(); got != "" {
		t.Fatalf("old kept values are stale: %q", got)
	}

	// With nothing kept, a missed read shows nothing; a real change (not
	// a transient miss) replaces the values.
	m.Update(AgentsMsg{At: time.Now(), Runtime: good})
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {Note: "the agent session is not running"}}})
	if got := summary(); got != "" {
		t.Fatalf("a stopped session is not kept: %q", got)
	}
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {ReportIdentity: identity, Unread: true}}})
	if got := summary(); got != "" {
		t.Fatalf("a missed read with nothing kept shows nothing: %q", got)
	}
}

func TestReportRetentionDoesNotRetainLaunchProof(t *testing.T) {
	m, _, _ := terminalModel(t)
	at := time.Now().Add(-time.Minute)
	identity := ReportIdentity{BoxID: "box-sol5", Holder: "running-holder", Container: "actual-container"}
	good := waiting(launchA, StateWaitingInput, at)
	good.Model = RuntimeValue{Value: "gpt-6.2-sol", Source: SourceStatusLine}
	good.ReportIdentity = identity
	m.Update(AgentsMsg{At: at, Runtime: map[string]AgentRuntime{"msol5": good}})
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"msol5": {ReportIdentity: identity, Unread: true}}})
	rt := m.runtime["msol5"]
	if rt.Model.Value != good.Model.Value || rt.State.Kind != good.State.Kind || !rt.at.Equal(at) || rt.Launch != (LaunchIdentity{}) || rt.WaitState.Kind != "" {
		t.Fatalf("display/action retention: %+v", rt)
	}
	if rows, _ := m.yourCallRows(); len(rows) != 0 {
		t.Fatal("displayed wait became an action")
	}
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"msol5": {ReportIdentity: identity, Unread: true}}})
	if rt := m.runtime["msol5"]; rt.Model.Value != good.Model.Value || rt.WaitState.Kind != "" || !rt.at.Equal(at) {
		t.Fatalf("same holder without record proof: %+v", rt)
	}
	// Even when neither launch is recorded, a new holder drops the cached
	// report. An unread holder never proves that the previous one survived.
	replacement := identity
	replacement.Holder = "replacement"
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"msol5": {ReportIdentity: replacement, Unread: true}}})
	if rt := m.runtime["msol5"]; rt.Model.Value != "" || rt.State.Kind != "" {
		t.Fatalf("replacement retained old data: %+v", rt)
	}
	good.ReportIdentity = ReportIdentity{}
	good.Launch = LaunchIdentity{}
	good.WaitState = RuntimeState{}
	m.Update(AgentsMsg{At: at, Runtime: map[string]AgentRuntime{"msol5": good}})
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"msol5": {Unread: true}}})
	if rt := m.runtime["msol5"]; rt.Model.Value != "" {
		t.Fatalf("two unknown holders retained data: %+v", rt)
	}
}
