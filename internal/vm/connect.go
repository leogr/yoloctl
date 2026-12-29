package vm

import (
	"context"
	"os/exec"

	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/internal/vmbinary"
)

// Connect selects the saved driver for one command. It never starts the VM,
// installs a companion or waits for the controller. Call again for a new
// command so a long-lived host view observes a changed selection.
func Connect(space string) Connection {
	driver, err := ForSpace(space)
	return Connection{space: space, driver: driver, err: err}
}

type Connection struct {
	space  string
	driver vmapi.Driver
	err    error
}

func (c Connection) command(ctx context.Context, dir string, args []string) *exec.Cmd {
	if c.err != nil {
		return failedCommand(ctx, c.err)
	}
	return c.driver.Shell(ctx, c.space, dir, args)
}

// GuestTool runs independently of the controller service. Retained inventory
// may use a verified temporary companion in place of the installed one.
func (c Connection) GuestTool(ctx context.Context, binary, action string) *exec.Cmd {
	return c.command(ctx, "", []string{"sudo", binary, "controller-internal", action})
}

// Controller supplies one bridge. The caller still performs the handshake.
func (c Connection) Controller(ctx context.Context) *exec.Cmd {
	return c.GuestTool(ctx, vmbinary.Path, "connect")
}

func (c Connection) ControllerService(ctx context.Context, action string) *exec.Cmd {
	if c.err != nil {
		return failedCommand(ctx, c.err)
	}
	return c.driver.ControllerService(ctx, c.space, action)
}

func (c Connection) InteractiveShell(ctx context.Context, args []string) *exec.Cmd {
	if c.err != nil {
		return failedCommand(ctx, c.err)
	}
	return c.driver.InteractiveShell(ctx, c.space, args)
}

// ReadStream numbers Follow requests on a retained connection. A zero number
// selects a finite command. Only the transport is reused. The caller supplies
// the current authority on every attempt, including a retry after a lost read.
type ReadStream struct {
	disk   string
	number uint64
}

func (s *ReadStream) Next(backend, disk string, drop func()) uint64 {
	if backend != "firecracker" {
		drop()
		return 0
	}
	if disk != s.disk {
		drop()
		s.disk = disk
	}
	s.number++
	return s.number
}
