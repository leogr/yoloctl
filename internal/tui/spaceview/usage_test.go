package spaceview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func usageFixture() *spacetelemetry.Inventory {
	inv := diskPlanInventory()
	p := &inv.Accounts[1].Plans[0]
	p.Windows = []agentplan.Window{{Name: "5h", Used: 27, ResetsAt: fixtureStart.Add(4 * time.Hour)}}
	p.Credits = &agentplan.Credits{Balance: "0"}
	return inv
}

func usageModel(t *testing.T, width, height int, inv *spacetelemetry.Inventory) *Model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := diskPlanModel(t, width, height, inv)
	m.opts.UsageProfiles = agentprofile.UsagePresentations
	now := m.now
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: fixtureStart, Inventory: inv}))
	m.now = now
	return m
}

func usageScreen(m *Model) string {
	m.View()
	return m.last.c.plain()
}

func TestUsageChipKeyAndResize(t *testing.T) {
	m := usageModel(t, 56, 24, usageFixture())
	m.opts.Connect = func(context.Context, func(spacetelemetry.Frame)) error {
		t.Fatal("Usage started a telemetry stream")
		return nil
	}
	m.opts.Run = func(context.Context, ...string) ([]byte, error) {
		t.Fatal("Usage started a command")
		return nil, nil
	}
	focus := m.focus
	usageScreen(m)
	x, y := findTarget(t, m, target{tUsage, ""})
	if row := strings.Split(m.last.c.plain(), "\n")[y]; !strings.Contains(row, "@ 2 accounts · Usage") {
		t.Fatalf("Usage chip detached from summary: %q", row)
	}
	if cmd := click(m, x, y, tea.MouseLeft); cmd != nil || m.popup == nil || m.popup.command != nil {
		t.Fatal("Usage chip did not open a local popup")
	}
	const wideFields = "pro · 5h: 27% used (resets 18:00) · Credits: 0"
	narrow := m.last.c.plain()
	for _, want := range []string{"Usage · dev", "5h: 12% used", "Resets 20:10 (UTC)", "5h: 27% used (resets 18:00)", "Credits: 0"} {
		if !strings.Contains(narrow, want) {
			t.Fatalf("narrow screen lacks %q:\n%s", want, narrow)
		}
	}
	if strings.Contains(narrow, "5h: 27% used (resets 18:00) ·") {
		t.Fatalf("narrow usage fields share a row:\n%s", narrow)
	}
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 24})
	wide := usageScreen(m)
	for _, want := range []string{"Usage · dev", wideFields, "observed 14:00 by docs-bot"} {
		if !strings.Contains(wide, want) {
			t.Fatalf("wide screen lacks %q:\n%s", want, wide)
		}
	}
	if strings.Contains(wide, "Credits: 0 · observed") {
		t.Fatal("observation must have its own row")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if m.popup != nil || m.focus != focus {
		t.Fatal("closing Usage disturbed the canvas focus")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	if cmd != nil || m.popup == nil || !strings.Contains(usageScreen(m), "Usage · dev") {
		t.Fatal("u did not open Usage")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: '/', Text: "/"}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	if m.popup != nil || m.filter != "u" {
		t.Fatal("u did not remain literal filter input")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	if !strings.Contains(usageScreen(m), "compare account usage") {
		t.Fatal("Space view help omits the Usage shortcut")
	}
}

func TestUsageChipInCompactCanvas(t *testing.T) {
	for _, width := range []int{40, 47, 48, 49} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := usageModel(t, width, 240, usageFixture())
			usageChipPosition(t, m)
			// At 48 columns a scrollbar changes only the body width and
			// switches it to the compact layout.
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			x, y := usageChipPosition(t, m)
			if cmd := click(m, x+2, y, tea.MouseLeft); cmd != nil || m.popup == nil || m.popup.title != "Usage" {
				t.Fatal("clicking Usage did not open the local popup")
			}
		})
	}
}

func usageChipPosition(t *testing.T, m *Model) (int, int) {
	t.Helper()
	screen := usageScreen(m)
	if strings.Count(screen, "Usage") != 1 {
		t.Fatalf("expected one Usage label:\n%s", screen)
	}
	x, y := findTarget(t, m, target{tUsage, ""})
	for i := range len("Usage") {
		if got, ok := m.last.targetAt(x+i, y); !ok || got.kind != tUsage {
			t.Fatalf("Usage cell %d has target %+v", i, got)
		}
	}
	return x, y
}

func TestUsagePopupFitsTitleAndClose(t *testing.T) {
	for _, width := range []int{28, 29, 30, 31, 32, 40} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m := usageModel(t, width, 15, usageFixture())
			m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
			rows := strings.Split(usageScreen(m), "\n")
			for _, row := range rows {
				if strings.Contains(row, "Usage · dev") && strings.Contains(row, "✕") {
					x, y := findTarget(t, m, target{tPopupClose, ""})
					if cmd := click(m, x, y, tea.MouseLeft); cmd != nil || m.popup != nil {
						t.Fatal("the close control did not close Usage")
					}
					return
				}
			}
			t.Fatalf("popup lost the title or close control:\n%s", strings.Join(rows, "\n"))
		})
	}
}

func TestUsageKeepsHeaderWhileScrolling(t *testing.T) {
	inv := usageFixture()
	for _, name := range []string{"team-a", "team-b", "team-c", "team-d", "team-e"} {
		p := inv.Accounts[1].Plans[0]
		p.Account = name
		inv.Accounts = append(inv.Accounts, spacetelemetry.Account{Name: name, Agents: []string{"codex"}, Plans: []agentplan.Shared{p}})
	}
	for _, width := range []int{56, 112} {
		m := usageModel(t, width, 16, inv)
		m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
		if strings.Contains(usageScreen(m), "@team-e") {
			t.Fatal("the last account should start below the visible rows")
		}
		for range 14 {
			m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
			m.View()
		}
		if screen := m.last.c.plain(); !strings.Contains(screen, "Usage · dev") || !strings.Contains(screen, "@team-e") {
			t.Fatalf("width %d lost the title or final account after scrolling:\n%s", width, screen)
		}
	}
}

func TestUsageWrapsAccountAndObserverNames(t *testing.T) {
	inv := usageFixture()
	for i, suffix := range []string{"east", "west"} {
		name := "production-analytics-europe-central-shared-subscription-" + suffix
		inv.Accounts[i].Name = name
		inv.Accounts[i].Plans[0].Account = name
		inv.Accounts[i].Plans[0].ObservedBy = name
	}
	inv.DefaultAccount = inv.Accounts[0].Name
	m := usageModel(t, 44, 40, inv)
	m.opts.Space = "production-analytics-europe-central-shared-subscription-north"
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	screen := usageScreen(m)
	for _, suffix := range []string{"subscription-east", "subscription-west"} {
		if strings.Count(screen, suffix) != 2 {
			t.Errorf("missing account or observer suffix %q:\n%s", suffix, screen)
		}
	}
	if !strings.Contains(screen, "★ default") {
		t.Fatalf("default account marker was lost:\n%s", screen)
	}
	for _, row := range strings.Split(screen, "\n") {
		if strings.Contains(row, "Usage · production-") && strings.Contains(row, "✕") {
			return
		}
	}
	t.Fatalf("long space name hid the close button:\n%s", screen)
}

func TestUsageMissingReadingsAndInventoryErrors(t *testing.T) {
	inv := usageFixture()
	reporters := []string{"agy", "claude", "codex", "gemini"}
	inv.Accounts[0] = spacetelemetry.Account{Name: "first-report", Agents: reporters}
	inv.Accounts = append(inv.Accounts, spacetelemetry.Account{Name: "api-key", Agents: reporters})
	m := usageModel(t, 112, 42, inv)
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	missing := []string{"5h and weekly limits require an eligible Claude subscription.",
		"Codex doesn’t report rolling limits with an OpenAI API key.",
		"Subscription quota is unavailable with a Gemini API key.", "not reported by this agent"}
	screen := usageScreen(m)
	for _, want := range missing {
		if strings.Count(screen, want) != 2 {
			t.Fatalf("equivalent evidence gave different or missing wording for %q:\n%s", want, screen)
		}
	}
	for _, tc := range []struct {
		name      string
		change    func(*spacetelemetry.Inventory)
		peerReady bool
	}{
		{"account list incomplete", func(inv *spacetelemetry.Inventory) { inv.AccountsError = "account list incomplete" }, false},
		{"boxes unavailable", func(inv *spacetelemetry.Inventory) { inv.BoxesError = "boxes unavailable" }, false},
		{"holders unavailable", func(inv *spacetelemetry.Inventory) {
			inv.Accounts[0].PlansError = "holders unavailable"
			inv.Accounts[2].PlansError = "holders unavailable"
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := *inv
			next.Accounts = slices.Clone(inv.Accounts)
			tc.change(&next)
			m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: fixtureStart, Inventory: &next}))
			got := usageScreen(m)
			if !strings.Contains(got, "Usage unavailable: "+tc.name) || !strings.Contains(got, "@first-report") ||
				strings.Contains(got, "Credits: 0") != tc.peerReady {
				t.Fatalf("error scope mishandled:\n%s", got)
			}
			for _, message := range missing {
				if strings.Contains(got, message) {
					t.Fatalf("inventory error was rendered as missing data:\n%s", got)
				}
			}
		})
	}
}

func TestUsageWaitsForInventoryAfterReconnect(t *testing.T) {
	m := usageModel(t, 112, 24, usageFixture())
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	if !strings.Contains(usageScreen(m), "Credits: 0") {
		t.Fatal("expected an account reading before reconnect")
	}
	m.Update(lostMsg{err: errors.New("stream ended")})
	if got := usageScreen(m); !strings.Contains(got, "Usage unavailable: stream ended") || strings.Contains(got, "Credits: 0") {
		t.Fatalf("lost connection retained usage as current:\n%s", got)
	}
	m.Update(connectingMsg{})
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindSample, At: fixtureStart, Sample: fixtureSample(40)}))
	if got := usageScreen(m); !strings.Contains(got, "waiting for account inventory") || strings.Contains(got, "Credits: 0") {
		t.Fatalf("a sample restored stale usage:\n%s", got)
	}
	next := usageFixture()
	next.Accounts[1].Plans[0].Credits.Balance = "12.5"
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: fixtureStart, Inventory: next}))
	got := usageScreen(m)
	if !strings.Contains(got, "Credits: 12.5") || strings.Contains(got, "Usage unavailable") || strings.Contains(got, "Credits: 0") {
		t.Fatalf("fresh inventory did not replace old usage:\n%s", got)
	}
}

func TestUsageProviderFormatting(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 11, 30, 14, 8, 0, 0, time.FixedZone("PST", -8*60*60))
	unlimited := true
	for _, tc := range []struct {
		agent   string
		reading agentplan.Reading
		want    []string
	}{
		{"claude", agentplan.Reading{Windows: []agentplan.Window{
			{Name: "5h", Used: 112, ResetsAt: now.Add(-time.Hour).UTC()},
			{Name: "week", Used: 50, ResetsAt: now.Add(48 * time.Hour).UTC()},
		}}, []string{"5h: 112% used", "Reset 13:08 (PST) passed",
			"Weekly: 50% used", "Resets Dec 2, 14:08 (PST)"}},
		{"codex", agentplan.Reading{Windows: []agentplan.Window{
			{Name: "1 day", Used: 107}, {Name: "week", Used: 25, ResetsAt: now.Add(72 * time.Hour).UTC()},
		}, Credits: &agentplan.Credits{Unlimited: &unlimited}},
			[]string{"1 day: 107% used", "Weekly: 25% used (resets 14:08 on Dec 3)", "Credits: Unlimited"}},
		{"codex", agentplan.Reading{Windows: []agentplan.Window{{Name: "5h", Used: 20}}},
			[]string{"5h: 20% used"}},
		{"codex", agentplan.Reading{Name: "plus", Windows: []agentplan.Window{{Name: "5h", Used: 100}},
			Credits: &agentplan.Credits{Balance: "12.5"}, ResetCredits: 2, UsageAllowed: new(bool)},
			[]string{"Included usage blocked", "plus", "5h: 100% used", "Credits: 12.5", "Reset credits: 2"}},
		{"agy", agentplan.Reading{Name: "Pro", Windows: []agentplan.Window{
			{Name: "5h", Used: 27, ResetsAt: now.Add(222 * time.Minute).UTC()},
			{Name: "week", Used: 100},
		}}, []string{"Models & Quota", "PLAN: Pro", "5h: 27% used", "Refreshes in 3h 42m", "Weekly: 100% used"}},
		{"agy", agentplan.Reading{Name: "Pro"}, []string{"Models & Quota", "PLAN: Pro", "quota data not available yet"}},
	} {
		profile, err := agentprofile.Lookup(tc.agent)
		if err != nil {
			t.Fatal(err)
		}
		got := usageParts(profile.Usage, agentplan.Shared{Agent: tc.agent, Reading: tc.reading}, now)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s parts = %q, want %q", tc.agent, got, tc.want)
		}
	}
}

func TestUsagePreservesDatedLayoutAndDatesClockOnlyResets(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("PST", -8*60*60))
	style := &agentprofile.UsagePresentation{Reset: &agentprofile.UsageReset{
		Clock: "15:04", Dated: "Jan 2, 15:04:05 MST", Upcoming: "Refreshes", Inline: true,
	}}
	reading := agentplan.Shared{Agent: "local-agent", Reading: agentplan.Reading{Windows: []agentplan.Window{
		{Name: "5h", Used: 27, ResetsAt: now.Add(time.Hour + 4*time.Second)},
		{Name: "week", Used: 50, ResetsAt: now.AddDate(0, 0, 1).Add(42 * time.Second)},
	}}}
	want := []string{"5h: 27% used (Refreshes 11:00)", "Weekly: 50% used (Refreshes Dec 4, 10:00:42 PST)"}
	if got := usageParts(style, reading, now); !slices.Equal(got, want) {
		t.Errorf("parts = %q, want %q", got, want)
	}
	style.Reset.Dated = ""
	want[1] = "Weekly: 50% used (Refreshes 2026-12-04 10:00)"
	if got := usageParts(style, reading, now); !slices.Equal(got, want) {
		t.Errorf("clock-only parts = %q, want %q", got, want)
	}
}

func TestUsageReadsCustomProfileOncePerPopup(t *testing.T) {
	const name = "local-agent"
	inv := usageFixture()
	inv.Accounts[0].Agents = []string{name}
	inv.Accounts[0].Plans = nil
	reading := &inv.Accounts[1].Plans[0]
	reading.Agent = name
	inv.Accounts[1].Agents = []string{name}
	m := usageModel(t, 112, 30, inv)
	path, err := layout.AgentPath(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	profile := `name: local-agent
image: base:latest
command: local-agent
usage:
  missing_status: Waiting for an observation
  eligibility: Applies to managed subscriptions
  percent_label: consumed
  remaining: true
  window_labels:
    5h: Trial window
`
	if err := os.WriteFile(path, []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	loads := 0
	m.opts.UsageProfiles = func() map[string]*agentprofile.UsagePresentation {
		loads++
		return agentprofile.UsagePresentations()
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	for _, width := range []int{112, 64, 112} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		for _, text := range []string{"Trial window: 27% used", "resets 18:00", "credits 0", "Waiting for an observation", "Applies to managed subscriptions"} {
			if got := usageScreen(m); !strings.Contains(got, text) {
				t.Fatalf("profile wording %q missing at width %d:\n%s", text, width, got)
			}
		}
	}
	if loads != 1 {
		t.Fatalf("Usage loaded the catalog %d times", loads)
	}

	// Keep the missing-reading text, and remove every override to the reading.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	profile, _, _ = strings.Cut(profile, "  percent_label:")
	if err := os.WriteFile(path, []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	got := usageScreen(m)
	for _, want := range []string{"Waiting for an observation", "pro · 5h: 27% used (resets 18:00) · credits 0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("partial profile lost %q:\n%s", want, got)
		}
	}
	if loads != 2 {
		t.Fatalf("reopening Usage loaded the catalog %d times, want 2", loads)
	}
}

// Codex's reset credits and ordinary included usage not allowed show in each
// view that shows a plan's credits: the Usage panel in the profile's wording,
// the disk popup's account comparison and the account popup through the
// shared renderer, narrow and wide.
func TestResetCreditsAndUsageBlockedInEveryPlanView(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	withValues := func() *spacetelemetry.Inventory {
		inv := usageFixture()
		p := &inv.Accounts[1].Plans[0]
		p.ResetCredits, p.UsageAllowed = 2, new(bool)
		return inv
	}
	for _, width := range []int{44, 100} {
		m := usageModel(t, width, 60, withValues())
		m.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
		screen := usageScreen(m)
		for _, want := range []string{"Included usage blocked", "Reset credits: 2"} {
			if !strings.Contains(screen, want) {
				t.Errorf("Usage panel, %d columns, lacks %q:\n%s", width, want, screen)
			}
		}
	}
	for _, width := range []int{56, 120} {
		m := diskPlanModel(t, width, 60, withValues())
		m.openDisk()
		m.View()
		screen := m.last.c.plain()
		for _, want := range []string{"included usage blocked", "2 reset credits"} {
			if !strings.Contains(screen, want) {
				t.Errorf("disk popup, %d columns, lacks %q:\n%s", width, want, screen)
			}
		}
	}
	raw := `{"space":"dev","state_available":true,"name":"work","secrets":[],"state_leaves":[{"agent":"codex","state_path":"/s/codex"}],
"plans":[{"agent":"codex","account":"work","name":"plus","windows":[{"name":"5h","used":100}],"reset_credits":2,"usage_allowed":false,"at":"2026-10-16T13:48:00Z","read_at":"2026-10-16T13:49:00Z","observed_by":"docs-bot"}]}`
	for _, width := range []int{60, 160} {
		m := fixtureModelOf(t, width, 50, planFixture(), fixtureSample)
		m.opts.Run = func(context.Context, ...string) ([]byte, error) { return []byte(raw), nil }
		m.openAccount("work")
		m.Update(m.popup.cmd())
		m.View()
		screen := m.last.c.plain()
		for _, want := range []string{"included usage blocked", "2 reset credits"} {
			if !strings.Contains(screen, want) {
				t.Errorf("account popup, %d columns, lacks %q:\n%s", width, want, screen)
			}
		}
	}
}
