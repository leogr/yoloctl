package spaceview

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func planFixture() *spacetelemetry.Inventory {
	inv := fixtureInventory()
	archy := &agentplan.Shared{Agent: "claude", Account: "personal", ObservedBy: "conductor", Reading: agentplan.Reading{
		Windows: []agentplan.Window{{Name: "5h", Used: 35, ResetsAt: fixtureStart.Add(4 * time.Hour)}, {Name: "week", Used: 16}},
		At:      fixtureStart.Add(-12 * time.Minute)}}
	for i, b := range inv.Boxes {
		switch b.Name {
		case "api-refactor", "conductor":
			inv.Boxes[i].Plan = archy
		}
	}
	return inv
}

// Every box card has a plan row, so cards side by side keep one height:
// the shared reading, or why there is none; it fits every width.
func TestBoxCardPlanRow(t *testing.T) {
	for _, size := range sizes {
		m := fixtureModelOf(t, size[0], size[1], planFixture(), fixtureSample)
		m.View()
		out := ansi.Strip(m.last.c.render())
		for i, row := range strings.Split(out, "\n") {
			if w := ansi.StringWidthWc(row); w != size[0] {
				t.Errorf("%dx%d row %d is %d columns: %q", size[0], size[1], i, w, row)
			}
		}
	}
	m := fixtureModelOf(t, 200, 80, planFixture(), fixtureSample)
	b := &builder{m: m, t: m.theme}
	for name, want := range map[string]string{
		"api-refactor": "plan 5h 35% · week 16% · 13:48 by conductor",
		"docs-bot":     "plan no plan report yet",
		"room":         "plan —",
	} {
		box, _ := m.box(name)
		if got := b.planRow(box, 60).plain(); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	// A declaration edited to another agent and account before a recreate:
	// the running container's reading says whose it is, also for no agent.
	edited, _ := m.box("api-refactor")
	edited.Agent, edited.Account = "gemini", "second"
	if got := b.planRow(edited, 60).plain(); got != "plan claude @personal: 5h 35% · week 16% · 13:48" {
		t.Errorf("edited declaration: %q", got)
	}
	edited.Agent, edited.Account = "none", "none"
	if got := b.planRow(edited, 60).plain(); got != "plan claude @personal: 5h 35% · week 16% · 13:48" {
		t.Errorf("edited to no agent: %q", got)
	}
	// A long owner is shortened before the numbers go; a reading with
	// nothing to print has no separator.
	edited.Agent, edited.Account = "gemini", "second"
	long := *edited.Plan
	long.Account = strings.Repeat("a", 34)
	edited.Plan = &long
	if got := b.planRow(edited, 36).plain(); !strings.HasPrefix(got, "plan claude @a") || !strings.HasSuffix(got, "…: 5h 35% · 13:48") || ansi.StringWidthWc(got) > 36 {
		t.Errorf("long owner: %q", got)
	}
	bare := long
	bare.Windows = nil
	edited.Plan = &bare
	if got := b.planRow(edited, 30).plain(); strings.Contains(got, "·") || !strings.HasSuffix(got, "13:48") {
		t.Errorf("nothing to print: %q", got)
	}
	box, _ := m.box("api-refactor")
	for inner, want := range map[int]string{
		38: "plan 5h 35% · week 16% · 13:48",
		29: "plan 5h 35% · 13:48",
	} {
		if got := b.planRow(box, inner).plain(); got != want {
			t.Errorf("inner %d: %q, want %q", inner, got, want)
		}
	}
}

// The account popup has one plan entry per agent, from account show
// --json: each part of the reading on its own line, then when and by which
// box it was observed, so the drawn popup cuts nothing at 80 or 160
// columns; unavailable readings are said, never shown as none.
func TestAccountPopupPlanUsage(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	raw := `{"space":"dev","state_available":true,"name":"personal","secrets":[],"state_leaves":[{"agent":"claude","state_path":"/s/claude"},{"agent":"gemini","state_path":"/s/gemini"}],
"plans":[{"agent":"claude","account":"personal","name":"max","windows":[{"name":"5h","used":35,"resets_at":"2026-10-16T18:00:00Z"},{"name":"week","used":16,"resets_at":"2026-10-20T09:00:00Z"}],"credits":{"unlimited":true},"at":"2026-10-16T13:48:00Z","read_at":"2026-10-16T13:49:00Z","observed_by":"conductor"}]}`
	for _, width := range []int{80, 160} {
		m := fixtureModelOf(t, width, 50, planFixture(), fixtureSample)
		m.opts.Run = func(context.Context, ...string) ([]byte, error) { return []byte(raw), nil }
		m.openAccount("personal")
		m.Update(m.popup.cmd())
		m.View()
		canvas := m.last.c.plain()
		for _, want := range []string{"Plan usage    ✳  claude    max", "5h 35% (resets 18:00)", "week 16% (2026-10-20 09:00)", "credits unlimited",
			"observed 13:48 by conductor", "✦  gemini    not reported by this agent"} {
			if !strings.Contains(canvas, want) {
				t.Errorf("%d columns: the drawn popup lacks %q:\n%s", width, want, canvas)
			}
		}
	}
	m := fixtureModelOf(t, 160, 50, planFixture(), fixtureSample)
	lines, err := m.accountLines("personal", []byte(`{"name":"personal","state_available":true,"plans":[],"plans_error":"engine unavailable"}`))
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, l := range lines {
		text = append(text, l.plain())
	}
	if joined := strings.Join(text, "\n"); !strings.Contains(joined, "unavailable: engine unavailable") || strings.Contains(joined, "no plan report yet") {
		t.Errorf("unavailable plans:\n%s", joined)
	}
}

// plain is a line's text without styles.
func (l line) plain() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.text)
	}
	return b.String()
}
