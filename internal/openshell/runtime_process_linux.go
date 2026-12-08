package openshell

import (
	"os"
	"syscall"
)

type runtimeProcess struct {
	role        runtimeChildRole
	process     *os.Process
	originalPID int // Process.Release invalidates process.Pid after our sole wait.
	exited      bool
	status      syscall.WaitStatus
}
