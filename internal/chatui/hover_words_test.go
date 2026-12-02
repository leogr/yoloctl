package chatui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// The sample room is archyFable's restyle harness (design-chat-restyle,
// zz_restyle_frames_test.go.txt): five participants, three channels, one
// question, one pinned message.
func restyleID(n int) string { return fmt.Sprintf("11111111-1111-4111-8111-%012d", n) }

// restyleDay is today at 21:00: the room's day separator reads "Today" on
// any date the tests run ("Yesterday" would hold the word "Yes").
func restyleDay() time.Time {
	n := time.Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 21, 0, 0, 0, time.Local)
}

func restyleRoom(t *testing.T, w, h int) (*Model, *[]PinRequest) {
	t.Helper()
	var pinReqs []PinRequest
	m := New(Options{Space: "yolospace", Channel: "#space", Account: "mh", Nick: "leogr",
		Send: func(Outgoing) tea.Cmd { return nil },
		Pins: func(r PinRequest) tea.Cmd { pinReqs = append(pinReqs, r); return nil }})
	m.opts.Identities = map[string]Identity{
		"mh": {Name: "leogr", Nick: "leogr", Human: true},
		"mc": {Name: "yolo-cla", Nick: "yolo-cla", Box: true, Agent: "claude"},
		"mo": {Name: "opus", Nick: "opus", Box: true, Agent: "claude"},
		"ms": {Name: "sol", Nick: "sol", Box: true, Agent: "codex"},
		"ma": {Name: "archyAstra", Nick: "archyAstra", Box: true, Agent: "codex"},
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.Update(ConnectionMsg{Connected: true, ChannelPins: true, PinLink: 1})
	m.Update(CatalogMsg{Generation: 1, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#ux"}, {Name: "#build"}}, Applied: true})
	for _, c := range []string{"#space", "#ux", "#build"} {
		m.Update(MembershipMsg{Channel: c, State: "joined"})
	}
	members := []Member{{Nick: "leogr", Account: "mh", Op: true}, {Nick: "yolo-cla", Account: "mc", Op: true},
		{Nick: "opus", Account: "mo", Away: true, AwayReason: "building named layouts"}, {Nick: "sol", Account: "ms"},
		{Nick: "archyAstra", Account: "ma", Away: true, AwayReason: "reviewing"}}
	m.Update(MembersMsg{Channel: "#space", Members: members})
	m.Update(MembersMsg{Channel: "#ux", Members: members[:2]})
	m.Update(MembersMsg{Channel: "#build", Members: members[1:4]})
	m.Update(AgentsMsg{Agents: map[string]string{"mc": "claude", "mo": "claude", "ms": "codex", "ma": "codex"}})
	m.Update(TopicMsg{Channel: "#space", Text: "Now: AIRC v0.3.0 release + a build leogr can check. Then: UX iterations, then performance (memory, CPU, waiting).", By: "yolo-cla"})
	day := restyleDay()
	say := func(ch string, n int, account, nick, text, reply string, min int, pinned bool) {
		msg := Message{ID: restyleID(n), Channel: ch, Account: account, Nick: nick, Text: text, ReplyTo: reply, Time: day.Add(time.Duration(min) * time.Minute), Delivery: Confirmed}
		if ch == "#space" {
			msg.Replay = true
			msg.Pin = &PinSnapshot{Link: 1, Mark: chatstream.PinMark{Revision: 3, Pinned: pinned}}
		}
		m.Update(IncomingMsg{Message: msg})
	}
	say("#space", 1, "mc", "yolo-cla", "Board for tonight: named layouts merged, Activity waits its gate, Your call S2 in review. Gates: max two, ask me for a slot.", "", 1, true)
	say("#space", 2, "mo", "opus", "named layouts follow-ups r2 is ready for review: the chip cuts a long name so the command line keeps 40 cells.", "", 4, false)
	say("#space", 3, "ms", "sol", "@leogr the rebuild is done on my side. Shall I start the chat UI fixes gate now?\n\n```choices\nStart the gate now?\n- Yes\n- No, wait for opus\n```", "", 6, false)
	say("#space", 4, "mh", "leogr", "thanks, looks **much** faster than before", "", 9, false)
	say("#space", 5, "ma", "archyAstra", "Named layouts follow-ups r2: SOURCE ACCEPT. See the review for the three cases.", restyleID(2), 12, false)
	say("#ux", 20, "mc", "yolo-cla", "@leogr the restyle proposal is on its way.", "", 13, false)
	say("#build", 30, "ms", "sol", "gate start, slot 2", "", 14, false)
	say("#build", 31, "mo", "opus", "gate end, slot 1: PASS", "", 15, false)
	return m, &pinReqs
}

var sgr = regexp.MustCompile("\x1b\\[([0-9;:]*)m")

// underlinedText lists the underlined text of a drawn frame, one entry per
// contiguous underlined stretch of a line, as plain text.
func underlinedText(frame string) []string {
	var out []string
	for _, line := range strings.Split(frame, "\n") {
		on := false
		var cur strings.Builder
		flush := func() {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		}
		for len(line) > 0 {
			if loc := sgr.FindStringSubmatchIndex(line); loc != nil && loc[0] == 0 {
				for _, p := range strings.Split(line[loc[2]:loc[3]], ";") {
					switch p {
					case "4", "4:1":
						on = true
					case "24", "0", "", "4:0":
						if on {
							flush()
						}
						on = false
					}
				}
				line = line[loc[1]:]
				continue
			}
			if strings.HasPrefix(line, "\x1b") {
				// another escape (OSC, CSI non-SGR): skip to its end
				if i := strings.IndexAny(line[1:], "\x07m\\"); i >= 0 {
					line = line[i+2:]
					continue
				}
			}
			r := []rune(line)[0]
			if on {
				cur.WriteRune(r)
			}
			line = line[len(string(r)):]
		}
		flush()
	}
	return out
}

// hoverAdds is what the pointer at x, y underlines beyond what the frame
// underlines with the pointer at rest (a link is always underlined).
func hoverAdds(m *Model, x, y, restX, restY int) (added []string, left []string) {
	move(m, restX, restY)
	base := underlinedText(m.View().Content)
	move(m, x, y)
	hovered := underlinedText(m.View().Content)
	for _, seg := range hovered {
		if i := slices.Index(base, seg); i >= 0 {
			base = slices.Delete(slices.Clone(base), i, i+1)
			continue
		}
		added = append(added, seg)
	}
	move(m, restX, restY)
	before := underlinedText(m.View().Content)
	return added, before
}

func TestUnderlinedReadsTheFrame(t *testing.T) {
	got := underlinedText("a \x1b[4mword\x1b[24m b \x1b[1;4mtwo\x1b[0m\nnext")
	if !slices.Equal(got, []string{"word", "two"}) {
		t.Fatal(got)
	}
}

// Each kind of target underlines exactly its words when the pointer rests on
// it: no padding cell, no mark, no icon, and nothing anywhere else; nothing
// stays after the pointer leaves (restyle part 8).
func TestHoverUnderlinesOnlyTheTargetsWords(t *testing.T) {
	for _, size := range [][2]int{{120, 34}, {80, 30}} {
		w, h := size[0], size[1]
		for _, c := range []struct {
			find, want string
			panel      bool
		}{
			{"#ux", "#ux", true},
			{"yolo-cla", "yolo-cla", true}, // the @ before a name is a role mark
			{"Yes", "Yes", false},
			{"No, wait for opus", "No, wait for opus", false},
			{"Write a reply", "Write a reply", false},
			{"For me", "For me", false},
			{"Your call", "Your call", true},
			{"Pinned", "Pinned", true},
			{"opus  21:04", "opus", false},
		} {
			t.Run(fmt.Sprintf("%d/%s", w, c.want), func(t *testing.T) {
				m, _ := restyleRoom(t, w, h)
				m.View()
				x, y, ok := findCell(m, c.find)
				if c.panel {
					x, y, ok = findInPanel(m, c.find)
				}
				if !ok {
					t.Skipf("%q not on screen at %d columns", c.find, w)
				}
				rest := underlinedText(m.View().Content)
				added, after := hoverAdds(m, x+1, y, 0, h-1)
				if !slices.Equal(added, []string{c.want}) {
					t.Errorf("pointer on %q: hover underlined %q", c.find, added)
				}
				if !slices.Equal(after, rest) {
					t.Errorf("after the pointer left %q: %q, at rest %q", c.find, after, rest)
				}
			})
		}
	}
}

// findInPanel finds text left of the messages, in the panel.
func findInPanel(m *Model, text string) (int, int, bool) {
	for y, line := range screen(m) {
		col := strings.Index(line, text)
		if col < 0 {
			continue
		}
		if x := m.widthMethod.StringWidth(line[:col]); x < m.layout.transcriptX {
			return x, y, true
		}
	}
	return 0, 0, false
}

// cellOnRow finds text on screen row y, as a cell column.
func cellOnRow(m *Model, text string, y int) (int, bool) {
	rows := screen(m)
	if y >= len(rows) {
		return 0, false
	}
	col := strings.Index(rows[y], text)
	if col < 0 {
		return 0, false
	}
	return m.widthMethod.StringWidth(rows[y][:col]), true
}

// The bar's actions, a link and the top bar's channel follow the same rule:
// the icon before Reply, the padding and the ▾ stay plain.
func TestHoverUnderlinesOnlyTheWordsElsewhereToo(t *testing.T) {
	m, _ := restyleRoom(t, 120, 34)
	m.Update(IncomingMsg{Message: Message{ID: restyleID(6), Channel: "#space", Account: "ms", Nick: "sol", Text: "the log is at https://example.com/gate/log here", Time: time.Date(2026, 12, 1, 21, 20, 0, 0, time.Local), Delivery: Confirmed}})
	m.View()
	x, y, ok := findCell(m, "https://example.com/gate/log")
	if !ok {
		t.Fatal("no link on screen")
	}
	if added, _ := hoverAdds(m, x+1, y, 0, 33); len(added) > 0 {
		t.Errorf("link: hover underlined more: %q", added)
	}
	if x, ok := cellOnRow(m, "#space", 0); ok {
		if added, _ := hoverAdds(m, x+1, 0, 0, 33); len(added) > 1 || len(added) == 1 && added[0] != "#space" {
			t.Errorf("top bar: hover underlined %q", added)
		}
	}
	m.selectMessage(-1)
	m.View()
	for _, c := range []struct{ find, want string }{{"Copy reference", "Copy reference"}, {"Reply", "Reply"}} {
		x, y, ok := findCell(m, c.find)
		if !ok {
			t.Fatalf("no %q in the bar", c.find)
		}
		if added, _ := hoverAdds(m, x+1, y, 0, 33); !slices.Equal(added, []string{c.want}) {
			t.Errorf("bar %q: hover underlined %q", c.find, added)
		}
	}
}

var _ = time.Now
var _ = chatstream.PinEvent{}
var _ = tea.KeyEnter
