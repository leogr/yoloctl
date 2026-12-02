package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// activityRoom is the restyle sample room with the proposal's three
// Activity lines after its messages (restyle part 9; in the product the chat
// view's trust check sets Message.Activity). The host stub classifies every
// line as a ⚠ Confirm card, as the TUI does for a command that is not one
// click, and records what it was asked and run.
func activityRoom(t *testing.T, w int) (*Model, *[]markdownview.CommandFence, *[]markdownview.Action) {
	t.Helper()
	m, _ := restyleRoom(t, w, 34)
	var asked []markdownview.CommandFence
	var ran []markdownview.Action
	m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		asked = append(asked, f)
		return markdownview.CommandCard{Line: strings.TrimPrefix(f.Line, "yoloctl "), Label: "⚠ Confirm", Watch: "space:yolospace",
			Chip: markdownview.Action{Kind: markdownview.IntentRun, Value: strings.TrimPrefix(f.Line, "yoloctl "), Extra: markdownview.ConfirmExtra("yolospace", "d1", "", "")}}, true
	}
	m.opts.Run = func(a markdownview.Action) tea.Cmd { ran = append(ran, a); return nil }
	day := restyleDay()
	for i, a := range []Activity{
		{Outcome: ActivityDone, Sentence: "box restart sol5 · by opus · 11 s", Operation: "op-1"},
		{Outcome: ActivityRunning, Sentence: "box recreate coder started · by leogr", Operation: "op-2"},
		{Outcome: ActivityFailed, Sentence: "box start qa-1 failed (exit 2) · by sol", Operation: "op-3"},
	} {
		a := a
		m.Update(IncomingMsg{Message: Message{ID: restyleID(20 + i), Channel: "#space", Account: "srv", Nick: "airc",
			Text: a.Sentence, Time: day.Add(time.Duration(13+i) * time.Minute), Delivery: Confirmed, Replay: true, Activity: &a}})
	}
	m.View()
	return m, &asked, &ran
}

// activityLines are the transcript rows of the Activity messages.
func activityLines(m *Model) []transcriptRow {
	var out []transcriptRow
	for _, row := range m.lastTranscript {
		if i := m.indexOf(row.key); i >= 0 && m.messages[i].Activity != nil {
			out = append(out, row)
		}
	}
	return out
}

func TestActivityLinesAreOneDimLineEach(t *testing.T) {
	for _, w := range []int{120, 80} {
		m, _, _ := activityRoom(t, w)
		rows := activityLines(m)
		if len(rows) != 3 {
			t.Fatalf("%d: %d Activity rows, want one per message: %+v", w, len(rows), rows)
		}
		screen := view(m)
		for i, want := range []struct{ mark, text, at string }{
			{"✓", "box restart sol5", "21:13"},
			{"◓", "box recreate coder", "21:14"},
			{"✗", "box start qa-1 failed", "21:15"},
		} {
			row := rows[i]
			if row.kind != rowEvent || row.line != lineHeader {
				t.Fatalf("%d: row %d is %v line %d, want an event row", w, i, row.kind, row.line)
			}
			text := runsText(row.runs)
			if !strings.HasPrefix(text, strings.Repeat(" ", bodyIndent)+want.mark+" "+want.text) || !strings.Contains(text, want.at) {
				t.Fatalf("%d: line %d = %q", w, i, text)
			}
			for _, gone := range []string{"airc", "System", "srv"} {
				if strings.Contains(text, gone) {
					t.Fatalf("%d: line %d names %q: %q", w, i, gone, text)
				}
			}
			if r := row.runs[1]; r.Style.FG != map[string]spaceview.Color{"✓": m.theme.OK, "◓": m.theme.Label, "✗": m.theme.Bad}[want.mark] {
				t.Fatalf("%d: mark %q in %v", w, want.mark, r.Style.FG)
			}
			if r := row.runs[2]; r.Style.FG != m.theme.Dim {
				t.Fatalf("%d: sentence not dim: %v", w, r.Style.FG)
			}
		}
		// The three lines stand together: no blank row between them.
		at := -1
		for i, row := range m.lastTranscript {
			if row.key == rows[0].key && row.kind == rowEvent && row.line == lineHeader {
				at = i
			}
		}
		for k := 1; k < 3; k++ {
			if got := m.lastTranscript[at+k]; got.key != rows[k].key {
				t.Fatalf("%d: row after Activity line %d is %+v", w, k-1, got)
			}
		}
		if !strings.Contains(screen, "✓ box restart sol5") {
			t.Fatalf("%d: not drawn:\n%s", w, screen)
		}
	}
}

func TestAFailedActivityLinePresentsTheAuditCommand(t *testing.T) {
	m, asked, ran := activityRoom(t, 120)
	rows := activityLines(m)
	for i, row := range rows[:2] {
		if strings.Contains(runsText(row.runs), "Activity") {
			t.Fatalf("line %d (not failed) has a chip: %q", i, runsText(row.runs))
		}
	}
	failed := rows[2]
	text := runsText(failed.runs)
	if !strings.HasSuffix(text, activityChipLabel) || m.widthMethod.StringWidth(text) != m.layout.transcriptWidth-1 {
		t.Fatalf("the chip is not at the line's end: %q (%d of %d)", text, m.widthMethod.StringWidth(text), m.layout.transcriptWidth)
	}
	want := "yoloctl activity yolospace --operation op-3"
	found := false
	for _, f := range *asked {
		if f.Line == want && strings.Join(f.Argv, " ") == "activity yolospace --operation op-3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the host was not asked for %q: %+v", want, *asked)
	}
	cells := targetCells(m, markdownview.IntentRun, "activity yolospace --operation op-3")
	if len(cells) == 0 {
		t.Fatal("no chip target on screen")
	}
	click(m, cells[0][0], cells[0][1])
	if len(*ran) != 1 || (*ran)[0].Value != "activity yolospace --operation op-3" {
		t.Fatalf("the click asked the TUI for %+v", *ran)
	}
	if _, confirm := markdownview.RunConfirm((*ran)[0].Extra); !confirm {
		t.Fatal("the TUI's own rule (Confirm) was not kept")
	}
	if m.picked {
		t.Fatal("the click selected the Activity line")
	}
	// Without a host TUI there is no Run chip: no Activity chip either.
	m.opts.Commands = nil
	m.touch()
	m.View()
	if strings.Contains(runsText(activityLines(m)[2].runs), "Activity") {
		t.Fatal("a chip without a host TUI")
	}
}

func TestActivityLinesAreNotSelected(t *testing.T) {
	m, _, _ := activityRoom(t, 120)
	press(m, tea.KeyUp, tea.ModAlt)
	if msg := m.selectedMessage(); msg == nil || msg.Activity != nil {
		t.Fatalf("Alt+↑ selected %+v", msg)
	}
	first := activityLines(m)[0]
	for i, row := range m.lastTranscript {
		if row.key == first.key && row.line == lineHeader {
			if got := m.pointerAt(m.layout.transcriptX+bodyIndent, m.layout.bodyTop+i-m.scroll); got != "" {
				t.Fatalf("the pointer is on an Activity line's message %q", got)
			}
		}
	}
}

func TestTheActivityChipFiltersLikeForMe(t *testing.T) {
	m, _ := restyleRoom(t, 120, 34)
	m.View()
	if strings.Contains(dividerLine(m), "Activity") {
		t.Fatal("an Activity chip without Activity lines")
	}
	m, _, _ = activityRoom(t, 120)
	div := dividerLine(m)
	if !strings.Contains(div, " For me ") || !strings.Contains(div, " Activity ") {
		t.Fatalf("divider: %q", div)
	}
	clickHitID(t, m, hitFilter, "activity")
	m.View()
	for _, row := range m.lastTranscript {
		if i := m.indexOf(row.key); i >= 0 && m.messages[i].Activity == nil {
			t.Fatalf("a message shown under Activity: %+v", m.messages[i])
		}
	}
	// A message arriving while filtered counts as hidden: +1, then ✕.
	m.Update(IncomingMsg{Message: Message{ID: restyleID(30), Channel: "#space", Account: "mo", Nick: "opus", Text: "back", Delivery: Confirmed}})
	m.View()
	if div := dividerLine(m); !strings.Contains(div, "Activity +1") || !strings.Contains(div, "✕") {
		t.Fatalf("divider: %q", div)
	}
	clickHitID(t, m, hitFilter, "clear")
	if m.filter != nil {
		t.Fatal("✕ kept the filter")
	}
	// The chip itself goes back to all messages, as For me does.
	clickHitID(t, m, hitFilter, "activity")
	clickHitID(t, m, hitFilter, "activity")
	if m.filter != nil {
		t.Fatal("the chip did not go back to all messages")
	}
}

// dividerLine is the composer divider as drawn: the row of its filter
// chips.
func dividerLine(m *Model) string {
	lines := strings.Split(view(m), "\n")
	for _, h := range m.hits {
		if h.area == hitFilter {
			return lines[h.y]
		}
	}
	return ""
}

// clickHitID clicks the hit of area with id.
func clickHitID(t *testing.T, m *Model, area hitArea, id string) {
	t.Helper()
	m.View()
	for _, h := range m.hits {
		if h.area == area && h.id == id {
			click(m, h.x0, h.y)
			return
		}
	}
	t.Fatalf("no %v hit %q", area, id)
}

func TestActivityOnlyFilterHasMatchesButNoSelectableMessages(t *testing.T) {
	m, _ := readyModel()
	for _, id := range []string{"a", "b"} {
		activity := Activity{Outcome: ActivityDone, Sentence: "box start completed"}
		m.Update(IncomingMsg{Message: Message{ID: id, Text: activity.Sentence, Activity: &activity}})
	}
	m.toggleActivity()
	if out := view(m); !strings.Contains(out, "2 of 2 loaded messages") {
		t.Fatalf("activity-only scope:\n%s", out)
	}
	press(m, tea.KeyUp, tea.ModAlt)
	if m.notice != "No selectable messages in loaded history." {
		t.Fatalf("selection notice: %q", m.notice)
	}
}
