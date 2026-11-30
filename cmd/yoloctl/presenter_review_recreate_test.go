// archyAstra's and archyAstra2's review fixtures for B2b-2b 52e6f13b, kept as
// regression tests.

package main

import (
	"os"
	"testing"

	"github.com/creack/pty"
	"github.com/spf13/cobra"
)

func TestLifecycleReviewRecreateOfferInAnInteractivePane(t *testing.T) {
	master, slave, err := pty.Open()
	if err != nil {
		t.Skipf("PTY unavailable: %v", err)
	}
	previous, out := presented, os.Stdout
	t.Cleanup(func() { presented, os.Stdout = previous, out; _ = master.Close(); _ = slave.Close() })
	os.Stdout = slave
	cmd := &cobra.Command{}
	cmd.SetIn(slave)
	presented = nil
	if !recreateOfferInteractive(cmd) {
		t.Fatal("ordinary interactive command lost its offer")
	}
	presented = &presentClaim{}
	if recreateOfferInteractive(cmd) {
		t.Fatal("chip tab still offers to recreate")
	}
}
