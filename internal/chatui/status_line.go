package chatui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// The chat's status message sits in the composer's separator line, in the
// byte counter's place: one message, grown left from the right edge to at
// most two thirds of the line, as "icon text ✕". The counter returns when it
// goes. A text too long for that room scrolls, like a clipped participant
// card (the same pauses and steps), for as long as it is shown; work in
// progress shows a spinner. When a message appears and goes is unchanged:
// ✕ and Esc remove it.

const (
	statusDismiss = " ✕ "
	// Ticks of marqueeStep: the pause before scrolling and at its end.
	statusHoldTicks = int(marqueeHold / marqueeStep)
	statusEndTicks  = int(marqueeEnd / marqueeStep)
)

var statusSpinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// statusAnim is the status message's scroll and spinner chain: it runs
// exactly while a message that scrolls or waits is shown, one tick per
// marqueeStep.
type statusAnim struct {
	gen     uint64
	key     string // the message, level and width the chain runs for
	steps   int    // graphemes to scroll until the end shows; 0 fits
	offset  int
	hold    int // ticks left to pause
	frame   int // spinner frame
	running bool
}

type statusTickMsg struct{ gen uint64 }

// statusAfter schedules a status tick; tests step the chain through it.
var statusAfter = tea.Tick

func statusTick(gen uint64) tea.Cmd {
	return statusAfter(marqueeStep, func(time.Time) tea.Msg { return statusTickMsg{gen} })
}

// noticeLook is the level's icon and colour, the same as the logs':
// info › in normal text, notice • in the label colour, done ✓ green,
// warning ! amber bold, error ✗ red bold, waiting a dim spinner.
func (m *Model) noticeLook() (string, spaceview.Style) {
	t := m.theme
	g := prettylog.DefaultGlyphs
	switch m.noticeLevel {
	case levelWait:
		return statusSpinner[m.status.frame%len(statusSpinner)], spaceview.Style{FG: t.Dim}
	case levelNotice:
		return g.Notice, spaceview.Style{FG: t.Label}
	case levelOK:
		return g.OK, spaceview.Style{FG: t.OK}
	case levelWarn:
		return g.Warn, spaceview.Style{FG: t.Warn, Bold: true}
	case levelError:
		return g.Error, spaceview.Style{FG: t.Bad, Bold: true}
	}
	return g.Info, spaceview.Style{FG: t.Text}
}

// statusTarget is the message text and the cells it may take on a line
// this wide: two thirds of the line less the icon, the spaces and ✕.
func (m *Model) statusTarget(w int, text string) marqueeTarget {
	icon, _ := m.noticeLook()
	// Two thirds of the line, but never less than a legible message: on a
	// narrow line the channel name gives way instead (composerDivider).
	limit := max(w*2/3, m.statusMinWidth())
	if _, avail := m.statusRoom(w); avail < limit {
		limit = avail
	}
	room := limit - m.widthMethod.StringWidth(" "+icon+" ") - 1 - m.widthMethod.StringWidth(statusDismiss)
	return marqueeTarget{channel: m.name, key: "status", text: text, width: max(room, 1)}
}

func (m *Model) statusText(st spaceview.Style) (string, []run) {
	text := oneLine(m.notice)
	marked := m.markLabels([]run{deco(text, st)})
	if len(marked) == 1 && marked[0].Text == text {
		return text, nil
	}
	var visible strings.Builder
	for _, r := range marked {
		visible.WriteString(r.Text)
	}
	return visible.String(), marked
}

// statusRoom is the channel name the separator line of width w shows beside
// the message and the cells it leaves the message. A narrow line shortens
// the name so the message stays readable, and the message never covers the
// name. Drawing and scheduling both use it, so a scroll is planned for the
// room it is drawn in.
func (m *Model) statusRoom(w int) (name string, avail int) {
	name = m.name
	used := func(n string) int { return m.widthMethod.StringWidth("─ " + n + " ") }
	if need := m.statusMinWidth(); w-used(name)-1 < need {
		if n := w - need - 1 - 3; n >= 2 {
			name = truncate(m.widthMethod, m.name, n, "…")
		}
	}
	return name, max(w-used(name)-1, 1)
}

// statusRuns draws the message for the separator line ending at cell w of
// row y and records the ✕ button.
func (m *Model) statusRuns(w, y int) []run {
	t := m.theme
	icon, st := m.noticeLook()
	style := spaceview.Style{FG: st.FG}
	text, marked := m.statusText(style)
	target := m.statusTarget(w, text)
	offset := 0
	if a := m.status; a.steps > 0 && a.key == m.statusKey() {
		offset = a.offset
	}
	content := []run{deco(target.text, style)}
	if marked != nil {
		content = m.markedStatusWindow(marked, target.width, offset, style)
	} else if m.widthMethod.StringWidth(target.text) > target.width {
		if offset > 0 {
			content[0].Text = marqueeWindow(m.widthMethod, target, offset)
		} else {
			content[0].Text = truncate(m.widthMethod, target.text, target.width, "…")
		}
	}
	bw := m.widthMethod.StringWidth(statusDismiss)
	runs := append([]run{deco(" "+icon+" ", st)}, content...)
	runs = append(runs, deco(" ", spaceview.Style{}))
	if _, room := m.statusRoom(w); runsWidth(m.widthMethod, runs)+bw <= room {
		m.trackFormatMarks(runs, w-bw-runsWidth(m.widthMethod, runs), y, room)
	}
	m.hits = append(m.hits, hit{x0: w - bw, x1: w, y: y, area: hitStatus, id: m.dismissID()})
	return append(runs, hoverRuns([]run{deco(statusDismiss, spaceview.Style{FG: t.Text, BG: t.Surface, Bold: true})}, m.hovered(hitStatus, 0, m.dismissID()))...)
}

// markedStatusWindow applies the scroll to the visible graphemes and retains
// the identity of each format marker for the footer's hover explanation.
func (m *Model) markedStatusWindow(runs []run, width, offset int, st spaceview.Style) []run {
	if offset == 0 {
		return m.clipMarked(runs, width)
	}
	for len(runs) > 0 && offset > 0 {
		g, _ := ansi.FirstGraphemeCluster(runs[0].Text, m.widthMethod)
		runs[0].Text = runs[0].Text[len(g):]
		if runs[0].Text == "" {
			runs = runs[1:]
		}
		offset--
	}
	if len(runs) == 0 {
		return []run{deco("…", st)}
	}
	return append([]run{deco("…", st)}, m.clipMarked(runs, width-1)...)
}

// dismissID names the ✕ of the message shown now: a click pressed on one
// message's ✕ and released after another replaced it dismisses nothing.
// statusMinWidth is the narrowest message worth drawing: icon, the fewest
// cells a scroll stays legible in plus its leading ellipsis, a space and ✕.
func (m *Model) statusMinWidth() int {
	icon, _ := m.noticeLook()
	return m.widthMethod.StringWidth(" "+icon+" ") + marqueeMin + 1 + 1 + m.widthMethod.StringWidth(statusDismiss)
}

// statusSteps is how far the composer message scrolls. Your call's footer
// draws its notice at a fixed position, even while the icon spins.
func (m *Model) statusSteps() int {
	if m.yourCall != nil {
		return 0
	}
	text, _ := m.statusText(spaceview.Style{})
	t := m.statusTarget(m.width, text)
	if m.widthMethod.StringWidth(t.text) <= t.width {
		return 0
	}
	return marqueeSteps(m.widthMethod, t)
}

func (m *Model) dismissID() string { return "dismiss:" + strconv.FormatUint(m.noticeSeq, 10) }

func (m *Model) statusKey() string {
	return fmt.Sprint(m.noticeSeq, "\x00", m.notice, "\x00", int(m.noticeLevel), "\x00", m.width, "\x00", m.name, "\x00", m.yourCall != nil)
}

// settleStatus runs after every update: a new message (or width) restarts
// the chain from the start; one that fits and does not wait runs none.
func (m *Model) settleStatus() tea.Cmd {
	a := &m.status
	key := ""
	if m.notice != "" && m.linkPrompt == nil && !m.compact() && !m.stoppedRecoveryShown() &&
		(m.yourCall == nil || m.noticeLevel == levelWait) {
		key = m.statusKey()
	}
	if key == a.key {
		return nil
	}
	a.gen++
	*a = statusAnim{gen: a.gen, key: key}
	if key == "" {
		return nil
	}
	a.steps = m.statusSteps()
	if a.steps == 0 && m.noticeLevel != levelWait {
		return nil
	}
	a.hold, a.running = statusHoldTicks, true
	return statusTick(a.gen)
}

// statusAdvance moves the spinner one frame and the text one step: pause
// at the start, step to the end, pause, back to the start, again.
func (m *Model) statusAdvance(msg statusTickMsg) tea.Cmd {
	a := &m.status
	if msg.gen != a.gen || !a.running || a.key != m.statusKey() {
		return nil
	}
	a.frame++
	if steps := m.statusSteps(); steps != a.steps {
		a.steps, a.offset, a.hold = steps, 0, statusHoldTicks // the room changed
	}
	if a.steps == 0 && m.noticeLevel != levelWait {
		a.running = false // it fits and does not spin: nothing to redraw
		return nil
	}
	if a.steps > 0 {
		switch {
		case a.hold > 0:
			a.hold--
		case a.offset < a.steps:
			a.offset++
			if a.offset == a.steps {
				a.hold = statusEndTicks
			}
		default:
			a.offset, a.hold = 0, statusHoldTicks
		}
	}
	return statusTick(a.gen)
}
