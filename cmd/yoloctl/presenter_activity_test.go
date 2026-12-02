package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const presentedOperation = "AAAABBBBCCCCDDDDEEEE"

// The audit line is one click for the displayed space with exactly one
// operation ID of the controller's shape and no other flag or word;
// another space asks first.
func TestActivityLineCards(t *testing.T) {
	empty := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
	line := "activity dev --operation " + presentedOperation
	for _, tc := range []struct {
		name, line, label string
		r                 *presenterRun
	}{
		{"the displayed space", line, "▶ Run · dev", answeredRun(empty, nil)},
		{"another space", "activity prod --operation " + presentedOperation, "⚠ Confirm · prod", withOther(t, runTargetReply{DiskID: prodDisk, Boxes: []runTarget{}}, false, false)},
		{"a word after the ID", line + " more", "", answeredRun(empty, nil)},
		{"an ID of another shape", "activity dev --operation op-1", "", answeredRun(empty, nil)},
		{"two IDs", line + " --operation " + presentedOperation, "", answeredRun(empty, nil)},
		{"no ID", "activity dev", "", answeredRun(empty, nil)},
		{"no space", "activity --operation " + presentedOperation, "", answeredRun(empty, nil)},
		{"another flag", line + " --help", "", answeredRun(empty, nil)},
	} {
		card := runCard(t, tc.r, tc.line, testDisk)
		if card.Label != tc.label || tc.label != "" && card.Chip.Value != tc.line {
			t.Errorf("%s: %+v", tc.name, card)
		}
	}
	d, err := presentRunForTUI(line, "dev", testDisk, "", controller.PresentRun, nil)
	if err != nil || !d.Live || strings.Join(d.Argv, " ") != line || d.Box != "" {
		t.Fatalf("the TUI's decision: %+v %v", d, err)
	}
	if _, err := presentRunForTUI(line, "dev", testDisk, testBoxID, controller.PresentRun, nil); err == nil {
		t.Fatal("activity with a box ID was accepted")
	}
}

// Through the real host presenter, a failed Activity line in chat shows the
// Activity chip for its operation; a plain SYSTEM row and a view without a
// host TUI show none.
func TestTheActivityChipThroughTheHostPresenter(t *testing.T) {
	empty := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
	render := func(commands func(markdownview.CommandFence) (markdownview.CommandCard, bool), msg chatui.Message) string {
		m := chatui.New(chatui.Options{Space: "dev", Channel: "#space", Account: "mh", Nick: "human", Commands: commands})
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
		m.Update(chatui.IncomingMsg{Message: msg})
		// The line's own row: the divider has an Activity filter chip too.
		for _, row := range strings.Split(ansi.Strip(m.View().Content), "\n") {
			if strings.Contains(row, "box start qa-1 failed") {
				return row
			}
		}
		return ""
	}
	at := time.Date(2026, 12, 2, 17, 0, 0, 0, time.UTC)
	failed := chatui.Message{ID: "s1", Channel: "#space", Text: "box start qa-1 failed", Time: at, Delivery: chatui.Confirmed,
		Activity: &chatui.Activity{Outcome: chatui.ActivityFailed, Sentence: "box start qa-1 failed", Operation: presentedOperation}}
	host := presenterView{root: newClientRootCmd(), space: "dev", run: answeredRun(empty, nil)}
	card, ok := host.commands()(markdownview.CommandFence{Line: "yoloctl activity dev --operation " + presentedOperation, Argv: []string{"activity", "dev", "--operation", presentedOperation}})
	if !ok || card.Chip.Kind != markdownview.IntentRun || card.Chip.Value != "activity dev --operation "+presentedOperation || card.Chip.Extra == "" {
		t.Fatalf("the presenter's card for the chip: %+v", card)
	}
	if screen := render(host.commands(), failed); !strings.Contains(screen, "box start qa-1 failed") || !strings.Contains(screen, "Activity") {
		t.Fatalf("no Activity chip through the presenter:\n%s", screen)
	}
	plain := failed
	plain.Activity, plain.System = nil, &chatui.SystemLine{Severity: chatui.SystemError}
	if screen := render(host.commands(), plain); !strings.Contains(screen, "box start qa-1 failed") || strings.Contains(screen, "Activity") {
		t.Fatalf("a plain row showed a chip:\n%s", screen)
	}
	standalone := presenterView{root: newClientRootCmd(), space: "dev", standalone: true}
	if screen := render(standalone.commands(), failed); !strings.Contains(screen, "box start qa-1 failed") || strings.Contains(screen, "Activity") {
		t.Fatalf("a standalone view showed a chip:\n%s", screen)
	}
}

// A chip's audit view opens only the space it showed, on the disk it
// showed; the check comes before the view needs its terminal.
func TestPresentedActivityChecksSpaceAndDisk(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousClaim, previousLoad := presented, loadSpaceBootstrapFn
	t.Cleanup(func() { presented, loadSpaceBootstrapFn = previousClaim, previousLoad })
	for _, tc := range []struct {
		name, space, disk, want string
	}{
		{"the shown space and disk", "work", testDisk, "needs an interactive terminal"},
		{"another space", "prod", testDisk, "a chip opens the activity of space work only"},
		{"another disk", "work", "11111111111111111111111111111111", "Nothing was opened"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			presented = &presentClaim{Class: controller.PresentRun, Space: "work", DiskID: testDisk}
			loadSpaceBootstrapFn = func(string) (*spaceconfig.Bootstrap, error) {
				return &spaceconfig.Bootstrap{Name: tc.space, DiskID: tc.disk}, nil
			}
			cmd := newActivityCmd()
			cmd.SetContext(t.Context())
			cmd.SetArgs([]string{tc.space, "--operation", presentedOperation})
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
		})
	}
}
