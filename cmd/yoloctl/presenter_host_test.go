package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// space stop names its space as an argument: a card pins the pane's space
// there, so a trial Follow in a dev window shows and runs "space stop trial".
func TestSpaceStopPinsThePanesSpace(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct{ in, want string }{
		{"space stop", "space stop trial"},
		{"space stop prod", "space stop prod"},
		{"space list", "space list"}, // its argument means one space, not this one
	} {
		got, ok := pinCommand(root, strings.Fields(tc.in), "trial")
		if !ok || strings.Join(got, " ") != tc.want {
			t.Errorf("%q: %q", tc.in, got)
		}
	}
}

// The host lines ask first, with the words their flags give, and only those.
func TestHostLines(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct {
		line, source string
		want         []string
		ok           bool
	}{
		{"space list", "dev", []string{warnHostWideRead}, true},
		{"space list --json", "dev", []string{warnHostWideRead}, true},
		{"box list --all-spaces", "dev", []string{warnHostWideRead}, true},
		{"box list --all-spaces --running", "dev", []string{warnHostWideRead}, true},
		{"box list --space dev", "dev", nil, true},
		{"space stop dev", "dev", []string{warnSpaceStop}, true},
		{"space stop prod", "dev", []string{warnSpaceStop, warnOtherSpace}, true}, // another space
		{"space list trial", "dev", nil, false},
	} {
		p, err := presentArgv(root, strings.Fields(tc.line), tc.source)
		if (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.line, err)
			continue
		}
		if !tc.ok {
			continue
		}
		got := lineWarning(p, runTarget{})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: %v, want %v", tc.line, got, tc.want)
		}
		class := controller.PresentRun
		if len(got) > 0 {
			class = controller.PresentConfirm
		}
		if !lineClassFits(p, class, got) {
			t.Errorf("%q: its own class does not fit", tc.line)
		}
		// A forged one click, or a Confirm naming other words, never fits.
		if len(got) > 0 && lineClassFits(p, controller.PresentRun, nil) {
			t.Errorf("%q fits a one-click class", tc.line)
		}
		if len(got) > 0 && lineClassFits(p, controller.PresentConfirm, []string{warnContainer}) {
			t.Errorf("%q fits other words", tc.line)
		}
	}
}

// The cards: a host-wide read names every space, space stop the pane's.
func TestHostChips(t *testing.T) {
	reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
	for line, label := range map[string]string{
		"space list":            "⚠ Confirm · every space on this host",
		"box list --all-spaces": "⚠ Confirm · every space on this host",
		"space stop":            "⚠ Confirm · dev",
	} {
		if card := runCard(t, answeredRun(reply, nil), line, testDisk); card.Label != label {
			t.Errorf("%s: %+v", line, card)
		}
	}
}

// space stop binds the space's disk under the host lifecycle lock, before
// any drain or stop: a space now on another disk stops nothing.
func TestPresentedSpaceStopChecksTheDisk(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousClaim, previousLoad := presented, loadSpaceBootstrapFn
	t.Cleanup(func() { presented, loadSpaceBootstrapFn = previousClaim, previousLoad })
	for _, tc := range []struct {
		name, disk string
		stopped    bool
	}{{"the shown disk", testDisk, true}, {"another disk", "11111111111111111111111111111111", false}} {
		t.Run(tc.name, func(t *testing.T) {
			presented = &presentClaim{Class: controller.PresentConfirm, Space: "work", DiskID: testDisk, Warning: []string{warnSpaceStop}}
			loadSpaceBootstrapFn = func(string) (*spaceconfig.Bootstrap, error) {
				return &spaceconfig.Bootstrap{Name: "work", DiskID: tc.disk}, nil
			}
			stopped := false
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			space := &cobra.Command{Use: "space"}
			stop := &cobra.Command{Use: "stop", Args: cobra.MaximumNArgs(1), RunE: func(*cobra.Command, []string) error { stopped = true; return nil }}
			space.AddCommand(stop)
			root.AddCommand(space)
			registerSpaceOperations(root)
			root.SetArgs([]string{"space", "stop", "work"})
			err := root.ExecuteContext(context.Background())
			if stopped != tc.stopped || !tc.stopped && (err == nil || !strings.Contains(err.Error(), "Nothing was stopped")) {
				t.Fatalf("stopped %v: %v", stopped, err)
			}
		})
	}
}

// A host command's chip attaches nothing to any controller request.
func TestHostClaimsBindNoController(t *testing.T) {
	previous := presented
	t.Cleanup(func() { presented = previous })
	for _, w := range []string{warnHostWideRead, warnSpaceStop} {
		presented = &presentClaim{Class: controller.PresentConfirm, Space: "dev", DiskID: testDisk, Warning: []string{w}}
		req := controller.Request{Method: "box.list", Space: "prod"}
		if err := presentRequest(&req, controllerTarget{Space: "prod", DiskID: "22222222222222222222222222222222"}); err != nil || req.Present != nil {
			t.Errorf("%s: %v %+v", w, err, req.Present)
		}
	}
}
