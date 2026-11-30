package vmservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// ErrChatServiceUnsupported is positive evidence that the guest has no
// Firecracker chat runtime. A failed query is separate from this result.
var ErrChatServiceUnsupported = errors.New("the running VM image cannot run a Firecracker chat service; recreate the Firecracker space with --update-vm-image")

// ChatSupported queries the booted supervisor without starting a unit.
func ChatSupported(ctx context.Context, c *container.Client) error {
	native, err := microvm(c)
	if err != nil {
		return err
	}
	if !native {
		return ErrChatServiceUnsupported
	}
	answer, err := request(ctx, c, vmwire.UnitRequest{Action: vmwire.ChatServiceCapabilityAction})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	switch answer {
	case vmwire.ChatServiceCapability:
		return nil
	case vmwire.ChatServiceUnavailable, "yoloctl-chat-service/v1":
		return ErrChatServiceUnsupported
	default:
		return fmt.Errorf("cannot confirm Firecracker chat service support (capability %q)", answer)
	}
}

// QuiesceChatForArchive checks the service writer while the controller is
// drained. Only the explicit stop option can retire the verified unit.
func QuiesceChatForArchive(ctx context.Context, c *container.Client, diskID, roomID string, stop bool) error {
	if err := ChatSupported(ctx, c); err != nil {
		return err
	}
	unit, err := vmwire.ChatServiceUnit(diskID, roomID)
	if err != nil {
		return err
	}
	action := vmwire.ChatArchiveCheckAction
	if stop {
		action = vmwire.ChatArchiveStopAction
	}
	_, err = request(ctx, c, vmwire.UnitRequest{Action: action, Unit: unit})
	return err
}

// RunChatClient carries the fixed operation through the root-only native
// supervisor. The supplied output writers are connected by pipes.
func RunChatClient(ctx context.Context, req vmwire.ChatClientRequest, in *os.File, out, notice io.Writer) error {
	if err := req.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/sbin/yoloctl-init", vmwire.ChatClientAction, string(raw))
	if in != nil {
		cmd.Stdin = in
	}
	cmd.Stdout = struct{ io.Writer }{out}
	cmd.Stderr = struct{ io.Writer }{notice}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("confined chat client: %w", err)
	}
	return nil
}
