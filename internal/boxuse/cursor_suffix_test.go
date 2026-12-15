package boxuse

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/terminal"
)

func TestCursorSuffixRedraw(t *testing.T) {
	const home = "\x1b[2;3H"
	const line = "❯\u00a0wide 漢 👩‍💻"
	s := testState(t, "\x1b[2;1H"+line+home)
	base, _ := s.observe(0, Observation{})
	if got := base.CursorSuffixStyle; got != (CursorSuffixStyle{Row: 1, Start: 2, End: 12}) {
		t.Fatalf("initial suffix = %+v, screen = %q", got, base.Lines)
	}
	styled := home + "\x1b[1;2;7;38;5;245;48;2;4;5;6mwide 漢 👩‍💻\x1b[0m" + home
	applyText(t, s, styled)
	if timedOut, err := s.wait(context.Background(), base.Revision, 0, 0); timedOut || err != nil {
		t.Fatalf("style change did not wake wait: timed out = %v, error = %v", timedOut, err)
	}
	delta, current := s.observe(base.Revision, base)
	want := CursorSuffixStyle{Row: 1, Start: 2, End: 12, Style: CellStyle{
		Bold: true, Faint: true, Inverse: true,
		Foreground: "index:245", Background: "#040506",
	}}
	if delta.Full || len(delta.Changed) != 0 || !slices.Equal(base.Lines, current.Lines) || delta.CursorSuffixStyle != want {
		t.Fatalf("style-only delta = %+v, want suffix %+v", delta, want)
	}
	applyText(t, s, styled)
	repeat, _ := s.observe(current.Revision, current)
	if repeat.Revision != current.Revision || repeat.CursorSuffixStyle != want {
		t.Fatalf("unchanged redraw took a revision: %+v", repeat)
	}
	applyText(t, s, "\x1b]4;245;#112233\x1b\\")
	mapped, _ := s.observe(current.Revision, current)
	want.Style.Foreground = "#112233"
	if mapped.CursorSuffixStyle != want || mapped.Revision <= current.Revision || len(mapped.Changed) != 0 {
		t.Fatalf("palette-only delta = %+v, want suffix %+v", mapped, want)
	}
	applyText(t, s, home+"wide 漢 👩‍💻"+home)
	reset, _ := s.observe(0, Observation{})
	if reset.CursorSuffixStyle != base.CursorSuffixStyle || reset.Revision <= mapped.Revision {
		t.Fatalf("reset suffix = %+v, want %+v", reset.CursorSuffixStyle, base.CursorSuffixStyle)
	}
}

func TestCursorSuffixSnapshotHoldAndResize(t *testing.T) {
	const start = "\x1b[2;1H"
	s := testState(t, start+"\x1b[2me\u0301漢\x1b[0m"+start)
	base, _ := s.observe(0, Observation{})
	want := CursorSuffixStyle{Row: 1, End: 3, Style: CellStyle{Faint: true}}
	if base.CursorSuffixStyle != want {
		t.Fatalf("restored suffix = %+v, want %+v", base.CursorSuffixStyle, want)
	}
	applyText(t, s, "\x1b[?2026h"+start+"\x1b[38;2;1;2;3mnew\x1b[0m"+start)
	held, heldFull := s.observe(base.Revision, base)
	if !held.Holding || len(held.Changed) != 0 || held.CursorSuffixStyle != (CursorSuffixStyle{}) {
		t.Fatalf("held delta = %+v", held)
	}
	if err := s.apply(context.Background(), session.ViewEvent{EndHold: true}); err != nil {
		t.Fatal(err)
	}
	want.Style = CellStyle{Foreground: "#010203"}
	released, latest := s.observe(held.Revision, heldFull)
	if released.Holding || released.CursorSuffixStyle != want || len(released.Changed) != 1 {
		t.Fatalf("released delta = %+v, want suffix %+v", released, want)
	}
	for _, rows := range []int{8, maxRows + 1} {
		if err := s.apply(context.Background(), session.ViewEvent{Size: terminal.Geometry{Rows: rows, Cols: 60}}); err != nil {
			t.Fatal(err)
		}
		resized, next := s.observe(latest.Revision, latest)
		target := want
		if rows > maxRows {
			target = CursorSuffixStyle{}
		}
		if !resized.Full || resized.Truncated != (rows > maxRows) || resized.CursorSuffixStyle != target {
			t.Fatalf("resized screen = %+v, want suffix %+v", resized, target)
		}
		latest = next
	}
}

func TestCursorSuffixClearsOnHiddenCursorAndMarksPendingWrap(t *testing.T) {
	s := testState(t, "\x1b[2m"+strings.Repeat("a", 40)+"\x1b[0m")
	base, _ := s.observe(0, Observation{})
	if want := (CursorSuffixStyle{Start: 39, End: 40, PendingWrap: true, Style: CellStyle{Faint: true}}); base.CursorSuffixStyle != want {
		t.Fatalf("pending wrap suffix = %+v, want %+v", base.CursorSuffixStyle, want)
	}
	applyText(t, s, "\x1b[?25l")
	hidden, _ := s.observe(base.Revision, base)
	if hidden.Cursor.Visible || hidden.CursorSuffixStyle != (CursorSuffixStyle{}) || len(hidden.Changed) != 0 {
		t.Fatalf("hidden cursor delta = %+v", hidden)
	}
}

func TestReadCursorSuffixRejectsUncertainCells(t *testing.T) {
	for _, c := range []struct {
		name, styled, plain string
		col                 int
	}{
		{"cursor splits wide glyph", "\x1b[2m漢字", "漢字", 1},
		{"style splits grapheme", "\x1b[2me\x1b[0m\u0301", "e\u0301", 0},
		{"mixed interior space", "\x1b[2ma\x1b[0m \x1b[2mb", "a b", 0},
		{"unknown rendition", "\x1b[4:3mabc", "abc", 0},
		{"linked interior space", "\x1b[2ma\x1b]8;;https://example.test\x1b\\ \x1b]8;;\x1b\\b", "a b", 0},
		{"different text", "\x1b[2mabc", "axc", 0},
		{"other control", "\x1b[2ma\x1b[1Cb", "a b", 0},
		{"empty suffix", "\x1b[2mabc  ", "abc", 3},
		{"invalid color", "\x1b[38;2;1;2;256mabc", "abc", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := readCursorSuffix(c.styled, c.plain, cursor{Col: c.col}, 80, false); got != (CursorSuffixStyle{}) {
				t.Fatalf("unexpected suffix %+v", got)
			}
		})
	}
}

func TestCursorSuffixLinkRedraw(t *testing.T) {
	const home = "\x1b[1;3H"
	const open = "\x1b]8;;https://example.test\x1b\\"
	const close = "\x1b]8;;\x1b\\"
	s := testState(t, open+"x"+close+" \x1b[2ma b\x1b[0m"+home)
	base, _ := s.observe(0, Observation{})
	if want := (CursorSuffixStyle{Start: 2, End: 5, Style: CellStyle{Faint: true}}); base.CursorSuffixStyle != want {
		t.Fatalf("prefix link suppressed suffix: got %+v, want %+v", base.CursorSuffixStyle, want)
	}
	applyText(t, s, home+"\x1b[2m"+open+"a b"+close+"\x1b[0m"+home)
	delta, _ := s.observe(base.Revision, base)
	if delta.Full || delta.Revision <= base.Revision || len(delta.Changed) != 0 || delta.CursorSuffixStyle != (CursorSuffixStyle{}) {
		t.Fatalf("link did not clear the delta suffix: %+v", delta)
	}
	wire, err := json.Marshal(delta)
	if err != nil || strings.Contains(string(wire), `"cursor_suffix_style"`) {
		t.Fatalf("cleared suffix must be absent in the delta: %s (%v)", wire, err)
	}
}
