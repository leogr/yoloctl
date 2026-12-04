package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
)

func TestNativeCallerStopFailureNeverRunsSuffix(t *testing.T) {
	for _, failed := range []string{"", "holder", "forwards", "stop", "state"} {
		t.Run("failure="+failed, func(t *testing.T) {
			var calls []string
			failure := errors.New("original failure")
			step := func(name string) func(context.Context) error {
				return func(context.Context) error {
					calls = append(calls, name)
					if name == failed {
						return failure
					}
					return nil
				}
			}
			err := completeNativeCallerStop(t.Context(), true, step("holder"), step("forwards"), step("stop"), step("state"))
			want := []string{"holder", "forwards", "stop", "state"}
			if failed != "" {
				want = want[:slices.Index(want, failed)+1]
				if !errors.Is(err, failure) {
					t.Fatalf("original error lost: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("calls=%v want=%v", calls, want)
			}
		})
	}
}

// The caller stop hands box restart a retirement only after its whole
// sequence succeeded: a failed step, or no engine stop, retires nothing.
func TestNativeCallerStopRetiresOnlyAfterTheWholeSequence(t *testing.T) {
	retired := &agentbox.NativeRetirement{}
	failure := errors.New("original failure")
	for _, failed := range []string{"", "holder", "forwards", "stop", "state"} {
		t.Run("failure="+failed, func(t *testing.T) {
			step := func(name string) func(context.Context) error {
				return func(context.Context) error {
					if name == failed {
						return failure
					}
					return nil
				}
			}
			got, err := completeNativeCallerStopRetiring(t.Context(), true, step("holder"), step("forwards"),
				func(ctx context.Context) (*agentbox.NativeRetirement, error) { return retired, step("stop")(ctx) },
				step("state"))
			if failed == "" && (err != nil || got != retired) || failed != "" && (!errors.Is(err, failure) || got != nil) {
				t.Fatalf("retired %v, err %v", got, err)
			}
		})
	}
	noop := func(context.Context) error { return nil }
	got, err := completeNativeCallerStopRetiring(t.Context(), false, noop, noop,
		func(context.Context) (*agentbox.NativeRetirement, error) {
			t.Fatal("engine Stop repeated")
			return retired, nil
		}, noop)
	if err != nil || got != nil {
		t.Fatalf("no engine stop retired %v (%v)", got, err)
	}
}

func TestNativeCallerAlreadyStoppedSkipsEngineStop(t *testing.T) {
	noop := func(context.Context) error { return nil }
	err := completeNativeCallerStop(t.Context(), false, noop, noop,
		func(context.Context) error { t.Fatal("engine Stop repeated"); return nil }, noop)
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeCallerStopNeverFallsThroughToLegacyCleanup(t *testing.T) {
	oldNative, oldHolder := lifecycleTryNativeStop, lifecycleStopHolderUnit
	t.Cleanup(func() { lifecycleTryNativeStop, lifecycleStopHolderUnit = oldNative, oldHolder })
	failure := errors.New("native acknowledgement uncertain")
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		return true, nil, failure
	}
	lifecycleStopHolderUnit = func(context.Context, *container.Client, string) error {
		t.Fatal("legacy cleanup ran after native selection")
		return nil
	}
	if err := stopAgentboxRuntimeParts(t.Context(), nil, "test", "trial", io.Discard, true, true); !errors.Is(err, failure) {
		t.Fatalf("err=%v", err)
	}
}

func TestNativeCallerMissingInventoryRowStillCleans(t *testing.T) {
	calls := recordStartFixtureStops(t)
	old := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = old })
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		t.Error("known missing inventory row performed a new Inspect route")
		return false, nil, errors.New("no such container")
	}
	if err := stopSpaceBoxes(t.Context(), "fixture", []boxstate.Box{{Name: "missing"}}, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"holder", "ports", "session", "netns"}; !slices.Equal(*calls, want) {
		t.Fatalf("calls=%v want=%v", *calls, want)
	}
}

func TestNativeCallerInspectionErrorDoesNotBecomeMissing(t *testing.T) {
	calls := recordStartFixtureStops(t)
	old := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = old })
	failure := errors.New("inspection failed: unavailable runtime inventory")
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		return false, nil, failure
	}
	if err := stopAgentboxRuntimeParts(t.Context(), nil, "fixture", "unknown", io.Discard, false, false); !errors.Is(err, failure) {
		t.Fatalf("err=%v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("unproved absence ran cleanup: %v", *calls)
	}
}
