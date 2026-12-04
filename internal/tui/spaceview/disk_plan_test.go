package spaceview

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func diskPlanInventory() *spacetelemetry.Inventory {
	inv := fixtureInventory()
	inv.Accounts = []spacetelemetry.Account{
		{Name: "personal", Agents: []string{"claude"}, Plans: []agentplan.Shared{{
			Agent: "claude", Account: "personal", ObservedBy: "conductor", Reading: agentplan.Reading{
				At:      fixtureStart.Add(2*time.Hour + 5*time.Minute),
				Windows: []agentplan.Window{{Name: "5h", Used: 12, ResetsAt: fixtureStart.Add(6*time.Hour + 10*time.Minute)}},
			},
		}}},
		{Name: "work", Agents: []string{"codex"}, Plans: []agentplan.Shared{{
			Agent: "codex", Account: "work", ObservedBy: "docs-bot", Reading: agentplan.Reading{
				At: fixtureStart, Name: "pro", Credits: &agentplan.Credits{Balance: "12.5"},
				Windows: []agentplan.Window{
					{Name: "5h", Used: 85, ResetsAt: fixtureStart.Add(4 * time.Hour)},
					{Name: "week", Used: 16, ResetsAt: fixtureStart.Add(4*24*time.Hour - 5*time.Hour)},
				},
			},
		}}},
	}
	return inv
}

func diskPlanModel(t *testing.T, width, height int, inv *spacetelemetry.Inventory) *Model {
	t.Helper()
	m := fixtureModelOf(t, width, height, inv, fixtureSample)
	m.now = fixtureStart.Add(3*time.Hour + 18*time.Minute)
	m.sampleSeen = m.now
	return m
}

func TestDiskAccountComparisonWidths(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	const work = "pro · 5h 85% (resets 18:00) · week 16% (2026-10-20 09:00) · credits 12.5"
	for _, tc := range []struct {
		name  string
		width int
	}{
		{"wide", 112},
		{"narrow", 56},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := diskPlanModel(t, tc.width, 28, diskPlanInventory())
			calls := 0
			m.opts.Run = func(context.Context, ...string) ([]byte, error) {
				calls++
				return nil, errors.New("unexpected popup command")
			}
			m.View()
			x, y := findTarget(t, m, target{tDisk, ""})
			if row := strings.Split(m.last.c.plain(), "\n")[y]; !strings.Contains(row, "@ 2 accounts") {
				t.Fatalf("first disk target is outside the account chip: %q", row)
			}
			cmd := click(m, x, y, tea.MouseLeft)
			if cmd == nil || calls != 0 || m.popup == nil || !slices.Equal(m.popup.command, []string{"space", "storage", "dev", "--disk", "data", "--json"}) {
				t.Fatal("account chip should open the popup and measure the data disk once")
			}
			// Plan readings do not wait for the measurement, nor depend on it.
			if loading := m.last.c.plain(); !strings.Contains(loading, "measuring what fills it") || !strings.Contains(loading, "observed 16:05 by conductor") {
				t.Fatalf("plan readings during the measurement:\n%s", loading)
			}
			m.Update(cmd())
			m.View()
			if calls != 1 {
				t.Fatalf("measured %d times", calls)
			}
			screen := m.last.c.plain()
			if !strings.Contains(screen, "unavailable: unexpected popup command") {
				t.Fatalf("read error:\n%s", screen)
			}
			for _, want := range []string{"data disk & accounts", "18 of 64 GiB", "46 GiB free · 28% used", "@personal  ★ default", "@work", "5h 12% (resets 20:10)", "observed 16:05 by conductor", "observed 14:00 by docs-bot"} {
				if !strings.Contains(screen, want) {
					t.Errorf("screen lacks %q:\n%s", want, screen)
				}
			}
			if tc.name == "wide" {
				if !strings.Contains(screen, work) || strings.Contains(screen, "credits 12.5 · observed") {
					t.Fatalf("wide reading or observation layout:\n%s", screen)
				}
				return
			}
			for _, want := range []string{"pro", "5h 85% (resets 18:00)", "week 16% (2026-10-20 09:00)", "credits 12.5", "observed 14:00 by docs-bot"} {
				if !strings.Contains(screen, want) {
					t.Errorf("narrow screen lacks %q:\n%s", want, screen)
				}
			}
			if strings.Contains(screen, "85% (resets 18:00) ·") || strings.Contains(screen, "credits 12.5 · observed") {
				t.Fatalf("narrow plan fields share a row:\n%s", screen)
			}
			m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})
			m.View()
			if !strings.Contains(m.last.c.plain(), work) {
				t.Fatal("the open popup did not reflow on resize")
			}
		})
	}
}

func TestDiskAccountComparisonUpdatesAndScrolls(t *testing.T) {
	inv := diskPlanInventory()
	inv.Accounts[0].Agents = []string{"agy", "claude", "gemini"}
	inv.Accounts[1].Agents = nil // include the agent supported by the plan alone
	m := diskPlanModel(t, 56, 15, inv)
	m.openDisk()
	m.View()
	if screen := m.last.c.plain(); !strings.Contains(screen, "↑↓") || strings.Contains(screen, "credits 12.5") {
		t.Fatalf("short popup should leave the later account off screen:\n%s", screen)
	}
	for range 3 {
		m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
		m.View()
	}
	if screen := m.last.c.plain(); !strings.Contains(screen, "@work") || !strings.Contains(screen, "credits 12.5") {
		t.Fatalf("page down should reach the account's reading:\n%s", screen)
	}

	next := diskPlanInventory()
	next.Accounts[0].Agents = inv.Accounts[0].Agents
	next.Accounts[1].Agents = nil
	next.Accounts[1].Plans[0].Credits = &agentplan.Credits{Balance: "0"}
	next.Accounts[1].Plans[0].At = fixtureStart.Add(2 * time.Hour)
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: m.now, Inventory: next}))
	m.now = fixtureStart.Add(3*time.Hour + 18*time.Minute)
	m.View()
	if screen := m.last.c.plain(); !strings.Contains(screen, "credits 0") || !strings.Contains(screen, "observed 16:00 by docs-bot") || strings.Contains(screen, "credits 12.5") {
		t.Fatalf("the open popup should redraw from the new inventory:\n%s", screen)
	}
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 42})
	m.View()
	if screen := m.last.c.plain(); !strings.Contains(screen, "no plan report yet") || !strings.Contains(screen, "not reported by this agent") {
		t.Fatalf("missing and unsupported agent reports should differ:\n%s", screen)
	}
}

func TestDiskAccountComparisonUnavailable(t *testing.T) {
	inv := diskPlanInventory()
	inv.AccountsError = "account list incomplete"
	inv.Accounts = append([]spacetelemetry.Account{{Name: "ci"}}, inv.Accounts...)
	inv.Accounts[1].PlansError = "holder unavailable"
	m := diskPlanModel(t, 112, 38, inv)
	m.openDisk()
	m.View()
	screen := m.last.c.plain()
	for _, want := range []string{"account list incomplete", "@ci", "no native state", "@personal", "Plan usage unavailable: holder unavailable", "@work", "credits 12.5"} {
		if !strings.Contains(screen, want) {
			t.Errorf("partial inventory lacks %q:\n%s", want, screen)
		}
	}
	if strings.Contains(screen, "5h 12% (resets 20:10)") {
		t.Fatalf("unavailable account must not show stale readings:\n%s", screen)
	}
	inv.BoxesError = "box inventory unavailable"
	inv.Boxes = nil
	m.View()
	if screen = m.last.c.plain(); !strings.Contains(screen, "Plan usage unavailable: box inventory unavailable") || !strings.Contains(screen, "@work") || strings.Contains(screen, "credits 12.5") || strings.Contains(screen, "no plan report yet") {
		t.Fatalf("failed box inventory should keep the account and explain the missing plans:\n%s", screen)
	}
}

func TestDiskAccountComparisonShortPlanStacksAtNarrowWidth(t *testing.T) {
	inv := diskPlanInventory()
	plan := &inv.Accounts[1].Plans[0]
	plan.Windows = []agentplan.Window{{Name: "5h", Used: 27}}
	plan.Credits = &agentplan.Credits{Balance: "0"}
	m := diskPlanModel(t, 56, 28, inv)
	m.openDisk()
	m.View()
	const combined = "pro · 5h 27% · credits 0"
	narrow := m.last.c.plain()
	if !strings.Contains(narrow, "5h 27%") || !strings.Contains(narrow, "credits 0") || strings.Contains(narrow, combined) {
		t.Fatalf("short narrow reading should stack its fields:\n%s", narrow)
	}
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})
	m.View()
	if wide := m.last.c.plain(); !strings.Contains(wide, combined) {
		t.Fatalf("short wide reading should join its fields:\n%s", wide)
	}
}

func TestDiskAccountComparisonPreservesLongNames(t *testing.T) {
	inv := diskPlanInventory()
	for i, suffix := range []string{"east", "west"} {
		name := "production-analytics-europe-central-shared-subscription-" + suffix
		inv.Accounts[i].Name = name
		inv.Accounts[i].Plans[0].Account = name
		inv.Accounts[i].Plans[0].ObservedBy = name
	}
	inv.DefaultAccount = inv.Accounts[0].Name
	m := diskPlanModel(t, 56, 42, inv)
	m.openDisk()
	m.View()
	screen := m.last.c.plain()
	for _, suffix := range []string{"subscription-east", "subscription-west"} {
		if count := strings.Count(screen, suffix); count != 2 {
			t.Errorf("%q should appear in its account and observation, saw %d:\n%s", suffix, count, screen)
		}
	}
	if !strings.Contains(screen, "★ default") {
		t.Fatalf("the default marker should survive wrapping:\n%s", screen)
	}
}

func TestDiskAccountComparisonDefaultMarkerWraps(t *testing.T) {
	inv := diskPlanInventory()
	name := "an-account-with-a-rather-long-name-for-a-team-of-reviewers-2026"
	inv.DefaultAccount = name
	inv.Accounts[0].Name = name
	inv.Accounts[0].Plans[0].Account = name
	m := diskPlanModel(t, 44, 42, inv)
	m.openDisk()
	m.View()
	screen := m.last.c.plain()
	if !strings.Contains(screen, "for-a-team-of-reviewers-2026") || !strings.Contains(screen, "│   ★ default") {
		t.Fatalf("the default marker should have its own row after the complete name:\n%s", screen)
	}
}
