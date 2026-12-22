package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/tui/panes"
)

func TestHeldDialogKeyStaysConsumed(t *testing.T) {
	repeat := func(k tea.KeyPressMsg) tea.KeyPressMsg { k.IsRepeat = true; return k }
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"Esc", key(tea.KeyEscape, 0, "")},
		{"Enter on Keep", key(tea.KeyEnter, 0, "")},
		{"n", key('n', 0, "n")},
	} {
		t.Run("close pane/"+tc.name, func(t *testing.T) {
			m := newTestModel(t, 80, 18)
			_, capture := mouseCapture(t, m, "\x1b[>11u")
			tab := m.tabs.Current()
			m.openConfirm(&closeConfirm{tab: tab, pane: tab.Focused(), listed: []*panes.Pane{tab.Focused()}})
			_, _ = m.Update(tc.key)
			if m.confirm != nil {
				t.Fatal("the initial press did not close the popup")
			}
			_, _ = m.Update(repeat(tc.key))
			_, _ = m.Update(tea.KeyReleaseMsg(tc.key))
			if got := capture(); got != "" {
				t.Fatalf("the pane beneath got %q", got)
			}
		})
	}
	t.Run("a child-owned key keeps its release", func(t *testing.T) {
		m := newTestModel(t, 80, 18)
		_, capture := mouseCapture(t, m, "\x1b[>11u")
		a := key('a', 0, "a")
		_, _ = m.Update(a)
		tab := m.tabs.Current()
		m.openConfirm(&closeConfirm{tab: tab, pane: tab.Focused(), listed: []*panes.Pane{tab.Focused()}})
		_, _ = m.Update(repeat(a))
		_, _ = m.Update(tea.KeyReleaseMsg(a))
		if got, want := capture(), "\x1b[97u\x1b[97;1:3u"; got != want {
			t.Fatalf("child-owned key got %q, want %q", got, want)
		}
	})
	t.Run("command card/Enter on Cancel", func(t *testing.T) {
		f := newPresentFixture(t, "yoloctl chat --space dev")
		f.m.focusPalette = true
		f.m.pal.Insert("version")
		f.confirm(1, "box recreate review --space dev -f --no-attach")
		if f.m.browserDialog == nil {
			t.Fatal("no popup")
		}
		f.key(tea.KeyEnter, false)
		if f.m.browserDialog != nil || f.m.console.Busy() {
			t.Fatal("Enter did not cancel")
		}
		f.key(tea.KeyEnter, true)
		_, _ = f.m.Update(tea.KeyReleaseMsg{Code: tea.KeyEnter})
		if line, _ := f.m.pal.Line(); f.m.console.Busy() || line != "version" {
			t.Fatalf("the held Enter ran the draft: busy %v, line %q", f.m.console.Busy(), line)
		}
	})
	t.Run("space picker", func(t *testing.T) {
		m := newTestModel(t, 80, 18)
		_, capture := mouseCapture(t, m, "\x1b[>11u")
		m.openSpacePicker()
		if m.spacePicker == nil {
			t.Fatal("no space picker")
		}
		m.spacePicker.rows = []pickerRow{{space: "one"}, {space: "two"}, {space: "three"}}
		down := key(tea.KeyDown, 0, "")
		_, _ = m.Update(down)
		_, _ = m.Update(repeat(down))
		_, _ = m.Update(tea.KeyReleaseMsg(down))
		if m.spacePicker.row != 2 {
			t.Fatal("held arrow did not scroll the open picker")
		}
		esc := key(tea.KeyEscape, 0, "")
		_, _ = m.Update(esc)
		if m.spacePicker != nil {
			t.Fatal("Esc did not close the picker")
		}
		_, _ = m.Update(repeat(esc))
		_, _ = m.Update(tea.KeyReleaseMsg(esc))
		if got := capture(); got != "" {
			t.Fatalf("the pane beneath the picker got %q", got)
		}
	})
	t.Run("chrome drag/Esc", func(t *testing.T) {
		m := newTestModel(t, 80, 18)
		_, capture := mouseCapture(t, m, "\x1b[>11u")
		m.layoutTab(m.tabs.Current())
		x, y := tabClickX(m, 0), m.tabStripRow()
		_, _ = m.Update(click(x, y))
		if m.chrome == nil {
			t.Fatal("no chrome gesture")
		}
		esc := key(tea.KeyEscape, 0, "")
		_, _ = m.Update(esc)
		if m.chrome != nil {
			t.Fatal("Esc did not cancel the gesture")
		}
		_, _ = m.Update(releaseAt(x, y))
		_, _ = m.Update(repeat(esc))
		_, _ = m.Update(tea.KeyReleaseMsg(esc))
		if got := capture(); got != "" {
			t.Fatalf("the pane beneath the gesture got %q", got)
		}
	})
}

func TestHeldStandaloneBrowserEscapeStaysConsumed(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		name := "through release"
		if fresh {
			name = "next deliberate key"
		}
		t.Run(name, func(t *testing.T) {
			m := newTestModel(t, 80, 18)
			m.standalone = true
			m.cfg.Seams.Browser = "ask"
			surface, capture := mouseCapture(t, m, "\x1b[>11u")
			prefix := key('y', tea.ModCtrl, "")
			_, _ = m.Update(prefix)
			_, _ = m.Update(tea.KeyReleaseMsg(prefix))
			if m.attachPrefix == nil {
				t.Fatal("standalone prefix was not armed")
			}
			done := make(chan struct{})
			defer close(done)
			_, _ = m.Update(browserRequestMsg{surface: surface, request: session.BrowserRequest{ID: "1", URL: "https://example.org"}, done: done})
			if m.browserDialog == nil {
				t.Fatal("browser prompt did not open")
			}
			esc := key(tea.KeyEscape, 0, "")
			_, _ = m.Update(esc)
			if m.browserDialog != nil {
				t.Fatal("Escape did not dismiss the prompt")
			}
			repeat := esc
			repeat.IsRepeat = true
			_, _ = m.Update(repeat)
			_, _ = m.Update(tea.KeyReleaseMsg(esc))
			if m.keyOwners[keyIdentity(esc.Key())] != nil {
				t.Error("consumed Escape left a child owner")
			}
			want := ""
			if fresh {
				// The still-pending prefix retains its ordinary forwarding
				// behavior when a new physical key is deliberately pressed.
				a := key('a', 0, "a")
				_, _ = m.Update(a)
				_, _ = m.Update(tea.KeyReleaseMsg(a))
				want = "\x1b[121;5u\x1b[121;5:3u\x1b[97u\x1b[97;1:3u"
			}
			if got := capture(); got != want {
				t.Fatalf("child input through held Escape and release: %q, want %q", got, want)
			}
		})
	}
}
