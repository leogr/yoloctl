package tui

import (
	"context"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/yoloctlcli"
)

// Tab with no on-screen suggestion never runs the completion on Update's
// own stack: a slow `yoloctl __complete` must not hold input, output or a
// resize. Its answer completes the line it was asked for, and only that.
func TestTabCompletionRunsOffTheUpdateLoop(t *testing.T) {
	m := newTestModel(t, 80, 24)
	m.focusPalette = true
	m.pal.Insert("box li")
	m.clearSuggestions()
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	onUpdate := false
	completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
		pcs := make([]uintptr, 64)
		frames := runtime.CallersFrames(pcs[:runtime.Callers(0, pcs)])
		for {
			f, more := frames.Next()
			if strings.HasSuffix(f.Function, "/tui.(*model).Update") {
				onUpdate = true
			}
			if !more {
				break
			}
		}
		return []yoloctlcli.Candidate{{Value: "list"}}, 0
	}
	var pending []tea.Cmd
	askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if line, _ := m.pal.Line(); line != "box li" {
		t.Fatalf("Tab completed %q before its answer", line)
	}
	var tab tea.Msg
	for _, request := range pending {
		if msg, ok := request().(tabCompletionMsg); ok {
			tab = msg
		}
	}
	if onUpdate {
		t.Fatal("Tab ran the completion on the Update stack")
	}
	if tab == nil {
		t.Fatal("Tab asked no completion")
	}
	// Typed on before the answer: the late answer changes nothing.
	m.pal.Insert("s")
	_, _ = m.Update(tab)
	if line, _ := m.pal.Line(); line != "box lis" {
		t.Fatalf("a late answer rewrote the line: %q", line)
	}
	// Back on the same line, it completes it.
	m.edit(m.pal.Backspace)
	_, _ = m.Update(tab)
	if line, _ := m.pal.Line(); line != "box list " {
		t.Fatalf("the answer did not complete its line: %q", line)
	}
}

// A Tab answer arriving after the person steered the menu leaves that
// selection and its Enter-to-pick alone.
func TestLateTabAnswerKeepsTheMenuSelection(t *testing.T) {
	m := newTestModel(t, 80, 24)
	m.focusPalette = true
	m.edit(func() { m.pal.Insert("box l") })
	m.clearSuggestions()
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
		return []yoloctlcli.Candidate{{Value: "list"}, {Value: "logs"}}, 0
	}
	var pending []tea.Cmd
	askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	var tab tea.Msg
	for _, req := range pending {
		switch msg := req().(type) {
		case suggestionsMsg:
			m.Update(msg)
		case tabCompletionMsg:
			tab = msg
		}
	}
	if tab == nil || len(m.sugg) != 2 {
		t.Fatal("fixture did not get both replies")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if !m.suggNav || m.sugg[m.selectedSuggestion()].Value != "logs" {
		t.Fatal("the person did not select logs")
	}
	m.Update(tab)
	if line, _ := m.pal.Line(); line != "box l" || !m.suggNav || m.sugg[m.selectedSuggestion()].Value != "logs" {
		t.Fatalf("late Tab changed the later selection: line=%q, steering=%v, index=%d", line, m.suggNav, m.suggSel)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if line, _ := m.pal.Line(); line != "box logs " {
		t.Fatalf("Enter should pick logs; line=%q", line)
	}
}

// The suggestion list arriving first, with no key after it, does not drop
// the Tab answer: it still completes the line (from archyFable's r2 review).
func TestLateTabAnswerCompletesWithTheListShown(t *testing.T) {
	m := newTestModel(t, 80, 24)
	m.focusPalette = true
	m.pal.Insert("box l")
	m.clearSuggestions()
	oldComplete, oldAsk := completeCLI, askCompletion
	t.Cleanup(func() { completeCLI, askCompletion = oldComplete, oldAsk })
	completeCLI = func(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
		return []yoloctlcli.Candidate{{Value: "list"}, {Value: "logs"}}, 0
	}
	var pending []tea.Cmd
	askCompletion = func(_ *model, request tea.Cmd) { pending = append(pending, request) }
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	var tab, list tea.Msg
	for _, request := range pending {
		switch msg := request().(type) {
		case tabCompletionMsg:
			tab = msg
		case suggestionsMsg:
			list = msg
		}
	}
	if tab == nil || list == nil {
		t.Fatalf("fixture: Tab asked tab=%v list=%v", tab != nil, list != nil)
	}
	askCompletion = func(*model, tea.Cmd) {}
	_, _ = m.Update(list)
	if len(m.sugg) != 2 || m.suggNav {
		t.Fatalf("fixture: list %d, steering %v", len(m.sugg), m.suggNav)
	}
	_, _ = m.Update(tab)
	if line, _ := m.pal.Line(); line != "box list " {
		t.Fatalf("the answer did not complete the line with the list shown: %q", line)
	}
}

// Until the next word's list arrives, the last word's is gone: a Tab in
// between never writes the finished word again.
func TestTabBeforeTheNextListRepeatsNoWord(t *testing.T) {
	oldAsk := askCompletion
	t.Cleanup(func() { askCompletion = oldAsk })
	askCompletion = func(*model, tea.Cmd) {} // every answer is still on its way
	tab := tea.KeyPressMsg{Code: tea.KeyTab}
	for name, tc := range map[string]struct {
		draft string
		first func(m *model)
	}{
		"Tab":             {"box st", func(m *model) { _, _ = m.Update(tab) }},
		"late Tab answer": {"box st", func(m *model) { _, _ = m.Update(tabCompletionMsg{Line: "box st", Value: "stop "}) }},
		"typed space":     {"box stop", func(m *model) { _, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}) }},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t, 80, 24)
			m.focusPalette = true
			m.pal.Insert(tc.draft)
			m.sugg, m.suggSel = candidates("start", "stop"), 1
			tc.first(m)
			if line, _ := m.pal.Line(); line != "box stop " {
				t.Fatalf("fixture: line %q", line)
			}
			_, _ = m.Update(tab)
			if line, _ := m.pal.Line(); line != "box stop " {
				t.Fatalf("Tab before the next list gives %q", line)
			}
		})
	}
}
