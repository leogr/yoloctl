package tui

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
)

func TestReopenedChatWaitsForClosedPaneInItsSpace(t *testing.T) {
	if mode := os.Getenv("YOLO_CHAT_PANE_TEST_CHILD"); mode != "" {
		view, err := termio.InheritedView()
		if err != nil || view == nil {
			t.Fatalf("private view descriptor: %v", err)
		}
		defer func() { _ = view.Close() }()
		closing := make(chan os.Signal, 1)
		signal.Notify(closing, syscall.SIGUSR1)
		defer signal.Stop(closing)
		if err := termio.WaitChatStart(view); err != nil {
			t.Fatal(err)
		}
		fmt.Println("chat opened")
		if mode == "old" {
			<-closing
			// The parent controls when this stand-in for the draft writer finishes.
			var release [1]byte
			if _, err := os.Stdin.Read(release[:]); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	t.Setenv("YOLO_CHAT_PANE_TEST_BINARY", os.Args[0])
	program := filepath.Join(t.TempDir(), "chat-child")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexec \"$YOLO_CHAT_PANE_TEST_BINARY\" -test.run='^TestReopenedChatWaitsForClosedPaneInItsSpace$'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldExec := executable
	t.Cleanup(func() { executable = oldExec })
	executable = func() (string, error) { return program, nil }

	t.Run("restore catalog view", func(t *testing.T) {
		t.Setenv("YOLO_CHAT_PANE_TEST_CHILD", "reopened")
		m := newTestModel(t, 100, 24)
		kept := m.keptPane([]string{"chat", "--space", "dev", "--catalog-read=observed", "--"}, time.Now())
		tab := tabs.New(kept)
		m.tabs.Add(tab)
		m.reopenAll(false)
		view := tab.Focused()
		if view == kept {
			t.Fatal("Reopen all did not launch the retained chat")
		}
		t.Cleanup(view.Session.Close)
		if err := view.Session.Wait(2 * time.Minute); err != nil {
			t.Fatalf("catalog chat: %v; %v", err, view.Session.RenderLines())
		}
		if screen := strings.Join(view.Session.RenderLines(), ""); !strings.Contains(screen, "chat opened") {
			t.Fatalf("catalog chat never opened: %q", screen)
		}
	})

	m := newTestModel(t, 100, 24)
	start := func(mode string, args ...string) *panes.Pane {
		t.Helper()
		t.Setenv("YOLO_CHAT_PANE_TEST_CHILD", mode)
		p := m.startPane(args, 24, 100)
		if p == nil {
			t.Fatalf("could not open chat: %s", m.noticeText())
		}
		t.Cleanup(p.Session.Close)
		return p
	}
	old := start("old", "chat", "--space=other", "--space", "dev")
	defer func() { _ = old.Session.SendInput([]byte("release\n")) }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for !strings.Contains(strings.Join(old.Session.RenderLines(), ""), "chat opened") {
		select {
		case <-tick.C:
		case <-old.Session.Done():
			t.Fatalf("original chat exited: %v", old.Session.RenderLines())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := start("other", "chat", "--space", "dev").Session.Wait(2 * time.Minute); err != nil {
		t.Fatalf("a still-open pane blocked another chat: %v", err)
	}
	tab := tabs.New(old)
	m.tabs.Add(tab)
	m.detachPane(tab, old)
	if len(m.tabs.Tabs) != 0 {
		t.Fatal("previous pane is still open")
	}
	reopened := start("reopened", "chat", "--space", "dev")
	if screen := strings.Join(reopened.Session.RenderLines(), ""); !strings.Contains(screen, "Waiting for the previous chat") {
		t.Fatalf("reopened chat failed to wait: %q", screen)
	}
	if err := start("other", "chat", "--space", "other").Session.Wait(2 * time.Minute); err != nil {
		t.Fatalf("another space waited for dev: %v", err)
	}
	if err := old.Session.SendInput([]byte("release\n")); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Session.Wait(2 * time.Minute); err != nil {
		t.Fatalf("reopened pane: %v; %v", err, reopened.Session.RenderLines())
	}
	if screen := strings.Join(reopened.Session.RenderLines(), ""); !strings.Contains(screen, "chat opened") {
		t.Fatalf("reopened chat never opened: %q", screen)
	}
}
