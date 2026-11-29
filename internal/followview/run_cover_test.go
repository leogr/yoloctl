package followview

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestFollowClearsCoveredCards(t *testing.T) {
	target := "dev/review · example"
	m, _ := runModel(t, &target)
	var last []string
	m.opts.CommandsShown = func(lines []string) { last = slices.Clone(lines) }
	m.shownCards = nil
	m.View()
	if len(last) != 1 {
		t.Fatalf("visible control: %v", last)
	}
	m.opts.ConfirmLinks = true
	m.opts.OpenLink = func(string) tea.Cmd { return nil }
	m.linkPrompt = &browserPrompt{url: "https://example.org"}
	if frame := m.View().Content; strings.Contains(frame, "git status") {
		t.Fatal("fixture still shows the command")
	}
	if len(last) != 0 {
		t.Fatalf("browser prompt covers the document but observer still has %v", last)
	}
}
