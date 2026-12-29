package agentbox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// WaitForSandboxSocketFn is the readiness wait of every lifecycle path. Tests
// replace it, as they replace InspectEndpointBinaryFn: both run only in the
// space controller.
var WaitForSandboxSocketFn = WaitForSandboxSocket

// WaitForSandboxSocket waits for the supervisor to accept a connection and
// return its SSH greeting. Shared by create, recreate, restart (including
// policy rollback), and start of an existing container, which all run in the
// space controller: it is in the guest and probes the endpoint itself. An
// unresponsive listener ends with the caller's context or the given
// fail-safe; each probe keeps its own per-try limit and is retried.
func WaitForSandboxSocket(ctx context.Context, space, name string, timeout time.Duration) error {
	if !spaceenv.Native() {
		return errors.New("box SSH readiness requires the native space controller")
	}
	return waitForSandboxSocket(ctx, space, name, sandbox.SocketHostPath(name), timeout)
}

func waitForSandboxSocket(ctx context.Context, space, name, socketPath string, timeout time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	nextInspect := time.Time{}
	for waitCtx.Err() == nil {
		err := probeSandboxSSH(waitCtx, socketPath)
		if err == nil && waitCtx.Err() == nil {
			return nil
		}
		if time.Now().After(nextInspect) {
			if code, exited := sandboxContainerExit(waitCtx, space, name); exited {
				return fmt.Errorf("box %s exited with code %d before its SSH endpoint was ready; inspect with yoloctl box logs %s --space %s", name, code, name, space)
			}
			nextInspect = time.Now().Add(200 * time.Millisecond)
		}
		select {
		case <-waitCtx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("box SSH endpoint %s not ready after %s; inspect with yoloctl box logs %s --space %s: %w",
		socketPath, timeout, name, space, waitCtx.Err())
}

// A socket inode can outlive its listener across stop/recreate, so the
// socket file alone is not a readiness check: connect and require the actual
// SSH greeting, without starting a sandboxed process.
func probeSandboxSSH(ctx context.Context, path string) error {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(probe, "unix", path)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(probe, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := probe.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, "SSH-2.0-yoloctl-readiness\r\n"); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 256)).ReadString('\n')
	if err != nil {
		return err
	}
	if !strings.HasPrefix(line, "SSH-2.0-") || !strings.HasSuffix(line, "\n") {
		return fmt.Errorf("invalid sandbox SSH greeting")
	}
	return probe.Err()
}

// Only inspect state: container environment and logs can contain secrets.
// A failed/ambiguous inspect is not evidence of exit; keep the bounded SSH
// readiness wait in that case.
func sandboxContainerExit(ctx context.Context, space, name string) (int, bool) {
	probeCtx, cancel := context.WithTimeout(ctx, vmapi.GuestProbeTimeout)
	defer cancel()
	cmd := vmhost.ShellCommand(probeCtx, space, "sudo", "nerdctl", "inspect", "--type", "container", "--format", "{{json .State}}", name)
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	var state struct {
		Status   string
		Running  bool
		ExitCode *int
	}
	if json.Unmarshal(out, &state) != nil || state.Running || state.ExitCode == nil {
		return 0, false
	}
	if state.Status == "exited" || state.Status == "dead" {
		return *state.ExitCode, true
	}
	return 0, false
}
