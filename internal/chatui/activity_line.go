package chatui

import (
	"strings"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// ActivityOutcome is how the yoloctl operation an Activity line reports
// ended, or that it still runs; the marks are the audit view's
// (yoloctl activity).
type ActivityOutcome int

const (
	ActivityDone        ActivityOutcome = iota + 1 // ✓
	ActivityFailed                                 // ✗, with an Activity chip
	ActivityRunning                                // ◓
	ActivityInterrupted                            // !
)

// Activity is one of yoloctl's activity records in a channel: the
// operation's one-line sentence and its ID. Only the verified stream may set
// it, from the room server's own records (ticket
// feat-chat-stream-system-events); nothing sets it yet, so no Activity line
// shows in a room today. A message that carries it is drawn as one dim line:
// no sender, no glyph, no "System" (restyle part 9).
type Activity struct {
	Outcome   ActivityOutcome
	Sentence  string
	Operation string
}

// activityChipLabel is the failed line's chip: it presents `yoloctl
// activity SPACE --operation ID` to the host TUI like any command card's
// chip, so the TUI's own rules decide whether it runs on one click.
const activityChipLabel = " Activity "

// activityRow is msg's one line: the mark in its outcome's color, the
// sentence and the time, all at the text's column; a failed line ends with
// the Activity chip when the host offers one. It is an event row: clicks and
// the pointer never select it.
func (m *Model) activityRow(msg *Message, key string, width int) transcriptRow {
	t := m.theme
	a := msg.Activity
	mark, st := "!", spaceview.Style{FG: t.Warn}
	switch a.Outcome {
	case ActivityDone:
		mark, st = "✓", spaceview.Style{FG: t.OK}
	case ActivityFailed:
		mark, st = "✗", spaceview.Style{FG: t.Bad}
	case ActivityRunning:
		mark, st = "◓", spaceview.Style{FG: t.Label}
	}
	at := deco("  "+msg.Time.Local().Format("15:04"), spaceview.Style{FG: t.Faint})
	if msg.Time.IsZero() {
		at = deco("", spaceview.Style{})
	}
	chip, hasChip := m.activityChip(msg)
	room := width - bodyIndent - 2 - m.widthMethod.StringWidth(at.Text) - 1
	if hasChip {
		room -= m.widthMethod.StringWidth(activityChipLabel) + 1
	}
	runs := []run{
		deco(strings.Repeat(" ", bodyIndent), spaceview.Style{}),
		deco(mark+" ", st),
		deco(truncate(m.widthMethod, oneLine(a.Sentence), max(room, 1), "…"), spaceview.Style{FG: t.Dim}),
		at,
	}
	if hasChip {
		pad := width - runsWidth(m.widthMethod, runs) - m.widthMethod.StringWidth(activityChipLabel) - 1
		runs = append(runs, deco(strings.Repeat(" ", max(pad, 1)), spaceview.Style{}),
			run{Text: activityChipLabel, Style: spaceview.Style{FG: t.Text, BG: t.Surface, Bold: true}, Act: chip.act})
	}
	return transcriptRow{key: key, line: lineHeader, kind: rowEvent, runs: fitRuns(m.widthMethod, runs, width)}
}

// activityChip is a failed line's Activity chip: the host's card for the
// line `yoloctl activity SPACE --operation ID`, through the same Commands
// hook as a ```yoloctl fence, so it runs or asks first as that card would.
// There is none without a host TUI (no Run chip) or an operation ID.
func (m *Model) activityChip(msg *Message) (messageChip, bool) {
	a := msg.Activity
	if a == nil || a.Outcome != ActivityFailed || a.Operation == "" || m.opts.Space == "" || m.opts.Commands == nil {
		return messageChip{}, false
	}
	line := "yoloctl activity " + m.opts.Space + " --operation " + a.Operation
	argv, ok := markdownview.CommandArgv(line)
	if !ok {
		return messageChip{}, false
	}
	card, ok := m.opts.Commands(markdownview.CommandFence{Line: line, Argv: argv})
	if !ok || card.Chip.Kind != markdownview.IntentRun || card.Chip.Extra == "" {
		return messageChip{}, false
	}
	return messageChip{label: "Activity", act: card.Chip, watch: card.Watch, line: lineHeader}, true
}

// hasActivity reports whether the visible channel holds an Activity line,
// which is when the divider offers the Activity chip beside For me.
func (m *Model) hasActivity() bool {
	for i := range m.messages {
		if m.messages[i].Activity != nil {
			return true
		}
	}
	return false
}
