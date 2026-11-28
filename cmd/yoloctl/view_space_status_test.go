package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/audit"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestViewSpaceDiagnosticRequiresConfirmedStop(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	target := controllerTarget{Space: boot.Name, DiskID: boot.DiskID}
	original := controllerSpaceLookup
	t.Cleanup(func() { controllerSpaceLookup = original })
	failed := errors.New("inventory unavailable")
	for _, tc := range []struct {
		name, status, detail string
		found                bool
		err                  error
	}{
		{name: "stopped", status: "Stopped", found: true},
		{name: "running", status: "Running", found: true},
		{name: "missing", status: "Stopped"},
		{name: "paused", status: "Paused", detail: "host storage paused", found: true},
		{name: "starting", status: "Starting", found: true},
		{name: "failed", status: "Stopped", found: true, err: failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			controllerSpaceLookup = func(ctx context.Context, name string) (vmhost.Instance, bool, error) {
				if name != target.Space {
					t.Fatalf("looked up %q instead of %q", name, target.Space)
				}
				return vmhost.Instance{Name: name, Status: tc.status, StatusDetail: tc.detail}, tc.found, tc.err
			}
			_, legacyErr := checkControllerSpace(t.Context(), boot.Name)
			viewErr := viewSpaceError(legacyErr)
			var stopped vmapi.SpaceStoppedError
			wantStopped := tc.name == "stopped"
			if errors.As(viewErr, &stopped) != wantStopped || (observeStoppedSpace(t.Context(), target) != "") != wantStopped {
				t.Fatalf("confirmed stop=%t, got %v and %q", wantStopped, viewErr, stopped)
			}
			if wantStopped && (legacyErr.Error() != "space work is not running; start it with: yoloctl space start work" ||
				viewErr.Error() != "Space work is stopped. Start it with: yoloctl space start work" || !IsUserError(viewErr)) {
				t.Fatalf("legacy=%v, live=%v", legacyErr, viewErr)
			}
			hasHint := viewErr != nil && strings.Contains(viewErr.Error(), "yoloctl space start")
			if hasHint != (wantStopped || tc.name == "missing") {
				t.Fatalf("wrong start hint: %v", viewErr)
			}
			if tc.detail != "" && (viewErr == nil || viewErr.Error() != tc.detail) {
				t.Fatalf("lost pause cause: %v", viewErr)
			}
			if tc.err != nil && !errors.Is(viewErr, tc.err) {
				t.Fatalf("lost lookup cause: %v", viewErr)
			}
		})
	}

	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		t.Fatal("unverified declaration reached VM adapter")
		return vmhost.Instance{}, false, nil
	}
	replaced := target
	replaced.DiskID += "-old"
	if stopped := observeStoppedSpace(t.Context(), replaced); stopped != "" {
		t.Fatalf("replacement was reported to an old view: %v", stopped)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if stopped := observeStoppedSpace(cancelled, target); stopped != "" {
		t.Fatalf("cancelled read reported stopped: %v", stopped)
	}
	if _, err := checkControllerSpace(t.Context(), "removed"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed space: %v", err)
	}
	boot.VM.Backend = "firecracker"
	boot.VM.Image = filepath.Join(t.TempDir(), "original")
	boot.ImageUpdate = &spaceconfig.VMImageUpdate{Previous: boot.VM.Image, Phase: "prepared", Target: filepath.Join(t.TempDir(), "replacement"), Bundle: boot.Bundle}
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	_, pendingErr := checkControllerSpace(t.Context(), boot.Name)
	if pendingErr == nil || !strings.Contains(pendingErr.Error(), "pending VM image update") {
		t.Fatalf("pending image update: %v", pendingErr)
	}
	boot.ImageUpdate = nil
	boot.VM.Image = ""
	boot.VM.Backend = "lima"
	boot.Bundle = "an-older-controller"
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	_, err := checkControllerSpace(t.Context(), boot.Name)
	var stopped vmapi.SpaceStoppedError
	if err == nil || errors.As(err, &stopped) || !strings.Contains(err.Error(), "selects controller bundle") {
		t.Fatalf("wrong bundle: %v", err)
	}
}

func TestStoppedSpaceViewsUseSelectedLimaInventory(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	boot.VM.LimaHome = t.TempDir()
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	peer := saveSpaceLookupFixture(t, "peer")
	peer.VM.LimaHome = boot.VM.LimaHome
	if err := peer.Save(); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, name := range []string{"work", "peer"} {
		if err := os.Mkdir(filepath.Join(boot.VM.LimaHome, "yolo-"+name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	calls := filepath.Join(bin, "calls")
	t.Setenv("YOLO_TEST_VM_CALLS", calls)
	const script = `#!/bin/sh
printf '%s\n' "$*" >> "$YOLO_TEST_VM_CALLS"
[ "$*" = "list --format json" ] || exit 97
printf '%s\n' '{"name":"yolo-work","status":"Stopped"}' '{"name":"yolo-peer","status":"Running"}'
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var stopped vmapi.SpaceStoppedError
	_, err := currentFollowGrants(t.Context(), boot.Name)
	if !errors.As(err, &stopped) || string(stopped) != boot.Name {
		t.Fatalf("follow grants should report the exact stopped Lima VM: %v", err)
	}
	err = streamSpaceView(t.Context(), boot.Name, time.Second, nil)
	if !errors.As(err, &stopped) || string(stopped) != boot.Name {
		t.Fatalf("space view should report the exact stopped Lima VM: %v", err)
	}
	log, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(log); got != "list --format json\nlist --format json\n" {
		t.Fatalf("unexpected adapter calls: %q", got)
	}
}

func TestAuditViewExplainsFailedReadOnlyWhenItsSpaceStopped(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	boot := saveSpaceLookupFixture(t, "work")
	disconnected := errors.New("controller disconnected")
	target := controllerTarget{Space: boot.Name, DiskID: boot.DiskID,
		Call: func(_ context.Context, req controller.Request, _ controller.ClientIO) error {
			if req.Method != "audit.status" || req.Space != boot.Name {
				t.Fatalf("unexpected audit read: %#v", req)
			}
			return disconnected
		}}
	original := controllerSpaceLookup
	t.Cleanup(func() { controllerSpaceLookup = original })
	for _, status := range []string{"Running", "Stopped"} {
		controllerSpaceLookup = func(_ context.Context, name string) (vmhost.Instance, bool, error) {
			return vmhost.Instance{Name: name, Status: status}, true, nil
		}
		batch, err := fetchAuditView(t.Context(), target, audit.Query{})
		var stopped vmapi.SpaceStoppedError
		if status == "Stopped" && (!errors.As(err, &stopped) || string(stopped) != boot.Name) ||
			status == "Running" && !errors.Is(err, disconnected) || len(batch.Events) != 0 {
			t.Fatalf("audit failed read with status %s: batch=%+v, err=%v", status, batch, err)
		}
	}
}
