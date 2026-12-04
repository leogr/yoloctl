package openshell

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type rustStatusRequest struct {
	RuntimeStatus
	Marker bool `json:"marker"`
}

func runRustStatus(t *testing.T, peer, dir, mode string, ref RuntimeRecord, req rustStatusRequest) string {
	t.Helper()
	for path, value := range map[string]any{"record.json": ref, "request.json": req} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return rustLibraryFixture(t, peer, dir, "status::tests::controller_publication", "YOLOCTL_TEST_STATUS="+mode)
}

func TestRustStatusPublication(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	ref := newMaterialFixture(t).record
	makeStatus := func(phase, reason string, s, b int, sx, bx *int) RuntimeStatus {
		return RuntimeStatus{Schema: BootstrapSchema, RecordSHA256: recordIdentity(ref), Phase: phase, Reason: reason,
			SupervisorPID: s, BoundaryPID: b, SupervisorExit: sx, BoundaryExit: bx, ObservedAt: time.Now().UTC()}
	}
	zero, signal, last, bad := 0, -64, 255, -65
	for _, tc := range []struct {
		name   string
		status RuntimeStatus
		marker bool
		code   *int
	}{
		{"initial", makeStatus("starting", "startup", 0, 0, nil, nil), false, nil},
		{"starting-both", makeStatus("starting", "startup", 10, 11, nil, nil), false, nil},
		{"confirmed", makeStatus("ready", "confirmed", 10, 11, nil, nil), false, nil},
		{"lost", makeStatus("degraded", "supervisor-lost", 10, 11, &signal, nil), false, nil},
		{"unready", makeStatus("degraded", "upstream-unready", 10, 11, nil, nil), false, nil},
		{"invalid-endpoint", makeStatus("degraded", "endpoint-invalid", 10, 11, nil, nil), false, nil},
		{"cleanup-unproved", makeStatus("stopping", "cleanup-unproved", 10, 11, nil, &zero), false, nil},
		{"stopped", makeStatus("stopped", "stopped", 10, 11, &last, &zero), false, nil},
		{"partial", makeStatus("stopped", "stopped", 10, 0, &zero, nil), false, nil},
		{"main-stopping", makeStatus("stopping", "cleanup-unproved", 10, 11, nil, nil), true, &zero},
		{"main-stopped", makeStatus("stopped", "stopped", 10, 11, &last, &zero), true, &last},
		{"malformed-marker", makeStatus("stopping", "cleanup-unproved", 10, 11, nil, nil), true, nil},
		{"same-pid", makeStatus("ready", "confirmed", 10, 10, nil, nil), false, nil},
		{"pid-one", makeStatus("starting", "startup", 1, 0, nil, nil), false, nil},
		{"negative-pid", makeStatus("stopping", "cleanup-unproved", -2, 0, nil, nil), false, nil},
		{"exit-without-pid", makeStatus("stopped", "stopped", 0, 0, &zero, nil), false, nil},
		{"invalid-signal", makeStatus("stopped", "stopped", 10, 0, &bad, nil), false, nil},
		{"starting-exited", makeStatus("starting", "startup", 10, 0, &zero, nil), false, nil},
		{"ready-partial", makeStatus("ready", "confirmed", 10, 0, nil, nil), false, nil},
		{"ready-with-marker", makeStatus("ready", "confirmed", 10, 11, nil, nil), true, &zero},
		{"lost-without-exit", makeStatus("degraded", "supervisor-lost", 10, 11, nil, nil), false, nil},
		{"unready-after-exit", makeStatus("degraded", "upstream-unready", 10, 11, &last, nil), false, nil},
		{"degraded-boundary-exited", makeStatus("degraded", "endpoint-invalid", 10, 11, nil, &last), false, nil},
		{"stopping-wrong-reason", makeStatus("stopping", "stopped", 10, 11, nil, nil), false, nil},
		{"stopped-with-live-child", makeStatus("stopped", "stopped", 10, 11, &zero, nil), false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			status := tc.status
			status.MainExit = tc.code
			req := rustStatusRequest{RuntimeStatus: status, Marker: tc.marker}
			if tc.marker {
				status.Reason = "main-exited"
			}
			target := filepath.Join(dir, "native", "generations", ref.Generation, "status", "runtime.json")
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				t.Fatal(err)
			}
			const previous = "previous observation"
			if err := os.WriteFile(target, []byte(previous), 0600); err != nil {
				t.Fatal(err)
			}
			old, err := os.Open(target)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = old.Close() }()
			start := time.Now().UTC()
			outcome := runRustStatus(t, peer, dir, "publish", ref, req)
			end := time.Now().UTC()
			wantOK := status.validate(ref) == nil
			if (outcome == "stored") != wantOK {
				t.Fatalf("writer returned %q, reference accepts %v", outcome, wantOK)
			}
			prior, err := io.ReadAll(old)
			if err != nil || string(prior) != previous {
				t.Fatalf("prior observation changed at open FD: %q, %v", prior, err)
			}
			raw, err := readPrivateRuntimeFile(dir, target, os.Geteuid(), os.Getegid())
			if err != nil {
				t.Fatal(err)
			}
			if !wantOK {
				if string(raw) != previous {
					t.Fatalf("invalid observation replaced the previous status: %s", raw)
				}
				return
			}
			got, err := DecodeRuntimeStatus(raw, ref)
			if err != nil {
				t.Fatal(err)
			}
			if got.ObservedAt.Before(start) || got.ObservedAt.After(end) {
				t.Fatalf("observation time %s outside publication interval", got.ObservedAt)
			}
			status.ObservedAt = got.ObservedAt
			if !reflect.DeepEqual(got, status) {
				t.Fatalf("decoded %+v, want %+v", got, status)
			}

			recordPath := filepath.Join(filepath.Dir(filepath.Dir(target)), "record.json")
			record, err := json.Marshal(ref)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(recordPath, record, 0600); err != nil {
				t.Fatal(err)
			}
			code, found, err := readMainExitAt(dir, recordPath, status.RecordSHA256, os.Geteuid(), os.Getegid())
			if err != nil || found != (tc.code != nil) || (found && code != *tc.code) {
				t.Fatalf("main exit reader returned %d, %v, %v", code, found, err)
			}
		})
	}
}

func TestRustStatusPaths(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	ref := newMaterialFixture(t).record
	req := rustStatusRequest{RuntimeStatus: RuntimeStatus{Phase: "starting", Reason: "startup"}}
	for _, kind := range []string{"fresh", "ancestor-link", "leaf-link", "occupied-directory", "interrupted-write"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			native := filepath.Join(dir, "native")
			parent := filepath.Join(native, "generations", ref.Generation, "status")
			target := filepath.Join(parent, "runtime.json")
			witness := filepath.Join(dir, "witness")
			switch kind {
			case "ancestor-link":
				if err := os.MkdirAll(filepath.Dir(parent), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(witness, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(witness, parent); err != nil {
					t.Fatal(err)
				}
			case "leaf-link":
				if err := os.MkdirAll(parent, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(witness, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(witness, target); err != nil {
					t.Fatal(err)
				}
			case "occupied-directory":
				if err := os.MkdirAll(target, 0700); err != nil {
					t.Fatal(err)
				}
			case "interrupted-write":
				name := runRustStatus(t, peer, dir, "temporary", ref, req)
				rel := filepath.Join("generations", ref.Generation, "status", name)
				isDir, socket, allowed := reservationMember(rel)
				if !allowed || isDir || socket {
					t.Fatalf("controller cleanup refused %s", rel)
				}
				info, err := os.Lstat(filepath.Join(native, rel))
				if err != nil {
					t.Fatal(err)
				}
				if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
					t.Fatalf("temporary status mode %s", info.Mode())
				}
				return
			}
			result := runRustStatus(t, peer, dir, "publish", ref, req)
			switch kind {
			case "ancestor-link":
				entries, err := os.ReadDir(witness)
				if err != nil || len(entries) != 0 || result == "stored" {
					t.Fatalf("ancestor symlink: entries %v, result %s, error %v", entries, result, err)
				}
				return
			case "occupied-directory":
				entries, err := os.ReadDir(parent)
				if err != nil || len(entries) != 1 || entries[0].Name() != "runtime.json" || !entries[0].IsDir() || result == "stored" {
					t.Fatalf("failed replacement: entries %v, result %s, error %v", entries, result, err)
				}
				return
			case "leaf-link":
				raw, err := os.ReadFile(witness)
				if err != nil || !bytes.Equal(raw, []byte("original")) {
					t.Fatalf("replaced symlink destination %q, %v", raw, err)
				}
			}
			if result != "stored" {
				t.Fatal(result)
			}
			raw, err := readPrivateRuntimeFile(dir, target, os.Geteuid(), os.Getegid())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeRuntimeStatus(raw, ref); err != nil {
				t.Fatal(err)
			}
		})
	}
}
