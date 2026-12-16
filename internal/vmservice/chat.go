package vmservice

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// ErrChatServiceUnsupported is positive evidence that the guest has no chat
// runtime. A failed query is separate from this result.
var ErrChatServiceUnsupported = errors.New("the running VM cannot run a managed chat service")

func chatServiceMissingMedia(firecracker bool) error {
	if firecracker {
		return fmt.Errorf("%w. Recreate the Firecracker space with --update-vm-image", ErrChatServiceUnsupported)
	}
	return fmt.Errorf("%w. Recreate the Lima space to install its chat profile", ErrChatServiceUnsupported)
}

// ChatSupported accepts the existing Firecracker launcher as well as the
// portable room launcher.
func ChatSupported(ctx context.Context, c *container.Client) error {
	_, err := ChatPortable(ctx, c)
	return err
}

// ChatPortable checks whether the selected guest can read the vm-service
// marker before this controller writes or launches that form.
func ChatPortable(ctx context.Context, c *container.Client) (bool, error) {
	native, err := microvm(c)
	if err != nil {
		return false, err
	}
	query := request
	if !native {
		query = limaChatRequest
	}
	answer, err := query(ctx, c, vmwire.UnitRequest{Action: vmwire.ChatServiceCapabilityAction})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		return false, err
	}
	switch answer {
	case vmwire.ChatServiceCapability:
		return true, nil
	case vmwire.ChatServiceLegacyCapability:
		if native {
			return false, nil
		}
	case vmwire.ChatServiceUnavailable, "yoloctl-chat-service/v1":
		return false, chatServiceMissingMedia(native)
	}
	return false, fmt.Errorf("cannot confirm VM chat service support (capability %q)", answer)
}

func RequireChatRoomSupport(ctx context.Context, c *container.Client, portable bool) error {
	available, err := ChatPortable(ctx, c)
	if err != nil {
		return err
	}
	if portable && !available {
		// Only the older Firecracker launcher can return a nonportable result.
		return chatServiceMissingMedia(true)
	}
	return nil
}

// QuiesceChatForArchive checks the service writer while the controller is
// drained. Only the explicit stop option can retire the verified unit.
func QuiesceChatForArchive(ctx context.Context, c *container.Client, diskID, roomID string, stop bool) error {
	unit, err := vmwire.ChatServiceUnit(diskID, roomID)
	if err != nil {
		return err
	}
	action := vmwire.ChatArchiveCheckAction
	if stop {
		action = vmwire.ChatArchiveStopAction
	}
	native, err := microvm(c)
	if err != nil {
		return err
	}
	req := vmwire.UnitRequest{Action: action, Unit: unit}
	if !native {
		// The selected Lima controller may have a newer AIRC pin than the
		// installed profile. The guest verifies that profile at retirement.
		_, err := limaChatRequest(ctx, c, req)
		return err
	}
	if err := ChatSupported(ctx, c); err != nil {
		return err
	}
	_, err = request(ctx, c, req)
	return err
}

// errChatClientCapabilityUnknown is an older init's refusal of the query.
var errChatClientCapabilityUnknown = errors.New("the guest init has no chat client capability query")

var chatClientCapabilityRequest = request

// ChatClientSystemMessages reports whether the guest's stream request accepts
// SystemMessages, for the running chat unit. On Lima the client is this
// binary. On Firecracker it is the image's init: an older one refuses the
// read-only query before any effect and gets requests without the field.
func ChatClientSystemMessages(ctx context.Context, c *container.Client, unit string) (bool, error) {
	return chatClientSupports(ctx, c, unit, vmwire.ChatClientCapabilityAction, vmwire.ChatClientCapability)
}

// RequireChatExportDownload runs only when a service export fetches a file.
// Lima runs the current companion. A Firecracker guest must advertise the operation.
func RequireChatExportDownload(ctx context.Context, c *container.Client, unit string) error {
	ok, err := chatClientSupports(ctx, c, unit, vmwire.ChatExportCapabilityAction, vmwire.ChatExportCapability)
	if err == nil && !ok {
		return fmt.Errorf("the Firecracker guest lacks attachment export support; run yoloctl space recreate %s --update-vm-image", c.Env())
	}
	return err
}

// ChatArtifact8Supported checks the reader before the chat service is started.
// On Lima the selected controller companion runs the artifact client.
func ChatArtifact8Supported(ctx context.Context, c *container.Client) (bool, error) {
	return chatClientSupports(ctx, c, "", vmwire.ChatArtifact8CapabilityAction, vmwire.ChatArtifact8Capability)
}

func chatClientSupports(ctx context.Context, c *container.Client, unit, action, capability string) (bool, error) {
	native, err := microvm(c)
	if err != nil || !native {
		return err == nil, err
	}
	answer, err := chatClientCapabilityRequest(ctx, c, vmwire.UnitRequest{Action: action, Unit: Unit{Name: unit}})
	if cause := ctx.Err(); cause != nil {
		return false, cause
	}
	if errors.Is(err, errChatClientCapabilityUnknown) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if answer != capability {
		return false, fmt.Errorf("cannot confirm the guest chat client's %s (capability %q)", action, answer)
	}
	return true, nil
}

// RunChatClient carries the fixed operation through the root-only native
// supervisor. The supplied output writers are connected by pipes.
func RunChatClient(ctx context.Context, c *container.Client, req vmwire.ChatClientRequest, in *os.File, out, notice io.Writer) error {
	if err := req.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	native, err := microvm(c)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	if native {
		cmd = exec.CommandContext(ctx, "/sbin/yoloctl-init", vmwire.ChatClientAction, string(raw))
	} else {
		cmd = exec.CommandContext(ctx, vmwire.GuestBinary, vmwire.LimaChatCommand, "client", string(raw))
	}
	if in != nil {
		cmd.Stdin = in
	}
	cmd.Stdout = struct{ io.Writer }{out}
	cmd.Stderr = struct{ io.Writer }{notice}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.Exited() && exit.ExitCode() == vmwire.ChatClientFailureExit {
			return vmwire.ChatClientExit{Status: 1}
		}
		return fmt.Errorf("confined chat client: %w", err)
	}
	return nil
}

func limaChatRequest(ctx context.Context, c *container.Client, req vmwire.UnitRequest) (string, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return "", err
	}
	cmd := vm.ShellCommand(ctx, c.Env(), "sudo", vmwire.GuestBinary, vmwire.LimaChatCommand, "unit")
	cmd.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("chat service on Lima: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
