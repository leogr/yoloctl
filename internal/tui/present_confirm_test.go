package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func (f *presentFixture) confirm(gesture uint64, line string) {
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentBoxID: presentBox,
		PresentGesture: gesture, PresentClass: termio.PresentConfirm, PresentWarning: "container,cache,declaration"}, f.source)
}

func (f *presentFixture) key(code rune, repeat bool) {
	f.m.Update(tea.KeyPressMsg(tea.Key{Code: code, IsRepeat: repeat}))
}

func popupText(m *model) string {
	o := m.presentOverlay()
	return ansi.Strip(strings.Join(m.renderPopup(o.frame, o.w, o.h), "\n"))
}

// A Confirm opens the popup, never a tab. Cancel has focus: Esc, Enter on
// Cancel and a held key open nothing; Run as me opens one tab with the
// line as written.
func TestConfirmPopupAsksFirst(t *testing.T) {
	line := "box recreate review --space dev -f --no-attach"
	for _, tc := range []struct {
		name string
		keys func(f *presentFixture)
		tabs int
	}{
		{"Esc", func(f *presentFixture) { f.key(tea.KeyEscape, false) }, 1},
		{"header close with Run as me focused", func(f *presentFixture) {
			f.m.View()
			f.key(tea.KeyTab, false)
			rows, y, _, _ := f.screen()
			index := strings.Index(rows[y], "✕")
			if index < 0 {
				t.Fatalf("no close glyph in %q", rows[y])
			}
			x := ansi.StringWidth(rows[y][:index])
			f.m.Update(click(x, y))
			f.m.Update(releaseAt(x, y))
		}, 1},
		{"Enter on Cancel", func(f *presentFixture) { f.key(tea.KeyEnter, false) }, 1},
		{"a held Enter on Run as me", func(f *presentFixture) { f.key(tea.KeyTab, false); f.key(tea.KeyEnter, true) }, 1},
		{"Run as me", func(f *presentFixture) { f.key(tea.KeyTab, false); f.key(tea.KeyEnter, false) }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPresentFixture(t, "yoloctl chat --space dev")
			f.confirm(1, line)
			if len(f.m.tabs.Tabs) != 1 || f.m.browserDialog == nil || f.m.browserDialog.present == nil {
				t.Fatal("no popup, or a tab before the decision", f.lastNotice())
			}
			text := popupText(f.m)
			for _, want := range []string{"yoloctl " + line, "dev/review · 4f2a91c0", "Removes the box's container"} {
				if !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
					t.Fatalf("popup lacks %q:\n%s", want, text)
				}
			}
			tc.keys(f)
			if len(f.m.tabs.Tabs) != tc.tabs {
				t.Fatalf("tabs %d, want %d", len(f.m.tabs.Tabs), tc.tabs)
			}
			if tc.tabs == 2 {
				p := f.m.tabs.Focused()
				defer p.Session.Close()
				if strings.Join(p.Args, " ") != line || !p.Presented {
					t.Fatal("ran", p.Args)
				}
				if f.m.browserDialog != nil {
					t.Fatal("the popup stayed open")
				}
			}
		})
	}
}

// A withdrawal closes only its own popup: the same view session and count.
// A later click's popup stays open for an earlier count or another pane's.
func TestConfirmWithdrawal(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	other := paneSession(t, 10, 40, "sleep", "20")
	t.Cleanup(func() { other.Close() })
	f.confirm(1, "box destroy review --space dev")
	f.key(tea.KeyEscape, false)
	f.confirm(2, "box destroy review --space dev")
	for name, w := range map[string]struct {
		r    termio.TabRequest
		from *term.Session
	}{
		"an earlier count":  {termio.TabRequest{Op: "present-withdraw", PresentGesture: 1}, f.source},
		"another pane's":    {termio.TabRequest{Op: "present-withdraw", PresentGesture: 2}, other},
		"with other fields": {termio.TabRequest{Op: "present-withdraw", PresentGesture: 2, PresentLine: "x"}, f.source},
	} {
		f.m.withdrawPresent(w.r, w.from)
		if f.m.browserDialog == nil {
			t.Fatalf("%s closed the current popup", name)
		}
	}
	f.m.withdrawPresent(termio.TabRequest{Op: "present-withdraw", PresentGesture: 2}, f.source)
	if f.m.browserDialog != nil || !strings.Contains(f.lastNotice(), "nothing was run") {
		t.Fatal("its own withdrawal left it open", f.lastNotice())
	}
	// The source view ending closes its popup too.
	f.confirm(3, "box destroy review --space dev")
	f.m.Update(tabExitMsg{session: f.source})
	if f.m.browserDialog != nil {
		t.Fatal("the popup outlived its view")
	}
}

// At 20×12 the last argument and every loss are reachable by scrolling,
// which runs nothing.
func TestConfirmPopupScrollsAtTwentyByTwelve(t *testing.T) {
	f := newPresentFixture(t, "yoloctl chat --space dev")
	f.m.width, f.m.height = 20, 12
	line := "box destroy review --space dev -f --keep-manifest"
	f.m.handlePresentRequest(termio.TabRequest{Op: "present", PresentLine: line, PresentDisk: presentDisk, PresentBoxID: presentBox,
		PresentGesture: 1, PresentClass: termio.PresentConfirm, PresentWarning: "container,cache,ephemeral-workdir"}, f.source)
	if f.m.browserDialog == nil {
		t.Fatal("no popup", f.lastNotice())
	}
	first := popupText(f.m)
	if !strings.Contains(first, "↓ more") {
		t.Fatalf("a clipped body without a mark:\n%s", first)
	}
	var seen strings.Builder
	for range 30 {
		seen.WriteString(popupText(f.m) + "\n")
		f.key(tea.KeyDown, false)
	}
	f.m.Update(tea.MouseWheelMsg{X: 1, Y: 1, Button: tea.MouseWheelUp})
	all := strings.Join(strings.Fields(seen.String()), " ")
	for _, want := range []string{"--keep-manifest", "host copy"} {
		if !strings.Contains(all, want) {
			t.Fatalf("%q never shown:\n%s", want, seen.String())
		}
	}
	if len(f.m.tabs.Tabs) != 1 || f.m.browserDialog == nil {
		t.Fatal("scrolling ran or closed it")
	}
}

// The popup has words for start's and the chat server's lifecycle losses.
func TestPresentLossesNameLifecycleTokens(t *testing.T) {
	for _, w := range []string{"privileged-start", "chat-server-lifecycle"} {
		if presentLosses[w] == "" {
			t.Errorf("%s has no popup words", w)
		}
	}
	if got, want := presentLosses["container-files"], "Stops its running sessions; conversations stay. Loses files written inside the container outside its binds (notably /tmp and /home/sandbox)."; got != want {
		t.Errorf("a recreate's popup says %q", got)
	}
}
