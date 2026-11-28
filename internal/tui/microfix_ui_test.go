package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestTabStripStripsOnlyExactLeadingYoloctlPrefix(t *testing.T) {
	m := newTestModel(t, 200, 24)
	s, err := term.Start(term.Options{Argv: []string{"true"}, Rows: 20, Cols: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.Wait(5 * time.Second)
	tab := testTab(s, "fallback", true)
	m.tabs.Add(tab)
	for _, tc := range []struct{ title, want string }{
		{"yoloctl — space view", "space view"},
		{"yoloctl — yoloctl — chat", "yoloctl — chat"},
		{"yoloctl · chat #space", "chat #space"},
		{"yoloctl ·chat", "yoloctl ·chat"},
		{"yoloctl⇢lab · chat #space", "chat #space"},
		{"yoloctl⇢lab", "yoloctl"},
		{"Yoloctl⇢lab · chat", "Yoloctl⇢lab · chat"},
		{"yoloctl→lab · chat", "yoloctl→lab · chat"},
		{"yoloctl⇢not a space · chat", "yoloctl⇢not a space · chat"},
		{"other yoloctl — chat", "other yoloctl — chat"},
		{"yoloctl - chat", "yoloctl - chat"},
		{"yoloctl – chat", "yoloctl – chat"},
		{"Yoloctl — chat", "Yoloctl — chat"},
		{"yoloctl —chat", "yoloctl —chat"},
	} {
		if _, err := s.Write([]byte("\x1b]2;" + tc.title + "\x07")); err != nil {
			t.Fatal(err)
		}
		if got := m.tabStripLabels()[0]; got != "❶ "+tc.want {
			t.Errorf("%q displayed as %q; want %q", tc.title, got, tc.want)
		}
		if got := tab.Title(); got != tc.title {
			t.Fatalf("stored title changed: %q", got)
		}
	}
}

func TestWindowTitleCollapsesOnlyExactGeneratedPrefixes(t *testing.T) {
	m := newTestModel(t, 200, 24)
	m.ctxSpace = "default"
	if got := m.View().WindowTitle; got != "yoloctl" {
		t.Fatalf("default space with no tab: window title %q", got)
	}
	m.ctxSpace = "yolospace"
	if got := m.View().WindowTitle; got != "yoloctl⇢yolospace" {
		t.Fatalf("no tab: window title %q", got)
	}
	s, err := term.Start(term.Options{Argv: []string{"true"}, Rows: 20, Cols: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_ = s.Wait(5 * time.Second)
	tab := testTab(s, "", true)
	m.tabs.Add(tab)
	setTitle := func(title string) {
		t.Helper()
		if _, err := s.Write([]byte("\x1b]2;" + title + "\x07")); err != nil {
			t.Fatal(err)
		}
		if got := s.Title(); got != title {
			t.Fatalf("terminal title %q; want %q", got, title)
		}
	}
	for _, tc := range []struct{ title, want string }{
		{"space view", "yoloctl⇢yolospace · space view"},
		{"yoloctl — space view", "yoloctl⇢yolospace · space view"},
		{"yoloctl — yoloctl — yoloctl — chat", "yoloctl⇢yolospace · chat"},
		{"yoloctl · chat #space", "yoloctl⇢yolospace · chat #space"},
		{"yoloctl ·chat", "yoloctl⇢yolospace · yoloctl ·chat"},
		{"yoloctl⇢lab · yoloctl — chat #space", "yoloctl⇢yolospace · chat #space"},
		{"yoloctl⇢long-existing-space · chat", "yoloctl⇢yolospace · chat"},
		{"yoloctl⇢lab", "yoloctl⇢yolospace"},
		{"", "yoloctl⇢yolospace"},
		{"yoloctl", "yoloctl⇢yolospace"},
		{"yoloctl — yoloctl", "yoloctl⇢yolospace"},
		{"yoloctl — ", "yoloctl⇢yolospace"},
		{"yoloctl — yoloctl — ", "yoloctl⇢yolospace"},
		{"other yoloctl — chat", "yoloctl⇢yolospace · other yoloctl — chat"},
		{"chat · yoloctl⇢lab · logs", "yoloctl⇢yolospace · chat · yoloctl⇢lab · logs"},
		{"yoloctl — chat — yoloctl — x", "yoloctl⇢yolospace · chat — yoloctl — x"},
		{"yoloctl — Yoloctl — chat", "yoloctl⇢yolospace · Yoloctl — chat"},
		{"yoloctl - chat", "yoloctl⇢yolospace · yoloctl - chat"},
		{"yoloctl – chat", "yoloctl⇢yolospace · yoloctl – chat"},
		{"Yoloctl — chat", "yoloctl⇢yolospace · Yoloctl — chat"},
		{"yoloctl —chat", "yoloctl⇢yolospace · yoloctl —chat"},
		{"yoloctl —", "yoloctl⇢yolospace"},
		{"yoloctl —x", "yoloctl⇢yolospace · yoloctl —x"},
		{"Yoloctl⇢lab · chat", "yoloctl⇢yolospace · Yoloctl⇢lab · chat"},
		{"yoloctl→lab · chat", "yoloctl⇢yolospace · yoloctl→lab · chat"},
		{"yoloctl⇢not a space · chat", "yoloctl⇢yolospace · yoloctl⇢not a space · chat"},
		{"yoloctl⇢lab·chat", "yoloctl⇢yolospace · yoloctl⇢lab·chat"},
	} {
		setTitle(tc.title)
		stored := tab.Title()
		got := m.View().WindowTitle
		if got != tc.want {
			t.Errorf("%q: window title %q; want %q", tc.title, got, tc.want)
		}
		if tab.Title() != stored || s.Title() != tc.title {
			t.Fatalf("%q: stored title changed to %q", tc.title, tab.Title())
		}
		// A nested yoloctl reports its window title as this tab's title.
		setTitle(got)
		if again := m.View().WindowTitle; again != got {
			t.Errorf("%q: nested window title %q; want %q", tc.title, again, got)
		}
	}
	m.ctxSpace = "default"
	for _, title := range []string{"chat #space", "yoloctl · chat #space", "yoloctl⇢lab · chat #space"} {
		setTitle(title)
		if got := m.View().WindowTitle; got != "yoloctl · chat #space" {
			t.Errorf("default space with tab %q: window title %q", title, got)
		}
	}
	m.ctxSpace = "Default"
	setTitle("chat #space")
	if got := m.View().WindowTitle; got != "yoloctl⇢Default · chat #space" {
		t.Fatalf("space named Default: window title %q", got)
	}
}

func TestChatCtrlPForwardsThroughHostInput(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{{"", "\x10"}, {"\x1b[>3u", "\x1b[112;5u"}} {
		target := newKeyTerminal(t)
		if _, err := target.Write([]byte(tc.mode)); err != nil {
			t.Fatal(err)
		}
		for _, sequence := range []string{"\x10", "\x1b[112;5u"} {
			var decoder uv.EventDecoder
			n, event := decoder.Decode([]byte(sequence))
			key, ok := event.(uv.KeyPressEvent)
			if !ok || n != len(sequence) {
				t.Fatalf("decode: %d %#v", n, event)
			}
			if isPaletteKey(tea.KeyPressMsg(key), "ctrl+y") {
				t.Fatal("default palette consumes Ctrl+P")
			}
			got, err := childKey(target, tea.Key(key), false)
			if err != nil || string(got) != tc.want {
				t.Fatalf("Ctrl+P reaches child as %q (%v), want %q", got, err, tc.want)
			}
			if !isPaletteKey(tea.KeyPressMsg(key), "ctrl+p") {
				t.Fatal("custom palette binding must retain priority")
			}
		}
	}
}
