// archyAstra's and archyAstra2's review fixtures for B2b-2b 52e6f13b, kept as
// regression tests.

package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

func TestLifecycleReviewBusyStopFinalReport(t *testing.T) {
	for _, after := range []bool{false, true} {
		original := strings.Repeat("a", 64)
		replacement := strings.Repeat("b", 64)
		calls, reads := 0, 0
		steps := besideSteps{
			read: func(context.Context) (boxTarget, error) {
				reads++
				if after && reads == 1 {
					return boxTarget{ID: original, Running: true}, nil
				}
				return boxTarget{ID: replacement, Running: true}, nil
			},
			stop: func(_ context.Context, id string) error {
				if id != original {
					t.Errorf("wrong target %s", id)
				}
				calls++
				return nil
			},
		}
		err := stopTargetBeside(t.Context(), "review", presentedBesideSteps(steps, "dev", "review", original))
		t.Logf("replacement after first read=%t engine calls=%d result=%v", after, calls, err)
		if err == nil {
			t.Fatal("missing replacement report")
		}
		if after && (calls != 1 || !strings.Contains(err.Error(), "targeted container") || strings.Contains(err.Error(), "Nothing was stopped")) {
			t.Errorf("final observation did not identify the stop already issued")
		}
		if !after && (calls != 0 || !strings.Contains(err.Error(), "Nothing was stopped")) {
			t.Errorf("unexpected result before the first read")
		}
	}
}

func TestLifecycleReviewRecreateOfferAtTerminal(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	oldOut, oldClaim := os.Stdout, presented
	defer func() { os.Stdout, presented = oldOut, oldClaim }()
	os.Stdout = slave
	cmd := &cobra.Command{}
	cmd.SetIn(slave)
	presented = nil
	if !recreateOfferInteractive(cmd) {
		t.Fatal("ordinary interactive command lost its offer")
	}
	presented = &presentClaim{Class: controller.PresentRun}
	if recreateOfferInteractive(cmd) {
		t.Fatal("chip tab still offers recreation")
	}
}
