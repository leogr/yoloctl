package openshell

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestRustMonitor(t *testing.T) {
	peer := os.Getenv("YOLOCTL_RUST_LIBRARY_TEST")
	if peer == "" {
		t.Skip("requires the Rust library test executable")
	}
	ref := newMaterialFixture(t).record
	record, err := json.Marshal(ref)
	if err != nil {
		t.Fatal(err)
	}
	const ready = "ready/confirmed"
	const main = "stopping/main-exited"
	const invalid = "degraded/endpoint-invalid"
	zero, seven, last := 0, 7, 255
	for _, tc := range []struct {
		name                   string
		marker                 string
		ended                  bool
		attempts               []string
		ordered, failure, main bool
		code                   *int
	}{
		{name: "pre-cancel"},
		{name: "malformed-cancel", marker: "invalid", attempts: []string{main}, main: true},
		{name: "ended-zero", marker: "exit_code=0\n", ended: true, attempts: []string{main}, main: true, code: &zero},
		{name: "drain-cancel", marker: "exit_code=7\n", attempts: []string{main}, main: true, code: &seven},
		{name: "drain-write-fails", marker: "exit_code=255\n", ended: true, attempts: []string{"write-failed"}, main: true, code: &last, failure: true},
		{name: "drain-relay-error", attempts: []string{ready, main}, main: true, code: &seven, failure: true},
		{name: "drain-deadline", attempts: []string{ready, main}, main: true, code: &seven},
		{name: "unavailable-at-start", attempts: []string{"write-failed"}, failure: true},
		{name: "probe-invalid-at-start", failure: true},
		{name: "initial-timeout", failure: true},
		{name: "listen-fails", failure: true},
		{name: "relay-ended", attempts: []string{ready}, failure: true},
		{name: "boundary-lost", failure: true},
		{name: "supervisor-lost", attempts: []string{ready, "degraded/supervisor-lost"}},
		{name: "marker-unavailable", attempts: []string{ready}, ordered: true},
		{name: "ready-stop", attempts: []string{ready}, ordered: true},
		{name: "cancel-in-probe", attempts: []string{ready}, ordered: true},
		{name: "invalid-at-cancel", attempts: []string{ready, invalid}},
		{name: "timed-out-after-ready", attempts: []string{ready}, ordered: true},
		{name: "retry", attempts: []string{ready, "write-failed", invalid, ready}, ordered: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "record.json"), record, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "blocked"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			run := filepath.Join(dir, "run")
			if tc.name == "marker-unavailable" {
				// Both descriptor-relative marker reads return ENOTDIR.
				if err := os.WriteFile(run, nil, 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(run, 0700); err != nil {
				t.Fatal(err)
			}
			if tc.marker != "" {
				if err := os.WriteFile(filepath.Join(run, runtimeMainExitName), []byte(tc.marker), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.ended {
				if err := os.WriteFile(filepath.Join(run, runtimeMainAttachmentsEndedName), []byte("ended\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			result := rustLibraryFixture(t, peer, dir, "monitor::tests::controller_monitor", "YOLOCTL_TEST_MONITOR="+tc.name)
			var got struct {
				Attempts []struct {
					Admission bool
					Status    json.RawMessage
				}
				Ordered, Diagnostics, Main, Admitted bool
				Code, Exit                           *int
				RecoveredAdmission                   *bool `json:"recovered_admission"`
				ElapsedMS                            int64 `json:"elapsed_ms"`
			}
			if err := json.Unmarshal([]byte(result), &got); err != nil {
				t.Fatal(err)
			}
			if got.Ordered != tc.ordered || got.Diagnostics != tc.failure || got.Main != tc.main || !reflect.DeepEqual(got.Code, tc.code) {
				t.Fatalf("unexpected monitor outcome %s", result)
			}
			if tc.main {
				exit := &runtimeMainExit{code: tc.code}
				if got.Exit == nil || *got.Exit != exit.exitCode() {
					t.Fatalf("lost main exit: %s", result)
				}
			}
			var phases []string
			for _, attempt := range got.Attempts {
				if attempt.Admission {
					t.Fatal("admitted a new connection during status change")
				}
				if string(attempt.Status) == "null" {
					phases = append(phases, "write-failed")
					continue
				}
				status, err := DecodeRuntimeStatus(attempt.Status, ref)
				if err != nil {
					t.Fatal(err)
				}
				phases = append(phases, status.Phase+"/"+status.Reason)
				if status.Reason == "main-exited" && !reflect.DeepEqual(status.MainExit, tc.code) {
					t.Fatalf("wrong published main exit %+v", status.MainExit)
				}
				if status.Reason == "supervisor-lost" && (status.SupervisorExit == nil || *status.SupervisorExit != -15) {
					t.Fatal("lost original signal outcome")
				}
			}
			if !slices.Equal(phases, tc.attempts) {
				t.Fatalf("status observations %v, want %v", phases, tc.attempts)
			}
			switch tc.name {
			case "retry":
				if got.RecoveredAdmission == nil || !*got.RecoveredAdmission {
					t.Fatal("recovered ready status left admission closed")
				}
			case "cancel-in-probe", "invalid-at-cancel", "timed-out-after-ready", "supervisor-lost":
				if !got.Admitted {
					t.Fatal("stored readiness never admitted a client")
				}
			case "drain-deadline":
				if time.Duration(got.ElapsedMS)*time.Millisecond < runtimeMainExitWait {
					t.Fatal("malformed attachment marker ended the drain early")
				}
			}
		})
	}
}
