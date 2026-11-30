package tui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestRestoredChatChildWaitsForAnExplicitReopen(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "record")
	output := filepath.Join(dir, "args")
	t.Setenv("CHAT_RESTORE_RECORD", output)
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$CHAT_RESTORE_RECORD\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	original := executable
	t.Cleanup(func() { executable = original })
	executable = func() (string, error) { return program, nil }
	childArgs := func(session *term.Session) []string {
		t.Helper()
		wait := 2 * time.Minute
		if deadline, ok := t.Deadline(); ok {
			wait = min(wait, time.Until(deadline))
		}
		if err := session.Wait(wait); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(output)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(raw))
	}

	// A trailing -- is valid retained argv. The launch-only flag must
	// precede it and must never be recorded in the saved pane.
	ordinary := []string{"chat", "--space", "dev", "--"}
	m := layoutModel(t, config.LayoutReopenAll)
	keptTab(t, m, ordinary)
	m.saveLayout("dev")
	n := layoutModel2(t, m)
	n.restoreLayout("dev")
	saved := n.tabs.Tabs[0].Layout.Panes()[0]
	defer saved.Session.Close()
	passive := []string{"chat", "--" + termio.PassiveChatRestoreFlag, "--space", "dev", "--"}
	if got := childArgs(saved.Session); !slices.Equal(got, passive) || !slices.Equal(saved.Args, ordinary) {
		t.Fatalf("automatic launch %q; saved args %q", got, saved.Args)
	}
	n.Update(tabExitMsg{session: saved.Session})
	slots := n.endedButtonSlots()
	frame := make([]string, n.viewRows())
	n.applyEndedButtons(frame)
	if len(slots) != 2 || slots[1].label != "[ Reopen chat ]" || !strings.Contains(ansi.Strip(frame[slots[1].y]), "[ Reopen chat ]") {
		t.Fatalf("restored tab does not show Reopen chat: %+v", slots)
	}
	for _, event := range []tea.Msg{
		tea.MouseClickMsg{Button: tea.MouseLeft, X: slots[1].x, Y: slots[1].y + n.tabTop()},
		tea.MouseReleaseMsg{Button: tea.MouseLeft, X: slots[1].x, Y: slots[1].y + n.tabTop()},
	} {
		n.Update(event)
	}
	explicit := n.tabs.Tabs[0].Layout.Panes()[0]
	if explicit == saved {
		t.Fatal("click did not reopen chat")
	}
	defer explicit.Session.Close()
	if got := childArgs(explicit.Session); !slices.Equal(got, ordinary) {
		t.Fatalf("explicit reopen launched %q, want %q", got, ordinary)
	}

	manual := layoutModel(t, config.LayoutSaveOnSwitchOrQuit)
	keptTab(t, manual, ordinary)
	manual.focusPalette = false
	manual.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: manual.width - 3, Y: manual.tabStripRow()})
	manual.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: manual.width - 3, Y: manual.tabStripRow()})
	all := manual.tabs.Tabs[0].Layout.Panes()[0]
	defer all.Session.Close()
	if got := childArgs(all.Session); !slices.Equal(got, ordinary) {
		t.Fatalf("Reopen all launched %q, want %q", got, ordinary)
	}
}
