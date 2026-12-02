package activityui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestActivityUsesSharedPalette(t *testing.T) {
	loaded := frame(sample(), true)
	_, plain := render(t, newModel(Options{}), 120, 30, loaded)
	for _, tc := range []struct {
		name string
		bg   color.Color
		dark bool
	}{
		{name: "dark", bg: color.Black, dark: true},
		{name: "light", bg: color.White},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bg := tea.BackgroundColorMsg{Color: tc.bg}
			_, out := render(t, newModel(Options{Color: true}), 120, 30, bg, loaded)
			theme := spaceview.NewTheme(tc.dark, tc.bg, nil)
			for _, part := range []struct {
				text  string
				style spaceview.Style
			}{
				{"ACTIVITY", spaceview.Style{FG: theme.Brand, Bold: true}},
				{"▸ ", spaceview.Style{FG: theme.Brand}},
				{"◐ running · 7 m 40 s", spaceview.Style{FG: theme.Label}},
				{"◐ preparing · 10 s", spaceview.Style{FG: theme.Label}},
				{"✓ done · 2 s", spaceview.Style{FG: theme.OK}},
				{"✗ failed (exit 2)", spaceview.Style{FG: theme.Bad}},
				{"! interrupted · outcome unknown", spaceview.Style{FG: theme.Warn}},
				{"Enter", spaceview.Style{FG: theme.Label, Bold: true}},
			} {
				if !strings.Contains(out, spaceview.StyleText(part.text, part.style)) {
					t.Errorf("%q is missing the shared style %+v", part.text, part.style)
				}
			}
			if ansi.Strip(out) != plain {
				t.Error("enabling colour changed the text or layout")
			}
			_, steps := render(t, newModel(Options{Color: true, Operation: "op-attach"}), 120, 30, bg, loaded)
			runningStep := spaceview.StyleText("still running, 7 m 40 s so far", spaceview.Style{FG: theme.Label})
			if !strings.Contains(steps, runningStep) {
				t.Error("the running step is missing the shared label colour")
			}
			_, disabled := render(t, newModel(Options{}), 120, 30, bg, loaded)
			if disabled != plain || ansi.Strip(disabled) != disabled {
				t.Error("background detection enabled colour on a plain view")
			}
		})
	}
}

func TestEarlierDayKeepsFailureAt60Columns(t *testing.T) {
	rows := sample()
	old := rows[2]
	old.ID = "op-yesterday"
	old.Started = old.Started.AddDate(0, 0, -1)
	old.Finished = old.Finished.AddDate(0, 0, -1)
	for _, withEarlierDay := range []bool{false, true} {
		list := rows
		if withEarlierDay {
			list = append(rows, old)
		}
		_, out := render(t, newModel(Options{}), 60, 30, frame(list, true))
		if strings.Contains(out, "Nov 30 14:06") != withEarlierDay {
			t.Fatalf("earlier day %t: date in WHEN:\n%s", withEarlierDay, out)
		}
		if !strings.Contains(out, "✗ failed (exit 2)") {
			t.Errorf("earlier day %t: STATE lost the exit status:\n%s", withEarlierDay, out)
		}
	}
}

func TestShortStepsMarkHiddenDetails(t *testing.T) {
	for _, size := range []struct {
		width, height int
		clipped       bool
	}{
		{80, 8, true},
		{80, 10, true},
		{60, 10, true},
		{80, 14, false},
	} {
		t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
			m := newModel(Options{Host: true, Operation: "op-failed-before-permission"})
			_, out := render(t, m, size.width, size.height, frame(sample(), true))
			lines := strings.Split(out, "\n")
			if len(lines) != size.height || !strings.HasSuffix(lines[len(lines)-1], "q close") {
				t.Fatalf("the frame did not fit with its footer:\n%s", out)
			}
			if !strings.Contains(out, "✗ failed (exit 2)") || !strings.Contains(out, "accepted by the controller") {
				t.Fatalf("the frame lost the result or the first step:\n%s", out)
			}
			if strings.Contains(lines[len(lines)-2], "… more details") != size.clipped {
				t.Errorf("clipped=%t: wrong indicator above the footer:\n%s", size.clipped, out)
			}
			if !size.clipped && !strings.Contains(out, "ended: failed (exit 2)") {
				t.Errorf("the complete timeline lost the exit status:\n%s", out)
			}
		})
	}
}

func TestActivityControllerNoteWrapsWithinThePane(t *testing.T) {
	// This is the abandoned-image sentence sent in ReceiptWatchFrame.Note.
	const note = "1 abandoned image attempt(s) may still use CPU, memory or disk; their slots are free and no acknowledgment is required."
	loaded := frame([]Operation{sample()[0]}, true)
	loaded.Frame.Note = note
	for _, width := range []int{80, 132} {
		for _, tc := range []struct {
			name string
			bg   color.Color
		}{
			{name: "plain"},
			{name: "dark", bg: color.Black},
			{name: "light", bg: color.White},
		} {
			t.Run(fmt.Sprintf("%d/%s", width, tc.name), func(t *testing.T) {
				messages := []tea.Msg{loaded}
				if tc.bg != nil {
					messages = append(messages, tea.BackgroundColorMsg{Color: tc.bg})
				}
				_, out := render(t, newModel(Options{Color: tc.bg != nil}), width, 16, messages...)
				plain := ansi.Strip(out)
				if !strings.Contains(strings.Join(strings.Fields(plain), " "), note) {
					t.Errorf("the complete controller note is missing:\n%s", plain)
				}
				if !strings.Contains(plain, "✗ failed (exit 2)") || !strings.HasSuffix(plain, "q close") {
					t.Errorf("the note displaced the operation or footer:\n%s", plain)
				}
			})
		}
	}
	t.Run("short pane", func(t *testing.T) {
		loaded.Frame.Note = note + "\n" + note
		loaded.Frame.HistoryComplete = false
		_, out := render(t, newModel(Options{}), 60, 8, loaded)
		lines := strings.Split(out, "\n")
		if len(lines) != 8 || !strings.Contains(out, "✗ failed (exit 2)") || !strings.HasSuffix(out, "q close") {
			t.Fatalf("the note displaced the operation or footer:\n%s", out)
		}
		if !strings.HasPrefix(lines[2], "! 1 abandoned image") || !strings.HasSuffix(lines[3], "…") {
			t.Errorf("the clipped note lost its opening or omission mark:\n%s", out)
		}
	})
}
