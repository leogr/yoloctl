package tui

// The guards of a late Tab answer: a space switch, new console output and
// lost palette focus each drop it (from archyFable's review).

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/yoloctlcli"
)

func TestTabAnswerAfterASpaceSwitchOrNewOutput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(m *model)
	}{
		{"the space changed before the answer", func(m *model) { m.spaceGeneration++ }},
		{"another output began before the answer", func(m *model) { m.console.ShowError("something else happened") }},
		{"the palette lost focus before the answer", func(m *model) { m.focusPalette = false }},
	} {
		m := newTestModel(t, 80, 24)
		m.focusPalette = true
		m.pal.Insert("box li")
		m.clearSuggestions()
		oldComplete, oldAsk := completeCLI, askCompletion
		completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
			return []yoloctlcli.Candidate{{Value: "list"}}, 0
		}
		var pending []tea.Cmd
		askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
		_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
		var tab tea.Msg
		for _, request := range pending {
			if msg, ok := request().(tabCompletionMsg); ok {
				tab = msg
			}
		}
		completeCLI, askCompletion = oldComplete, oldAsk
		if tab == nil {
			t.Fatalf("%s: fixture: Tab asked no completion", tc.name)
		}
		tc.after(m)
		_, _ = m.Update(tab)
		line, _ := m.pal.Line()
		t.Logf("RESULT %s: the line is %q", tc.name, line)
		if line != "box li" {
			t.Errorf("%s: the late answer completed the line: %q", tc.name, line)
		}
	}
}
