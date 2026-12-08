package chatui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func pressKey(m *Model, k tea.Key) { m.Update(tea.KeyPressMsg(k)) }

// The trip from the ticket: at the latest messages, open B, go back, a new
// message arrives, forward opens B again, back shows the updated latest.
// Being at the latest messages never drops the way forward.
func TestForwardSurvivesTheLatestMessages(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 30)
	m.showMessage(mid(5))
	if len(m.back) != 1 || len(m.fwd) != 0 {
		t.Fatalf("jump: back %d fwd %d", len(m.back), len(m.fwd))
	}
	m.View()
	press(m, tea.KeyEscape, 0)
	if !m.follow || len(m.back) != 0 || len(m.fwd) != 1 {
		t.Fatalf("back: follow %v back %d fwd %d", m.follow, len(m.back), len(m.fwd))
	}
	r.arrive("#space", 31, 31)
	m.View()
	if len(m.fwd) != 1 {
		t.Fatal("a new message at the latest dropped the way forward")
	}
	sideForward(m)
	if r.selectedID() != mid(5) || m.follow || len(m.back) != 1 || len(m.fwd) != 0 {
		t.Fatalf("forward: selected %q follow %v back %d fwd %d", r.selectedID(), m.follow, len(m.back), len(m.fwd))
	}
	m.View()
	press(m, tea.KeyEscape, 0)
	if !m.follow || m.messages[len(m.messages)-1].ID != mid(31) || len(m.fwd) != 1 {
		t.Fatalf("back again: follow %v last %q fwd %d", m.follow, m.messages[len(m.messages)-1].ID, len(m.fwd))
	}
}

// A new jump that is shown starts a new path; a jump that fails or is
// cancelled changes neither list.
func TestOnlyAShownJumpDropsTheWayForward(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 30)
	m.showMessage(mid(5))
	m.View()
	press(m, tea.KeyEscape, 0)
	if len(m.fwd) != 1 {
		t.Fatalf("fwd %d", len(m.fwd))
	}
	// Unloaded C: cancelled with Esc while it is fetched.
	m.showMessage("msg-900")
	if m.reference == nil {
		t.Fatal("no fetch for an unloaded message")
	}
	press(m, tea.KeyEscape, 0)
	if m.reference != nil || len(m.fwd) != 1 {
		t.Fatalf("cancel: reference %v fwd %d", m.reference != nil, len(m.fwd))
	}
	// Unloaded C again: its page fails.
	m.showMessage("msg-901")
	q := r.find("msg-901", "#space")
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Err: errors.New("server busy")})
	if len(m.fwd) != 1 || len(m.back) != 0 {
		t.Fatalf("failed jump: back %d fwd %d", len(m.back), len(m.fwd))
	}
	// A loaded C that is shown drops B.
	m.showMessage(mid(9))
	if r.selectedID() != mid(9) || len(m.fwd) != 0 || len(m.back) != 1 {
		t.Fatalf("new path: selected %q back %d fwd %d", r.selectedID(), len(m.back), len(m.fwd))
	}
}

// Forward to a place the chat no longer holds fetches it by its saved ID; a
// failed fetch keeps it for another try; a page without it drops it.
func TestForwardFetchesAGonePlace(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 30)
	gone := backEntry{channel: "#space", focus: focusMessages, at: position{anchorID: "msg-900", selectedID: "msg-900", picked: true}}
	m.appendForward(gone)
	cmd, ok := m.goForward()
	_ = cmd
	if !ok || m.reference == nil || m.reference.forward == nil {
		t.Fatal("forward to a gone place did not fetch it")
	}
	q := r.last()
	if !q.Window || q.Around != "msg-900" {
		t.Fatalf("request %+v", q)
	}
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Err: errors.New("server busy")})
	if len(m.fwd) != 1 || !m.follow {
		t.Fatalf("failed forward: fwd %d follow %v", len(m.fwd), m.follow)
	}
	m.goForward()
	q = r.last()
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Messages: msgs("#space", 800, 850)[:10]})
	if len(m.fwd) != 0 || len(m.back) != 0 {
		t.Fatalf("page without the target: back %d fwd %d", len(m.back), len(m.fwd))
	}
	m.appendForward(gone)
	m.goForward()
	q = r.last()
	page := msgs("#space", 890, 910)
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Messages: page})
	if r.selectedID() != "msg-900" || len(m.fwd) != 0 || len(m.back) != 1 {
		t.Fatalf("forward applied: selected %q back %d fwd %d", r.selectedID(), len(m.back), len(m.fwd))
	}
}

// Jump to latest, a channel chosen by hand and a reconnect drop both lists.
func TestHistoryDroppedByJumpToLatestChannelAndReconnect(t *testing.T) {
	for name, drop := range map[string]func(r *jumpRig){
		"jump to latest": func(r *jumpRig) { r.m.jumpToLatest() },
		"channel":        func(r *jumpRig) { r.m.chooseChannel("#other") },
		"reconnect":      func(r *jumpRig) { r.m.Update(ConnectionMsg{Connected: true}) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newJumpRig(t, "#space", "#other")
			m := r.m
			r.history("#space", 1, 30)
			m.showMessage(mid(5))
			m.showMessage(mid(9))
			m.View()
			press(m, tea.KeyEscape, 0)
			if len(m.back) != 1 || len(m.fwd) != 1 {
				t.Fatalf("setup: back %d fwd %d", len(m.back), len(m.fwd))
			}
			drop(r)
			if len(m.back) != 0 || len(m.fwd) != 0 {
				t.Fatalf("back %d fwd %d", len(m.back), len(m.fwd))
			}
		})
	}
}

// Ctrl+[ is Esc; the mouse's side buttons go back and forward. Ctrl+] is
// not a forward key (it means back in Your call).
func TestNavKeysAndSideButtons(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 30)
	m.showMessage(mid(5))
	m.View()
	pressKey(m, tea.Key{Code: '[', Mod: tea.ModCtrl})
	if !m.follow || len(m.fwd) != 1 {
		t.Fatalf("Ctrl+[: follow %v fwd %d", m.follow, len(m.fwd))
	}
	pressKey(m, tea.Key{Code: ']', Mod: tea.ModCtrl})
	if !m.follow || len(m.fwd) != 1 || len(m.back) != 0 {
		t.Fatalf("Ctrl+] moved: follow %v fwd %d back %d", m.follow, len(m.fwd), len(m.back))
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 5, Y: 5, Button: tea.MouseForward}))
	if r.selectedID() != mid(5) || len(m.back) != 1 {
		t.Fatalf("side forward: selected %q back %d", r.selectedID(), len(m.back))
	}
	m.View()
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 5, Y: 5, Button: tea.MouseBackward}))
	if !m.follow || len(m.fwd) != 1 {
		t.Fatalf("side back: follow %v fwd %d", m.follow, len(m.fwd))
	}
}

func navHit(m *Model, id string) (hit, bool) {
	for _, h := range m.hits {
		if h.area == hitNav && h.id == id {
			return h, true
		}
	}
	return hit{}, false
}

func navScreen(m *Model) string { return ansi.Strip(m.View().Content) }

// sideForward presses the mouse's forward button: with no forward key, it
// and the chip are the ways forward.
func sideForward(m *Model) {
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 5, Y: 5, Button: tea.MouseForward}))
}

// The chips: back on the message the jump landed on and before Jump to
// latest; forward after the link that was clicked, once back. Clicks on
// them move like the keys.
func TestNavChipsAppearWhereTheReaderLooks(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 29)
	m.Update(IncomingMsg{Message: Message{ID: mid(30), Channel: "#space", Nick: "peer", Account: "peer", Text: "about that", ReplyTo: mid(5), Replay: true}})
	if out := navScreen(m); strings.Contains(out, "‹") || strings.Contains(out, "›") {
		t.Fatalf("chips without history:\n%s", out)
	}
	// The click on msg 30's reply link to msg 5.
	m.pendingVia = &linkVia{key: "server:" + mid(30), to: mid(5), token: "reply"}
	m.showMessage(mid(5))
	out := navScreen(m)
	if !strings.Contains(out, strings.TrimSpace(navBackLong)) {
		t.Fatalf("no back chip on the target:\n%s", out)
	}
	if !strings.Contains(out, "‹ ─ ↓ Jump to latest") {
		t.Fatalf("no ‹ before Jump to latest:\n%s", out)
	}
	h, ok := navHit(m, "back")
	if !ok {
		t.Fatal("no back hit")
	}
	click(m, h.x0, h.y)
	out = navScreen(m)
	if !m.follow || !strings.Contains(out, strings.TrimSpace(navFwdLong)) || strings.Contains(out, strings.TrimSpace(navBackLong)) {
		t.Fatalf("after back: follow %v\n%s", m.follow, out)
	}
	h, ok = navHit(m, "forward")
	if !ok {
		t.Fatal("no forward hit")
	}
	// Its hover hint says what it does, as other controls' hints do (a
	// selected message's actions take the footer instead). There is no
	// forward key: Ctrl+] means back in Your call.
	m.Update(tea.MouseMotionMsg(tea.Mouse{X: h.x0, Y: h.y}))
	if out := navScreen(m); !strings.Contains(out, "› Forward") || !strings.Contains(out, "go to the message you left") || strings.Contains(out, "Ctrl+]") {
		t.Fatalf("no hover hint on the forward chip:\n%s", out)
	}
	click(m, h.x0, h.y)
	if r.selectedID() != mid(5) {
		t.Fatalf("forward chip: selected %q", r.selectedID())
	}
}

// On a narrow pane the long labels shorten, never covering the text.
func TestNavChipsShortenWhenNarrow(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	r.history("#space", 1, 20)
	m.showMessage(mid(5))
	out := navScreen(m)
	if strings.Contains(out, strings.TrimSpace(navBackLong)) || !strings.Contains(out, strings.TrimSpace(navBackShort)) {
		t.Fatalf("narrow back chip:\n%s", out)
	}
}

// A → B → C, back to B on a narrow pane: B's reply-link row is full, so its
// header carries both chips, shortened: ‹ back (to A) and › (to C).
func TestNavBothChipsOnOneHeaderWhenNarrow(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 18})
	r.history("#space", 1, 20)
	// C is long, so B's reply line quoting it fills the row.
	m.Update(IncomingMsg{Message: Message{ID: "msg-c", Channel: "#space", Nick: "peer", Account: "peer", Text: strings.Repeat("words ", 20), Replay: true}})
	m.Update(IncomingMsg{Message: Message{ID: mid(21), Channel: "#space", Nick: "peer", Account: "peer", Text: "B", ReplyTo: "msg-c", Replay: true}})
	r.history("#space", 22, 30)
	m.showMessage(mid(21))
	m.View()
	m.pendingVia = &linkVia{key: "server:" + mid(21), to: "msg-c", token: "reply"}
	m.showMessage("msg-c")
	m.View()
	press(m, tea.KeyEscape, 0)
	if r.selectedID() != mid(21) || len(m.back) != 1 || len(m.fwd) != 1 {
		t.Fatalf("at B: selected %q back %d fwd %d", r.selectedID(), len(m.back), len(m.fwd))
	}
	navScreen(m)
	b, okb := navHit(m, "back")
	f, okf := navHit(m, "forward")
	if !okb || !okf || b.y != f.y || f.x0 < b.x1 {
		t.Fatalf("both chips on one header: back %+v %v forward %+v %v\n%s", b, okb, f, okf, navScreen(m))
	}
}

// The forward chip follows a real click: the mouse opens the reply link,
// Esc goes back, and "› again" is on the clicked link's row.
func TestForwardChipFollowsAClickedLink(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 29)
	m.Update(IncomingMsg{Message: Message{ID: mid(30), Channel: "#space", Nick: "peer", Account: "peer", Text: "about that", ReplyTo: mid(5), Replay: true}})
	m.View()
	linkRow, x := -1, 0
	for i, row := range m.lastTranscript {
		if row.key != "server:"+mid(30) {
			continue
		}
		cells := 0
		for _, rn := range row.runs {
			if rn.Act.Kind == actReply && rn.Act.Value == mid(5) {
				linkRow, x = i, m.layout.transcriptX+cells+1 // a screen column
				break
			}
			cells += m.widthMethod.StringWidth(rn.Text)
		}
		if linkRow >= 0 {
			break
		}
	}
	if linkRow < 0 {
		t.Fatal("no reply link drawn")
	}
	y := m.layout.bodyTop + linkRow - m.scroll
	click(m, x, y)
	if r.selectedID() != mid(5) {
		t.Fatalf("the click did not open the replied message: %q", r.selectedID())
	}
	m.View()
	press(m, tea.KeyEscape, 0)
	navScreen(m)
	f, ok := navHit(m, "forward")
	if !ok {
		t.Fatalf("no forward chip after going back:\n%s", navScreen(m))
	}
	if f.y != m.layout.bodyTop+indexOfRow(m, "server:"+mid(30), mid(5))-m.scroll {
		t.Fatalf("forward chip on row %d, not the clicked link's row", f.y)
	}
}

// indexOfRow is the transcript row of key that links to id.
func indexOfRow(m *Model, key, id string) int {
	for i, row := range m.lastTranscript {
		if row.key == key && rowLinksTo(row, id) {
			return i
		}
	}
	return -1
}

// Ctrl+[ is Esc everywhere, also for an open panel. (The channel menu this
// opened is gone with the restyle; the help panel is another overlay.)
func TestCtrlBracketClosesAPanelLikeEsc(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.openOverlay(overlayState{kind: overlayHelp})
	if m.overlay == nil {
		t.Fatal("no panel")
	}
	pressKey(m, tea.Key{Code: '[', Mod: tea.ModCtrl})
	if m.overlay != nil {
		t.Fatal("Ctrl+[ did not close the panel")
	}
}

// Cases from the source review (archyAstra): a fetched jump keeps its
// clicked link, the second of two links keeps its chip, a completed move
// supersedes a pending jump, Ctrl+[ leaves the panel.
func reviewSourceLink(t *testing.T, r *jumpRig, id, body string) [][2]int {
	t.Helper()
	m := r.m
	m.Update(IncomingMsg{Message: Message{ID: "src", Channel: "#space", Nick: "author", Account: "author", Text: body, Replay: true}})
	m.View()
	cells := targetCells(m, actRef, id)
	if len(cells) == 0 {
		t.Fatal("missing source link")
	}
	return cells
}

func TestForwardChipAfterAFetchedJump(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 25)
	cells := reviewSourceLink(t, r, refTarget, "open "+sharedTarget)
	clickCell(m, cells[0])
	q := r.find(refTarget, "#space")
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Messages: []Message{{ID: refTarget, Channel: "#space", Nick: "peer", Text: "found"}}})
	m.View()
	if r.selectedID() != refTarget {
		t.Fatal("fetch did not land")
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if !m.follow || len(m.fwd) != 1 || len(targetCells(m, actRef, refTarget)) == 0 {
		t.Fatal("source did not return")
	}
	if _, ok := navHit(m, "forward"); !ok {
		t.Error("visible source link lost its Forward button after the server lookup")
	}
}

func TestForwardChipOnTheClickedOfTwoLinks(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 25)
	m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: "#space", Nick: "peer", Text: "short target", Replay: true}})
	cells := reviewSourceLink(t, r, refTarget, "first "+sharedTarget+"\nsecond "+sharedTarget)
	if len(cells) != 2 || cells[0][1] == cells[1][1] {
		t.Fatalf("expected two source rows: %v", cells)
	}
	clickCell(m, cells[1])
	m.View()
	if r.selectedID() != refTarget {
		t.Fatal("second link did not jump")
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	cells = targetCells(m, actRef, refTarget)
	h, ok := navHit(m, "forward")
	if !ok || h.y != cells[1][1] {
		t.Errorf("Forward y=%d; links on y=%d and y=%d, second clicked", h.y, cells[0][1], cells[1][1])
	}
	// A resize reflows the rows; the chip stays with the clicked link.
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 24})
	m.View()
	cells = targetCells(m, actRef, refTarget)
	if h, ok := navHit(m, "forward"); !ok || len(cells) != 2 || h.y != cells[1][1] {
		t.Errorf("after a resize: Forward %+v %v, links %v", h, ok, cells)
	}
}

func TestLaterMoveSupersedesAPendingJump(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 30)
	m.showMessage(mid(5))
	m.View()
	press(m, tea.KeyEscape, 0)
	m.View()
	m.showMessage(mid(900))
	q := r.find(mid(900), "#space")
	sideForward(m)
	m.View()
	if r.selectedID() != mid(5) {
		t.Fatalf("Forward did not show B, got %q", r.selectedID())
	}
	m.Update(WindowPageMsg{ID: q.ID, Channel: "#space", Messages: msgs("#space", 898, 902)})
	m.View()
	if r.selectedID() != mid(5) {
		t.Errorf("Forward showed B (005) but the older fetch moved it to %q", r.selectedID())
	}
}

// With the restyle, Ctrl+G moves the keyboard to the panel on the left
// instead of opening a channel picker; Ctrl+[ leaves it like Esc.
func TestCtrlBracketLeavesThePanelLikeEsc(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	for _, extended := range []bool{false, true} {
		pressKey(m, tea.Key{Code: 'g', Mod: tea.ModCtrl})
		if m.focus != focusPanel {
			t.Fatalf("Ctrl+G did not move to the panel: focus %v", m.focus)
		}
		if extended {
			pressKey(m, tea.Key{Code: '[', Mod: tea.ModCtrl})
		} else {
			press(m, tea.KeyEscape, 0)
		}
		if m.focus == focusPanel {
			t.Errorf("extended=%v left the keyboard on the panel", extended)
		}
	}
}

// Cases from the r2 source review (archyAstra): a wrapped link keeps its
// chip when the pane widens; forward supersedes a jump waiting for a join.
func TestForwardChipSurvivesAWrappedLinkReflow(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	r.history("#space", 1, 25)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 40})
	m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: "#space", Nick: "tester", Account: "tester", Text: "a long explanation about the tests", Replay: true}})
	cells := reviewSourceLink(t, r, refTarget, "first preview here: "+sharedTarget+"\nsecond preview here: "+sharedTarget)
	if len(cells) <= 2 {
		t.Fatalf("fixture: need a wrapped link; got cells %v", cells)
	}
	clickCell(m, cells[len(cells)-1])
	m.View()
	if r.selectedID() != refTarget {
		t.Fatal("click did not jump")
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if len(m.fwd) != 1 || !m.follow {
		t.Fatal("Esc did not return")
	}
	narrow := len(cells)
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	m.View()
	cells = targetCells(m, actRef, refTarget)
	if len(cells) != 2 {
		t.Fatalf("wide layout has %d source rows, want 2", len(cells))
	}
	chip, ok := navHit(m, "forward")
	if !ok || chip.y != cells[1][1] {
		t.Fatalf("two source links occupied %d rows before resize and %d after; clicked the second, forward history %d, found chip %v at y=%d, want y=%d", narrow, len(cells), len(m.fwd), ok, chip.y, cells[1][1])
	}
}

func TestForwardSupersedesAPendingJoinJump(t *testing.T) {
	m, _, actions := channelModel(t)
	for _, msg := range msgs("#space", 1, 30) {
		msg.Replay = true
		m.Update(IncomingMsg{Message: msg})
	}
	m.Update(IncomingMsg{Message: Message{ID: refMissing, Channel: "#build", Nick: "x", Text: "build message"}})
	m.Update(MembershipMsg{Channel: "#build", State: "left"})
	m.Update(IncomingMsg{Message: Message{ID: "source", Channel: "#space", Nick: "peer", Text: "see msgid:" + refMissing, Replay: true}})
	m.View()
	m.showMessage(mid(5))
	m.View()
	press(m, tea.KeyEscape, 0)
	m.View()
	if !m.follow || len(m.fwd) != 1 {
		t.Fatal("fixture: no forward to B")
	}
	cells := targetCells(m, actRef, refMissing)
	if len(cells) == 0 {
		t.Fatal("fixture: no link to #build")
	}
	clickCell(m, cells[0])
	m.View()
	if len(*actions) != 1 || (*actions)[0].Kind != "join" {
		t.Fatalf("fixture: missing join: %v", *actions)
	}
	sideForward(m)
	m.View()
	selected := func() string {
		if m.selected < 0 || m.selected >= len(m.messages) {
			return ""
		}
		return m.messages[m.selected].ID
	}
	if m.name != "#space" || selected() != mid(5) {
		t.Fatalf("fixture: Forward did not show B: %s %s", m.name, selected())
	}
	a := (*actions)[0]
	m.Update(MembershipMsg{Channel: a.Channel, State: "joined", ID: a.ID})
	m.Update(ControlMsg{ID: a.ID, Kind: "join", Channel: a.Channel, State: "confirmed"})
	m.View()
	if m.name != "#space" || selected() != mid(5) {
		t.Fatalf("Forward showed #space/%s; late JOIN moved reader to %s/%s", mid(5), m.name, selected())
	}
	if m.views[a.Channel].membership != "joined" {
		t.Fatalf("membership not updated")
	}
}

// Case from the r3 source review (archyAstra): two bare references to one
// message on successive lines, or one space apart; the first is clicked.
func TestForwardChipOnTheClickedOfTwoBareReferences(t *testing.T) {
	for _, tc := range []struct {
		name, separator string
		width           int
	}{
		{"separate source lines", "\n", 110},
		{"same source line, separated by a space", " ", 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newJumpRig(t, "#space")
			m := r.m
			r.history("#space", 1, 25)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 40})
			m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: "#space", Nick: "peer", Text: "short target", Replay: true}})
			cells := reviewSourceLink(t, r, refTarget, sharedTarget+tc.separator+sharedTarget)
			if len(cells) != 2 || cells[0][1] == cells[1][1] {
				t.Fatalf("fixture needs two distinct rows containing references: %v", cells)
			}
			clickCell(m, cells[0])
			m.View()
			if r.selectedID() != refTarget {
				t.Fatal("first click did not navigate")
			}
			press(m, tea.KeyEscape, 0)
			m.View()
			cells = targetCells(m, actRef, refTarget)
			if len(cells) != 2 || !m.follow || len(m.fwd) != 1 {
				t.Fatal("original view did not return")
			}
			wantY := cells[0][1]
			first := m.lastTranscript[m.scroll+wantY-m.layout.bodyTop]
			if runsWidth(m.widthMethod, first.runs)+2+m.widthMethod.StringWidth(navFwdShort) > m.transcriptWidth() {
				wantY = -1
				for i, row := range m.lastTranscript {
					if row.key == "server:src" && row.kind == rowHeader {
						wantY = i - m.scroll + m.layout.bodyTop
						break
					}
				}
				if wantY < 0 {
					t.Fatal("missing source header")
				}
			}
			chip, ok := navHit(m, "forward")
			if !ok || chip.y != wantY {
				t.Fatalf("clicked first reference at row %d, want chip at row %d; actual present=%v row=%d (last row of second reference: %d)", cells[0][1], wantY, ok, chip.y, cells[1][1])
			}
		})
	}
}

// Cases from the r4 source review (archyAstra): an earlier reference
// turning into a preview, or a drawing finishing above, keeps the chip.
func TestForwardChipStaysWhenAnEarlierReferenceLoads(t *testing.T) {
	r := newJumpRig(t, "#space", "#build")
	m := r.m
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	r.history("#space", 1, 20)
	m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: "#space", Nick: "peer", Text: "reviewed target", Replay: true}})
	cells := reviewSourceLink(t, r, refTarget, sharedMissing+" then "+sharedTarget)
	if len(cells) != 1 {
		t.Fatal("expected the clicked link on one physical row")
	}
	clickCell(m, cells[0])
	m.View()
	if r.selectedID() != refTarget {
		t.Fatal("click missed the target")
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if _, ok := navHit(m, "forward"); !ok {
		t.Fatal("forward chip missing before preview update")
	}
	// A normal incoming message in another joined channel resolves the first
	// reference while the reader stays on the same source message in #space.
	m.Update(IncomingMsg{Message: Message{ID: refMissing, Channel: "#build", Nick: "builder", Text: "a much longer preview than before", Replay: true}})
	m.View()
	clicked := targetCells(m, actRef, refTarget)
	if m.name != "#space" || len(clicked) != 1 || len(m.fwd) != 1 {
		t.Fatalf("source view after update: channel=%s clicked=%v forward entries=%d", m.name, clicked, len(m.fwd))
	}
	if chip, ok := navHit(m, "forward"); !ok || chip.y != clicked[0][1] {
		t.Fatalf("earlier preview loaded; clicked link still on row %d, forward entries %d, chip present=%v row=%d", clicked[0][1], len(m.fwd), ok, chip.y)
	}
}

func TestForwardChipStaysWhenAnEarlierDiagramFinishes(t *testing.T) {
	f := &fakeDiagrams{rows: 8}
	r := newJumpRig(t, "#space")
	m := r.m
	m.opts.Mermaid = f
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	r.history("#space", 1, 20)
	m.Update(IncomingMsg{Message: Message{ID: refTarget, Channel: "#space", Nick: "peer", Text: "reviewed target", Replay: true}})
	reviewSourceLink(t, r, refTarget, chatFence(1)+"\nsee "+sharedTarget)
	m.View()
	cells := targetCells(m, actRef, refTarget)
	if len(cells) != 1 {
		t.Fatalf("fixture: expected one visible link, got %v", cells)
	}
	clickCell(m, cells[0])
	m.View()
	if m.selected < 0 || m.messages[m.selected].ID != refTarget {
		t.Fatal("click missed the target")
	}
	press(m, tea.KeyEscape, 0)
	m.View()
	if _, ok := navHit(m, "forward"); !ok {
		t.Fatal("forward chip missing before drawing")
	}
	job := m.diagramActive
	if job == nil {
		t.Fatal("fixture: no pending diagram")
	}
	result := f.Render(t.Context(), job.key.source, job.key.width, job.method)
	_, next := m.Update(diagramResultMsg{job, result})
	settle(t, m, next)
	if drawings, _ := shownDiagrams(m); len(drawings) != 1 || f.count() != 1 {
		t.Fatalf("fixture: drawing did not finish: %v", drawings)
	}
	after := targetCells(m, actRef, refTarget)
	if len(after) != 1 || len(m.fwd) != 1 {
		t.Fatalf("clicked link/historical destination missing: %v, history=%d", after, len(m.fwd))
	}
	if chip, ok := navHit(m, "forward"); !ok || chip.y != after[0][1] {
		t.Fatalf("drawing ready; clicked link still on row %d; forward entries=%d chip present=%v at row %d", after[0][1], len(m.fwd), ok, chip.y)
	}
}

// rowLinksTo reports whether the row draws a link to message id.
func rowLinksTo(r transcriptRow, id string) bool {
	for _, run := range r.runs {
		if isLinkTo(run, id) {
			return true
		}
	}
	return false
}
