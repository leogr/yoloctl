package openshell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"syscall"
	"testing"
)

func TestRustReapedStatus(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	ref := newMaterialFixture(t).record
	record, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"complete", "partial"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "record.json"), record, 0600); err != nil {
				t.Fatal(err)
			}
			raw := rustLibraryFixture(t, peer, dir, "children::tests::controller_wait", "YOLOCTL_TEST_WAIT="+name)
			var seen struct {
				Status                          json.RawMessage
				Supervisor, Boundary, Untracked int
			}
			if err := json.Unmarshal([]byte(raw), &seen); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeRuntimeStatus(seen.Status, ref)
			if err != nil {
				t.Fatal(err)
			}
			if got.Phase != "stopped" || got.SupervisorPID != seen.Supervisor || got.BoundaryPID != seen.Boundary ||
				got.SupervisorPID == seen.Untracked || got.BoundaryPID == seen.Untracked || got.SupervisorExit == nil || *got.SupervisorExit != 7 {
				t.Fatalf("unexpected child observation %+v", got)
			}
			if name == "partial" {
				if got.BoundaryPID != 0 || got.BoundaryExit != nil {
					t.Fatal("invented a boundary wait result")
				}
			} else if got.BoundaryExit == nil || *got.BoundaryExit != -int(syscall.SIGTERM) {
				t.Fatalf("lost signaled boundary result %+v", got)
			}
		})
	}
}

func TestRustStopSignal(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT} {
		t.Run(sig.String(), func(t *testing.T) {
			got := rustLibraryFixture(t, peer, t.TempDir(), "signals::tests::controller_signal", "YOLOCTL_TEST_SIGNAL="+strconv.Itoa(int(sig)))
			if got != "cancelled" {
				t.Fatal("termination signal did not cancel the wait")
			}
		})
	}
}

func TestRustChildShutdown(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	ref := newMaterialFixture(t).record
	record, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	grace := []int{int(syscall.SIGTERM)}
	force := []int{int(syscall.SIGKILL)}
	both := []int{int(syscall.SIGTERM), int(syscall.SIGKILL)}
	seven, last, killed := 7, 41, -int(syscall.SIGKILL)
	for _, tc := range []struct {
		name                 string
		supervisor, boundary []int
		sExit, bExit         *int
	}{
		{"empty", nil, nil, nil, nil},
		{"partial", grace, nil, &seven, nil},
		{"ordered", grace, grace, &seven, &last},
		{"pre-exited", grace, nil, &seven, &last},
		{"force", both, force, &killed, &killed},
		{"together", both, grace, &killed, &last},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "record.json"), record, 0600); err != nil {
				t.Fatal(err)
			}
			raw := rustLibraryFixture(t, peer, dir, "children::shutdown::tests::controller_shutdown", "YOLOCTL_TEST_SHUTDOWN="+tc.name)
			var delivered [][]int
			if err := json.Unmarshal([]byte(raw), &delivered); err != nil {
				t.Fatal(err)
			}
			if len(delivered) != 2 || !slices.Equal(delivered[0], tc.supervisor) || !slices.Equal(delivered[1], tc.boundary) {
				t.Fatalf("unexpected shutdown signals %v", delivered)
			}
			path := filepath.Join(dir, "native", "generations", ref.Generation, "status", "runtime.json")
			body, err := readPrivateRuntimeFile(dir, path, os.Geteuid(), os.Getegid())
			if err != nil {
				t.Fatal(err)
			}
			status, err := DecodeRuntimeStatus(body, ref)
			if err != nil {
				t.Fatal(err)
			}
			if status.Phase != "stopped" || status.Reason != "stopped" || !reflect.DeepEqual(status.SupervisorExit, tc.sExit) || !reflect.DeepEqual(status.BoundaryExit, tc.bExit) ||
				(status.SupervisorPID == 0) != (tc.sExit == nil) || (status.BoundaryPID == 0) != (tc.bExit == nil) {
				t.Fatalf("unexpected final observation %+v", status)
			}
		})
	}
}
