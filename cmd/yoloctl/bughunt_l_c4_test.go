package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/container"
)

func TestBughuntLC4RefusedPrivilegedRecreateNamesACommandThatWorks(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := privilegedTestConfig("dev")
	confined := *cfg
	confined.Privileged = false
	inner := &fakeManagedInner{}
	a := managedApplier{
		inner: inner,
		inspect: func(context.Context, string) (*container.Details, error) {
			return confinedTestRuntime("c1", false), nil
		},
		cleanup: func(context.Context, *agentbox.Config) (bool, error) { return true, nil },
	}
	refusal := a.Recreate(withControllerPrincipal(t.Context(), testOperator), cfg, nil)
	if refusal == nil || len(inner.calls) != 0 {
		t.Fatalf("fixture: the operator's recreate was not refused: %v %v", refusal, inner.calls)
	}
	// The host follows the advice: the real start check on that container.
	actual, err := agentbox.ExpectedActual(&confined)
	if err != nil {
		t.Fatal(err)
	}
	start := agentbox.CheckStart(t.Context(), cfg, fixedInspector{state: &actual})
	if start == nil {
		t.Fatal("fixture: a start would launch the box privileged")
	}
	if !strings.Contains(refusal.Error(), "yoloctl box recreate dev --space ") || strings.Contains(refusal.Error(), "yoloctl box start dev") {
		t.Fatalf("the refusal advises a start that cannot work\n  refusal: %v\n  start:   %v", refusal, start)
	}

	// A start facing the same positively identified mode mismatch also needs
	// recreation. The predicate is the runtime evidence, not the command.
	blockedStart := guardPrivilegedLaunch(withControllerPrincipal(t.Context(), testOperator), cfg, launchStart, confinedTestRuntime("c1", false), nil)
	if blockedStart == nil || !strings.Contains(blockedStart.Error(), "yoloctl box recreate dev --space ") {
		t.Fatalf("known confined start remedy: %v", blockedStart)
	}
	// A stopped container already created as privileged still uses start.
	stopped := privilegedTestRuntime("p1", boxendpoint.ProtocolVersion, boxendpoint.ProtocolVersion, false)
	startRefusal := guardPrivilegedLaunch(withControllerPrincipal(t.Context(), testOperator), cfg, launchStart, stopped, nil)
	if startRefusal == nil || !strings.Contains(startRefusal.Error(), "yoloctl box start dev --space ") {
		t.Fatalf("existing privileged start remedy: %v", startRefusal)
	}
	// With no container to replace, the existing host-start remedy remains.
	absent := guardPrivilegedLaunch(withControllerPrincipal(t.Context(), testOperator), cfg, launchCreate, nil, nil)
	if absent == nil || !strings.Contains(absent.Error(), "yoloctl box start dev --space ") {
		t.Fatalf("absent container remedy: %v", absent)
	}
}
