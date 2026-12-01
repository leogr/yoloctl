package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// box attach is one click on a running ordinary box and space view on the
// space it names; a stopped box or space, and a box a chip does not join,
// keep Copy; another space asks first.
func TestLiveLineCards(t *testing.T) {
	reply := func(t runTarget) runTargetReply {
		return runTargetReply{DiskID: testDisk, Boxes: []runTarget{t}}
	}
	running := runTarget{Name: "review", ID: testBoxID, Running: true}
	prod := runTargetReply{DiskID: prodDisk, Boxes: []runTarget{running}}
	empty := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
	for _, tc := range []struct {
		name, line string
		r          *presenterRun
		label      string
		value      string
		note       string
	}{
		{"attach a running box", "box attach review", answeredRun(reply(running), nil), "▶ Run · dev/review · 4f2a91c0", "box attach review --space dev", ""},
		{"the root alias", "attach review", answeredRun(reply(running), nil), "▶ Run · dev/review · 4f2a91c0", "attach review --space dev", ""},
		{"a stopped box", "box attach review", answeredRun(reply(runTarget{Name: "review", ID: testBoxID, Reason: runStopped}), nil), "", "", "dev/review is not running"},
		{"a privileged box", "box attach review", answeredRun(reply(runTarget{Name: "review", ID: testBoxID, Running: true, Privileged: true, Reason: runPrivileged}), nil), "", "", "a chip does not attach there"},
		{"the chat server", "box attach review", answeredRun(reply(runTarget{Name: "review", ID: testBoxID, Running: true, Server: true, Reason: runServer}), nil), "", "", "a chip does not attach there"},
		{"an unverified runtime", "box attach review", answeredRun(reply(runTarget{Name: "review", ID: testBoxID, Running: true, Unverified: true, Reason: runUnverified}), nil), "", "", "cannot be verified as confined"},
		{"no ID yet", "box attach review", answeredRun(reply(runTarget{Name: "review", Running: true, Reason: runNoID}), nil), "", "", "has no ID"},
		{"another flag", "box attach review --no-autoupdate", answeredRun(reply(running), nil), "", "", ""},
		{"attach in another space", "box attach review --space prod", withOther(t, prod, false, false), "⚠ Confirm · prod/review · 4f2a91c0", "box attach review --space prod", ""},
		{"space view", "space view", answeredRun(empty, nil), "▶ Run · dev", "space view dev", ""},
		{"space view with its flags", "space view --interval 2s --no-motion", answeredRun(empty, nil), "▶ Run · dev", "space view --interval 2s --no-motion dev", ""},
		{"a stopped space", "space view", stoppedRun(), "", "", "space dev is not running"},
		{"another space", "space view prod", withOther(t, runTargetReply{DiskID: prodDisk, Boxes: []runTarget{}}, false, false), "⚠ Confirm · prod", "space view prod", ""},
		{"another stopped space", "space view prod", withOther(t, runTargetReply{}, true, true), "", "", "space prod is not running"},
	} {
		card := runCard(t, tc.r, tc.line, testDisk)
		if card.Label != tc.label || tc.value != "" && card.Chip.Value != tc.value || tc.note != "" && !strings.Contains(card.Note, tc.note) {
			t.Errorf("%s: %+v", tc.name, card)
		}
	}
}

// The TUI opens a live line as the palette would; other lines run once.
func TestLiveLineDecision(t *testing.T) {
	for _, tc := range []struct {
		line, box string
		live      bool
	}{
		{"box attach review --space dev", testBoxID, true},
		{"attach review --space dev", testBoxID, true},
		{"space view dev", "", true},
		{"box logs review --space dev", testBoxID, false},
		{"box start review --space dev", testBoxID, false},
	} {
		d, err := presentRunForTUI(tc.line, "dev", testDisk, tc.box, controller.PresentRun, nil)
		if err != nil || d.Live != tc.live {
			t.Errorf("%s: live %v, %v", tc.line, d.Live, err)
		}
	}
	if _, err := presentRunForTUI("space view dev", "dev", testDisk, testBoxID, controller.PresentRun, nil); err == nil {
		t.Error("space view with a box ID was accepted")
	}
}

// attachUnderLock runs a stub box attach from a chip through the space
// operation wrapper, the target read as current.
func attachUnderLock(t *testing.T, present *controller.Present, current runTarget) (bool, error) {
	t.Helper()
	observeRunTargetsFn = func(ctx context.Context, space string, names []string) ([]runTarget, error) {
		if !spaceOperationHeld(ctx) {
			t.Error("target read outside the lock")
		}
		return []runTarget{current}, nil
	}
	ran := false
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	attach := &cobra.Command{Use: "attach", RunE: func(cmd *cobra.Command, _ []string) error {
		ran = true
		return releaseSpaceOperation(cmd.Context())
	}}
	attach.Flags().String("space", "work", "")
	box.AddCommand(attach)
	root.AddCommand(box)
	registerSpaceOperations(root)
	root.SetArgs([]string{"box", "attach", "--space", "work", "peer"})
	err := root.ExecuteContext(withPresentedRequest(t.Context(), present))
	return ran, err
}

// Under the lock a chip's attach joins only the running, ordinary box it
// showed: it never starts a stopped one.
func TestPresentedAttachIsCheckedUnderTheLock(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	run := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
	other := &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnOtherSpace}}
	running := runTarget{Name: "peer", ID: testBoxID, Running: true}
	for _, tc := range []struct {
		name    string
		present *controller.Present
		current runTarget
		want    string // "" runs
	}{
		{"the shown running box", run, running, ""},
		{"confirmed in another space", other, running, ""},
		{"stopped since", run, runTarget{Name: "peer", ID: testBoxID, Reason: runStopped}, "a chip attaches only to a running box"},
		{"stopped since, confirmed", other, runTarget{Name: "peer", ID: testBoxID, Reason: runStopped}, "a chip attaches only to a running box"},
		{"replaced", run, runTarget{Name: "peer", ID: otherID, Running: true}, "not the box the chip showed"},
		{"now privileged", run, runTarget{Name: "peer", ID: testBoxID, Running: true, Privileged: true, Reason: runPrivileged}, "a privileged box"},
		{"now the chat server", run, runTarget{Name: "peer", ID: testBoxID, Running: true, Server: true, Reason: runServer}, "chat server"},
		{"unverified", run, runTarget{Name: "peer", ID: testBoxID, Running: true, Unverified: true, Reason: runUnverified}, "cannot be verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ran, err := attachUnderLock(t, tc.present, tc.current)
			if tc.want == "" && (!ran || err != nil) || tc.want != "" && (ran || err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Nothing was run")) {
				t.Fatalf("ran %v: %v", ran, err)
			}
		})
	}
}

// An attach that joins a live holder without the lock is checked the same
// way, with the settled double read; a typed one reads nothing.
func TestPresentedFastAttachIsChecked(t *testing.T) {
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	root := &cobra.Command{Use: "yoloctl"}
	box := &cobra.Command{Use: "box"}
	attach := &cobra.Command{Use: "attach"}
	attach.Flags().String("space", "work", "")
	box.AddCommand(attach)
	root.AddCommand(box)
	run := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
	for _, tc := range []struct {
		name    string
		present *controller.Present
		current runTarget
		want    string
	}{
		{"typed", nil, runTarget{Name: "peer", Reason: runStopped}, ""},
		{"the shown running box", run, runTarget{Name: "peer", ID: testBoxID, Running: true}, ""},
		{"replaced", run, runTarget{Name: "peer", ID: otherID, Running: true}, "not the box the chip showed"},
		{"now privileged", run, runTarget{Name: "peer", ID: testBoxID, Running: true, Privileged: true, Reason: runPrivileged}, "a privileged box"},
	} {
		reads := 0
		observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) {
			reads++
			return []runTarget{tc.current}, nil
		}
		attach.SetContext(withPresentedRequest(t.Context(), tc.present))
		err := checkPresentedFastAttach(attach, "work", "peer")
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.present == nil && reads != 0 || tc.present != nil && tc.want == "" && reads != 2 {
			t.Errorf("%s: %d reads", tc.name, reads)
		}
	}
}

// A chip's space view opens only the space it showed, on the disk it
// showed; the check comes before the view needs its terminal.
func TestPresentedSpaceViewChecksSpaceAndDisk(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousClaim, previousLoad := presented, loadSpaceBootstrapFn
	t.Cleanup(func() { presented, loadSpaceBootstrapFn = previousClaim, previousLoad })
	for _, tc := range []struct {
		name, space, disk, want string
	}{
		{"the shown space and disk", "work", testDisk, "needs an interactive terminal"},
		{"another space", "prod", testDisk, "a chip opens the view of space work only"},
		{"another disk", "work", "11111111111111111111111111111111", "Nothing was opened"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			presented = &presentClaim{Class: controller.PresentRun, Space: "work", DiskID: testDisk}
			loadSpaceBootstrapFn = func(string) (*spaceconfig.Bootstrap, error) {
				return &spaceconfig.Bootstrap{Name: tc.space, DiskID: tc.disk}, nil
			}
			cmd := &cobra.Command{Use: "view"}
			cmd.SetContext(t.Context())
			err := runSpaceView(cmd, []string{tc.space}, time.Second, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
		})
	}
}
