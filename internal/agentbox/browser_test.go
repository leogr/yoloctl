package agentbox

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
)

func TestBrowserMountRequiresSingleManagedReadOnlyBind(t *testing.T) {
	current := browserbridge.InstallRoot + "/" + strings.Repeat("a", 64)
	older := browserbridge.InstallRoot + "/" + strings.Repeat("b", 64)
	good := container.DetailMount{Source: current, Destination: browserbridge.Mount, ReadOnly: true}
	for _, tc := range []struct {
		name   string
		mounts []container.DetailMount
		source string
	}{
		{name: "missing"},
		{name: "lookalike", mounts: []container.DetailMount{{Source: "/workdir/opt", Destination: browserbridge.Mount, ReadOnly: true}}},
		{name: "old selection", mounts: []container.DetailMount{{Source: older, Destination: browserbridge.Mount, ReadOnly: true}}, source: older},
		{name: "writable", mounts: []container.DetailMount{{Source: current, Destination: browserbridge.Mount}}},
		{name: "shadowed shim", mounts: []container.DetailMount{good, {Source: "/workdir/shim", Destination: browserbridge.Mount + "/open-url", ReadOnly: true}}},
		{name: "duplicate target", mounts: []container.DetailMount{good, good}},
		{name: "selected pair", mounts: []container.DetailMount{good}, source: current},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, running := range []bool{false, true} {
				d := &container.Details{Mounts: tc.mounts, Running: running}
				if got := browserMountSource(d); got != tc.source {
					t.Fatalf("running=%v: source=%q, want %q", running, got, tc.source)
				}
			}
		})
	}
}

func TestOlderProgramSetNeedsObservedDifferentManagedSet(t *testing.T) {
	current := browserbridge.InstallRoot + "/" + strings.Repeat("a", 64)
	older := browserbridge.InstallRoot + "/" + strings.Repeat("b", 64)
	bind := func(source string) []container.DetailMount {
		return []container.DetailMount{{Source: source, Destination: browserbridge.Mount, ReadOnly: true}}
	}
	for _, tc := range []struct {
		name    string
		details *container.Details
		current string
		want    bool
	}{
		{"older", &container.Details{MountsObserved: true, Mounts: bind(older)}, current, true},
		{"current", &container.Details{MountsObserved: true, Mounts: bind(current)}, current, false},
		{"mounts not reported", &container.Details{Mounts: bind(older)}, current, false},
		{"no managed set", &container.Details{MountsObserved: true}, current, false},
		{"not a managed set", &container.Details{MountsObserved: true, Mounts: bind("/workdir/opt")}, current, false},
		{"this build's set unknown", &container.Details{MountsObserved: true, Mounts: bind(older)}, "", false},
		{"no container", nil, current, false},
	} {
		if got := olderProgramSet(tc.details, tc.current); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestBrowserMountCollisionRefusedBeforeReplacement(t *testing.T) {
	for _, privileged := range []bool{false, true} {
		for _, target := range []string{browserbridge.Mount, browserbridge.Mount + "/open-url", "/opt/yoloctl"} {
			cfg := validConfig()
			cfg.Privileged = privileged
			cfg.Mounts = []Mount{{Source: "/workdir/shared", Target: target}}
			// A zero applier cannot touch a container or its forwards.
			for _, preflight := range []func() error{
				func() error { return (LiveApplier{}).PreflightRecreate(t.Context(), cfg, nil) },
				func() error { return (LiveApplier{}).Recreate(t.Context(), cfg, nil) },
				func() error { return (LiveApplier{}).Create(t.Context(), cfg, nil) },
			} {
				if err := preflight(); err == nil || !strings.Contains(err.Error(), target) ||
					!strings.Contains(err.Error(), "box edit coder --space default") {
					t.Fatalf("privileged=%v, target=%s: %v", privileged, target, err)
				}
			}
		}
	}
}

func TestBrowserMountUpgradeKeepsOldBoxUntilRecreationOrMountEdit(t *testing.T) {
	cfg := validConfig()
	oldPolicy, err := composePolicy(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	planned := mustCompose(t, cfg)
	desired := mustResolveImage(t, cfg)
	actual := ActualState{Exists: true, Image: desired, PolicyContent: oldPolicy, BrowserMountKnown: true}
	inspector := &fakeInspector{state: actual}
	applier := &fakeApplier{}

	if got := Diff(cfg, actual, desired, planned); !got.NeedsRecreate || got.RecreateReason != browserMountRecreateReason {
		t.Fatalf("upgrade plan: %+v", got)
	}
	if got, err := ReconcileForStart(t.Context(), cfg, inspector, applier); err != nil || got.HasChanges() {
		t.Fatalf("starting an old box changed its policy or mounts: %+v %v", got, err)
	}
	if got, err := Reconcile(t.Context(), cfg, inspector, applier); err == nil || got.HasChanges() || !strings.Contains(err.Error(), "files stored only in the container") {
		t.Fatalf("apply must ask for explicit replacement: %+v %v", got, err)
	}

	// A box on the preceding immutable set still has the same policy.
	// Keep the read-only grant while upgrade advice offers the current set.
	inspector.state.BrowserMountVerified = true
	inspector.state.PolicyContent = planned
	if got, err := ReconcileForStart(t.Context(), cfg, inspector, applier); err != nil || got.HasChanges() {
		t.Fatalf("starting with an older installed set changed the policy: %+v %v", got, err)
	}
	// Any one executable can change. The advice identifies the complete set.
	if got := Diff(cfg, inspector.state, desired, planned); !got.NeedsRecreate ||
		got.RecreateReason != "the read-only box program set (browser peers, agent reporter, and image-paste helper) is missing or out of date" {
		t.Fatalf("upgrade advice did not offer the new set: %+v", got)
	}
	// Native prepared start uses the same verified-set fact, regardless
	// of browser-peer compatibility. Check the actual launched policy.
	var launched []byte
	prepared, err := retainNativePreparedStart(t.Context(), cfg, false, &startCheckpointFixture{}, nativePreparedStartActions{
		programSetVerified: inspector.state.BrowserMountVerified,
		qualify:            func(_ context.Context, c *Config, _ []byte) (*Config, error) { return c, nil },
		preserve:           func(context.Context) error { return nil },
		launch: func(_ context.Context, _ *Config, p []byte) error {
			launched = bytes.Clone(p)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = prepared.Close() })
	if err := prepared.Start(t.Context(), cfg); err != nil || !bytes.Equal(launched, planned) {
		t.Fatalf("native prepared start did not retain the verified set's grant: %v", err)
	}

	inspector.state = actual
	inspector.state.BrowserMountKnown = false
	if got, err := Reconcile(t.Context(), cfg, inspector, applier); err != nil || got.HasChanges() || len(applier.restartCalls) != 0 {
		t.Fatalf("reconciling an unchanged pre-mount box changed its policy: %+v %v", got, err)
	}

	inspector.state.BrowserMountKnown = true
	// Editing away the previously allowed extra mount is an independent
	// recreate-only change. The normal edit reconciliation still applies it.
	inspector.state.Mounts = []Mount{{Source: "/workdir/shared", Target: browserbridge.Mount + "/open-url"}}
	if got, err := Reconcile(t.Context(), cfg, inspector, applier); err != nil || !got.ContainerRecreated || len(applier.recreateCalls) != 1 {
		t.Fatalf("saving a corrected mount must replace the box once: %+v %v", got, err)
	}
	if !bytes.Equal(applier.recreateCalls[0].policy, planned) {
		t.Fatal("replacement did not receive the creation policy")
	}
	inspector.state.Mounts = nil
	inspector.state.BrowserMountVerified = true
	inspector.state.BrowserMountCurrent = true
	inspector.state.PolicyContent = planned
	if got, err := Reconcile(t.Context(), cfg, inspector, applier); err != nil || got.HasChanges() || len(applier.recreateCalls) != 1 {
		t.Fatalf("the replacement did not settle: %+v %v", got, err)
	}
}
