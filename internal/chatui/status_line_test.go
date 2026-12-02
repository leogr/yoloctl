package chatui

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func sepLineOf(m *Model) string {
	for _, line := range strings.Split(view(m), "\n") {
		if strings.HasPrefix(line, "─ ") {
			return line
		}
	}
	return ""
}

// The message takes the byte counter's place, ends right after its ✕, and
// the counter comes back when it goes; the footer keeps its hints.
func TestStatusMessageReplacesTheCounter(t *testing.T) {
	m, _ := readyModel()
	paste(m, "draft")
	if line := sepLineOf(m); !strings.HasSuffix(line, "─ 5 B ─") {
		t.Fatalf("counter: %q", line)
	}
	m.say(levelOK, "Copied 3 lines")
	line := sepLineOf(m)
	if !strings.HasSuffix(line, "✓ Copied 3 lines  ✕ ") || strings.Contains(line, "5 B") {
		t.Fatalf("message in the counter's place: %q", line)
	}
	lines := strings.Split(view(m), "\n")
	if footer := lines[len(lines)-1]; strings.Contains(footer, "Copied") {
		t.Fatalf("the footer no longer shows the message: %q", footer)
	}
	h, ok := hitWith(m, hitStatus, m.dismissID())
	if !ok {
		t.Fatal("no ✕")
	}
	clickAt(m, h.x0, h.y)
	if m.notice != "" || !strings.HasSuffix(sepLineOf(m), "─ 5 B ─") {
		t.Fatalf("✕ did not dismiss: %q %q", m.notice, sepLineOf(m))
	}
	m.say(levelError, "could not send")
	press(m, tea.KeyEscape, 0)
	if m.notice != "" {
		t.Fatal("Esc did not dismiss the message")
	}
}

// A message grows from the right edge to at most two thirds of the line,
// and never covers the channel name on a narrow line.
func TestStatusMessageWidthIsBounded(t *testing.T) {
	m, _ := readyModel()
	m.say(levelWarn, strings.Repeat("long warning text ", 10))
	line := sepLineOf(m)
	at := strings.Index(line, "!")
	if at < 0 || len([]rune(line[:at])) < 80/3-2 {
		t.Fatalf("more than two thirds: %q", line)
	}
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 12})
	if line := sepLineOf(m); !strings.HasPrefix(line, "─ #space ") || !strings.Contains(line, "✕") {
		t.Fatalf("narrow: %q", line)
	}
}

// A long message scrolls with the participant cards' timing, for as long
// as it is shown; a waiting message spins.
func TestStatusMessageScrollsAndSpins(t *testing.T) {
	var ticks []tea.Cmd
	old := statusAfter
	statusAfter = func(_ time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		cmd := func() tea.Msg { return fn(time.Time{}) }
		ticks = append(ticks, cmd)
		return cmd
	}
	t.Cleanup(func() { statusAfter = old })
	m, _ := readyModel()
	_, cmd := m.Update(tea.KeyPressMsg{}) // settle once with no message
	_ = cmd
	m.say(levelError, "could not send: the server refused the message because it is over 8 KiB")
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if cmd == nil || m.status.steps == 0 {
		t.Fatal("a long message starts no scroll")
	}
	start := sepLineOf(m)
	step := func(n int) {
		for range n {
			_, next := m.Update(statusTickMsg{gen: m.status.gen})
			if next == nil {
				t.Fatal("the chain stopped while the message shows")
			}
		}
	}
	step(statusHoldTicks + 3)
	if moved := sepLineOf(m); moved == start || !strings.Contains(moved, "…") {
		t.Fatalf("no scroll after the pause:\n%q\n%q", start, moved)
	}
	// To the end, the pause there, then one tick back to the start.
	step(m.status.steps - m.status.offset + statusEndTicks + 1)
	if m.status.offset != 0 || m.status.hold != statusHoldTicks {
		t.Fatalf("did not return to the start: offset %d", m.status.offset)
	}
	m.say(levelWait, "Joining #design…")
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if cmd == nil {
		t.Fatal("a waiting message runs no spinner")
	}
	first := sepLineOf(m)
	step(1)
	if sepLineOf(m) == first {
		t.Fatal("the spinner did not move")
	}
}

// The heads-up messages show as notice •, work in progress as waiting.
func TestStatusLevelsForHeadsUpAndWaiting(t *testing.T) {
	r := newJumpRig(t, "#space")
	m := r.m
	m.Update(ConnectionMsg{})
	m.lookupReference("missing", nil)
	if m.noticeLevel != levelNotice || !strings.Contains(m.notice, "disconnected") {
		t.Fatalf("heads-up: level %d %q", m.noticeLevel, m.notice)
	}
	m.Update(ConnectionMsg{Connected: true})
	m.lookupReference("missing", nil)
	if m.noticeLevel != levelWait {
		t.Fatalf("opening a message: level %d %q", m.noticeLevel, m.notice)
	}
}

// Cases from the source review (archyAstra): the quit warning disarms when
// dismissed, a click dismisses only its own message, narrow widths keep the
// message readable with ✕ where it is drawn, fitting static text goes idle.
func TestDismissingTheQuitWarningDisarmsQuit(t *testing.T) {
	m, _ := readyModel()
	paste(m, "unsent work")
	press(m, 'c', tea.ModCtrl)
	t.Logf("before click: %q", sepLineOf(m))
	h, ok := hitWith(m, hitStatus, m.dismissID())
	if !ok {
		t.Fatal("no dismiss button")
	}
	clickAt(m, h.x0+1, h.y)
	t.Logf("after click: %q, armed=%v", sepLineOf(m), m.quitArmed)
	cmd := press(m, 'c', tea.ModCtrl)
	if cmd != nil {
		if _, ok := cmd().(tea.QuitMsg); ok {
			t.Fatal("Ctrl+C after dismiss returns tea.QuitMsg with an unsent draft")
		}
	}
	if m.notice == "" {
		t.Fatal("missing fresh confirmation")
	}
}

func TestFittingStaticMessageGoesIdle(t *testing.T) {
	old := statusAfter
	t.Cleanup(func() { statusAfter = old })
	ticks := 0
	statusAfter = func(_ time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		ticks++
		return func() tea.Msg { return fn(time.Time{}) }
	}
	m, _ := readyModel()
	m.say(levelError, "Send failed")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	first := sepLineOf(m)
	if !strings.Contains(first, "Send failed") {
		t.Fatalf("warning missing from frame %q", first)
	}
	before := ticks
	for i := 0; i < 16 && m.status.running; i++ {
		m.Update(statusTickMsg{gen: m.status.gen})
		if line := sepLineOf(m); line != first {
			t.Fatalf("unexpected different line %q", line)
		}
	}
	if m.status.running {
		t.Fatalf("%d more scheduled ticks with identical frame %q", ticks-before, first)
	}
}

func TestWarningScrollsAtTheMinimumWidth(t *testing.T) {
	m, _ := readyModel()
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	paste(m, "draft")
	press(m, 'c', tea.ModCtrl)
	first := sepLineOf(m)
	if !strings.Contains(first, "✕") {
		t.Fatalf("no button in %q", first)
	}
	for i := 0; i < 160 && m.status.running; i++ {
		m.Update(statusTickMsg{gen: m.status.gen})
		if sepLineOf(m) != first {
			return
		}
	}
	t.Fatalf("all separator frames identical, steps=%d: %q; text=%q", m.status.steps, first, m.notice)
}

func TestDismissClickAppliesOnlyToItsMessage(t *testing.T) {
	m, _ := readyModel()
	m.say(levelOK, "Copied")
	sepLineOf(m)
	h, ok := hitWith(m, hitStatus, m.dismissID())
	if !ok {
		t.Fatal("missing target")
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: h.x0 + 1, Y: h.y})
	m.say(levelError, "Send failed")
	sepLineOf(m)
	m.Update(tea.MouseReleaseMsg{Button: tea.MouseLeft, X: h.x0 + 1, Y: h.y})
	if m.notice != "Send failed" {
		t.Fatal("release dismissed the replacement error")
	}
}

func TestLongChannelLeavesRoomForTheMessage(t *testing.T) {
	m := newJumpRig(t, "#release-engineering").m
	m.Update(tea.WindowSizeMsg{Width: 24, Height: 12})
	paste(m, "draft")
	press(m, 'c', tea.ModCtrl)
	line := sepLineOf(m)
	h, ok := hitWith(m, hitStatus, m.dismissID())
	t.Logf("separator=%q, dismiss hit=%v x=[%d,%d)", line, ok, h.x0, h.x1)
	if !strings.Contains(line, "!") || !strings.Contains(line, "✕") {
		t.Fatal("quit warning or its dismiss control missing from visible separator")
	}
}

// archyAstra's control: the scroll is planned for the room the message is
// drawn in after the channel name, so its end shows; widening the pane until
// it fits stops the ticks.
func TestStatusScrollsInTheRoomItIsDrawnIn(t *testing.T) {
	m := newJumpRig(t, "#release-engineering").m
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 16})
	m.say(levelError, "Message delivery failed")
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 16})
	if !m.status.running || m.status.steps == 0 {
		t.Fatalf("separator=%q steps=%d running=%v: a clipped message must scroll", sepLineOf(m), m.status.steps, m.status.running)
	}
	seen := strings.Contains(sepLineOf(m), "failed")
	for i := 0; i < 160 && !seen; i++ {
		m.Update(statusTickMsg{gen: m.status.gen})
		seen = strings.Contains(sepLineOf(m), "failed")
	}
	if !seen {
		t.Fatal("the last word of the error never becomes visible")
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 16})
	m.Update(statusTickMsg{gen: m.status.gen})
	if m.status.running || !strings.Contains(sepLineOf(m), "Message delivery failed") {
		t.Fatalf("separator=%q running=%v: a message that fits after widening must stop", sepLineOf(m), m.status.running)
	}
}

func TestStatusRetainsFormatMarkerAndClose(t *testing.T) {
	m, _ := readyModel()
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 14})
	m.say(levelWait, "Saved nickname a\u202Eb; reconnecting…")
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 14})
	for range statusHoldTicks + 10 {
		m.Update(statusTickMsg{gen: m.status.gen})
	}
	frame := view(m)
	if strings.ContainsRune(frame, '\u202E') || !strings.Contains(sepLineOf(m), "⟐") {
		t.Fatalf("format marker did not reach the scrolled divider: %q", sepLineOf(m))
	}
	var marker hit
	for _, h := range m.hits {
		if h.area == hitFormatMark && h.item == 0x202E {
			marker = h
		}
	}
	if marker.x1 == 0 {
		t.Fatal("visible marker has no hover target")
	}
	m.Update(tea.MouseMotionMsg{X: marker.x0, Y: marker.y})
	if frame := view(m); !strings.Contains(frame, "Hidden format character") || m.hoveredFormat() != 0x202E {
		t.Fatalf("hover did not explain the generated status marker: %s", frame)
	}
	h, ok := hitWith(m, hitStatus, m.dismissID())
	if !ok {
		t.Fatal("status has no close target")
	}
	clickAt(m, h.x0, h.y)
	if m.notice != "" {
		t.Fatalf("status close did not dismiss: %q", m.notice)
	}
}

func TestStatusKeepsYourCallNoticeInFooter(t *testing.T) {
	m, _ := yourCallModel(t)
	m.openYourCall()
	m.Update(ActionResultMsg{Text: "Copied the question"})
	lines := strings.Split(view(m), "\n")
	if !strings.Contains(lines[len(lines)-1], "Copied the question") {
		t.Fatalf("Your call lost its notice: %s", strings.Join(lines, "\n"))
	}
	if _, ok := hitWith(m, hitStatus, m.dismissID()); ok || m.status.running {
		t.Fatal("Your call should not have a composer status close target or timer")
	}
}

func TestStatusBrowserCancellationPreservesNotice(t *testing.T) {
	m, opened := confirmingLinkModel()
	t.Cleanup(m.CloseLinks)
	m.opts.ReadImage = func(ImageRequest) tea.Cmd { return nil }
	press(m, 'v', tea.ModCtrl)
	if m.imageRead == nil || m.noticeLevel != levelWait {
		t.Fatal("expected a pending clipboard read with a waiting notice")
	}
	press(m, 'o', tea.ModCtrl)
	if m.linkPrompt == nil {
		t.Fatal("no browser confirmation")
	}
	before, seq := m.notice, m.noticeSeq
	press(m, tea.KeyEscape, 0)
	if m.linkPrompt != nil || len(*opened) != 0 || m.notice != before || m.noticeSeq != seq {
		t.Fatalf("cancellation changed the notice or opened a browser: %q, opens=%d", m.notice, len(*opened))
	}
}

func TestStatusFormatHintLeavesReopenClickable(t *testing.T) {
	for _, width := range []int{80, 120} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			m, _ := readyModel()
			t.Cleanup(m.CloseLinks)
			reconnects := 0
			m.opts.Reconnect = func() tea.Cmd {
				reconnects++
				return nil
			}
			m.Update(tea.WindowSizeMsg{Width: width, Height: 18})
			m.Update(ConnectionMsg{Err: errors.New("peer A\u200bB")})
			for range statusHoldTicks + m.status.steps + 1 {
				view(m)
				for _, marker := range m.hits {
					if marker.area != hitFormatMark || marker.item != 0x200B {
						continue
					}
					m.Update(tea.MouseMotionMsg{X: marker.x0, Y: marker.y})
					frame := view(m)
					button, ok := hitWith(m, hitFooter, "reopen")
					if !ok || !strings.Contains(frame, "Hidden format character U+200B") {
						t.Fatalf("expected the marker explanation and Reopen:\n%s", frame)
					}
					clickAt(m, button.x0, button.y)
					if reconnects != 1 {
						t.Fatalf("Reopen issued %d reconnects", reconnects)
					}
					return
				}
				m.Update(statusTickMsg{gen: m.status.gen})
			}
			t.Fatal("no generated mark in the rendered status")
		})
	}
}

func TestStatusRepeatedWarningRewinds(t *testing.T) {
	m, copied := copyingModel(30, 24)
	t.Cleanup(m.CloseLinks)
	m.opts.Clipboard = "off"
	m.Update(IncomingMsg{Message: Message{ID: "c", Nick: "Ivy", Text: "```sh\necho hello\n```"}})
	refuseCopy := func() {
		t.Helper()
		buttons := copyButtons(m, "server:c")
		if len(buttons) != 1 {
			t.Fatalf("wanted one Copy button, saw %d", len(buttons))
		}
		click(m, buttons[0][0], buttons[0][1])
	}
	refuseCopy()
	first := sepLineOf(m)
	old := statusTickMsg{gen: m.status.gen}
	if !strings.Contains(first, "Host clip") || m.status.steps == 0 {
		t.Fatalf("expected a scrolling clipboard warning: %q", first)
	}
	for range statusHoldTicks + m.status.steps {
		m.Update(old)
	}
	if tail := sepLineOf(m); tail == first {
		t.Fatalf("the clipboard warning never scrolled: %q", tail)
	}

	refuseCopy()
	if line := sepLineOf(m); line != first || len(*copied) != 0 {
		t.Fatalf("expected a new refused copy from the start: %q, copies=%d", line, len(*copied))
	}
	m.Update(old)
	if m.status.hold != statusHoldTicks {
		t.Fatal("a tick from the old warning advanced the new one")
	}
}
