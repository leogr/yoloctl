package chatui

// archyAstra's fixtures from the restyle review of 84871998: a blank row of
// the narrow panel covers the link under it, the wheel over the panel
// scrolls it beside Your call and Pinned, Ctrl+G reaches the panel from
// both, and the Pinned count outlives Esc while its revision is current.

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatstream"
)

func reviewRestyleOpenPins(t *testing.T, m *Model, requests *[]PinRequest) {
	t.Helper()
	x, y := screenCell(t, m, "Pinned")
	runCmd(click(m, x+1, y))
	if m.overlay == nil || m.overlay.kind != overlayPinned || len(*requests) == 0 {
		t.Fatal("Pinned did not open")
	}
	pinReply(m, (*requests)[len(*requests)-1], chatstream.PinEvent{Kind: "list", Revision: 3, Items: []chatstream.PinItem{
		{MsgID: firstPin, Sender: "QA", Snippet: "Release A"}, {MsgID: secondPin, Sender: "QA", Snippet: "Release B"},
	}})
	screenCell(t, m, "PINNED IN #space 2")
}

func TestReviewRestylePinnedCountAfterEscape(t *testing.T) {
	for _, width := range []int{80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, requests := pinsView(true, false)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			reviewRestyleOpenPins(t, m, requests)
			runCmd(press(m, tea.KeyEscape, 0))
			_, line := lineWith(t, m, "Pinned")
			side, _, _ := strings.Cut(line, "│")
			if !strings.HasSuffix(strings.TrimRight(side, " "), "2") {
				t.Fatalf("Esc after the complete two-pin list, panel shows %q", side)
			}
		})
	}
}

func TestReviewRestylePanelWheel(t *testing.T) {
	for _, which := range []string{"Transcript", "Your call", "Pinned"} {
		t.Run(which, func(t *testing.T) {
			m, requests := pinsView(true, false)
			members := make([]Member, 25)
			for i := range members {
				name := fmt.Sprintf("reader%02d", i)
				members[i] = Member{Nick: name, Account: name}
			}
			m.Update(MembersMsg{Channel: "#space", Members: members})
			switch which {
			case "Your call":
				x, y := screenCell(t, m, "Your call")
				runCmd(click(m, x, y))
			case "Pinned":
				reviewRestyleOpenPins(t, m, requests)
			}
			view(m)
			x, y := hitFor(t, m, hitPanel, 0)
			x += 5
			line := strings.Split(view(m), "\n")[y]
			if !strings.Contains(strings.Split(line, "│")[0], "reader00") {
				t.Fatalf("fixture did not find reader00 in the panel: %q", line)
			}
			t.Logf("pointer=(%d,%d), rosterPage=%d, panel=[%d,%d), body=%d+%d, onRoster=%v, before=%d", x, y, m.layout.rosterPage, m.layout.panelX0, m.layout.panelX1, m.layout.bodyTop, m.layout.bodyHeight, m.inRoster(x, y), m.rosterScroll)
			m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
			frame := view(m)
			if !strings.Contains(frame, "1 above") || m.rosterScroll != 1 {
				selected := -1
				if m.overlay != nil {
					selected = m.overlay.index
				}
				t.Fatalf("wheel on reader00: roster offset=%d, pin selection=%d", m.rosterScroll, selected)
			}
		})
	}
}

func TestReviewRestyleCtrlGWhileReading(t *testing.T) {
	for _, width := range []int{60, 120} {
		for _, which := range []string{"Your call", "Pinned"} {
			t.Run(fmt.Sprintf("%d-%s", width, which), func(t *testing.T) {
				m, req := pinsView(true, false)
				m.Update(MembershipMsg{Channel: "#other", State: "joined"})
				m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				if width < 80 {
					runCmd(press(m, 'g', tea.ModCtrl))
				}
				if which == "Pinned" {
					reviewRestyleOpenPins(t, m, req)
				} else {
					x, y := screenCell(t, m, "Your call")
					runCmd(click(m, x, y))
				}
				runCmd(press(m, 'g', tea.ModCtrl))
				frame := view(m)
				if !strings.Contains(frame, "CHANNELS") || m.focus != focusPanel {
					t.Fatalf("Ctrl+G: panel visible=%v, focused=%v", strings.Contains(frame, "CHANNELS"), m.focus == focusPanel)
				}
				runCmd(press(m, tea.KeyDown, 0))
				view(m)
				runCmd(press(m, tea.KeyEnter, 0))
				if m.name != "#other" || m.yourCall != nil || m.overlay != nil {
					t.Fatalf("Down/Enter did not switch: %s", m.name)
				}
			})
		}
	}
}

func TestReviewRestyleCoveredLink(t *testing.T) {
	for _, covered := range []bool{false, true} {
		t.Run(fmt.Sprint(covered), func(t *testing.T) {
			m, _ := readyModel()
			m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
			opened := 0
			m.opts.OpenLink = func(string) tea.Cmd { opened++; return nil }
			arrive(m, "m", "qa", "qa", strings.Repeat("ordinary text\n", 8)+"https://example.test/ticket")
			x, y := screenCell(t, m, "https://example.test")
			if covered {
				runCmd(press(m, 'p', tea.ModCtrl))
				line := strings.Split(view(m), "\n")[y]
				if strings.Contains(line, "https:") || strings.TrimSpace(strings.Split(line, "│")[0]) != "" {
					t.Fatalf("fixture expected blank covering the link: %q", line)
				}
			}
			runCmd(click(m, x+1, y))
			acted := opened > 0 || m.linkPrompt != nil
			if acted == covered {
				t.Fatalf("covered=%t but a link action occurred=%t", covered, acted)
			}
		})
	}
}

func TestRightClickNarrowPanelOverAuthor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		covered bool
	}{
		{name: "visible author"},
		{name: "blank panel row", covered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := readyModel()
			m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
			arrive(m, "previous", "p", "firstPerson", strings.Repeat("ordinary text\n", 7))
			arrive(m, "last", "q", "quincy", "second message")
			x, y := screenCell(t, m, "quincy")
			x++
			if tc.covered {
				runCmd(press(m, 'p', tea.ModCtrl))
				row := strings.Split(view(m), "\n")[y]
				if side, _, ok := strings.Cut(row, "│"); !ok || x >= len(side) || strings.TrimSpace(side) != "" {
					t.Fatalf("expected a blank panel row covering %d,%d, got %q", x, y, row)
				}
			}
			m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
			m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseRight})
			if tc.covered {
				if m.overlay != nil {
					t.Fatalf("right click on blank panel opened %+v", m.overlay)
				}
			} else if m.overlay == nil || m.overlay.kind != overlayCard || m.overlay.who.account != "q" {
				t.Fatalf("right click on visible author did not open Quincy’s card: %+v", m.overlay)
			}
		})
	}
}
