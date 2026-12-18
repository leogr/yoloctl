package container

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/resources"
)

// Each tmpfs is one --tmpfs pair generated from typed values; binds keep their
// exact -v argv, with shared and explicit memory, on create and run.
func TestTmpfsMountArgv(t *testing.T) {
	for _, create := range []bool{false, true} {
		for _, memory := range []string{"shared", "2g"} {
			t.Run(fmt.Sprintf("create=%v/memory=%s", create, memory), func(t *testing.T) {
				log := tmpfsArgvFixture(t)
				client := New("fixture")
				client.stdout, client.stderr = io.Discard, io.Discard
				options := RunOptions{Name: "fixture", Image: "unit-image", WorkloadPool: true, Memory: memory, Mounts: []Mount{
					{Source: "/unit/project", Destination: "/workdir"},
					{Source: "/unit/ref", Destination: "/ref", ReadOnly: true},
					{Destination: "/tmp/yolo-ci", Tmpfs: Tmpfs{Size: 8589934592, UID: 1001, GID: 1002}},
					{Destination: "/scratch", Tmpfs: Tmpfs{Size: 536870912, UID: 1001, GID: 1002}},
				}}
				var err error
				if create {
					_, err = client.Create(t.Context(), options)
				} else {
					err = client.Run(t.Context(), options)
				}
				if err != nil {
					t.Fatal(err)
				}
				raw, err := os.ReadFile(log)
				if err != nil {
					t.Fatal(err)
				}
				var call []string
				for _, line := range strings.Split(string(raw), "\n") {
					if strings.Contains(line, "nerdctl --cgroup-manager") {
						call = strings.Fields(line)
					}
				}
				var mounts []string
				for i, arg := range call {
					if (arg == "-v" || arg == "--tmpfs") && i+1 < len(call) {
						mounts = append(mounts, arg+" "+call[i+1])
					}
				}
				want := []string{
					"-v /unit/project:/workdir",
					"-v /unit/ref:/ref:ro",
					"--tmpfs /tmp/yolo-ci:size=8589934592,uid=1001,gid=1002,mode=0700,exec,nosuid,nodev",
					"--tmpfs /scratch:size=536870912,uid=1001,gid=1002,mode=0700,exec,nosuid,nodev",
				}
				if !slices.Equal(mounts, want) {
					t.Fatalf("mount argv = %q", mounts)
				}
				if got := slices.Contains(call, "--memory"); got != (memory == "2g") {
					t.Fatalf("memory flags changed: %q", call)
				}
			})
		}
	}
}

func TestTmpfsMountRefusedBeforeTheEngine(t *testing.T) {
	for name, mounts := range map[string][]Mount{
		"masks the workdir":    {{Source: "/unit/project", Destination: "/workdir/p"}, {Destination: "/workdir", Tmpfs: Tmpfs{Size: 1, UID: 1, GID: 1}}},
		"inside a bind":        {{Source: "/unit/project", Destination: "/workdir"}, {Destination: "/workdir/build", Tmpfs: Tmpfs{Size: 1, UID: 1, GID: 1}}},
		"same destination":     {{Destination: "/tmp/a", Tmpfs: Tmpfs{Size: 1}}, {Destination: "/tmp/a", Tmpfs: Tmpfs{Size: 2}}},
		"option injection":     {{Destination: "/tmp/a:size=1,uid=0", Tmpfs: Tmpfs{Size: 1}}},
		"relative":             {{Destination: "tmp/a", Tmpfs: Tmpfs{Size: 1}}},
		"unclean":              {{Destination: "/tmp/../a", Tmpfs: Tmpfs{Size: 1}}},
		"negative identity":    {{Destination: "/tmp/a", Tmpfs: Tmpfs{Size: 1, UID: -1}}},
		"the whole filesystem": {{Destination: "/", Tmpfs: Tmpfs{Size: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			log := tmpfsArgvFixture(t)
			client := New("fixture")
			client.stdout, client.stderr = io.Discard, io.Discard
			if err := client.Run(t.Context(), RunOptions{Name: "fixture", Image: "unit-image", WorkloadPool: true, Mounts: mounts}); err == nil {
				t.Fatal("refused tmpfs reached the engine")
			}
			if raw, _ := os.ReadFile(log); strings.Contains(string(raw), " run ") {
				t.Fatalf("engine called: %s", raw)
			}
		})
	}
}

func tmpfsArgvFixture(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	dir := t.TempDir()
	log := filepath.Join(dir, "commands.log")
	t.Setenv("YOLOCTL_TEST_TMPFS_LOG", log)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	budget, _ := resources.Workloads(4 * resources.GiB)
	script := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> "$YOLOCTL_TEST_TMPFS_LOG"
case "$*" in
  *'cat /sys/fs/cgroup/'*) printf '%d\nmax\n0\nMemTotal: 4194304 kB\nMemAvailable: 100 kB\n' ;;
  *'nerdctl --cgroup-manager systemd'*) printf '%%s\n' %s ;;
  *) exit 97 ;;
esac
`, budget.Max, strings.Repeat("a", 64))
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return log
}

// nerdctl records a tmpfs in Mounts with Type and its merged options as Mode,
// and repeats it in HostConfig.Tmpfs; binds may omit Type.
func TestParseInspectTmpfs(t *testing.T) {
	raw := `[{"Name":"box","HostConfig":{"Memory":0,"Tmpfs":{"/tmp/yolo-ci":"size=8589934592,uid=1000,gid=1000,mode=0700,exec,nosuid,nodev"}},"Mounts":[
	{"Source":"/host/project","Destination":"/workdir","RW":true},
	{"Type":"bind","Source":"/host/ref","Destination":"/ref","Mode":"ro","RW":false},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/tmp/yolo-ci","Mode":"size=8589934592,uid=1000,gid=1000,mode=0700,exec,nosuid,nodev","RW":true},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/shuffled","Mode":"nodev,exec,size=1048576,nosuid","RW":true},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/no-size","Mode":"uid=1000,gid=1000,mode=0700","RW":true},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/unit-size","Mode":"size=8g","RW":true},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/two-sizes","Mode":"size=1024,size=2048","RW":true},
	{"Type":"tmpfs","Source":"tmpfs","Destination":"/read-only","Mode":"size=1024,ro","RW":false}
	]}]`
	d, err := parseInspect([]byte(raw), "box")
	if err != nil {
		t.Fatal(err)
	}
	want := []DetailMount{
		{Source: "/host/project", Destination: "/workdir"},
		{Source: "/host/ref", Destination: "/ref", ReadOnly: true},
		{Destination: "/tmp/yolo-ci", Tmpfs: true, TmpfsSize: 8589934592},
		{Destination: "/shuffled", Tmpfs: true, TmpfsSize: 1048576},
		{Destination: "/no-size", Tmpfs: true},
		{Destination: "/unit-size", Tmpfs: true},
		{Destination: "/two-sizes", Tmpfs: true},
		{Destination: "/read-only", ReadOnly: true, Tmpfs: true, TmpfsSize: 1024},
	}
	if !slices.Equal(d.Mounts, want) {
		t.Fatalf("mounts = %+v", d.Mounts)
	}
	// A bind whose source is named tmpfs stays a bind.
	d, err = parseInspect([]byte(`[{"Name":"box","Mounts":[{"Source":"tmpfs","Destination":"/x","RW":true}]}]`), "box")
	if err != nil || d.Mounts[0] != (DetailMount{Source: "tmpfs", Destination: "/x"}) {
		t.Fatalf("source-named bind = %+v, %v", d.Mounts, err)
	}
}
