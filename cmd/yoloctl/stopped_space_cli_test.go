package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/audit"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

func TestStoppedSpaceCLIReportKeepsPartialResults(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	stubOperatorClient(t, nil)
	stopped := saveSpaceLookupFixture(t, "work")
	saveSpaceLookupFixture(t, "healthy")
	oldLookup, oldCall := controllerSpaceLookup, callControllerView
	t.Cleanup(func() { controllerSpaceLookup, callControllerView = oldLookup, oldCall })
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		status := "Running"
		if name == stopped.Name {
			status = "Stopped"
		}
		return vmhost.Instance{Name: name, Status: status}, true, nil
	}
	for _, args := range [][]string{
		{"box", "list", "--space", "work", "--json"},
		{"space", "storage", "work", "--json"},
		{"space", "operation", "work"},
		{"chat", "status", "--space", "work"},
	} {
		out, err := executeSpaceLookupCLI(t, args...)
		if classifyError(err) != exitUser || !strings.Contains(err.Error(), "Space work is stopped. Start it with: yoloctl space start work") || out != "" {
			t.Fatalf("%v: unexpected status, diagnostic or stdout: %v, %q", args, err, out)
		}
	}

	callControllerView = func(_ context.Context, boot *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		if boot.Name != "healthy" || req.Method != "agent.status" {
			t.Fatalf("unexpected read on %q: %s", boot.Name, req.Method)
		}
		_, err := io.WriteString(streams.Out, `[{"name":"helper","runtime_status":"Up","agent":"codex","installed_version":"1.0.0","drift":"unchecked"}]`)
		return err
	}
	var stdout, diagnostics, expected bytes.Buffer
	restoreLogger := bindCLITestLogger(t, &diagnostics)
	defer restoreLogger()
	cmd := newAgentStatusCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"--all-spaces", "--json"})
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cmd.RunE = func(cmd *cobra.Command, _ []string) error { return controllerAllSpaces(cmd, "agent.status") }
	err := cmd.ExecuteContext(t.Context())
	if classifyError(err) != exitRuntime || !strings.Contains(err.Error(), "partial results: 1 space(s) unavailable") {
		t.Fatalf("partial results status: %v", err)
	}
	if err := writeAgentStatusJSON(&expected, []agentStatusRow{{Space: "healthy", Name: "helper", RuntimeStatus: "Up",
		Agent: "codex", InstalledVersion: "1.0.0", Drift: "unchecked"}}); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != expected.String() || !strings.Contains(diagnostics.String(), "yoloctl space start work") {
		t.Fatalf("partial output=%q, want %q; diagnostics=%q", stdout.String(), expected.String(), diagnostics.String())
	}
}

func TestStoppedSpaceLogHintsPreserveOutputAndExit(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	oldLookup, oldTarget := controllerSpaceLookup, controllerTargetForCommand
	t.Cleanup(func() { controllerSpaceLookup, controllerTargetForCommand = oldLookup, oldTarget })
	status := "Running"
	controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: name, Status: status}, true, nil
	}
	lost := &controller.OutcomeUnknown{ID: "test-id", Method: "box.logs", Space: boot.Name, Cause: io.EOF}
	calls := 0
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: boot.Name, DiskID: boot.DiskID,
			Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				calls++
				if req.Method != "box.logs" {
					t.Fatalf("unexpected request %s", req.Method)
				}
				_, _ = io.WriteString(streams.Out, "2026-11-05T20:44:42.925Z INFO openshell_supervisor: retained box log\n")
				return lost
			}}, nil
	}
	var runningBox, runningAudit string
	for _, step := range []string{"Running", "Stopped"} {
		status = step
		box, boxErr := executeSpaceLookupCLI(t, "box", "logs", "helper", "--space", boot.Name, "--follow")
		if !errors.Is(boxErr, lost) || classifyError(boxErr) != exitRuntime {
			t.Fatalf("box logs on %s lost uncertainty or exit classification: %v", step, boxErr)
		}
		auditCmd, auditTarget, auditOut, _ := auditLogFixture(t, []string{"Warning"}, io.ErrUnexpectedEOF)
		auditTarget.Space, auditTarget.DiskID = boot.Name, boot.DiskID
		if err := auditCmd.Flags().Set("json", "true"); err != nil {
			t.Fatal(err)
		}
		auditErr := streamAuditLogs(auditCmd, auditTarget, audit.Query{}, true, func(context.Context) error {
			t.Fatal("failed audit stream started another read")
			return nil
		})
		if classifyError(auditErr) != exitRuntime || !strings.Contains(auditErr.Error(), "incomplete or oversized audit response") {
			t.Fatalf("audit logs on %s lost failure: %v", step, auditErr)
		}
		hint := "yoloctl space start work"
		if strings.Contains(boxErr.Error(), hint) != (step == "Stopped") ||
			strings.Contains(auditErr.Error(), hint) != (step == "Stopped") {
			t.Fatalf("wrong hint on %s: box=%v audit=%v", step, boxErr, auditErr)
		}
		if step == "Running" {
			runningBox, runningAudit = box, auditOut.String()
			continue
		}
		if box != runningBox || box == "" || auditOut.String() != runningAudit || auditOut.Len() == 0 {
			t.Fatalf("status hint changed existing log data: box=%q audit=%q", box, auditOut.String())
		}
	}
	if calls != 2 {
		t.Fatalf("diagnostic replayed a request: %d calls", calls)
	}
}

func TestStoppedSpaceShellAndGuestLogsKeepTheirExitClass(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	boot.VM.LimaHome = t.TempDir()
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(boot.VM.LimaHome, "yolo-work"), 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const fixture = `#!/bin/sh
case "$1" in
 list) printf '%s\n' '{"name":"yolo-work","status":"Stopped"}' ;;
 shell) printf '%s\n' 'retained guest log'; printf '%s\n' 'closing guest log' >&2; exit 7 ;;
 *) exit 97 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	if err := ensureSpaceRunningForShell(t.Context(), boot.Name, false); classifyError(err) != exitUser ||
		!strings.Contains(err.Error(), "yoloctl space start work") || !strings.Contains(err.Error(), "--start") {
		t.Fatalf("shell preflight: %v", err)
	}
	var out bytes.Buffer
	err := tailUnitLog(t.Context(), boot.Name, "yoloctl-audit", 10, true, &out, io.Discard)
	code, exited := subprocessExitCode(err)
	if classifyError(err) != exitRuntime || !exited || code != 7 ||
		!strings.Contains(err.Error(), "yoloctl space start work") || !strings.Contains(out.String(), "retained guest log") {
		t.Fatalf("unit logs lost output or exit: %v, %q", err, out.String())
	}

	// An existing same-name disk replacement cannot explain an earlier
	// stream's failure, even when the replacement VM is stopped.
	replacement := *boot
	replacement.DiskID = "deadbeef00112233deadbeef00112233"
	replacement.DiskUUID = "replacement-disk"
	var swapped bool
	diagnostics := stoppedLogWriter(func(data []byte) (int, error) {
		saveErr := replacement.Save()
		swapped = saveErr == nil
		return len(data), saveErr
	})
	out.Reset()
	err = tailUnitLog(t.Context(), boot.Name, "yoloctl-audit", 10, true, &out, diagnostics)
	code, exited = subprocessExitCode(err)
	if !swapped || !exited || code != 7 || !strings.Contains(out.String(), "retained guest log") ||
		strings.Contains(err.Error(), "yoloctl space start") {
		t.Fatalf("old log used a replacement disk: replaced=%v err=%v out=%q", swapped, err, out.String())
	}

	out.Reset()
	err = tailUnitLog(t.Context(), "legacy", "yoloctl-audit", 10, true, &out, io.Discard)
	code, exited = subprocessExitCode(err)
	if !exited || code != 7 || !strings.Contains(out.String(), "retained guest log") ||
		strings.Contains(err.Error(), "yoloctl space start") {
		t.Fatalf("retained Lima log lost its legacy read: %v, %q", err, out.String())
	}
}

type stoppedLogWriter func([]byte) (int, error)

func (w stoppedLogWriter) Write(data []byte) (int, error) { return w(data) }

func TestAuditLogLocalWriteFailureSkipsStopProbe(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	cmd, target, _, _ := auditLogFixture(t, []string{"Warning"}, nil)
	target.Space, target.DiskID = boot.Name, boot.DiskID
	if err := cmd.Flags().Set("json", "true"); err != nil {
		t.Fatal(err)
	}
	cmd.SetOut(stoppedLogWriter(func([]byte) (int, error) { return 0, syscall.ENOSPC }))
	original := controllerSpaceLookup
	t.Cleanup(func() { controllerSpaceLookup = original })
	probes := 0
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		probes++
		return vmhost.Instance{Name: boot.Name, Status: "Stopped"}, true, nil
	}
	if err := streamAuditLogs(cmd, target, audit.Query{}, false, nil); err != syscall.ENOSPC || probes != 0 {
		t.Fatalf("local output failure changed: error=%v VM lookups=%d", err, probes)
	}
}

func TestGuestUnitLogLocalWriteFailureSkipsStopProbe(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const fixture = `#!/bin/sh
[ "$1" = shell ] || exit 97
printf '%s' 'guest output'
[ "$YOLO_TEST_FINAL_LINE" = unterminated ] || printf '\n'
exit "$YOLO_TEST_GUEST_EXIT"
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	original := controllerSpaceLookup
	t.Cleanup(func() { controllerSpaceLookup = original })
	probes := 0
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		probes++
		return vmhost.Instance{Name: boot.Name, Status: "Stopped"}, true, nil
	}
	for _, mode := range []string{"terminated", "unterminated"} {
		for _, exit := range []string{"0", "7"} {
			t.Run(mode+" guest exit "+exit, func(t *testing.T) {
				t.Setenv("YOLO_TEST_FINAL_LINE", mode)
				t.Setenv("YOLO_TEST_GUEST_EXIT", exit)
				out := stoppedLogWriter(func([]byte) (int, error) { return 0, syscall.ENOSPC })
				err := tailUnitLog(t.Context(), boot.Name, "yoloctl-audit", 10, true, out, io.Discard)
				if err != syscall.ENOSPC || probes != 0 {
					t.Fatalf("local output failure changed: error=%v VM lookups=%d", err, probes)
				}
			})
		}
	}
}

func TestBoxLogClosedOutputSkipsStopProbe(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	oldLookup, oldTarget := controllerSpaceLookup, controllerTargetForCommand
	t.Cleanup(func() { controllerSpaceLookup, controllerTargetForCommand = oldLookup, oldTarget })
	probes := 0
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		probes++
		return vmhost.Instance{Name: boot.Name, Status: "Stopped"}, true, nil
	}
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: boot.Name, DiskID: boot.DiskID,
			Call: func(_ context.Context, _ controller.Request, streams controller.ClientIO) error {
				_, err := io.WriteString(streams.Out, "2026-11-05T20:44:42.925Z INFO openshell_supervisor: retained box log\n")
				return err
			}}, nil
	}
	reader, output := io.Pipe()
	_ = reader.Close()
	defer func() { _ = output.Close() }()
	root := newClientRootCmd()
	root.SetArgs([]string{"box", "logs", "helper", "--space", boot.Name, "--follow"})
	root.SetOut(output)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader(""))
	err := root.ExecuteContext(t.Context())
	if !errors.Is(err, io.ErrClosedPipe) || probes != 0 || strings.Contains(err.Error(), "yoloctl space start") {
		t.Fatalf("closed local box log output: error=%v VM lookups=%d", err, probes)
	}
}
