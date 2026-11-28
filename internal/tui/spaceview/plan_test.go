package spaceview

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
)

func planFixture() *spacetelemetry.Inventory {
	inv := fixtureInventory()
	archy := &agentplan.Shared{Agent: "claude", ObservedBy: "conductor", Reading: agentplan.Reading{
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

// The account popup has one plan line per agent, from account show --json;
// unavailable readings are said, never shown as none.
func TestAccountPopupPlanUsage(t *testing.T) {
	m := fixtureModelOf(t, 160, 50, planFixture(), fixtureSample)
	raw := `{"space":"dev","state_available":true,"name":"personal","secrets":[],"state_leaves":[{"agent":"claude","state_path":"/s/claude"},{"agent":"gemini","state_path":"/s/gemini"}],
"plans":[{"agent":"claude","windows":[{"name":"5h","used":35}],"at":"2026-10-16T13:48:00Z","read_at":"2026-10-16T13:49:00Z","observed_by":"conductor"}]}`
	lines, err := m.accountLines("personal", []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var text []string
	for _, l := range lines {
		text = append(text, strings.TrimSpace(l.plain()))
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{"Plan usage", "claude", "5h 35% · observed 13:48 by conductor", "not reported by this agent"} {
		if !strings.Contains(joined, want) {
			t.Errorf("popup lacks %q:\n%s", want, joined)
		}
	}
	lines, err = m.accountLines("personal", []byte(`{"name":"personal","state_available":true,"plans":[],"plans_error":"engine unavailable"}`))
	if err != nil {
		t.Fatal(err)
	}
	text = text[:0]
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
