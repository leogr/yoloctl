package tui

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/yoloctlcli"
	"github.com/spf13/cobra"
)

// Hunt I, finding 5. The palette never completes --flag=value: Cobra answers
// with the value alone, and the palette compares it with the whole token.
func TestBughuntI5PaletteCompletesFlagEqualsValue(t *testing.T) {
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
		return []yoloctlcli.Candidate{{Value: "alpha"}}, 0
	}
	for input, want := range map[string]string{
		"box list --space al": "box list --space alpha ",
		"box list --space=al": "box list --space=alpha ",
	} {
		m := newTestModel(t, 80, 24)
		m.focusPalette = true
		m.pal.Insert(input)
		m.clearSuggestions()
		var pending []tea.Cmd
		askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
		_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
		for _, request := range pending {
			if msg, ok := request().(tabCompletionMsg); ok {
				_, _ = m.Update(msg)
			}
		}
		if line, _ := m.pal.Line(); line != want {
			t.Errorf("Tab after %q gives %q, want %q", input, line, want)
		}
	}
}

// The shown suggestion and the delayed Tab use the same matcher. A flag
// value can itself contain an equals sign, and path candidates retain their
// directory terminator behavior.
func TestEqualsCompletionMenuAndPendingTab(t *testing.T) {
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	for _, tc := range []struct {
		draft     string
		value     string
		desc      string
		directive yoloctlcli.Directive
		want      string
	}{
		{"box list --space=al", "alpha", "Space alpha", 0, "box list --space=alpha "},
		{"box create coder --env=K=v", "K=value=other", "", 0, "box create coder --env=K=value=other "},
		{"box create coder --workdir=~/s", "~/src/", "", yoloctlcli.Directive(cobra.ShellCompDirectiveNoSpace), "box create coder --workdir=~/src/"},
		{"box create coder --workdir=/s", "/src/project", "", 0, "box create coder --workdir=/src/project "},
		{"box create coder --env=K=v", "K=value", "", yoloctlcli.Directive(cobra.ShellCompDirectiveNoSpace), "box create coder --env=K=value"},
		{"box show name=al", "name=alpha", "", 0, "box show name=alpha "},
		{"box exec coder -- --name=al", "--name=alpha", "", 0, "box exec coder -- --name=alpha "},
	} {
		for _, shown := range []bool{false, true} {
			m := newTestModel(t, 80, 24)
			m.focusPalette = true
			m.pal.Insert(tc.draft)
			m.clearSuggestions()
			completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
				return []yoloctlcli.Candidate{{Value: tc.value, Desc: tc.desc}}, tc.directive
			}
			var pending []tea.Cmd
			askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
			if shown {
				words, last, _ := m.pal.CompletionInput()
				_, _ = m.Update(m.suggestionsCommand(tc.draft, words, last, false)())
				if len(m.sugg) != 1 || m.sugg[0].Desc != tc.desc {
					t.Errorf("%q: suggestion %#v, want one with description %q", tc.draft, m.sugg, tc.desc)
				}
			}
			_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			for _, request := range pending {
				if msg, ok := request().(tabCompletionMsg); ok {
					_, _ = m.Update(msg)
				}
			}
			if line, _ := m.pal.Line(); line != tc.want {
				t.Errorf("%q, shown=%t: got %q, want %q", tc.draft, shown, line, tc.want)
			}
		}
	}
}

// The palette splits its line at spaces. A name with a space in it would
// arrive as two arguments, so the menu and Tab leave it out.
func TestPaletteOffersOnlyNamesItsLineCarries(t *testing.T) {
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	noSpace := yoloctlcli.Directive(cobra.ShellCompDirectiveNoSpace)
	for _, tc := range []struct {
		offered   []string
		directive yoloctlcli.Directive
		want      string
	}{
		{[]string{"/d/my notes.md"}, 0, "follow --host /d/my"},
		{[]string{"/d/my\u00a0notes.md"}, 0, "follow --host /d/my"},
		{[]string{"/d/my notes.md", "/d/mynotes.md"}, 0, "follow --host /d/mynotes.md "},
		// The folder left out is still why Cobra asked for no space.
		{[]string{"/d/my dir/", "/d/mynotes.md"}, noSpace, "follow --host /d/mynotes.md "},
	} {
		completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
			return candidates(tc.offered...), tc.directive
		}
		for _, shown := range []bool{false, true} {
			m := newTestModel(t, 80, 24)
			m.focusPalette = true
			m.pal.Insert("follow --host /d/my")
			m.clearSuggestions()
			var pending []tea.Cmd
			askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
			if shown {
				words, last, _ := m.pal.CompletionInput()
				line, _ := m.pal.Line()
				_, _ = m.Update(m.suggestionsCommand(line, words, last, false)())
			}
			m.completePalette()
			for _, request := range pending {
				_, _ = m.Update(request())
			}
			if line, _ := m.pal.Line(); line != tc.want {
				t.Errorf("%q, menu shown %v: Tab gives %q, want %q", tc.offered, shown, line, tc.want)
			}
		}
	}
}
