package chatimage

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi/kitty"
)

func tile(r, c int) string { return ph + string(kitty.Diacritic(r)) + string(kitty.Diacritic(c)) }

func TestFilterLineAdmitsOnlyTheSessionsPlacement(t *testing.T) {
	p := Placement{ID: 0x010203, Rows: 2, Cols: 3}
	link := "\x1b]8;;https://example.org\x1b\\"
	good := "x " + rgb(p.ID) + tile(0, 0) + tile(0, 2) + "\x1b[0m " + link + "y\x1b]8;;\x1b\\"
	if got := FilterLine(good, []Placement{p}); got != good {
		t.Fatalf("valid cells changed:\n%q\n%q", got, good)
	}
	for name, bad := range map[string]string{
		"other id":         rgb(0x0a0b0c) + tile(0, 0),
		"no colour":        tile(0, 0),
		"palette colour":   "\x1b[38;5;196m" + tile(0, 0),
		"row outside":      rgb(p.ID) + tile(2, 0),
		"column outside":   rgb(p.ID) + tile(0, 3),
		"missing marks":    rgb(p.ID) + ph,
		"one mark":         rgb(p.ID) + ph + string(kitty.Diacritic(0)),
		"id byte mark":     rgb(p.ID) + tile(0, 0) + string(kitty.Diacritic(1)),
		"unknown mark":     rgb(p.ID) + ph + "̀̅",
		"reset colour":     rgb(p.ID) + "\x1b[0m" + tile(0, 0),
		"default fg after": rgb(p.ID) + "\x1b[39m" + tile(0, 0),
	} {
		got := FilterLine("a"+bad+"b", []Placement{p})
		if strings.ContainsRune(got, Placeholder) || !strings.HasPrefix(got, "a") || !strings.HasSuffix(got, " b") {
			t.Errorf("%s: %q", name, got)
		}
	}
	// A session without a registered preview shows no placeholder at all.
	if got := FilterLine(good, nil); strings.ContainsRune(got, Placeholder) {
		t.Fatalf("unregistered session kept a placeholder: %q", got)
	}
	// Width is kept: one inert cell per placeholder cell.
	if got := FilterLine("|"+tile(0, 0)+tile(0, 1)+"|", nil); got != "|  |" {
		t.Fatalf("width changed: %q", got)
	}
}

func TestRegistryIsPerOwnerAndRecordsChips(t *testing.T) {
	l := NewLedger()
	r := NewRegistry(l)
	a, b := new(int), new(int)
	r.Activate(a, Placement{ID: 7, Rows: 1, Cols: 1, Token: "t7"}, "[file a.png · 1 KiB]", 1)
	if len(r.Active(b)) != 0 {
		t.Fatal("another owner inherited the preview")
	}
	if ps := r.Active(a); len(ps) != 1 || ps[0].ID != 7 {
		t.Fatalf("active %v", ps)
	}
	if l.Chip(7) != "[file a.png · 1 KiB]" {
		t.Fatal("chip not recorded")
	}
	// At the limit the oldest goes first.
	if ev, _ := r.Activate(a, Placement{ID: 8, Rows: 1, Cols: 1, Token: "t8"}, "[file b.png · 1 KiB]", 1); len(ev) != 1 || ev[0].ID != 7 {
		t.Fatalf("evicted %v", ev)
	}
	if ps := r.Active(a); len(ps) != 1 || ps[0].ID != 8 {
		t.Fatal("one preview per owner at limit 1")
	}
	r.Release(a)
	if len(r.Active(a)) != 0 {
		t.Fatal("released preview still active")
	}
	if l.Chip(8) != "[file b.png · 1 KiB]" {
		t.Fatal("copy provenance lost on release")
	}
	for _, bad := range []Placement{{ID: 0, Rows: 1, Cols: 1}, {ID: 1 << 24, Rows: 1, Cols: 1}, {ID: 9}} {
		r.Activate(b, bad, "x", 3)
		if len(r.Active(b)) != 0 {
			t.Fatalf("invalid placement %+v accepted", bad)
		}
	}
}

// With a limit of 3 an owner keeps three previews, oldest first; a token
// releases only its own, and a fourth evicts the oldest.
func TestRegistryKeepsUpToTheLimit(t *testing.T) {
	r := NewRegistry(NewLedger())
	a := new(int)
	for id := uint32(1); id <= 3; id++ {
		if ev, _ := r.Activate(a, Placement{ID: id, Rows: 1, Cols: 1, Token: string(rune('a' + id))}, "c", 3); len(ev) != 0 {
			t.Fatalf("evicted %v below the limit", ev)
		}
	}
	if _, ok := r.ReleaseToken(a, "stale"); ok {
		t.Fatal("an unknown token released something")
	}
	if p, ok := r.ReleaseToken(a, "c"); !ok || p.ID != 2 {
		t.Fatalf("release by token %v %v", p, ok)
	}
	r.Activate(a, Placement{ID: 4, Rows: 1, Cols: 1, Token: "e"}, "c", 3)
	ev, _ := r.Activate(a, Placement{ID: 5, Rows: 1, Cols: 1, Token: "f"}, "c", 3)
	if len(ev) != 1 || ev[0].ID != 1 {
		t.Fatalf("evicted %v, want the oldest", ev)
	}
	var ids []uint32
	for _, p := range r.Active(a) {
		ids = append(ids, p.ID)
	}
	if len(ids) != 3 || ids[0] != 3 || ids[1] != 4 || ids[2] != 5 {
		t.Fatalf("active %v", ids)
	}
}

// With several placements live, each admits only its own cells; a forged
// ID, a cell outside its own size, or a released placement shows nothing.
func TestFilterLineWithSeveralPlacements(t *testing.T) {
	p, q := Placement{ID: 0x010203, Rows: 2, Cols: 2}, Placement{ID: 0x0a0b0c, Rows: 1, Cols: 4}
	ps := []Placement{p, q}
	good := rgb(p.ID) + tile(1, 1) + rgb(q.ID) + tile(0, 3)
	if got := FilterLine(good, ps); got != good {
		t.Fatalf("valid cells changed: %q", got)
	}
	for name, bad := range map[string]string{
		"forged id":          rgb(0x111111) + tile(0, 0),
		"p's cell outside":   rgb(p.ID) + tile(0, 3),
		"q's row outside":    rgb(q.ID) + tile(1, 0),
		"released placement": rgb(0x0d0e0f) + tile(0, 0),
	} {
		if got := FilterLine(bad, ps); strings.ContainsRune(got, Placeholder) {
			t.Errorf("%s kept a placeholder: %q", name, got)
		}
	}
}

// Malformed escapes cannot hide placeholder cells (review step 3 F2).
func TestFilterLineScansEscapesStrictly(t *testing.T) {
	p := Placement{ID: 0x010203, Rows: 1, Cols: 1}
	cell := rgb(p.ID) + tile(0, 0)
	for name, row := range map[string]string{
		"control":           "a" + tile(0, 0) + "Z",
		"bare ESC":          "a\x1b" + tile(0, 0) + "Z",
		"unfinished CSI":    "a\x1b[" + tile(0, 0) + "Z",
		"CSI params":        "a\x1b[38;2" + tile(0, 0) + "Z",
		"unterminated OSC":  "a\x1b]8;;x" + tile(0, 0) + "Z",
		"OSC ESC not ST":    "a\x1b]8;;x\x1b" + tile(0, 0) + "Z",
		"ESC then non-text": "a\x1b\x01" + tile(0, 0) + "Z",
	} {
		if got := FilterLine(row, nil); strings.ContainsRune(got, Placeholder) {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Well-formed sequences still pass through and still set the colour.
	ok := "\x1b]8;;https://example.org\x1b\\" + cell + "\x1b]8;;\x07"
	if got := FilterLine(ok, []Placement{p}); got != ok {
		t.Fatalf("well-formed row changed: %q", got)
	}
}

func TestNeutralizeTextForChrome(t *testing.T) {
	for in, want := range map[string]string{
		"plain title":                       "plain title",
		"T" + tile(0, 0) + tile(0, 1) + "Z": "T  Z",
		"bare" + ph:                         "bare ",
		"url/" + tile(1, 2) + "?q":          "url/ ?q",
	} {
		if got := NeutralizeText(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

// A shown preview's rows come back as they are, and the cells cost no
// allocation: a row of 40 kept cells allocates as one of 1 (its colour
// escapes are parsed either way), and a row with cleared cells is copied
// once.
func TestFilterLineCopiesOnlyRowsItChanges(t *testing.T) {
	p := Placement{ID: 0x010203, Rows: 1, Cols: 40}
	ps := []Placement{p}
	row := func(cells int) string {
		s := "text " + rgb(p.ID)
		for c := 0; c < cells; c++ {
			s += tile(0, c)
		}
		return s + "\x1b[39m more text"
	}
	one, forty := row(1), row(40)
	if got := FilterLine(forty, ps); got != forty {
		t.Fatalf("a kept row changed: %q", got)
	}
	allocs := func(line string, ps []Placement) float64 {
		return testing.AllocsPerRun(100, func() { _ = FilterLine(line, ps) })
	}
	base := allocs(one, ps)
	if a := allocs(forty, ps); a != base {
		t.Fatalf("40 kept cells: %.0f allocations, 1 kept cell: %.0f", a, base)
	}
	if a := allocs(forty, nil); a != base+1 {
		t.Fatalf("40 cleared cells: %.0f allocations, want %.0f", a, base+1)
	}
}
