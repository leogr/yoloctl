package openshell

import (
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRuntimeMainExitPublishesBeforeNormalCleanupAndRetainsCode(t *testing.T) {
	f := newMaterialFixture(t)
	children := []*runtimeProcess{{role: runtimeSupervisor, originalPID: 7}, {role: runtimeBoundary, originalPID: 8}}
	for _, known := range []bool{false, true} {
		for _, code := range []int{0, 7, 255} {
			exit := &runtimeMainExit{}
			if known {
				exit.code = &code
			}
			var admission atomic.Bool
			admission.Store(true)
			writeFailure := errors.New("status store unavailable")
			result := stopForRuntimeMainExit(f.record, children, exit, &admission, func(record RuntimeRecord, status RuntimeStatus) error {
				if admission.Load() || status.Reason != "main-exited" || status.Phase != "stopping" || status.MainExit != exit.code {
					t.Fatalf("admission/status ordering: %+v", status)
				}
				return errors.Join(status.validate(record), writeFailure)
			})
			if !errors.Is(result, writeFailure) || projectedRuntimeResult(result) != exit.exitCode() {
				t.Fatal("publication failure lost the recorded main outcome", result)
			}
			for _, reaped := range []bool{false, true} {
				children[0].exited, children[1].exited = reaped, reaped
				phase, reason := "stopping", "cleanup-unproved"
				if reaped {
					phase, reason = "stopped", "stopped"
				}
				status := observeRuntimeEnd(f.record, phase, reason, children, errors.Join(result, errors.New("cleanup diagnostic")), time.Now())
				if status.Phase != phase || status.Reason != "main-exited" || status.MainExit != exit.code || status.validate(f.record) != nil {
					t.Fatalf("cleanup overwrote main outcome: %+v", status)
				}
			}
		}
	}
	if projectedRuntimeResult(nil) != 0 || projectedRuntimeResult(errors.New("infrastructure failure")) != 1 {
		t.Fatal("changed ordinary helper results")
	}
}

func TestRuntimeMainExitStatusDecodingBindsTheExactRun(t *testing.T) {
	f := newMaterialFixture(t)
	for _, code := range []int{-1, 0, 7, 255, 256} {
		status := observeRuntimeEnd(f.record, "stopped", "stopped", nil, &runtimeMainExit{&code}, time.Now())
		raw, err := json.Marshal(status)
		if err != nil {
			t.Fatal(err)
		}
		_, err = DecodeRuntimeStatus(raw, f.record)
		if (err == nil) != (code >= 0 && code <= 255) {
			t.Fatal(code, err)
		}
		other := f.record
		other.Generation = "g" + strings.Repeat("1", 48)
		if _, err := DecodeRuntimeStatus(raw, other); err == nil {
			t.Fatal("foreign generation supplied a main exit")
		}
		status.Phase, status.Reason = "ready", "confirmed"
		if status.validate(f.record) == nil {
			t.Fatal("main exit accepted outside end phase")
		}
	}
	legacy := observeRuntimeStatus(f.record, "stopped", "stopped", nil, time.Now())
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "main_exit") {
		t.Fatal("legacy record gained a required field")
	}
	if _, err := DecodeRuntimeStatus(raw, f.record); err != nil {
		t.Fatal("old status rejected", err)
	}
	for _, bad := range []string{`"main_exit":1,"main_exit":2,`, `"unknown":1,`} {
		if _, err := DecodeRuntimeStatus([]byte("{"+bad+string(raw[1:])), f.record); err == nil {
			t.Fatalf("invalid keys accepted: %s", bad)
		}
	}
}

func TestRuntimeMainExitDiagnosticKeepsCleanupErrorsOnly(t *testing.T) {
	code := 0
	exit := &runtimeMainExit{&code}
	if runtimeMainExitDiagnostics(errors.Join(exit, nil)) != nil {
		t.Fatal("ordinary exit logged as a failure")
	}
	failure := errors.New("relay drain failed")
	if !errors.Is(runtimeMainExitDiagnostics(errors.Join(errors.Join(exit, failure), nil)), failure) {
		t.Fatal("cleanup diagnostic lost")
	}
}

func TestRuntimeMainExitCleanupCandidateNamesAreProducerSpecific(t *testing.T) {
	prefix := "generations/g" + strings.Repeat("a", 48) + "/status/runtime-supervisor/"
	for _, name := range []string{"main-exit", ".main-exit.tmp-1", ".main-exit.tmp-12345"} {
		rule, ok := runtimeReservationMember(prefix + name)
		if !ok || rule.kind != unix.S_IFREG || rule.permissions != 0o600 || rule.mask != 0o7777 {
			t.Fatal("producer member not covered", name, rule)
		}
	}
	for _, name := range []string{"main-exit.other", ".main-exit.tmp-", ".main-exit.tmp-0", ".main-exit.tmp-07", ".main-exit.tmp-+7", ".main-exit.tmp-7/other"} {
		if _, ok := runtimeReservationMember(prefix + name); ok {
			t.Fatal("generic name admitted", name)
		}
	}
}
