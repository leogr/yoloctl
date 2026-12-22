package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/tabs"
)

func TestHeldDismissKeyClosesOneEndedPane(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"Enter", key(tea.KeyEnter, 0, "")},
		{"Ctrl+W", key('w', tea.ModCtrl, "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t, 100, 20)
			for _, name := range []string{"one", "two", "three"} {
				addExitedTab(t, m, name)
			}
			m.focusPalette = false
			_, _ = m.Update(tc.key)
			if len(m.tabs.Tabs) != 2 {
				t.Fatalf("initial press left %d tabs", len(m.tabs.Tabs))
			}
			repeat := tc.key
			repeat.IsRepeat = true
			_, _ = m.Update(repeat)
			_, _ = m.Update(repeat)
			_, _ = m.Update(tea.KeyReleaseMsg(tc.key))
			if len(m.tabs.Tabs) != 2 {
				t.Fatalf("one held key left %d of 3 ended tabs", len(m.tabs.Tabs))
			}
			_, _ = m.Update(tc.key)
			if len(m.tabs.Tabs) != 1 {
				t.Fatalf("a new press left %d tabs", len(m.tabs.Tabs))
			}
		})
	}
}

func TestHeldReattachKeyDoesNotTypeIntoReplacement(t *testing.T) {
	dir := t.TempDir()
	program, capture := filepath.Join(dir, "peer"), filepath.Join(dir, "input")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexec python3 -c \"$YOLOCTL_TEST_ENDED_KEY_PEER\" \"$YOLOCTL_TEST_ENDED_KEY_INPUT\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_TEST_ENDED_KEY_PEER", captureMouseScript)
	t.Setenv("YOLOCTL_TEST_ENDED_KEY_INPUT", capture)
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return program, nil }

	m := newTestModel(t, 100, 20)
	ended := endedAttach(t, "box", "attach", "api", "--space", "fixture")
	tab := tabs.New(ended)
	m.tabs.Add(tab)
	m.layoutTab(tab)
	m.focusPalette = false

	r := key('r', 0, "r")
	_, _ = m.Update(r)
	p := tab.Focused()
	if p == ended || p.Exited {
		t.Fatal("r did not reopen the ended pane")
	}
	t.Cleanup(p.Session.Close)
	waitFor(t, func() bool { return strings.Contains(p.Session.GridText(), "READY") })
	_, _ = p.Session.Write([]byte("\x1b[>11u"))

	repeat := r
	repeat.IsRepeat = true
	_, _ = m.Update(repeat)
	_, _ = m.Update(repeat)
	_, _ = m.Update(tea.KeyReleaseMsg(r))
	// The next physical press is ordinary child input.
	_, _ = m.Update(r)
	_, _ = m.Update(tea.KeyReleaseMsg(r))
	if err := p.Session.SendInput([]byte("\x00YOLOCTL_MOUSE_END\x00")); err != nil {
		t.Fatal(err)
	}
	if err := p.Session.Wait(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	if want := "\x1b[114u\x1b[114;1:3u"; string(got) != want {
		t.Fatalf("replacement input %q, want only a new press and release %q", got, want)
	}
}

func TestRepeatFromLivePaneCannotActOnEndedPane(t *testing.T) {
	for _, tc := range []struct {
		name          string
		key           tea.KeyPressMsg
		kitty, legacy string
		reopen        bool
	}{
		{"Enter", key(tea.KeyEnter, 0, ""), "\x1b[13u\x1b[13;1:3u", "\r", false},
		{"Ctrl+W", key('w', tea.ModCtrl, ""), "\x1b[119;5u\x1b[119;5:3u", "\x17", false},
		{"r", key('r', 0, "r"), "\x1b[114u\x1b[114;1:3u", "r", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, owner := range []bool{true, false} {
				name, modes, want := "ownerless", "", tc.legacy
				if owner {
					name, modes, want = "child owner", "\x1b[>11u", tc.kitty
				}
				t.Run(name, func(t *testing.T) {
					old := executable
					t.Cleanup(func() { executable = old })
					executable = func() (string, error) { return truePath(t), nil }
					m := newTestModel(t, 100, 20)
					_, capture := mouseCapture(t, m, modes)
					ended := endedAttach(t, "box", "attach", "api", "--space", "fixture")
					tab := tabs.New(ended)
					m.tabs.Add(tab)
					addExitedTab(t, m, "another ended pane")
					m.tabs.Select(0)
					m.focusPalette = false
					_, _ = m.Update(tc.key)
					if (m.keyOwners[keyIdentity(tc.key.Key())] != nil) != owner {
						t.Fatal("fixture did not establish the requested ownership")
					}
					x, y := tabClickX(m, 1), m.tabStripRow()
					_, _ = m.Update(click(x, y))
					_, _ = m.Update(releaseAt(x, y))
					if m.tabs.Current() != tab || m.focusPalette {
						t.Fatal("mouse did not focus the ended pane")
					}
					repeat := tc.key
					repeat.IsRepeat = true
					_, _ = m.Update(repeat)
					_, _ = m.Update(repeat)
					if p := tab.Focused(); p != nil && p != ended {
						t.Cleanup(p.Session.Close)
					}
					if len(m.tabs.Tabs) != 3 || tab.Focused() != ended || m.tabs.Current() != tab {
						t.Fatal("a repeat started an ended-pane action")
					}
					_, _ = m.Update(tea.KeyReleaseMsg(tc.key))
					if got := capture(); got != want {
						t.Fatalf("original child input %q, want %q", got, want)
					}
					_, _ = m.Update(tc.key)
					if tc.reopen {
						p := tab.Focused()
						if p == ended || p.Exited {
							t.Fatal("fresh r did not reopen")
						}
						t.Cleanup(p.Session.Close)
					} else if len(m.tabs.Tabs) != 2 {
						t.Fatalf("fresh dismiss left %d tabs", len(m.tabs.Tabs))
					}
				})
			}
		})
	}
}
