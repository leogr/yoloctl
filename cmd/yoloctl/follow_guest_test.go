package main

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/session"
)

// followGuestChildEnv selects TestFollowGuestReaderChild, which runs the
// real VM Follow reader locally: an explicitly selected test, never the test
// binary with CLI arguments.
const followGuestChildEnv = "YOLOCTL_TEST_FOLLOW_GUEST_ARGS"

func TestFollowGuestReaderChild(t *testing.T) {
	args, ok := os.LookupEnv(followGuestChildEnv)
	if !ok {
		t.Skip("the Follow reader's test guest only")
	}
	var rest []string
	if args != "" {
		rest = []string{args}
	}
	os.Exit(followview.GuestMain(rest))
}

// localFollowGuest runs the companion reader the adapter asks for, as the
// VM would, in a local test guest.
func localFollowGuest(t *testing.T, ctx context.Context, args ...string) *exec.Cmd {
	t.Helper()
	if len(args) == 0 || args[0] != session.VMBinaryPath || !followview.IsGuestReader(args[1:]) {
		t.Fatalf("not the companion reader: %q", args)
	}
	stream := ""
	if slices.Contains(args, "--stream") {
		stream = "--stream"
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFollowGuestReaderChild$")
	cmd.Env = append(os.Environ(), followGuestChildEnv+"="+stream)
	return cmd
}
