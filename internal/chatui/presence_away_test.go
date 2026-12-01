package chatui

import (
	"strings"
	"testing"
)

// /away and /back show in the channel as event lines, like a topic change
// (leogr, #ux m:RpEddTXoQWywjt88t18Ujw): "• leogr is away: going to sleep",
// "• leogr is back". The first roster is the room as it is, not a change.
func TestAwayAndBackShowAsEventLines(t *testing.T) {
	m, _ := restyleRoom(t, 120, 34)
	members := func(awaySol bool, reason string) []Member {
		return []Member{{Nick: "leogr", Account: "mh", Op: true}, {Nick: "yolo-cla", Account: "mc", Op: true},
			{Nick: "opus", Account: "mo", Away: true, AwayReason: "building named layouts"}, {Nick: "sol", Account: "ms", Away: awaySol, AwayReason: reason},
			{Nick: "archyAstra", Account: "ma", Away: true, AwayReason: "reviewing"}}
	}
	if out := view(m); strings.Contains(out, "is away") {
		t.Fatalf("the first roster made away lines:\n%s", out)
	}
	m.Update(MembersMsg{Channel: "#space", Members: members(true, "going to sleep")})
	if out := view(m); !strings.Contains(out, "• sol is away: going to sleep") {
		t.Fatalf("no away line:\n%s", out)
	}
	m.Update(MembersMsg{Channel: "#space", Members: members(false, "")})
	if out := view(m); !strings.Contains(out, "• sol is back") {
		t.Fatalf("no back line:\n%s", out)
	}
	m.Update(MembersMsg{Channel: "#space", Members: members(true, "")})
	out := view(m)
	if strings.Count(out, "• sol is away") != 2 || strings.Contains(out, "is away: \n") {
		t.Fatalf("an away without a reason:\n%s", out)
	}
	// Each person's line is their own, never folded with another's.
	two := members(false, "")
	two[1].Away, two[1].AwayReason = true, "at the gate"
	two[3].Away, two[3].AwayReason = true, "lunch"
	m.Update(MembersMsg{Channel: "#space", Members: members(false, "")})
	m.Update(MembersMsg{Channel: "#space", Members: two})
	out = view(m)
	if !strings.Contains(out, "• yolo-cla is away: at the gate") || !strings.Contains(out, "• sol is away: lunch") {
		t.Fatalf("two away lines:\n%s", out)
	}
}

// panelOf keeps each screen row up to the panel's divider, so a test of the
// panel does not read the messages beside it.
func panelOf(screen string) string {
	rows := strings.Split(screen, "\n")
	for i, row := range rows {
		if j := strings.Index(row, "│"); j >= 0 {
			rows[i] = row[:j]
		}
	}
	return strings.Join(rows, "\n")
}

// A participant's glyph has no dark square behind it and keeps a slot two
// cells wide, then one space, so names line up whether the glyph is one
// cell (●) or two (👤) (restyle part 7).
func TestParticipantGlyphsHaveNoTileAndNamesLineUp(t *testing.T) {
	m, _ := restyleRoom(t, 120, 34)
	m.View()
	cols := map[string]int{}
	for _, mem := range sortedMembers(m.members) {
		name, role := m.memberCard(mem, 28, 0)
		for _, r := range name {
			if r.Style.BG == m.theme.Raised {
				t.Fatalf("%s: a run on the raised tile: %+v", mem.Nick, r)
			}
		}
		w := m.identify(mem.Nick, mem.Account)
		col := 0
		for _, r := range name {
			if r.Act.Kind == actAuthor {
				break
			}
			col += m.widthMethod.StringWidth(r.Text)
		}
		cols[w.name] = col
		if got := m.widthMethod.StringWidth(role[0].Text) - m.widthMethod.StringWidth(strings.TrimLeft(role[0].Text, " ")); got != memberIndent && strings.TrimSpace(role[0].Text) != "" {
			t.Fatalf("%s: second row starts at %d, the name at %d", mem.Nick, got, memberIndent)
		}
	}
	if cols["leogr"] != memberIndent || cols["yolo-cla"] != memberIndent || cols["opus"] != memberIndent {
		t.Fatalf("names do not line up: %v (want %d)", cols, memberIndent)
	}
}
