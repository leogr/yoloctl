package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/cobra"
)

type tabRequestsKey struct{}
type setupInputKey struct{}

// Claim once before any external helpers run. Descendants inherit neither the
// descriptor (ViewFile marks it close-on-exec) nor its environment variable.
func claimTabRequests(ctx context.Context) (context.Context, func(), error) {
	holdSetupInput := os.Getenv(termio.SetupInputEnv) == "1"
	_ = os.Unsetenv(termio.SetupInputEnv)
	f, err := termio.InheritedTabRequests()
	if err != nil || f == nil {
		return ctx, func() {}, err
	}
	_ = os.Unsetenv(termio.TabRequestFDEnv)
	ctx = context.WithValue(ctx, tabRequestsKey{}, f)
	if holdSetupInput {
		ctx = context.WithValue(ctx, setupInputKey{}, true)
	}
	return ctx, func() { _ = f.Close() }, nil
}

func tabRequests(ctx context.Context) *os.File {
	f, _ := ctx.Value(tabRequestsKey{}).(*os.File)
	return f
}

// setSetupInput is a private notification to the origin frontend. An ordinary
// CLI or a pane that does not attach retains its own terminal's input handling.
func setSetupInput(ctx context.Context, op string) error {
	if ctx.Value(setupInputKey{}) != true {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := termio.CopyView(tabRequests(ctx))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cancel := context.AfterFunc(ctx, func() { _ = f.Close() })
	defer cancel()
	if err := termio.WriteTabRequest(f, termio.TabRequest{Op: op}); err != nil {
		return err
	}
	var ack [1]byte
	if _, err := io.ReadFull(f, ack[:]); err != nil {
		return err
	}
	if ack[0] != termio.InputAck {
		return fmt.Errorf("invalid tab request framing")
	}
	return nil
}

// publishControllerResumeTarget records an explicit ordinary attach action for
// an eligible host lifecycle request. It is not evidence of remote success or
// of reaching the auto-attach tail; the original outcome remains unchanged.
func publishControllerResumeTarget(cmd *cobra.Command, target controllerTarget, req controller.Request) error {
	if target.Operator || !req.Terminal || tabRequests(cmd.Context()) == nil ||
		flagTrue(req.Flags, "no-attach") || flagTrue(req.Flags, "manifest-only") || flagTrue(req.Flags, "box-use") {
		return nil
	}
	count := 1
	switch req.Method {
	case "box.create", "box.start", "box.restart", "box.recreate":
	case "box.copy":
		count = 2
	default:
		return nil
	}
	if len(req.Args) != count || layout.ValidateExistingSpaceName(req.Space) != nil || layout.ValidateName("agentbox", req.Args[count-1]) != nil {
		return nil // never publish managedBoxName's display fallback
	}
	return publishResumeTarget(cmd, req.Space, req.Args[count-1], flagTrue(req.Flags, "no-autoupdate"), flagTrue(req.Flags, "passthrough"))
}

// publishResumeTarget writes only names and applicable attach options to
// the originating pane's context-owned channel, never a command or argv.
func publishResumeTarget(cmd *cobra.Command, space, box string, noAutoupdate, passthrough bool) error {
	r := termio.TabRequest{Op: "resume-target", Space: space, Box: box, NoAutoupdate: noAutoupdate, Passthrough: passthrough}
	kind := termio.ResumeTargetSpace
	if box != "" {
		kind = termio.ResumeTargetBox
	}
	if err := r.ValidateResumeTarget(kind); err != nil {
		return err
	}
	f := tabRequests(cmd.Context())
	if f == nil {
		return nil
	}
	if err := termio.WriteTabRequest(f, r); err != nil {
		return fmt.Errorf("record pane resume target: %w", err)
	}
	return nil
}
