package chatui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/agentfailure"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func stateRow(m *Model, account string) string {
	m.openCard(account[1:], account)
	defer func() { m.overlay = nil }()
	for _, line := range strings.Split(ansi.Strip(strings.Join(m.cardRows(100, nil), "\n")), "\n") {
		if strings.Contains(line, "State ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func stateTagOf(m *Model, account string) string {
	tag, _ := m.stateTag(m.identify(account[1:], account), m.now())
	return tag
}

// A reported state has a State row on the card with the report that
// carried it. Only a wait is tagged beside the name, and an old read
// shows neither the State row nor a tag.
func TestReportedStateRowAndTag(t *testing.T) {
	m := presenceModel(t)
	at := time.Date(2026, 10, 28, 14, 2, 0, 0, time.Local)
	m.opts.Now = func() time.Time { return at.Add(time.Minute) }
	report := func(kind string) {
		m.Update(AgentsMsg{At: m.now(), Runtime: map[string]AgentRuntime{
			"mopus": {Model: RuntimeValue{Value: "claude-opus-5-5", Source: SourceStatusLine}, State: RuntimeState{Kind: kind, Source: SourceHook, At: at}},
		}})
	}
	for _, c := range []struct {
		kind, row, tag string
	}{
		{StateWaitingPermission, "State         waiting for permission since 14:02 (reported by an agent hook", "⏳ needs permission"},
		{StateWaitingInput, "State         waiting for input since 14:02 (reported by an agent hook", "⏳ needs input"},
		{StateWaitingDialog, "State         waiting for a dialog since 14:02 (reported by an agent hook", "⏳ dialog"},
		{StateFailed, "State         The agent's last turn ended with an error it didn't explain · reported at 14:02", ""},
		{StateWorking, "State         working (reported by an agent hook", ""},
		{StateIdle, "State         idle (reported by an agent hook", ""},
	} {
		report(c.kind)
		if got := stateRow(m, "mopus"); (c.row == "" && got != "") || !strings.HasPrefix(got, c.row) {
			t.Errorf("%s row: %q, want %q…", c.kind, got, c.row)
		}
		if got := stateTagOf(m, "mopus"); got != c.tag {
			t.Errorf("%s tag: %q, want %q", c.kind, got, c.tag)
		}
		panel := view(m)
		splitTag := strings.Contains(panel, "⏳") && strings.Contains(panel, strings.TrimPrefix(c.tag, "⏳ "))
		if c.tag != "" && !strings.Contains(panel, c.tag) && !splitTag {
			t.Errorf("%s: panel lacks %q:\n%s", c.kind, c.tag, panel)
		}
		for _, words := range []string{"working", "idle"} {
			if strings.Contains(panel, words) {
				t.Errorf("%s: panel names %q:\n%s", c.kind, words, panel)
			}
		}
	}
	report(StateWaitingPermission)
	m.Update(AgentsMsg{Err: errors.New("controller busy")})
	if row, tag := stateRow(m, "mopus"), stateTagOf(m, "mopus"); row == "" || tag == "" {
		t.Fatalf("a failed read blanked the last good state: %q %q", row, tag)
	}
	m.Update(AgentsMsg{At: m.now().Add(-3 * time.Minute), Runtime: map[string]AgentRuntime{
		"mopus": {State: RuntimeState{Kind: StateWaitingPermission, Source: SourceHook, At: at}},
	}})
	if row, tag := stateRow(m, "mopus"), stateTagOf(m, "mopus"); row != "" || tag != "" {
		t.Fatalf("an old read kept the state: %q %q", row, tag)
	}
	// A box without an agent has no state, whatever it reports.
	m.Update(AgentsMsg{At: m.now(), Runtime: map[string]AgentRuntime{
		"msol": {State: RuntimeState{Kind: StateFailed, Source: SourceHook}},
	}})
	if row, tag := stateRow(m, "msol"), stateTagOf(m, "msol"); row != "" || tag != "" {
		t.Fatalf("an agentless box shows a state: %q %q", row, tag)
	}
}

// Without a reported state the card falls back to the box's activity:
// active is working, idle is idle, unknown is no row, and the fallback is
// never a wait, so it is never tagged.
func TestStateFallsBackToActivity(t *testing.T) {
	m := presenceModel(t)
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{
		"mopus": {Model: RuntimeValue{Value: "claude-opus-5-5", Source: SourceStatusLine}},
	}})
	if row := stateRow(m, "mopus"); row != "" {
		t.Fatalf("unknown activity is a state: %q", row)
	}
	m.Update(inventoryFrame(presenceInventory()))
	output := func(n uint64) {
		m.Update(sampleFrame(map[string]spacetelemetry.BoxSample{"opus": {PTY: &spacetelemetry.PTYCounters{Session: "s", OutputBytes: n}}}))
	}
	output(0)
	output(5)
	const from = "(from the box's activity; the agent reported no state)"
	if row := stateRow(m, "mopus"); row != "State         working "+from {
		t.Fatalf("active box: %q", row)
	}
	for range spacetelemetry.ActivityHold + 2 {
		output(5)
	}
	if a := m.boxActivity("mopus"); a != spacetelemetry.ActivityIdle {
		t.Fatalf("activity = %v, want idle", a)
	}
	if row := stateRow(m, "mopus"); row != "State         idle "+from {
		t.Fatalf("idle box: %q", row)
	}
	if tag := stateTagOf(m, "mopus"); tag != "" {
		t.Fatalf("the fallback was tagged: %q", tag)
	}
	// A reported state wins over activity.
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{
		"mopus": {State: RuntimeState{Kind: StateWaitingInput, Source: SourceStatusLine}},
	}})
	if tag := stateTagOf(m, "mopus"); tag != "⏳ needs input" {
		t.Fatalf("report over activity: %q", tag)
	}
	m.Update(AgentsMsg{At: time.Now(), Runtime: map[string]AgentRuntime{"mopus": {}}})
	m.Update(TelemetryLostMsg{})
	if row := stateRow(m, "mopus"); row != "" {
		t.Fatalf("activity outlived the stream: %q", row)
	}
}

func TestParticipantsRendersUnclassifiedFailure(t *testing.T) {
	const detail = "The agent's last turn ended with an error it didn't explain · reported at 14:02"
	at := time.Date(2026, 12, 1, 14, 2, 0, 0, time.Local)
	for _, tc := range []struct {
		name, agent string
		category    agentfailure.Category
	}{
		{"no code", "pi", ""},
		{"unmapped category", "claude", "future_failure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := presenceModel(t)
			m.opts.Now = func() time.Time { return at.Add(time.Minute) }
			m.opts.Identities["mopus"] = Identity{Name: "opus", Box: true, Agent: tc.agent}
			m.Update(AgentsMsg{At: m.now(), Runtime: map[string]AgentRuntime{
				"mopus": {Model: RuntimeValue{Value: "example-model", Source: SourceStatusLine}, State: RuntimeState{
					Kind: StateFailed, Source: SourceHook, At: at, Category: tc.category,
				}},
			}})
			for _, width := range []int{20, 40, 80, 120} {
				m.Update(tea.WindowSizeMsg{Width: width, Height: 25})
				m.rosterOpen, m.rosterOverlay = true, true
				frame := view(m)
				rows := strings.Split(frame, "\n")
				found := false
				for i := 1; i < len(rows); i++ {
					if strings.Contains(rows[i], "stopped") && strings.Contains(rows[i-1], "opus") {
						found = true
						break
					}
				}
				if !found || strings.Contains(frame, "API error") || tc.category != "" && strings.Contains(frame, string(tc.category)) {
					t.Fatalf("unclassified failure at width %d:\n%s", width, frame)
				}
				m.openCard("opus", "mopus")
				card := strings.Join(strings.Fields(ansi.Strip(strings.Join(m.cardRows(width, nil), "\n"))), " ")
				m.overlay = nil
				if !strings.Contains(card, "State "+detail+" (reported by an agent hook)") {
					t.Fatalf("Details at width %d = %q", width, card)
				}
			}
			_, role := m.memberCard(Member{Nick: "opus", Account: "mopus"}, 40, 0)
			if len(role) != 1 || strings.TrimSpace(role[0].Text) != "stopped" || role[0].Style.FG != m.theme.Bad || !role[0].Style.Bold {
				t.Fatalf("stopped did not use the error tone: %+v", role)
			}
		})
	}
}

func TestParticipantsRendersClassifiedFailureAtSidebarWidths(t *testing.T) {
	m := presenceModel(t)
	at := time.Date(2026, 11, 30, 14, 2, 0, 0, time.Local)
	m.opts.Now = func() time.Time { return at.Add(time.Minute) }
	for _, tc := range []struct {
		category      agentfailure.Category
		short, detail string
	}{
		{"rate_limit", "rate limit", "Provider rate limit reached"},
		{"authentication", "sign-in failed", "Provider authentication failed"},
		{"access", "no access", "Provider denied account access"},
		{"cloud_credentials", "cred load err", "Cloud credentials unavailable"},
		{"server_error", "server error", "Provider server error"},
	} {
		m.Update(AgentsMsg{At: m.now(), Runtime: map[string]AgentRuntime{
			"mopus": {Model: RuntimeValue{Value: "claude-opus-5-5", Source: SourceStatusLine}, State: RuntimeState{
				Kind: StateFailed, Source: SourceHook, At: at, Category: tc.category,
			}},
		}})
		for _, width := range []int{20, 40, 80, 120} {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 25})
			m.rosterOpen, m.rosterOverlay = true, true
			frame := view(m)
			lines := strings.Split(frame, "\n")
			row := -1
			for i, line := range lines {
				if strings.Contains(line, tc.short) {
					row = i
					break
				}
			}
			fits := width != 20 || len(tc.short) <= roleCells(20)
			if !fits && row != -1 {
				t.Fatalf("failure label %q should be left to Details at width %d:\n%s", tc.short, width, frame)
			}
			if fits && (row <= 0 || !strings.Contains(lines[row-1], "opus") || !strings.Contains(lines[row-1], "●")) {
				t.Fatalf("failure %q is not on the row below the participant at width %d:\n%s", tc.short, width, frame)
			}
			if got := stateRow(m, "mopus"); !strings.Contains(got, tc.detail+" · reported at 14:02") {
				t.Fatalf("Details at width %d = %q", width, got)
			}
		}
	}
}

func TestParticipantsRendersOpenCodeRateLimit(t *testing.T) {
	m := presenceModel(t)
	m.opts.Identities["mopus"] = Identity{Name: "opus", Box: true, Agent: "opencode"}
	m.Update(AgentsMsg{At: m.now(), Runtime: map[string]AgentRuntime{
		"mopus": {
			Model: RuntimeValue{Value: "provider/model", Source: "opencode_execution"},
			State: RuntimeState{Kind: StateFailed, Source: "opencode", Category: "rate_limit"},
		},
	}})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 25})
	m.rosterOpen, m.rosterOverlay = true, true
	if frame := view(m); !strings.Contains(frame, "rate limit") {
		t.Fatalf("roster did not show the OpenCode label:\n%s", frame)
	}
	m.openCard("opus", "mopus")
	card := strings.Join(strings.Fields(ansi.Strip(strings.Join(m.cardRows(80, nil), "\n"))), " ")
	if !strings.Contains(card, "Provider rate limit reached") {
		t.Fatalf("Details did not show the OpenCode explanation: %q", card)
	}
}
