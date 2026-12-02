package chatui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// Restyle part 1: the panel is on the left, as wide as before, and every
// target in it and in the messages is where the frame draws it.
func TestRestylePanelIsOnTheLeft(t *testing.T) {
	for _, tc := range []struct{ width, panel int }{{120, 28}, {100, 28}, {80, 22}} {
		t.Run(fmt.Sprint(tc.width), func(t *testing.T) {
			r := newJumpRig(t, "#space", "#work")
			m := r.m
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 24})
			m.Update(MembersMsg{Members: []Member{{Nick: "sol", Account: "ms"}}})
			arrive(m, "a", "ms", "sol", "hello from the left panel layout")
			lines := strings.Split(view(m), "\n")
			if m.layout.transcriptX != tc.panel+1 || m.layout.panelX0 != 0 || m.layout.panelX1 != tc.panel {
				t.Fatalf("layout %+v, want the panel at 0..%d", m.layout, tc.panel)
			}
			if m.layout.transcriptWidth < 48 || m.layout.transcriptX+m.layout.transcriptWidth != tc.width {
				t.Fatalf("messages %d wide from %d at %d columns", m.layout.transcriptWidth, m.layout.transcriptX, tc.width)
			}
			for y := m.layout.bodyTop; y < m.layout.bodyTop+m.layout.bodyHeight; y++ {
				if cells := ansi.Strip(lines[y]); ansi.StringWidthWc(cells) <= tc.panel || !strings.HasPrefix(ansi.TruncateLeftWc(cells, tc.panel, ""), "│") {
					t.Fatalf("row %d has no divider at %d:\n%s", y, tc.panel, view(m))
				}
			}
			_, head := lineWith(t, m, "CHANNELS")
			_, people := lineWith(t, m, "PARTICIPANTS")
			if !strings.HasPrefix(head, " ▾ CHANNELS") || !strings.HasPrefix(people, " ▾ PARTICIPANTS") {
				t.Fatalf("the lists do not start at the left edge:\n%s", view(m))
			}

			// The second channel's row switches to it.
			x, y := hitFor(t, m, hitChannel, 1)
			if x != 0 {
				t.Fatalf("channel row starts at %d", x)
			}
			runCmd(click(m, x+3, y))
			if m.name != "#work" {
				t.Fatalf("clicking #work in the panel shows %s", m.name)
			}
			runCmd(click(m, x+3, y-1))
			if m.name != "#space" {
				t.Fatalf("clicking #space in the panel shows %s", m.name)
			}

			// A right click on the participant opens their card.
			view(m)
			px, py := hitFor(t, m, hitPanel, 0)
			m.Update(tea.MouseClickMsg{X: px + 4, Y: py, Button: tea.MouseRight})
			if m.overlay == nil || m.overlay.kind != overlayCard {
				t.Fatalf("right click on the participant opened %+v", m.overlay)
			}
			m.overlay = nil
		})
	}
}

// A drag in the messages copies the text under it: its columns follow the
// panel, which now comes first.
func TestRestyleDragSelectsAfterThePanel(t *testing.T) {
	for _, width := range []int{120, 80} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, copied := copyingModel(width, 24)
			m.Update(IncomingMsg{Message: Message{ID: "a", Nick: "sol", Account: "ms", Text: "copy exactly this text"}})
			view(m)
			x0, y0 := cellOf(t, m, "server:a", 0, 0)
			x1, y1 := cellOf(t, m, "server:a", 0, len("copy exactly")-1) // its last cell
			if x0 <= m.layout.panelX1 {
				t.Fatalf("the message starts at %d, inside the panel", x0)
			}
			runCmd(drag(m, x0, y0, x1, y1))
			if len(*copied) != 1 || (*copied)[0] != "copy exactly" {
				t.Fatalf("drag copied %q", *copied)
			}
		})
	}
}

// Under 80 columns no panel stands beside the messages; Ctrl+P opens the
// same panel over them from the left, and Esc closes it.
func TestRestyleNarrowPanelOpensFromTheLeft(t *testing.T) {
	r := newJumpRig(t, "#space", "#work")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.Update(MembersMsg{Members: []Member{{Nick: "sol", Account: "ms"}}})
	arrive(m, "a", "ms", "sol", "the messages stay under the panel")
	view(m)
	if m.layout.transcriptX != 0 || m.layout.transcriptWidth != 60 || strings.Contains(view(m), "PARTICIPANTS") {
		t.Fatalf("a panel is drawn beside the messages at 60 columns:\n%s", view(m))
	}
	press(m, 'p', tea.ModCtrl)
	frame := view(m)
	_, head := lineWith(t, m, "CHANNELS")
	_, people := lineWith(t, m, "PARTICIPANTS")
	if !m.rosterOverlay || !strings.HasPrefix(head, " ▾ CHANNELS") || !strings.HasPrefix(people, " ▾ PARTICIPANTS") {
		t.Fatalf("Ctrl+P did not open the panel at the left:\n%s", frame)
	}
	if m.layout.panelX0 != 0 || m.layout.panelX1 != 30 {
		t.Fatalf("the panel over the messages spans %d..%d", m.layout.panelX0, m.layout.panelX1)
	}
	x, y := hitFor(t, m, hitChannel, 1)
	runCmd(click(m, x+3, y))
	if m.name != "#work" {
		t.Fatalf("clicking #work in the panel over the messages shows %s", m.name)
	}
	press(m, 'p', tea.ModCtrl)
	if !m.rosterOverlay {
		press(m, 'p', tea.ModCtrl)
	}
	runCmd(press(m, tea.KeyEscape, 0))
	if m.rosterOverlay || strings.Contains(view(m), "PARTICIPANTS") {
		t.Fatalf("Esc left the panel open:\n%s", view(m))
	}
}

// Restyle part 2: the top bar is the space, the channel and its topic, and
// the state; a cut topic scrolls while the pointer is on it.
func TestRestyleTopBar(t *testing.T) {
	const topic = "Now: AIRC v0.3.0 release and a build leogr can check, then UX iterations"
	delays := marqueeDelays(t)
	m, _ := readyModel()
	m.opts.NoMotion = false
	for _, width := range []int{120, 80, 40} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		m.Update(TopicMsg{Text: ""})
		if header := strings.SplitN(view(m), "\n", 2)[0]; !strings.HasPrefix(header, " ◈ trial #space ") || strings.Contains(header, "·") || !strings.HasSuffix(header, "◉ LIVE ") {
			t.Fatalf("%d, no topic: %q", width, header)
		}
		m.Update(TopicMsg{Text: topic})
		header := strings.SplitN(view(m), "\n", 2)[0]
		if !strings.Contains(header, "#space · Now: AIR") || !strings.HasSuffix(header, "◉ LIVE ") {
			t.Fatalf("%d: %q", width, header)
		}
		if ansi.StringWidthWc(header) != width {
			t.Fatalf("%d: header is %d wide", width, ansi.StringWidthWc(header))
		}
	}

	// At 40 columns the topic is cut; the pointer on it scrolls it, and it
	// returns when the pointer leaves.
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	before := strings.SplitN(view(m), "\n", 2)[0]
	if !strings.Contains(before, "…") || m.layout.topicWidth == 0 {
		t.Fatalf("the topic is not cut at 40: %q", before)
	}
	_, cmd := m.Update(tea.MouseMotionMsg{X: m.layout.topicX + 1, Y: 0})
	for range 4 {
		if cmd == nil {
			t.Fatalf("no marquee tick on the topic (delays %v)", *delays)
		}
		_, cmd = m.Update(cmd())
	}
	scrolled := strings.SplitN(view(m), "\n", 2)[0]
	if scrolled == before || !strings.Contains(scrolled, "· …") {
		t.Fatalf("the topic did not scroll:\nbefore %q\nafter  %q", before, scrolled)
	}
	if underlined(m.View().Content, "AIRC") {
		t.Fatal("the topic is not a click target: it is never underlined")
	}
	m.Update(tea.MouseMotionMsg{X: m.layout.transcriptX + 2, Y: m.layout.bodyTop})
	if back := strings.SplitN(view(m), "\n", 2)[0]; back != before {
		t.Fatalf("the topic did not return:\nwant %q\ngot  %q", before, back)
	}
}

// Restyle part 3: under the channels the panel has a Your call row (open
// requests, "N?" while some are only not known) and, where the room has
// pins, a Pinned row; the participants heading carries the online and away
// counts, or a dim row under it at 22 cells.
func TestRestylePanelViewRowsAndCounts(t *testing.T) {
	m, sends := yourCallModel(t)
	m.Update(MembersMsg{Members: []Member{{Nick: "sol", Account: "sol"}, {Nick: "qa", Account: "mq", Away: true}}})
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
	_, row := lineWith(t, m, "Your call")
	if side, _, _ := strings.Cut(row, "│"); !strings.Contains(side, "⏳ Your call") || !strings.HasSuffix(strings.TrimRight(side, " "), "1") {
		t.Fatalf("the Your call row does not count the open question: %q", row)
	}
	if strings.Contains(view(m), "Pinned") {
		t.Fatal("a room without pins has no Pinned row")
	}
	_, heading := lineWith(t, m, "PARTICIPANTS")
	if !strings.Contains(heading, "2 · 1 away") {
		t.Fatalf("at 28 cells the heading carries the counts: %q", heading)
	}
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 30})
	y, heading := lineWith(t, m, "PARTICIPANTS")
	if lines := strings.Split(view(m), "\n"); strings.Contains(heading, "away") || !strings.Contains(lines[y+1], "2 online · 1 away") {
		t.Fatalf("at 22 cells the counts are on the row under the heading:\n%s", view(m))
	}

	// A click on the row opens Your call beside the panel; its row is the
	// selected one, and the top bar still names the channel.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	view(m)
	x, ry := hitForID(t, m, hitPanelView, panelYourCall)
	runCmd(click(m, x+3, ry))
	frame := view(m)
	if m.yourCall == nil || m.yourCall.left != 29 || !strings.Contains(frame, "QUESTIONS 1") {
		t.Fatalf("Your call did not open in the message area:\n%s", frame)
	}
	if header := strings.SplitN(frame, "\n", 2)[0]; !strings.Contains(header, "#space") || strings.Contains(header, "Your call") {
		t.Fatalf("the top bar names the channel: %q", header)
	}
	if _, row := lineWith(t, m, "Your call"); !strings.HasPrefix(row, "▌⏳ Your call") {
		t.Fatalf("the open view's row is not selected: %q", row)
	}
	// The detail's buttons are where they are drawn.
	bx, by := screenCell(t, m, "Close")
	runCmd(click(m, bx+1, by))
	if m.yourCall == nil || len(*sends) != 1 || (*sends)[0].Text != closeMarkText("done", refFor("q")) {
		t.Fatalf("Close beside the panel sent %+v", *sends)
	}
	// A channel row returns to the messages.
	cx, cy := hitFor(t, m, hitChannel, 1)
	runCmd(click(m, cx+3, cy))
	if m.yourCall != nil || m.name != m.order[1] {
		t.Fatalf("a channel click left Your call open or showed %s", m.name)
	}
}

// Restyle part 4: Pinned opens in the message area beside the panel; Esc
// or a channel row returns to the messages.
func TestRestylePinnedInTheMessageArea(t *testing.T) {
	m, requests := pinsView(true, false)
	m.Update(MembershipMsg{Channel: "#other", State: "joined"})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	view(m)
	x, y := hitForID(t, m, hitPanelView, panelPinned)
	runCmd(click(m, x+3, y))
	if m.overlay == nil || m.overlay.kind != overlayPinned || len(*requests) == 0 {
		t.Fatalf("the Pinned row did not open Pinned: %+v", m.overlay)
	}
	pinReply(m, (*requests)[len(*requests)-1], chatstream.PinEvent{Kind: "list", Revision: 3, Items: []chatstream.PinItem{
		{MsgID: firstPin, Sender: "qa", Snippet: "Release notes are final", Time: time.Unix(60, 0)},
	}})
	frame := view(m)
	hy, heading := lineWith(t, m, "PINNED IN #space 1")
	_, notes := lineWith(t, m, "Release notes are final")
	if hy != m.layout.bodyTop || !strings.Contains(heading, "│ PINNED IN") || !strings.Contains(notes, "│") {
		t.Fatalf("Pinned is not in the message area beside the panel:\n%s", frame)
	}
	if _, row := lineWith(t, m, "Pinned"); !strings.Contains(row, "▌⊡  Pinned") || !strings.Contains(strings.SplitN(row, "│", 2)[0], "1") {
		t.Fatalf("the Pinned row is not selected with its count: %q", row)
	}
	runCmd(press(m, tea.KeyEscape, 0))
	if m.overlay != nil {
		t.Fatal("Esc left Pinned open")
	}
	runCmd(click(m, x+3, y))
	cx, cy := hitFor(t, m, hitChannel, 1)
	runCmd(click(m, cx+3, cy))
	if m.overlay != nil || m.name != "#other" {
		t.Fatalf("a channel row did not leave Pinned for #other: %+v %s", m.overlay, m.name)
	}
}

func hitForID(t *testing.T, m *Model, area hitArea, id string) (int, int) {
	t.Helper()
	for _, h := range m.hits {
		if h.area == area && h.id == id {
			return h.x0, h.y
		}
	}
	t.Fatalf("no hit for area %d id %q", area, id)
	return 0, 0
}

// Restyle part 4: no channel menu. Ctrl+G moves the keyboard to the panel
// (↑↓ and Enter); under 80 columns it opens the panel over the messages,
// and Esc closes it again. A click on the top bar's channel does the same.
func TestRestyleCtrlGMovesToThePanel(t *testing.T) {
	r := newJumpRig(t, "#space", "#work")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	press(m, 'g', tea.ModCtrl)
	if m.overlay != nil || m.focus != focusPanel {
		t.Fatalf("Ctrl+G opened %+v, focus %v", m.overlay, m.focus)
	}
	if !strings.Contains(view(m), " ›#space") {
		t.Fatalf("the keyboard is not on the shown channel:\n%s", view(m))
	}
	press(m, tea.KeyDown, 0)
	if !strings.Contains(view(m), " ›#work") {
		t.Fatalf("Down did not move to #work:\n%s", view(m))
	}
	runCmd(press(m, tea.KeyEnter, 0))
	if m.name != "#work" || m.focus != focusComposer {
		t.Fatalf("Enter showed %s, focus %v", m.name, m.focus)
	}
	press(m, 'g', tea.ModCtrl)
	press(m, tea.KeyDown, 0) // past #work: Your call
	runCmd(press(m, tea.KeyEnter, 0))
	if m.yourCall == nil {
		t.Fatal("Enter on the Your call row did not open it")
	}
	m.closeYourCall()
	press(m, 'g', tea.ModCtrl)
	paste(m, "x")
	if m.focus != focusComposer || m.Draft() != "x" {
		t.Fatalf("typing did not return to the composer: focus %v draft %q", m.focus, m.Draft())
	}

	// Narrow: Ctrl+G and a click on #name open the panel over the messages.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	m.edit(m.editor.replace(0, len(m.editor.text), ""))
	press(m, 'g', tea.ModCtrl)
	if !m.rosterOverlay || m.focus != focusPanel || !strings.Contains(view(m), "PARTICIPANTS") {
		t.Fatalf("narrow Ctrl+G did not open the panel:\n%s", view(m))
	}
	runCmd(press(m, tea.KeyEscape, 0))
	if m.rosterOverlay || m.focus != focusComposer {
		t.Fatal("Esc left the panel open over the messages")
	}
	view(m)
	x, y := hitForID(t, m, hitTop, "channels")
	runCmd(click(m, x+1, y))
	if !m.rosterOverlay {
		t.Fatalf("a click on the channel did not open the panel:\n%s", view(m))
	}
	cx, cy := hitFor(t, m, hitChannel, 0)
	runCmd(click(m, cx+3, cy))
	if m.rosterOverlay || m.name != "#space" {
		t.Fatalf("choosing a channel left the panel over the messages: %v %s", m.rosterOverlay, m.name)
	}
}

// Restyle part 5: after a reconnect that missed messages the questions held
// before are not known: the panel reads "3?" (never 0), each row keeps its
// question, and one Load newer messages on the group's heading reads what
// was missed for all of them.
func TestRestyleYourCallAfterAGap(t *testing.T) {
	m, _ := yourCallModel(t)
	var reads []HistoryRequest
	m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { reads = append(reads, r); return nil }
	for i, prompt := range []string{"Ship it?", "Tag it?", "Merge it?"} {
		arriveIn(m, "#space", fmt.Sprint("q", i), "sol", "sol", question("human", prompt), t0.Add(time.Duration(i)*time.Minute))
	}
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(IncomingMsg{Message: Message{ID: "n1", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Time: t0.Add(time.Hour), Replay: true}})
	if open, _, unknown := m.yourCallCounts(); open != 0 || unknown != 3 {
		t.Fatalf("counts open %d unknown %d, want 0 and 3", open, unknown)
	}
	if _, row := lineWith(t, m, "Your call"); !strings.Contains(strings.SplitN(row, "│", 2)[0], "3?") {
		t.Fatalf("the panel row does not read 3?: %q", row)
	}
	m.openYourCall()
	list := strings.Join(listPart(m), "\n")
	for _, want := range []string{"STATUS NOT KNOWN 3", "Ship it?", "Tag it?", "Merge it?"} {
		if !strings.Contains(list, want) {
			t.Fatalf("missing %q in the list:\n%s", want, list)
		}
	}
	if strings.Contains(list, "newer messages are not loaded") {
		t.Fatalf("rows lost their question:\n%s", list)
	}
	// The heading's own Load newer (the detail offers it too).
	y, line := lineWith(t, m, "STATUS NOT KNOWN 3 · Load newer")
	x := ansi.StringWidthWc(line[:strings.Index(line, "Load newer")])
	runCmd(click(m, x+2, y))
	// One read at a time; each ends with what arrived after the gap.
	for i := 0; i < len(reads) && i < 5; i++ {
		r := reads[i]
		m.Update(WindowPageMsg{Channel: r.Channel, ID: r.ID, Messages: []Message{{ID: "n1", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Time: t0.Add(time.Hour)}}})
	}
	if len(reads) != 3 {
		t.Fatalf("one press read %d questions' messages, want 3: %+v", len(reads), reads)
	}
}

// A question closed with a status mark says so in the channel, where its
// answers were; no answer is offered any more.
func TestRestyleClosedQuestionInTheChannel(t *testing.T) {
	for _, outcome := range []string{"done", "dismissed"} {
		t.Run(outcome, func(t *testing.T) {
			m, _ := yourCallModel(t)
			arriveIn(m, "#space", "q", "sol", "sol", question("human", "Ship it?"), t0)
			if !strings.Contains(view(m), " Yes ") {
				t.Fatal("the open question offers its answers")
			}
			arriveIn(m, "#space", "c", "sol", "sol", "Shipped.\n\n"+closeMarkText(outcome, refFor("q")), t0.Add(time.Minute))
			frame := view(m)
			want := "closed · ✓ Done · sol"
			if outcome == "dismissed" {
				want = "closed · — Dismissed · sol"
			}
			if !strings.Contains(frame, want) || strings.Contains(frame, " Yes ") || strings.Contains(frame, "Write a reply") {
				t.Fatalf("the closed question still offers answers or misses %q:\n%s", want, frame)
			}
		})
	}
}

// One Load newer messages with the host's rule for history requests: one
// waiting request, a second refused. The scans go one after another, so
// none is refused and every question is read (archyFable, finding 4).
func TestRestyleLoadAllNewerOneRequestAtATime(t *testing.T) {
	m, _ := yourCallModel(t)
	var waiting *HistoryRequest
	refused := 0
	m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd {
		return func() tea.Msg {
			if waiting != nil {
				refused++
				return WindowPageMsg{Channel: r.Channel, ID: r.ID, Err: errors.New("another history request is queued")}
			}
			waiting = &r
			return nil
		}
	}
	for i, prompt := range []string{"Ship it?", "Tag it?", "Merge it?"} {
		arriveIn(m, "#space", fmt.Sprint("q", i), "sol", "sol", question("human", prompt), t0.Add(time.Duration(i)*time.Minute))
	}
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(IncomingMsg{Message: Message{ID: "n1", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Time: t0.Add(time.Hour), Replay: true}})
	m.openYourCall()
	y, line := lineWith(t, m, "STATUS NOT KNOWN 3 · Load newer")
	x := ansi.StringWidthWc(line[:strings.Index(line, "Load newer")])
	var run func(cmd tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case nil:
		case tea.BatchMsg:
			for _, c := range msg {
				run(c)
			}
		default:
			_, next := m.Update(msg)
			run(next)
		}
	}
	run(click(m, x+2, y))
	asked := map[string]bool{}
	for range 3 {
		if waiting == nil {
			break
		}
		r := *waiting
		asked[r.After] = true
		waiting = nil
		// The room answers with what arrived after the gap: the scan ends.
		_, next := m.Update(WindowPageMsg{Channel: r.Channel, ID: r.ID, Messages: []Message{{ID: "n1", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Time: t0.Add(time.Hour)}}})
		run(next)
	}
	if refused != 0 || len(asked) != 3 {
		t.Fatalf("one press read %d questions, %d refused (%v)", len(asked), refused, asked)
	}
	if open, _, unknown := m.yourCallCounts(); unknown != 0 || open != 3 {
		t.Fatalf("after the reads: open %d, not known %d", open, unknown)
	}
}

// Hidden characters in the topic are marks at rest (with their hover hint)
// and while it scrolls: never raw in the frame (archyFable, finding 5).
func TestRestyleTopicFormatMarks(t *testing.T) {
	m, _ := readyModel()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(TopicMsg{Text: "⟐" + wordJoiner + "Release"})
	x, y := screenCell(t, m, "⟐⟐Release")
	assertFormatHover(t, m, x+1, y, "U+200B")

	delays := marqueeDelays(t)
	m.opts.NoMotion = false
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
	m.Update(TopicMsg{Text: "deploy \u202eevil\u202c then the gate" + wordJoiner + " and the long tail of the topic"})
	view(m)
	_, cmd := m.Update(tea.MouseMotionMsg{X: m.layout.topicX + 1, Y: 0})
	for range 8 {
		if cmd == nil {
			t.Fatalf("no marquee tick (delays %v)", *delays)
		}
		_, cmd = m.Update(cmd())
	}
	raw := m.View().Content
	if strings.ContainsAny(raw, "\u202e\u202c"+wordJoiner) {
		t.Fatalf("the scrolled topic sent a hidden character raw: %q", strings.SplitN(raw, "\n", 2)[0])
	}
	if header := strings.SplitN(view(m), "\n", 2)[0]; !strings.Contains(header, "⟐") || !strings.Contains(header, "· …") {
		t.Fatalf("the scrolled topic lost its marks: %q", header)
	}
}
