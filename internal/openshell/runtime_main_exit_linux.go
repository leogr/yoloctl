package openshell

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	runtimeMainExitName             = "main-exit"
	runtimeMainAttachmentsEndedName = "main-attachments-ended"
	// A fixed wait whose end fails nothing: the box stops as it should once
	// its main process has exited. It is kept independent of the endpoint's
	// close fail-safe, which would keep a finished box up for minutes.
	runtimeMainExitWait = 4 * time.Second
)

// runtimeMainExit is carried through normal relay/child cleanup to the helper's
// entry point. A nil code means a present but invalid marker, not a known exit.
type runtimeMainExit struct{ code *int }

func (e *runtimeMainExit) Error() string {
	if e.code == nil {
		return "OpenShell main exited without a valid exit code"
	}
	return fmt.Sprintf("OpenShell main exited with code %d", *e.code)
}

func (e *runtimeMainExit) exitCode() int {
	if e.code == nil {
		return 1
	}
	return *e.code
}

func stopForRuntimeMainExit(record RuntimeRecord, children []*runtimeProcess, exit *runtimeMainExit, admission *atomic.Bool, publish func(RuntimeRecord, RuntimeStatus) error) error {
	admission.Store(false)
	status := observeRuntimeEnd(record, "stopping", "cleanup-unproved", children, exit, time.Now())
	if err := publish(record, status); err != nil {
		return errors.Join(exit, err)
	}
	return exit
}

func observeRuntimeEnd(record RuntimeRecord, phase, reason string, children []*runtimeProcess, outcome error, now time.Time) RuntimeStatus {
	status := observeRuntimeStatus(record, phase, reason, children, now)
	var exit *runtimeMainExit
	if errors.As(outcome, &exit) {
		status.Reason, status.MainExit = "main-exited", exit.code
	}
	return status
}

// Both markers use the pinned atomic producer's .<basename>.tmp-<PID>.
func runtimeMainExitTemporary(name string) bool {
	for _, marker := range []string{runtimeMainExitName, runtimeMainAttachmentsEndedName} {
		prefix := "." + marker + ".tmp-"
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
		return err == nil && pid > 0 && name == prefix+strconv.Itoa(pid)
	}
	return false
}

// Normal cleanup uses errors.Join. Report its failures without treating the
// main process's ordinary exit as an infrastructure failure.
func runtimeMainExitDiagnostics(err error) error {
	if _, ok := err.(*runtimeMainExit); ok {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var diagnostics error
		for _, part := range joined.Unwrap() {
			diagnostics = errors.Join(diagnostics, runtimeMainExitDiagnostics(part))
		}
		return diagnostics
	}
	return err
}
