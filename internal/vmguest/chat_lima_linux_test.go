//go:build linux && (amd64 || arm64)

package vmguest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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
