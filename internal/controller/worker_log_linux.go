package controller

import (
	"os"

	"golang.org/x/sys/unix"
)

// OpenWorkerLog claims the worker's structured log pipe. It accepts only the
// appended write end whose identity the controller recorded in the private
// input, and makes it close-on-exec before the worker starts any child, so
// tools never inherit it and EOF arrives when the worker exits. A missing or
// mismatched descriptor is left untouched and logging falls back to stderr.
func OpenWorkerLog(work WorkerInput) *os.File {
	return openWorkerPipe(work.LogFD, work.LogPipe, "worker-log")
}

func OpenWorkerExec(work WorkerInput) *os.File {
	return openWorkerPipe(work.ExecFD, work.ExecPipe, "worker-exec")
}

func openWorkerPipe(fd int, expected *NativePhasePipeID, label string) *os.File {
	if fd <= 4 || expected == nil {
		return nil
	}
	actual, ok := nativePhasePipeIdentity(fd)
	if !ok || *actual != *expected {
		return nil
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err == nil {
		_, err = unix.FcntlInt(uintptr(fd), unix.F_SETFD, flags|unix.FD_CLOEXEC)
	}
	if err != nil {
		_ = unix.Close(fd)
		return nil
	}
	return os.NewFile(uintptr(fd), label)
}
