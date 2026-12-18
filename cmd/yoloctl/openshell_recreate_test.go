package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

type replacementRemovalFixture struct {
	calls *[]string
	fail  string
	err   error
}

func (r replacementRemovalFixture) Remove(context.Context) error {
	*r.calls = append(*r.calls, "remove")
	if r.fail == "remove" {
		return r.err
	}
	return nil
}
func (r replacementRemovalFixture) Close() error {
	*r.calls = append(*r.calls, "close")
	if r.fail == "close" {
		return r.err
	}
	return nil
}

func TestNativeReplacementRemovalSettlesBeforeCreate(t *testing.T) {
	for _, failed := range []string{"", "prefix", "remove", "close", "create"} {
		t.Run("failure="+failed, func(t *testing.T) {
			var calls []string
			failure := errors.New("original result")
			removal := replacementRemovalFixture{&calls, failed, failure}
			step := func(name string) func(context.Context) error {
				return func(context.Context) error {
					calls = append(calls, name)
					if failed == name {
						return failure
					}
					return nil
				}
			}
			err := completeNativeReplacement(t.Context(), removal, step("prefix"), step("create"))
			want := []string{"prefix", "remove", "close", "create"}
			if failed != "" && !errors.Is(err, failure) {
				t.Fatalf("err=%v", err)
			}
			if failed == "" && err != nil {
				t.Fatal(err)
			}
			wantUncertain := false
			if workerEffectsUncertain(err) != wantUncertain {
				t.Fatalf("uncertainty=%v want=%v err=%v", workerEffectsUncertain(err), wantUncertain, err)
			}
			switch failed {
			case "prefix":
				want = []string{"prefix", "close"}
			case "remove", "close":
				want = want[:3]
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("calls=%v want=%v", calls, want)
			}
		})
	}
}

func TestNativeReplacementCancellationClosesWithoutEffects(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var calls []string
	forbidden := func(context.Context) error { t.Fatal("effect after cancellation"); return nil }
	err := completeNativeReplacement(ctx, replacementRemovalFixture{calls: &calls}, forbidden, forbidden)
	if !errors.Is(err, context.Canceled) || !slices.Equal(calls, []string{"close"}) {
		t.Fatalf("err=%v calls=%v", err, calls)
	}
}

// An acknowledged step's ordinary/missing-record error is not a lost reply.
// Keep real typed uncertainty while avoiding new holds for known failures.
func TestNativeReplacementPreservesEachStepsOwnCertainty(t *testing.T) {
	for _, step := range []string{"prefix", "remove", "close"} {
		for _, uncertain := range []bool{false, true} {
			t.Run(step+fmt.Sprint(uncertain), func(t *testing.T) {
				var calls []string
				cause := error(os.ErrNotExist)
				if uncertain {
					cause = &agentbox.NativeEffectsUncertain{Cause: cause}
				}
				removal := replacementRemovalFixture{calls: &calls, fail: step, err: cause}
				prefix := func(context.Context) error {
					calls = append(calls, "prefix")
					if step == "prefix" {
						return cause
					}
					return nil
				}
				create := func(context.Context) error { t.Fatal("create followed a failed cleanup step"); return nil }
				err := completeNativeReplacement(t.Context(), removal, prefix, create)
				if !errors.Is(err, os.ErrNotExist) || workerEffectsUncertain(err) != uncertain {
					t.Fatal("step result was reclassified", err)
				}
				if slices.Contains(calls, "create") || countReplacementClose(calls) != 1 {
					t.Fatal("cleanup ownership changed", calls)
				}
			})
		}
	}
}

func countReplacementClose(calls []string) int {
	count := 0
	for _, call := range calls {
		if call == "close" {
			count++
		}
	}
	return count
}

func TestRequestedReplacementHookAfterConfirmedAbsence(t *testing.T) {
	for _, fail := range []string{"", "remove", "still present", "inspect unavailable", "unrelated not found", "hook"} {
		t.Run(fail, func(t *testing.T) {
			var steps []string
			failure := errors.New("fixture failure")
			inspectExit := exec.CommandContext(t.Context(), "sh", "-c", "exit 1").Run()
			if inspectExit == nil {
				t.Fatal("fixture did not exit nonzero")
			}
			inner := &fakeManagedInner{}
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir("coder")}
			applier := managedApplier{inner: inner, inspect: func(context.Context, string) (*container.Details, error) {
				steps = append(steps, "inspect")
				switch fail {
				case "still present":
					return &container.Details{}, nil
				case "inspect unavailable":
					return nil, failure
				case "unrelated not found":
					return nil, fmt.Errorf("inspect coder: %w (sudo: nerdctl: command not found)", inspectExit)
				default:
					return nil, fmt.Errorf("inspect coder: %w (1 errors: [no such object coder])", inspectExit)
				}
			}}
			ctx := withReplacementHook(t.Context(), func(_ context.Context, got *agentbox.Config) error {
				if got != cfg {
					t.Fatal("wrong replacement declaration")
				}
				steps = append(steps, "hook")
				if fail == "hook" {
					return failure
				}
				return nil
			})
			removal := replacementRemovalFixture{calls: &steps, fail: fail, err: failure}
			err := completeNativeReplacement(ctx, removal, func(context.Context) error { return nil }, func(ctx context.Context) error { return applier.createReplacement(ctx, cfg, []byte("old policy")) })
			want := []string{"remove", "close", "inspect", "hook"}
			switch fail {
			case "remove":
				want = want[:2]
			case "still present", "inspect unavailable", "unrelated not found":
				want = want[:3]
			}
			if !slices.Equal(steps, want) || (fail == "") != (err == nil) {
				t.Fatalf("steps %v want %v, error %v", steps, want, err)
			}
			if fail == "" && !slices.Equal(inner.calls, []string{"create"}) || fail != "" && len(inner.calls) != 0 {
				t.Fatalf("create calls %v", inner.calls)
			}
		})
	}
}

func TestRequestedReplacementCannotSkipRetirementHook(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir("coder")}
	inner := &fakeManagedInner{}
	inspectExit := exec.CommandContext(t.Context(), "sh", "-c", "exit 1").Run()
	if inspectExit == nil {
		t.Fatal("fixture did not exit nonzero")
	}
	a := managedApplier{inner: inner, inspect: func(context.Context, string) (*container.Details, error) {
		return nil, fmt.Errorf("inspect coder: %w (1 errors: [no such object coder])", inspectExit)
	}}
	ctx := agentbox.WithRequestedChange(t.Context(), agentbox.RequestedChange{})
	ctx = withReplacementHook(ctx, func(context.Context, *agentbox.Config) error {
		t.Fatal("replacement hook ran without retirement")
		return nil
	})
	if err := a.Recreate(ctx, cfg, nil); err == nil || len(inner.calls) != 0 {
		t.Fatalf("runtime calls %v, error %v", inner.calls, err)
	}
}
