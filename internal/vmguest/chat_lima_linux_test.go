//go:build linux && (amd64 || arm64)

package vmguest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/vmwire"
)

func TestLimaChatSystemdProcessRequiresExactIdentity(t *testing.T) {
	const id = "11111111111111111111111111111111"
	const name = vmwire.ChatServiceUnitPrefix + id + ".service"
	const active = "Id=" + name + "\nLoadState=loaded\nActiveState=active\nMainPID=42\nInvocationID=" + id + "\nControlGroup=/system.slice/" + name + "\n"
	const absent = "Id=" + name + "\nLoadState=not-found\nActiveState=inactive\nMainPID=0\nInvocationID=\nControlGroup=\n"
	for _, tc := range []struct {
		name, text  string
		absent, bad bool
	}{
		{name: "active", text: active},
		{name: "absent", text: absent, absent: true},
		{name: "wrong group", text: strings.Replace(active, "/system.slice/", "/user.slice/", 1), bad: true},
		{name: "active pid missing", text: strings.Replace(active, "MainPID=42", "MainPID=0", 1), bad: true},
		{name: "active invocation missing", text: strings.Replace(active, "InvocationID="+id, "InvocationID=", 1), bad: true},
		{name: "duplicate", text: absent + "MainPID=42\n", bad: true},
		{name: "stale group on absent unit", text: strings.Replace(absent, "ControlGroup=", "ControlGroup=/system.slice/"+name, 1), bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unit, isAbsent, err := parseLimaChatUnit(name, tc.text)
			if (err != nil) != tc.bad || isAbsent != tc.absent {
				t.Fatalf("unit %+v, absent %v, error %v", unit, isAbsent, err)
			}
			if !tc.bad && !tc.absent && (unit.process.PID != 42 || unit.process.LaunchID != id) {
				t.Fatalf("wrong verified process %+v", unit.process)
			}
		})
	}
}

func TestLimaChatOldProfileCanRetireButCannotLaunch(t *testing.T) {
	const diskID, roomID = "11111111111111111111111111111111", "22222222222222222222222222222222"
	unit, err := vmwire.ChatServiceUnit(diskID, roomID)
	if err != nil {
		t.Fatal(err)
	}
	boot := vmwire.Boot{DiskID: diskID}
	old := limaChatReceipt{Version: 1, Arch: runtime.GOARCH, Asset: chatDigest([]byte("old archive")),
		Server: chatDigest([]byte("old aircd")), Client: chatDigest([]byte("old airc"))}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := parseLimaChatReceipt(raw)
	if err != nil || receipt != old {
		t.Fatalf("valid older profile receipt failed: %+v %v", receipt, err)
	}
	server := filepath.Join(t.TempDir(), "aircd")
	client := filepath.Join(t.TempDir(), "airc")
	if err := os.WriteFile(server, []byte("old aircd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(client, []byte("old airc"), 0o700); err != nil {
		t.Fatal(err)
	}
	profile := func(current bool) error {
		if err := verifyLimaChatFileDigest(server, receipt.Server); err != nil {
			return err
		}
		if err := verifyLimaChatFileDigest(client, receipt.Client); err != nil {
			return err
		}
		return checkLimaChatPin(receipt, current)
	}
	for _, tc := range []struct {
		name   string
		action string
		stop   bool
	}{
		{"already inactive", vmwire.ChatArchiveCheckAction, false},
		{"running writer", vmwire.ChatArchiveStopAction, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := 0
			_, err := dispatchLimaChatUnit(t.Context(), boot, vmwire.UnitRequest{Action: tc.action, Unit: unit}, profile,
				func(_ context.Context, name string, stop bool) error {
					called++
					if name != unit.Name || stop != tc.stop {
						t.Fatalf("wrong verified retirement: %q, stop=%v", name, stop)
					}
					return nil
				})
			if err != nil || called != 1 {
				t.Fatalf("old profile did not reach retirement: %d calls, %v", called, err)
			}
		})
	}
	for _, action := range []string{vmwire.ChatServiceCapabilityAction, "start"} {
		out, err := dispatchLimaChatUnit(t.Context(), boot, vmwire.UnitRequest{Action: action, Unit: unit}, profile,
			func(context.Context, string, bool) error { t.Fatal("unexpected retirement"); return nil })
		if action == "start" && !errors.Is(err, errLimaChatUnavailable) || action == vmwire.ChatServiceCapabilityAction && (err != nil || out != vmwire.ChatServiceUnavailable) {
			t.Fatalf("%s accepted an older pin: %q, %v", action, out, err)
		}
	}
	if err := os.WriteFile(server, []byte("tampered aircd"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = dispatchLimaChatUnit(t.Context(), boot, vmwire.UnitRequest{Action: vmwire.ChatArchiveStopAction, Unit: unit}, profile,
		func(context.Context, string, bool) error { t.Fatal("retired an unverified profile"); return nil })
	if err == nil || !strings.Contains(err.Error(), "differs from its provisioning receipt") {
		t.Fatalf("retirement did not preserve the profile error: %v", err)
	}
}

// systemd-run --quiet says nothing when the service ends before it is ready.
// The error carries the supervisor's reason for this start and nothing that the
// chat program wrote: that can quote the room's configuration.
func TestLimaChatFailedStartNamesTheSupervisorsReason(t *testing.T) {
	const disk, room = "11111111111111111111111111111111", "22222222222222222222222222222222"
	unit, err := vmwire.ChatServiceUnit(disk, room)
	if err != nil {
		t.Fatal(err)
	}
	bin, temp := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("TMPDIR", temp)
	program := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// The chat program's own words are in the journal only.
	program("journalctl", "echo 'token_sha256 = private-marker'")
	// The supervisor's last argument is the file for its reason. The starts
	// follow each other at once, so a time could not tell them apart.
	for _, tc := range []struct{ name, run, want string }{
		{"the supervisor's reason", `for last; do :; done; printf 'stat /proc/6179/exe: no such file or directory' >"$last"; exit 1`,
			"systemd-run: exit status 1: stat /proc/6179/exe: no such file or directory"},
		{"no reason, right after a start that had one", "exit 1", "systemd-run: exit status 1"},
		{"systemd's reason", "echo 'Unit exists.' >&2; exit 1", "systemd-run: exit status 1: Unit exists."},
	} {
		program("systemd-run", tc.run)
		_, err := dispatchLimaChatUnit(t.Context(), vmwire.Boot{DiskID: disk}, vmwire.UnitRequest{Action: "start", Unit: unit},
			func(bool) error { return nil }, nil)
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: a failed start says %q, want %q", tc.name, err, tc.want)
		}
		if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
			t.Fatalf("%s: the start left %v, %v", tc.name, left, err)
		}
	}
}

func TestLimaChatServerLeavesItsReason(t *testing.T) {
	reason := filepath.Join(t.TempDir(), "reason")
	if err := LimaChatServer(t.Context(), vmwire.Boot{}, "no disk", "no room", reason); err == nil {
		t.Fatal("a chat server started without a room")
	} else if _, statErr := os.Lstat(reason); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the reason made a file that nobody reads: %v", statErr)
	}
	if err := os.WriteFile(reason, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err := LimaChatServer(t.Context(), vmwire.Boot{}, "no disk", "no room", reason)
	if raw, readErr := os.ReadFile(reason); readErr != nil || err == nil || string(raw) != err.Error() {
		t.Fatalf("the start would read %q, %v; the server failed with %v", raw, readErr, err)
	}
}

// A process whose program is being replaced has no /proc/PID/exe for a moment.
// The wait must not take that for the end of the chat program, and must still
// report a child that has ended, with the child's own status.
func TestLimaChatStartWaitsForTheProgramOfALiveChild(t *testing.T) {
	missing := &os.PathError{Op: "stat", Path: "/proc/1/exe", Err: os.ErrNotExist}
	start := func(script string) *exec.Cmd {
		cmd := exec.Command("/bin/sh", "-c", script)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		return cmd
	}

	asked := 0
	if err := waitLimaChatDaemon(t.Context(), start("exec sleep 60"), func() (bool, error) {
		if asked++; asked < 3 {
			return false, missing
		}
		return true, nil
	}); err != nil || asked != 3 {
		t.Fatalf("a live child without a program for a moment: %v after %d looks", err, asked)
	}

	if err := waitLimaChatDaemon(t.Context(), start("echo private-marker >&2; exit 7"), func() (bool, error) { return false, missing }); err == nil || err.Error() != "exit status 7" {
		t.Fatalf("an ended child is reported as %v, want its status alone", err)
	}
	if err := waitLimaChatDaemon(t.Context(), start("exit 0"), func() (bool, error) { return false, missing }); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a child that ended with 0 before it was ready is reported as %v", err)
	}
}
