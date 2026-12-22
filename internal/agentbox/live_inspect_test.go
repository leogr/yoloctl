package agentbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/sandbox"
)

// Exercise real inspect decoding/classification and the reconcile decision. The
// fake VM accepts only inventory reads; the recording applier exposes an unwanted
// recreate without risking a real container's private home.
func TestLiveInspectorDistinguishesWorkdirFromExtraProjectMounts(t *testing.T) {
	for _, ephemeral := range []bool{false, true} {
		for _, reversed := range []bool{false, true} {
			name := "host"
			if ephemeral {
				name = "ephemeral"
			}
			if reversed {
				name += "/reversed"
			}
			t.Run(name, func(t *testing.T) {
				c := validConfig()
				if !ephemeral {
					c.Workdir = Workdir{Mode: WorkdirModeHost, Source: "/host/yoloctl", Canonical: "/host/yoloctl"}
				}
				c.Mounts = []Mount{
					{Source: "/host/airc", Target: "/workdir/host/airc", ReadOnly: true},
					{Source: "/host/data", Target: c.Workdir.ContainerPath() + "/data"},
				}
				mounts := mustBuildMounts(c)
				if reversed {
					slices.Reverse(mounts)
				}
				inspector := fixtureLiveInspector(t, c, sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity"), mounts)
				state, err := inspector.Inspect(t.Context(), c)
				if err != nil {
					t.Fatal(err)
				}
				if state.WorkdirSource != c.WorkdirSource() || state.WorkdirDest != c.Workdir.ContainerPath() || state.ReadOnlyWD {
					t.Fatalf("wrong primary workdir: source=%q target=%q readonly=%v", state.WorkdirSource, state.WorkdirDest, state.ReadOnlyWD)
				}
				if reason := extraMountsRecreateReason(c.Mounts, state.Mounts); reason != "" {
					t.Fatalf("extra project mounts were lost: %s; got %+v", reason, state.Mounts)
				}
				applier := &fakeApplier{}
				result, err := Reconcile(t.Context(), c, inspector, applier)
				if err != nil || result.ContainerCreated || result.ContainerRecreated || result.ContainerRestarted || len(applier.recreateCalls) != 0 {
					t.Fatalf("unchanged multi-project box did not converge: result=%+v error=%v", result, err)
				}

				for _, test := range []struct {
					name, reason string
					mutate       func(*Config)
				}{
					{"moved workdir", "workdir source", func(desired *Config) {
						desired.Workdir = Workdir{Mode: WorkdirModeHost, Source: "/host/new", Canonical: "/host/new"}
					}},
					{"primary read only", "workdir read-only", func(desired *Config) { desired.Capabilities = nil }},
					{"removed extra", "extra mounts", func(desired *Config) { desired.Mounts = desired.Mounts[:1] }},
					{"extra read only", "extra mount", func(desired *Config) { desired.Mounts[0].ReadOnly = false }},
					{"extra source", "extra mount", func(desired *Config) { desired.Mounts[0].Source = "/host/another" }},
				} {
					t.Run(test.name, func(t *testing.T) {
						desired := *c
						desired.Mounts = slices.Clone(c.Mounts)
						test.mutate(&desired)
						// Re-inspect against the edited declaration: using its new
						// path to identify the old primary would mask real drift.
						actual, err := inspector.Inspect(t.Context(), &desired)
						if err != nil {
							t.Fatal(err)
						}
						plan := Diff(&desired, actual, state.Image, state.PolicyContent)
						if !plan.NeedsRecreate || !strings.Contains(plan.RecreateReason, test.reason) {
							t.Fatalf("lost real drift: %+v", plan)
						}
					})
				}
			})
		}
	}
}

func TestLiveInspectorUncertainWorkdirDoesNotApply(t *testing.T) {
	c := validConfig()
	command := sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity")
	for _, test := range []struct {
		name    string
		command []string
		mounts  []container.Mount
	}{
		{"missing command", nil, mustBuildMounts(c)},
		{"unknown command", []string{"sh", "-c", "--workdir /workdir"}, mustBuildMounts(c)},
		{"missing bind", command, mustBuildMounts(c)[:4]},
		{"duplicate bind", command, append(mustBuildMounts(c), mustBuildMounts(c)[4])},
	} {
		t.Run(test.name, func(t *testing.T) {
			inspector := fixtureLiveInspector(t, c, test.command, test.mounts)
			applier := &fakeApplier{}
			_, err := Reconcile(t.Context(), c, inspector, applier)
			if err == nil || !strings.Contains(err.Error(), "inspect container coder workdir") {
				t.Fatalf("expected attributed inspection refusal, got %v", err)
			}
			if !reflect.DeepEqual(applier, &fakeApplier{}) {
				t.Fatalf("uncertain workdir triggered runtime mutation: %+v", applier)
			}
		})
	}
}

func TestLiveWorkdirCommandBoundaries(t *testing.T) {
	binary := sandbox.BinaryDirContainerPath + "/openshell-sandbox"
	for _, test := range []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"supervised child arguments ignored", sandbox.EntrypointArgs("/workdir", true, "echo", "--workdir", "/workdir/other"), false},
		{"direct sandbox command", []string{binary, "--workdir", "/workdir"}, false},
		{"no workdir", []string{binary, "--", "--workdir", "/workdir"}, true},
		{"missing value", []string{binary, "--workdir"}, true},
		{"child delimiter as value", []string{binary, "--workdir", "--"}, true},
		{"duplicate argument", []string{binary, "--workdir", "/workdir", "--workdir", "/workdir"}, true},
		{"unknown flag", []string{binary, "--unknown", "value", "--workdir", "/workdir"}, true},
		{"path outside workdir", []string{binary, "--workdir", "/workdir-else"}, true},
		{"unclean path", []string{binary, "--workdir", "/workdir/../else"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			index, err := liveWorkdirMount(&container.Details{Command: test.args, Mounts: []container.DetailMount{{Source: "/source", Destination: "/workdir"}}})
			if (err != nil) != test.wantErr || (!test.wantErr && index != 0) {
				t.Fatalf("index=%d error=%v", index, err)
			}
		})
	}
}

func fixtureLiveInspector(t *testing.T, c *Config, command []string, mounts []container.Mount) LiveInspector {
	t.Helper()
	var inspectedMounts []map[string]any
	for _, mount := range mounts {
		if mount.IsTmpfs() {
			// nerdctl 2.4.2 records the merged --tmpfs options as Mode.
			inspectedMounts = append(inspectedMounts, map[string]any{"Type": "tmpfs", "Source": "tmpfs", "Destination": mount.Destination, "RW": true,
				"Mode": fmt.Sprintf("size=%d,uid=%d,gid=%d,mode=0700,exec,nosuid,nodev", mount.Tmpfs.Size, mount.Tmpfs.UID, mount.Tmpfs.GID)})
			continue
		}
		inspectedMounts = append(inspectedMounts, map[string]any{"Source": mount.Source, "Destination": mount.Destination, "RW": !mount.ReadOnly})
	}
	return fixtureLiveInspectorRecords(t, c, command, inspectedMounts)
}

func fixtureLiveInspectorRecords(t *testing.T, c *Config, command []string, inspectedMounts []map[string]any) LiveInspector {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WORKDIR_TEST_FIXTURE", bin)
	var executable string
	var args []string
	if len(command) > 0 {
		executable, args = command[0], command[1:]
	}
	inspect, err := json.Marshal([]any{map[string]any{
		"Name": c.Name, "Path": executable, "Args": args,
		"Config": map[string]any{
			"Image": mustResolveImage(t, c), "WorkingDir": "/unrelated-image-default",
			"Labels": map[string]string{resources.WorkloadLabel: resources.WorkloadVersion},
		},
		"Mounts": inspectedMounts,
	}})
	if err != nil {
		t.Fatal(err)
	}
	// These inspected containers predate the managed program mount.
	policy, err := composePolicy(c, false)
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{
		"inspect.json": inspect,
		"policy.yaml":  policy,
		"limactl": []byte(`#!/bin/sh
case "$*" in
  *'nerdctl ps'*) printf '{"Names":"coder","Status":"Up"}\n' ;;
  *'nerdctl inspect'*) cat "$WORKDIR_TEST_FIXTURE/inspect.json" ;;
  *'sudo cat'*) cat "$WORKDIR_TEST_FIXTURE/policy.yaml" ;;
  *'systemctl list-units'*) exit 0 ;;
  *) exit 42 ;;
esac
`),
	} {
		if err := os.WriteFile(filepath.Join(bin, name), raw, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return LiveInspector{Client: container.New(c.Space)}
}

func mustBuildMounts(c *Config) []container.Mount {
	mounts, err := buildMounts(c)
	if err != nil {
		panic(err)
	}
	return mounts
}

// Observed tmpfs mounts come from nerdctl's Type and Mode, compared by kind,
// target, mode and bytes. Unreadable size evidence stops before any plan.
func TestLiveInspectorComparesTmpfsByKindAndBytes(t *testing.T) {
	c := validConfig()
	c.Mounts = []Mount{
		{Source: "/host/ref", Target: "/ref", ReadOnly: true},
		{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"},
		{Type: MountTypeTmpfs, Target: "/scratch", Size: "512m"},
	}
	command := sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity")
	inspector := fixtureLiveInspector(t, c, command, mustBuildMounts(c))
	state, err := inspector.Inspect(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{
		{Source: "/host/ref", Target: "/ref", ReadOnly: true},
		{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8589934592"},
		{Type: MountTypeTmpfs, Target: "/scratch", Size: "536870912"},
	}
	if !slices.Equal(state.Mounts, want) || state.WorkdirDest != c.Workdir.ContainerPath() {
		t.Fatalf("observed mounts = %+v", state.Mounts)
	}
	applier := &fakeApplier{}
	result, err := Reconcile(t.Context(), c, inspector, applier)
	if err != nil || result.ContainerCreated || result.ContainerRecreated || result.ContainerRestarted || len(applier.recreateCalls) != 0 {
		t.Fatalf("unchanged tmpfs box did not converge: result=%+v error=%v", result, err)
	}
	for _, test := range []struct {
		name, reason string
		mutate       func(*Config)
	}{
		{"same size in another unit", "", func(d *Config) { d.Mounts[1].Size = "8192MiB" }},
		{"resized", "extra mount /tmp/yolo-ci changed", func(d *Config) { d.Mounts[1].Size = "4g" }},
		{"added", "extra mounts: 3 -> 4", func(d *Config) {
			d.Mounts = append(d.Mounts, Mount{Type: MountTypeTmpfs, Target: "/tmp/more", Size: "1g"})
		}},
		{"removed", "extra mounts: 3 -> 2", func(d *Config) { d.Mounts = d.Mounts[:2] }},
		{"kind switch", "extra mount /scratch changed", func(d *Config) { d.Mounts[2] = Mount{Source: "/host/scratch", Target: "/scratch"} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			desired := *c
			desired.Mounts = slices.Clone(c.Mounts)
			test.mutate(&desired)
			actual, err := inspector.Inspect(t.Context(), &desired)
			if err != nil {
				t.Fatal(err)
			}
			if got := extraMountsRecreateReason(desired.Mounts, actual.Mounts); got != test.reason {
				t.Fatalf("reason = %q, want %q", got, test.reason)
			}
			if test.reason != "" {
				if plan := Diff(&desired, actual, state.Image, state.PolicyContent); !plan.NeedsRecreate || plan.RecreateReason != test.reason {
					t.Fatalf("plan = %+v", plan)
				}
			}
		})
	}

	records := func(tmpfs map[string]any) []map[string]any {
		var out []map[string]any
		for _, m := range mustBuildMounts(c)[:5] {
			out = append(out, map[string]any{"Source": m.Source, "Destination": m.Destination, "RW": !m.ReadOnly})
		}
		return append(out, map[string]any{"Source": "/host/ref", "Destination": "/ref", "RW": false}, tmpfs,
			map[string]any{"Type": "tmpfs", "Source": "tmpfs", "Destination": "/scratch", "RW": true, "Mode": "nodev,size=536870912,nosuid,exec"})
	}
	shuffled := fixtureLiveInspectorRecords(t, c, command, records(map[string]any{
		"Type": "tmpfs", "Source": "tmpfs", "Destination": "/tmp/yolo-ci", "RW": true, "Mode": "nosuid,mode=0700,size=8589934592,uid=7,gid=9,exec,nodev",
	}))
	if actual, err := shuffled.Inspect(t.Context(), c); err != nil || extraMountsRecreateReason(c.Mounts, actual.Mounts) != "" {
		t.Fatalf("option order changed the observation: %+v, %v", actual.Mounts, err)
	}
	for name, mode := range map[string]string{"missing": "mode=0700,uid=7,gid=9", "unit": "size=8g", "repeated": "size=8589934592,size=8589934592"} {
		t.Run("size "+name, func(t *testing.T) {
			unknown := fixtureLiveInspectorRecords(t, c, command, records(map[string]any{
				"Type": "tmpfs", "Source": "tmpfs", "Destination": "/tmp/yolo-ci", "RW": true, "Mode": mode,
			}))
			applier := &fakeApplier{}
			if _, err := Reconcile(t.Context(), c, unknown, applier); err == nil || !strings.Contains(err.Error(), "inspect container coder mounts: the tmpfs at /tmp/yolo-ci reports no size") {
				t.Fatalf("unreadable size = %v", err)
			}
			if !reflect.DeepEqual(applier, &fakeApplier{}) {
				t.Fatalf("missing evidence planned a change: %+v", applier)
			}
		})
	}
}

func TestLiveInspectorReportsAStoppedBox(t *testing.T) {
	c := validConfig()
	inspector := fixtureLiveInspector(t, c, sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity"), mustBuildMounts(c))
	path := filepath.Join(os.Getenv("WORKDIR_TEST_FIXTURE"), "inspect.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, running := range []bool{false, true} {
		var records []map[string]any
		if err := json.Unmarshal(raw, &records); err != nil {
			t.Fatal(err)
		}
		records[0]["State"] = map[string]any{"Running": running}
		body, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
		state, err := inspector.Inspect(t.Context(), c)
		if err != nil || !state.Exists || state.Stopped == running {
			t.Fatalf("running=%v: %+v %v", running, state, err)
		}
	}
}
