package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestReopenAllOffersOneStartForStoppedSpace(t *testing.T) {
	for _, tc := range []struct {
		name       string
		exit       string
		width      int
		next       bool
		wantReopen bool
	}{
		{name: "cancel"},
		{name: "narrow cancel", width: 20},
		{name: "start fails", exit: "17"},
		{name: "start succeeds", exit: "0", wantReopen: true},
		{name: "narrow 20", exit: "0", width: 20, wantReopen: true},
		{name: "narrow 24", exit: "0", width: 24, wantReopen: true},
		{name: "later command after success", exit: "0", next: true, wantReopen: true},
		{name: "later command after failure", exit: "17", next: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := layoutModel(t, "")
			tab := keptTab(t, m, logsCoder, chatDev)
			current := keptTab(t, m, attachCoder)
			if tc.width != 0 {
				m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 12})
			}
			tab.Layout.SetFocus(tab.Layout.Panes()[1])
			m.focusPalette = false
			m.layoutSig = m.layoutSignature()
			originalPanes := m.allPanes()
			t.Cleanup(func() {
				for _, p := range m.allPanes() {
					p.Session.Close()
				}
			})

			dir := t.TempDir()
			program, log := filepath.Join(dir, "yoloctl"), filepath.Join(dir, "calls")
			t.Setenv("REOPEN_CALLS", log)
			t.Setenv("REOPEN_START_EXIT", tc.exit)
			if err := os.WriteFile(program, []byte(`#!/bin/sh
printf '%s\n' "$*" >> "$REOPEN_CALLS"
if [ "$1" = space ]; then
	IFS= read -r resume
	exit "$REOPEN_START_EXIT"
fi
`), 0700); err != nil {
				t.Fatal(err)
			}
			old := executable
			t.Cleanup(func() { executable = old })
			executable = func() (string, error) { return program, nil }

			var reads int
			m.reopenContext = t.Context()
			m.readStoppedSpace = func(ctx context.Context, space, disk string) vmapi.SpaceStoppedError {
				reads++
				if ctx.Err() != nil || space != "dev" || disk != m.layoutDisk {
					t.Fatalf("status read: %q/%q, %v", space, disk, ctx.Err())
				}
				return vmapi.SpaceStoppedError(space)
			}

			view := ansi.Strip(m.View().Content)
			if !strings.Contains(view, m.reopenAllLabel()) {
				t.Fatalf("Reopen all missing:\n%s", view)
			}
			button := tea.MouseClickMsg{Button: tea.MouseLeft, X: m.width - 3, Y: m.tabStripRow()}
			_, check := m.Update(button)
			_, duplicate := m.Update(button)
			if check == nil || duplicate != nil || len(m.keptPanes()) != len(originalPanes) {
				t.Fatal("the click must schedule one check and keep every pane closed")
			}
			m.Update(check())
			o := m.confirmOverlay()
			_, rows := overlayRows(m)
			footer, _ := m.confirmButtons()
			controls := strings.Join(rows[len(rows)-2-strings.Count(footer, "\n"):len(rows)-1], "\n")
			if reads != 1 || strings.Count(controls, "▸Cancel ") != 1 || strings.Count(controls, " Start ") != 1 {
				t.Fatalf("expected one visible start confirmation, got %d reads:\n%s", reads, controls)
			}
			if tc.width != 0 {
				m.Update(key(tea.KeyTab, 0, ""))
				if frame := m.View().Content; !strings.Contains(frame, "48;5;67mStart") || !strings.Contains(ansi.Strip(frame), "▸Start ") {
					t.Fatal("Tab did not highlight the whole Start button")
				}
			}
			if _, err := os.Stat(log); !os.IsNotExist(err) {
				t.Fatalf("a child ran before consent: %v", err)
			}
			if tc.exit == "" && tc.width == 0 {
				m.Update(key(tea.KeyEnter, 0, "")) // Cancel is the default
			} else {
				label := " Start "
				if tc.exit == "" {
					label = "▸Cancel "
				}
				clickReopenAction(t, m, o, rows, label)
			}
			if tc.exit == "" {
				if m.confirm != nil || len(m.keptPanes()) != len(originalPanes) {
					t.Fatal("Cancel must close the prompt and keep every pane")
				}
				if _, err := os.Stat(log); !os.IsNotExist(err) {
					t.Fatalf("cancelling launched a child: %v", err)
				}
				return
			}

			if m.confirm != nil || !m.console.Busy() || len(m.keptPanes()) != len(originalPanes) {
				t.Fatal("Start must run with all saved panes still closed")
			}
			if err := m.console.SendInput([]byte("ready\n")); err != nil {
				t.Fatal(err)
			}
			waitForReopenConsole(t, m)
			want := []string{"space start dev"}
			if tc.next {
				// Submit before delivering the original command's completion
				// wake. Its success or failure must still govern reopening.
				m.Update(tea.PasteMsg{Content: "version"})
				m.Update(key(tea.KeyEnter, 0, ""))
				waitForReopenConsole(t, m)
				want = append(want, "version")
			}
			m.Update(wakeMsg{})
			if tc.wantReopen {
				if len(m.keptPanes()) != 0 || m.tabs.Current() != current || tab.Layout.Focus().ID != originalPanes[1].ID {
					t.Fatal("reopen must keep the shown tab and split focus")
				}
				for i, p := range m.allPanes() {
					if p.ID != originalPanes[i].ID || !slices.Equal(p.Args, originalPanes[i].Args) {
						t.Fatalf("pane %d changed identity or argv: %d %v", i, p.ID, p.Args)
					}
					if err := p.Session.Wait(2 * time.Minute); err != nil {
						t.Fatal(err)
					}
					want = append(want, strings.Join(p.Args, " "))
				}
			} else if len(m.keptPanes()) != len(originalPanes) {
				t.Fatal("a failed start must leave all the saved panes closed")
			}
			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			calls := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(calls) == 0 || calls[0] != "space start dev" {
				t.Fatalf("the first command must be the space start: %q", calls)
			}
			slices.Sort(want)
			slices.Sort(calls)
			if !slices.Equal(calls, want) {
				t.Fatalf("commands %q; want %q", calls, want)
			}
		})
	}
}

func clickReopenAction(t *testing.T, m *model, o *overlay, rows []string, label string) {
	t.Helper()
	for y := len(rows) - 2; y > 0; y-- {
		row := rows[y]
		if col := strings.Index(row, label); col >= 0 {
			x := o.x + ansi.StringWidth(row[:col]) + 1
			y := m.tabTop() + o.y + y
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: x, Y: y})
			m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: x, Y: y})
			return
		}
	}
	t.Fatalf("missing painted button %q", label)
}

func waitForReopenConsole(t *testing.T, m *model) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for m.console.Busy() {
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("palette fixture did not finish")
		}
	}
}

func TestReopenAllLateReplyKeepsPaletteDraft(t *testing.T) {
	m := layoutModel(t, "")
	tab := keptTab(t, m, chatDev)
	t.Cleanup(func() { tab.Layout.Panes()[0].Session.Close() })
	m.focusPalette = false
	m.layoutSig = m.layoutSignature()
	m.reopenContext = t.Context()
	m.readStoppedSpace = func(_ context.Context, space, _ string) vmapi.SpaceStoppedError {
		return vmapi.SpaceStoppedError(space)
	}

	clickReopen := func() tea.Msg {
		t.Helper()
		if !strings.Contains(ansi.Strip(m.View().Content), m.reopenAllLabel()) {
			t.Fatal("Reopen all is missing")
		}
		press := tea.MouseClickMsg{Button: tea.MouseLeft, X: m.width - 2, Y: m.tabStripRow()}
		_, check := m.Update(press)
		m.Update(tea.MouseReleaseMsg(press))
		if check == nil {
			t.Fatal("missing stopped-space read")
		}
		return check()
	}

	late := clickReopen()
	input := tea.MouseClickMsg{Button: tea.MouseLeft, X: 3, Y: 0}
	m.Update(input)
	m.Update(tea.MouseReleaseMsg(input))
	m.Update(tea.PasteMsg{Content: "box cop"})
	m.Update(late)
	if m.confirm != nil {
		t.Fatal("a late lookup captured the palette after the person moved on")
	}
	m.Update(key('y', 0, "y"))
	if line, _ := m.pal.Line(); line != "box copy" || m.console.Busy() {
		t.Fatalf("draft %q, console busy %v", line, m.console.Busy())
	}
	m.Update(clickReopen())
	if !strings.Contains(ansi.Strip(m.View().Content), "Start space dev?") {
		t.Fatal("a fresh Reopen all click did not offer to start the space")
	}
}
