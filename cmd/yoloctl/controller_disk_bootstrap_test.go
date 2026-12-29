package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/accountstate"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// bootstrapDiskVM records the deployment VM calls the disk bootstrap makes.
type bootstrapDiskVM struct {
	controllerDeploymentVM
	events    *[]string
	revokeErr error
}

func (v bootstrapDiskVM) SetAccountDisk(space, id string, format bool) error {
	if format {
		*v.events = append(*v.events, "allow format")
	} else {
		*v.events = append(*v.events, "revoke format")
		return v.revokeErr
	}
	return nil
}

// stubDiskBootstrap replaces the companion install and the account-storage
// request; the injected errors fail the step they name.
func stubDiskBootstrap(t *testing.T, events *[]string, fail map[string]error, uuid string) {
	t.Helper()
	oldInstall, oldInitialize := installControllerBinary, initializeAccountDisk
	t.Cleanup(func() { installControllerBinary, initializeAccountDisk = oldInstall, oldInitialize })
	installControllerBinary = func(_ context.Context, space string) error {
		*events = append(*events, "install "+space)
		return fail["install"]
	}
	initializeAccountDisk = func(_ context.Context, space, id, diskUUID string, uid, gid int, req accountstate.Request) (accountstate.Result, error) {
		*events = append(*events, "account-state "+req.Action+" "+space)
		if diskUUID != "" || id == "" {
			t.Fatalf("initialize for disk %q with UUID %q", id, diskUUID)
		}
		return accountstate.Result{UUID: uuid}, fail["initialize"]
	}
}

// A fresh space's companion is installed before its first account-storage
// request, which it serves; the UUID is saved after the format permission is
// revoked. A failed install or initialization saves nothing, and a retry
// repeats both. Without initialization authority nothing runs.
func TestDiskBootstrapInstallsTheCompanionBeforeFirstUse(t *testing.T) {
	injected := errors.New("injected")
	for _, tc := range []struct {
		name       string
		uuid       string
		authority  bool
		fail       map[string]error
		reported   string
		wantEvents []string
		wantErr    string
		wantUUID   string
	}{
		{name: "fresh disk", authority: true, reported: "disk-uuid",
			wantEvents: []string{"install fixture", "account-state initialize fixture", "revoke format"}, wantUUID: "disk-uuid"},
		{name: "install fails", authority: true, reported: "disk-uuid", fail: map[string]error{"install": injected},
			wantEvents: []string{"install fixture"}, wantErr: "injected"},
		{name: "initialize fails", authority: true, fail: map[string]error{"initialize": injected},
			wantEvents: []string{"install fixture", "account-state initialize fixture"}, wantErr: "injected"},
		{name: "no UUID reported", authority: true,
			wantEvents: []string{"install fixture", "account-state initialize fixture"}, wantErr: "did not report its UUID"},
		{name: "format permission revocation fails", authority: true, reported: "disk-uuid", fail: map[string]error{"revoke": injected},
			wantEvents: []string{"install fixture", "account-state initialize fixture", "revoke format"}, wantErr: "injected"},
		// Not a state a bootstrap can save: only the deployment's own check
		// stands between it and the disk.
		{name: "no authority", wantErr: "no initialization authority", wantUUID: "retained-uuid"},
		{name: "initialized disk", uuid: "retained-uuid", wantEvents: []string{"install fixture"}, wantUUID: "retained-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot := imageUpdateFixture(t)
			boot.DiskUUID, boot.Initializing = tc.uuid, tc.authority
			if tc.uuid != "" || tc.authority {
				if err := boot.Save(); err != nil {
					t.Fatal(err)
				}
			}
			var events []string
			stubDiskBootstrap(t, &events, tc.fail, tc.reported)
			err := installAndInitializeDisk(t.Context(), boot, bootstrapDiskVM{events: &events, revokeErr: tc.fail["revoke"]})
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err %v, want %q", err, tc.wantErr)
			}
			if !slices.Equal(events, tc.wantEvents) {
				t.Fatalf("events %q, want %q", events, tc.wantEvents)
			}
			saved, err := spaceconfig.LoadBootstrap(boot.Name)
			if err != nil {
				t.Fatal(err)
			}
			if saved.DiskUUID != tc.wantUUID || saved.Initializing != (tc.wantUUID == "" && tc.authority) {
				t.Fatalf("saved UUID %q initializing %t", saved.DiskUUID, saved.Initializing)
			}
		})
	}
}

// A space that selects another controller build is refused before anything
// is installed or run in its VM; the refusal names the update.
func TestDiskBootstrapRefusesAnotherSelectedBuildFirst(t *testing.T) {
	// The fixture selects Firecracker, and the start path checks the backend
	// before the build, so the test needs a build that has Firecracker.
	if vmhost.DefaultBackend() != "firecracker" {
		t.Skip("the Firecracker backend is not in this build")
	}
	boot := imageUpdateFixture(t)
	boot.DiskUUID, boot.Initializing = "", true
	var events []string
	stubDiskBootstrap(t, &events, nil, "disk-uuid")
	oldVM := newDeploymentVM
	t.Cleanup(func() { newDeploymentVM = oldVM })
	newDeploymentVM = func() controllerDeploymentVM {
		events = append(events, "deployment VM")
		return bootstrapDiskVM{events: &events}
	}
	err := startControllerSpaceImpl(t.Context(), boot, false, nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "yoloctl space upgrade fixture on the host") || len(events) != 0 {
		t.Fatalf("err %v after %q", err, events)
	}
}
