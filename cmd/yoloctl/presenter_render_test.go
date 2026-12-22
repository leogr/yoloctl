package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestFollowHomeDuringDocumentRender(t *testing.T) {
	path := filepath.Join(t.TempDir(), "steps.md")
	doc := "```yoloctl\nbox list --json\n```\n" + strings.Repeat("readme tail\n\n", 45)
	if err := os.WriteFile(path, []byte(doc), 0600); err != nil {
		t.Fatal(err)
	}
	v := presenterView{root: newClientRootCmd(), space: "dev", run: answeredRun(runTargetReply{DiskID: testDisk}, nil)}
	var pause func()
	var shown []string
	opts := followview.Options{Path: path, Format: followview.Markdown, Reader: followview.HostReader{Path: path}}
	opts.CommandsAt = func(string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		render := v.commandsAt(testDisk)
		return func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
			if pause != nil {
				pause()
			}
			return render(f)
		}
	}
	opts.CommandsShown = func(lines []string) { shown = lines; v.run.shown(lines) }
	m := followview.New(t.Context(), opts)
	defer m.Close()
	size := tea.WindowSizeMsg{Width: 80, Height: 12}
	_, initial := m.Update(size)
	m.Update(initial())
	_, end := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd})) // this case starts at the tail
	m.Update(end())
	m.View()
	if len(shown) != 0 {
		t.Fatal("initial tail unexpectedly shows a command")
	}
	entered, start, done := make(chan struct{}), make(chan struct{}), make(chan tea.Msg, 1)
	pause = func() { close(entered); <-start }
	_, render := m.Update(size)
	go func() { done <- render() }()
	<-entered
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyHome}))
	close(start)
	m.View()
	<-done
	if len(shown) != 1 {
		t.Fatalf("Home did not expose the card: %v", shown)
	}
}
