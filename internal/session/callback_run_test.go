package session

import (
	"slices"
	"strings"
	"testing"
)

func TestRunIdentityReachesTheHolderUnit(t *testing.T) {
	run := RunIdentity{ContainerID: strings.Repeat("ab", 32), PID: 4242, StartedAt: "2026-11-28T01:02:03.456Z"}
	if !run.Valid() {
		t.Fatal("valid run rejected")
	}
	spec := UnitSpec{Agentbox: "gh", Argv: []string{"codex"}, HostIntegration: true, Run: run}
	args, err := holderUnitArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(args, "--run-container")
	if i < 0 || !slices.Equal(args[i:i+6], []string{"--run-container", run.ContainerID, "--run-pid", "4242", "--run-started", run.StartedAt}) {
		t.Fatalf("args %q", args)
	}
	// Without host integration there is no bridge, so no callback check either.
	if args, _ := holderUnitArgs(UnitSpec{Agentbox: "gh", Argv: []string{"codex"}, Run: run}); slices.Contains(args, "--run-container") {
		t.Fatalf("run identity without host integration: %q", args)
	}
	if args, _ := holderUnitArgs(UnitSpec{Agentbox: "gh", Argv: []string{"codex"}, HostIntegration: true}); slices.Contains(args, "--run-container") {
		t.Fatalf("empty run passed: %q", args)
	}
	for _, bad := range []RunIdentity{
		{ContainerID: "short", PID: 4242, StartedAt: "t"},
		{ContainerID: strings.Repeat("AB", 32), PID: 4242, StartedAt: "t"},
		{ContainerID: run.ContainerID, PID: 1, StartedAt: "t"},
		{ContainerID: run.ContainerID, PID: 4242},
		{ContainerID: run.ContainerID, PID: 4242, StartedAt: "two words"},
	} {
		spec.Run = bad
		if bad.Valid() {
			t.Fatalf("%+v accepted", bad)
		}
		if _, err := holderUnitArgs(spec); err == nil {
			t.Fatalf("%+v reached the unit", bad)
		}
	}
}

func TestLaunchPolicyReachesHolderUnit(t *testing.T) {
	for _, tt := range []struct {
		policy         string
		tracked, valid bool
	}{
		{"keep", true, true}, {"new", true, true}, {"unmanaged", false, true}, {"unsupported", false, true},
		{"", false, true}, {"", true, false}, {"new", false, false}, {"unmanaged", true, false}, {"other", false, false},
	} {
		spec := UnitSpec{Agentbox: "coder", Argv: []string{"codex"}, LaunchPolicy: tt.policy, Tracked: tt.tracked}
		args, err := holderUnitArgs(spec)
		if (err == nil) != tt.valid {
			t.Fatalf("%+v: %v", tt, err)
		}
		if !tt.valid {
			continue
		}
		i := slices.Index(args, "--launch-policy")
		if tt.policy == "" {
			if i >= 0 {
				t.Fatalf("%+v: %q", tt, args)
			}
			continue
		}
		tracked := "--tracked=false"
		if tt.tracked {
			tracked = "--tracked=true"
		}
		if i < 0 || !slices.Equal(args[i:i+3], []string{"--launch-policy", tt.policy, tracked}) {
			t.Fatalf("%+v: %q", tt, args)
		}
	}
}
