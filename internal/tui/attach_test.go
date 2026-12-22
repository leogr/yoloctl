package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestStandaloneGeometryAndMouse(t *testing.T) {
	m := newTestModel(t, 40, 8)
	m.standalone = true
	m.focusPalette = false
	s, capture := mouseCapture(t, m, "\x1b[?1002h\x1b[?1006h")
	if m.viewRows() != 8 || m.chromeRows() != 0 {
		t.Fatal("standalone reserved chrome")
	}
	_, _ = m.Update(click(3, 0))
	_, _ = m.Update(releaseAt(3, 0))
	if got := capture(); got != "\x1b[<0;4;1M\x1b[<0;4;1m" {
		t.Fatalf("mouse reached wrong row or child: %q", got)
	}
	_, _ = s.Write([]byte("\x1bcTOP"))
	m.postNotice(prettylog.KindNotice, "copy blocked")
	view := m.View()
	text := ansi.Strip(view.Content)
	if !strings.Contains(text, "copy blocked") || strings.Contains(strings.Split(text, "\n")[7], "copy blocked") {
		t.Fatalf("standalone frame=%q", text)
	}
}

func TestStandalonePrefixAndOrdinaryKeys(t *testing.T) {
	m := newTestModel(t, 40, 8)
	m.standalone = true
	m.focusPalette = false
	_, capture := mouseCapture(t, m, "\x1b[>3u")
	for _, key := range []tea.Key{
		{Code: tea.KeyEnter, Mod: tea.ModShift},
		{Code: 'y', Mod: tea.ModCtrl}, {Code: 'y', Mod: tea.ModCtrl},
		{Code: 'y', Mod: tea.ModCtrl}, {Code: 'x', Text: "x"},
	} {
		_, _ = m.Update(tea.KeyPressMsg(key))
	}
	want := "\x1b[13;2u\x1b[121;5u\x1b[121;5:3u\x1b[121;5u\x1b[121;5:3ux"
	if got := capture(); got != want {
		t.Fatalf("keys=%q want %q", got, want)
	}
}

func TestStandaloneTmuxStyleDetachKeys(t *testing.T) {
	for name, key := range map[string]tea.Key{
		"ctrl+w":        {Code: 'w', Mod: tea.ModCtrl},
		"ctrl+d":        {Code: 'd', Mod: tea.ModCtrl},
		"d":             {Code: 'd', Text: "d"},
		"d num lock":    {Code: 'd', Text: "d", Mod: tea.ModNumLock},
		"legacy ctrl+w": {Code: 0x17},
		"legacy ctrl+d": {Code: 0x04},
	} {
		t.Run(name, func(t *testing.T) {
			m, s, path, _ := hostIntegrationView(t, "legacy") // an established session
			m.standalone = true
			_, _ = m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
			_, cmd := m.Update(tea.KeyPressMsg(key))
			if cmd == nil {
				t.Fatal("did not detach")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("detach was not a quit")
			}
			if err := s.SendInput([]byte("END")); err != nil {
				t.Fatal(err)
			}
			if err := s.Wait(4 * time.Second); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "END" {
				t.Fatalf("prefix or key reached the child: %q %v", got, err)
			}
		})
		t.Run(name+", no session yet", func(t *testing.T) {
			m := newTestModel(t, 40, 8)
			m.standalone = true
			_, capture := mouseCapture(t, m, "")
			_, _ = m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
			_, cmd := m.Update(tea.KeyPressMsg(key))
			held := key
			held.IsRepeat = true
			_, _ = m.Update(tea.KeyPressMsg(held))
			_, _ = m.Update(tea.KeyReleaseMsg(key))
			if cmd != nil {
				t.Fatal("the window closed over a running operation")
			}
			if got := capture(); got != "" {
				t.Fatalf("prefix or key reached the child: %q", got)
			}
		})
	}
	for name, key := range map[string]tea.Key{
		"D":     {Code: 'd', ShiftedCode: 'D', Text: "D", Mod: tea.ModShift},
		"alt+d": {Code: 'd', Mod: tea.ModAlt},
		"e":     {Code: 'e', Text: "e"},
	} {
		t.Run("forwards "+name, func(t *testing.T) {
			m := newTestModel(t, 40, 8)
			m.standalone = true
			m.focusPalette = false
			_, capture := mouseCapture(t, m, "")
			_, _ = m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
			_, cmd := m.Update(tea.KeyPressMsg(key))
			if cmd != nil {
				if _, ok := cmd().(tea.QuitMsg); ok {
					t.Fatal("detached")
				}
			}
			if got := capture(); !strings.HasPrefix(got, "\x19") || len(got) < 2 {
				t.Fatalf("prefix and key not forwarded: %q", got)
			}
		})
	}
}

func TestStandaloneDoubledCustomPrefixStillForwards(t *testing.T) {
	for _, key := range []string{"ctrl+d", "d"} {
		t.Run(key, func(t *testing.T) {
			m := newTestModel(t, 40, 8)
			m.cfg.PaletteKey = key
			m.standalone = true
			m.focusPalette = false
			_, capture := mouseCapture(t, m, "")
			press := tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
			if key == "d" {
				press = tea.KeyPressMsg{Code: 'd', Text: "d"}
			}
			_, _ = m.Update(press)
			_, cmd := m.Update(press)
			if cmd != nil {
				if _, ok := cmd().(tea.QuitMsg); ok {
					t.Fatal("doubled prefix detached")
				}
			}
			want := "\x04"
			if key == "d" {
				want = "d"
			}
			if got := capture(); got != want {
				t.Fatalf("doubled prefix sent %q, want %q once", got, want)
			}
		})
	}
}

// setupChild stands for the client of an operation without a session yet:
// "go" ends it with 7, any other line with 9, an interrupt with 75. Only an
// attach also listens to detach requests.
func setupChild(attach bool) {
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	if attach {
		signal.Notify(interrupts, syscall.SIGUSR1)
	}
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		lines <- line
	}()
	fmt.Print("SETUP")
	select {
	case <-interrupts:
		os.Exit(75)
	case line := <-lines:
		if strings.TrimSpace(line) == "go" {
			os.Exit(7)
		}
		os.Exit(9)
	}
}

// The detach keys before there is a session reach the client as a request:
// an attach answers it, any other operation goes on. The child's own status
// counts, and Ctrl+C reaches the operation.
func TestStandaloneKeysWithoutASession(t *testing.T) {
	if command := os.Getenv("YOLOCTL_TEST_SETUP_CHILD"); command != "" {
		setupChild(command == "attach")
	}
	detach := []tea.Key{{Code: 'y', Mod: tea.ModCtrl}, {Code: 'd', Text: "d"}}
	enter := []tea.Key{{Code: 'g', Text: "g"}, {Code: 'o', Text: "o"}, {Code: tea.KeyEnter}}
	for name, tc := range map[string]struct {
		command string
		keys    []tea.Key
		status  int
	}{
		"attach":           {"attach", detach, 75},
		"recreate goes on": {"recreate", append(detach, enter...), 7},
		"recreate, Ctrl+C": {"recreate", []tea.Key{{Code: 'c', Mod: tea.ModCtrl}}, 75},
	} {
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t, 40, 8)
			m.standalone = true
			m.focusPalette = false
			s, err := term.Start(term.Options{TrustedView: true, Rows: 8, Cols: 40,
				Argv: []string{os.Args[0], "-test.run=^TestStandaloneKeysWithoutASession$"},
				Env:  append(os.Environ(), "YOLOCTL_TEST_SETUP_CHILD="+tc.command)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(s.Close)
			m.tabs.Add(testTab(s, "setup", false))
			p := m.tabs.Focused()
			for deadline := time.Now().Add(10 * time.Second); !strings.Contains(s.GridText(), "SETUP"); time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("setup did not start")
				}
			}
			for _, key := range tc.keys {
				if _, cmd := m.Update(tea.KeyPressMsg(key)); cmd != nil {
					t.Fatalf("%v closed the window", key)
				}
			}
			select {
			case <-s.Done():
			case <-time.After(10 * time.Second):
				t.Fatal("setup did not end")
			}
			p.Exited = true
			detached, err := attachedOutcome(t.Context(), p, nil)
			var status *exec.ExitError
			if detached || !errors.As(err, &status) || status.ExitCode() != tc.status {
				t.Fatalf("detached %v, %v; want status %d", detached, err, tc.status)
			}
		})
	}
}

// A window that a signal closes leaves a running session only when there is one.
func TestStandaloneCancelDetachesOnlyASession(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	m, _, _, _ := hostIntegrationView(t, "legacy")
	if detached, err := attachedOutcome(canceled, m.tabs.Focused(), nil); !detached || err != nil {
		t.Fatalf("session: detached %v, %v", detached, err)
	}
	m = newTestModel(t, 40, 8)
	_, _ = mouseCapture(t, m, "")
	if detached, err := attachedOutcome(canceled, m.tabs.Focused(), nil); detached || !errors.Is(err, context.Canceled) {
		t.Fatalf("no session: detached %v, %v", detached, err)
	}
}
