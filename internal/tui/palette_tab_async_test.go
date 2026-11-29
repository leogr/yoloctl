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
