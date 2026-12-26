package agentbox

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/sandbox"
)

const mountManifestHeader = `schema_version: 2
name: coder
space: default
image: img:1
workdir:
    mode: ephemeral
    source: /var/lib/yoloctl/agentboxes/coder
`

// declareMounts runs a manifest's mounts block through the real decoder and
// the save-time validation, returning the first refusal.
func declareMounts(mounts string) (*Config, error) {
	c, err := ParseManifest([]byte(mountManifestHeader + mounts))
	if err != nil {
		return nil, err
	}
	return c, c.Validate()
}

func TestMountDeclarationRefusals(t *testing.T) {
	const tmpfsShape = "expected {type: tmpfs, target: /tmp/yolo-ci, size: 8g}"
	const bindShape = "expected {type: bind, source: /host, target: /box}"
	for _, test := range []struct {
		name, mounts, want string
	}{
		{"unknown type", "mounts:\n  - {type: volume, source: /h, target: /x}\n", `mounts[0].type "volume" must be bind or tmpfs; expected {type: bind, source: /host, target: /box} or ` + tmpfsShape[len("expected "):]},
		{"explicit empty type", "mounts:\n  - {type: \"\", source: /h, target: /x}\n", "mounts[0].type is empty"},
		{"null type", "mounts:\n  - {type: null, source: /h, target: /x}\n", "mounts[0].type is empty"},
		{"size on bind", "mounts:\n  - {source: /h, target: /x, size: 8g}\n", "mounts[0].size applies only to tmpfs; " + bindShape},
		{"empty size on bind", "mounts:\n  - {type: bind, source: /h, target: /x, size: \"\"}\n", "mounts[0].size applies only to tmpfs; " + bindShape},
		{"null size on bind", "mounts:\n  - {source: /h, target: /x, size: null}\n", "mounts[0].size applies only to tmpfs"},
		{"source on tmpfs", "mounts:\n  - {type: tmpfs, source: /h, target: /tmp/a, size: 1g}\n", "mounts[0].source does not apply to tmpfs; " + tmpfsShape},
		{"empty source on tmpfs", "mounts:\n  - {type: tmpfs, source: \"\", target: /tmp/a, size: 1g}\n", "mounts[0].source does not apply to tmpfs"},
		{"null source on tmpfs", "mounts:\n  - {type: tmpfs, source: ~, target: /tmp/a, size: 1g}\n", "mounts[0].source does not apply to tmpfs"},
		{"read_only on tmpfs", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g, read_only: true}\n", "mounts[0].read_only does not apply to tmpfs"},
		{"false read_only on tmpfs", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g, read_only: false}\n", "mounts[0].read_only does not apply to tmpfs; " + tmpfsShape},
		{"null read_only on tmpfs", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g, read_only: null}\n", "mounts[0].read_only does not apply to tmpfs"},
		{"merged source on tmpfs", "mounts:\n  - &b {source: /h, target: /x}\n  - <<: *b\n    type: tmpfs\n    target: /tmp/a\n    size: 1g\n", "mounts[1].source does not apply to tmpfs"},
		{"missing size", "mounts:\n  - {type: tmpfs, target: /tmp/a}\n", "mounts[0].size is required; " + tmpfsShape},
		{"null size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: null}\n", "mounts[0].size is required"},
		{"empty size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: \"\"}\n", "mounts[0].size is required"},
		{"zero size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: \"0\"}\n", `mounts[0].size size "0" is not a positive size such as 8g; ` + tmpfsShape},
		{"shared size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: shared}\n", `mounts[0].size size "shared" is not a positive size`},
		{"negative size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: -1g}\n", `size "-1g" is not a positive size`},
		{"malformed size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 8x}\n", `size "8x" is not a positive size`},
		{"overflowing size", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 9e}\n", `size "9e" is not a positive size`},
		{"empty target", "mounts:\n  - {type: tmpfs, target: \"\", size: 1g}\n", "mounts[0].target is required; " + tmpfsShape},
		{"relative target", "mounts:\n  - {type: tmpfs, target: tmp/a, size: 1g}\n", `mounts[0]: target "tmp/a" must be an absolute path`},
		{"root target", "mounts:\n  - {type: tmpfs, target: /, size: 1g}\n", `mounts[0].target "/" would hide the whole filesystem; ` + tmpfsShape},
		{"unclean target", "mounts:\n  - {type: tmpfs, target: /tmp/../tmp/a/, size: 1g}\n", `mounts[0].target "/tmp/../tmp/a/" is not clean; use "/tmp/a"`},
		{"colon target", "mounts:\n  - {type: tmpfs, target: \"/tmp/a:size=1\", size: 1g}\n", `mounts[0].target "/tmp/a:size=1" contains ':' or NUL`},
		{"NUL target", "mounts:\n  - {type: tmpfs, target: \"/tmp/a\\0\", size: 1g}\n", "contains ':' or NUL"},
		{"unknown field", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g, mode: \"0700\"}\n", "field mode not found"},
		{"duplicate field", "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g, size: 2g}\n", "already defined"},
		{"bind keeps its source error", "mounts:\n  - {type: bind, target: /x}\n", "mounts[0]: source and target are required"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := declareMounts(test.mounts)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if strings.Contains(err.Error(), "use shared or a size such as") {
				t.Fatalf("refusal suggested the memory parser's shared value: %v", err)
			}
		})
	}
	if _, err := ParseManifest([]byte(mountManifestHeader + "mounts:\n  - {type: tmpfs, target: /tmp/a, size: 1g}\n---\n{}\n")); err == nil || !strings.Contains(err.Error(), "trailing YAML document") {
		t.Fatalf("trailing document = %v", err)
	}
}

func TestMountDeclarationAcceptsTmpfsAndBinds(t *testing.T) {
	c, err := declareMounts(`mounts:
  - &t {type: tmpfs, target: /tmp/yolo-ci, size: 8g}
  - <<: *t
    target: /tmp/other
    size: 8192MiB
  - {type: bind, source: /h/a, target: /a}
  - {source: /h/b, target: /b, read_only: true}
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{
		{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"},
		{Type: MountTypeTmpfs, Target: "/tmp/other", Size: "8192MiB"},
		{Type: MountTypeBind, Source: "/h/a", Target: "/a"},
		{Source: "/h/b", Target: "/b", ReadOnly: true},
	}
	if !slices.Equal(c.Mounts, want) {
		t.Fatalf("mounts = %+v", c.Mounts)
	}
	for _, m := range c.Mounts[:2] {
		if n, err := m.SizeBytes(); err != nil || n != 8589934592 {
			t.Fatalf("%s size = %d, %v", m.Size, n, err)
		}
	}
	if !SameMount(c.Mounts[0], Mount{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8589934592"}) ||
		SameMount(c.Mounts[0], Mount{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "4g"}) ||
		!SameMount(c.Mounts[2], Mount{Source: "/h/a", Target: "/a"}) {
		t.Fatal("effective kind and bytes are not what identifies a mount")
	}
}

// A declaration written by 12fbbfb1a goes through the real decoder, a save and
// a load with only its schema version changed, keeps its controller JSON, and shows no drift against the
// container it made.
func TestMountPreviousVersionDeclarationUnchanged(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fixture, err := os.ReadFile("testdata/mounts-12fbbfb1a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseUpgradeManifest(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(c.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != strings.Replace(string(fixture), "schema_version: 1", "schema_version: 2", 1) {
		t.Fatalf("save changed the previous declaration:\n%s\nwant:\n%s", saved, fixture)
	}
	loaded, err := Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(loaded.Mounts)
	if err != nil {
		t.Fatal(err)
	}
	// Captured from 12fbbfb1a's json.Marshal of the same mounts.
	if want := `[{"Source":"/home/me/data","Target":"/data","ReadOnly":false},{"Source":"/home/me/ref","Target":"/ref","ReadOnly":true}]`; string(raw) != want {
		t.Fatalf("controller JSON = %s, want %s", raw, want)
	}
	observed := ActualState{}
	for _, m := range mustBuildMounts(loaded)[5:] {
		observed.Mounts = append(observed.Mounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	if reason := extraMountsRecreateReason(loaded.Mounts, observed.Mounts); reason != "" {
		t.Fatalf("previous binds drift: %s", reason)
	}
}

func TestMountRoundTripsExplicitBindAndTmpfs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := validConfig()
	c.Mounts = []Mount{
		{Type: MountTypeBind, Source: "/h/a", Target: "/a"},
		{Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"},
		{Source: "/h/b", Target: "/b", ReadOnly: true},
	}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(c.Path())
	if err != nil {
		t.Fatal(err)
	}
	want := `mounts:
    - type: bind
      source: /h/a
      target: /a
    - type: tmpfs
      target: /tmp/yolo-ci
      size: 8g
    - source: /h/b
      target: /b
      read_only: true
`
	if !strings.Contains(string(raw), want) {
		t.Fatalf("saved mounts:\n%s\nwant:\n%s", raw, want)
	}
	loaded, err := Load(c.Space, c.Name)
	if err != nil || !slices.Equal(loaded.Mounts, c.Mounts) {
		t.Fatalf("round trip = %+v, %v", loaded, err)
	}
	encoded, err := json.Marshal(loaded.Mounts[1:])
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"Type":"tmpfs","Source":"","Target":"/tmp/yolo-ci","ReadOnly":false,"Size":"8g"},{"Source":"/h/b","Target":"/b","ReadOnly":true}]`; string(encoded) != want {
		t.Fatalf("controller JSON = %s", encoded)
	}
}

func TestTmpfsPlacement(t *testing.T) {
	tmpfs := func(target string) Mount { return Mount{Type: MountTypeTmpfs, Target: target, Size: "1g"} }
	for _, test := range []struct {
		name   string
		mounts []Mount
		want   string
	}{
		{"workdir", []Mount{tmpfs("/workdir")}, "mount target /workdir conflicts with /workdir; choose another target"},
		{"inside workdir", []Mount{tmpfs("/workdir/build")}, "mount target /workdir/build conflicts with /workdir"},
		{"another tmpfs", []Mount{tmpfs("/tmp/a"), tmpfs("/tmp/a")}, "mount target /tmp/a conflicts with /tmp/a"},
		{"masks a bind", []Mount{tmpfs("/data"), {Source: "/h", Target: "/data/sub"}}, "mount target /data conflicts with /data/sub"},
		{"masked by a bind", []Mount{{Source: "/h", Target: "/data"}, tmpfs("/data/sub")}, "mount target /data/sub conflicts with /data"},
		{"sockets", []Mount{tmpfs("/run")}, "mount target /run conflicts with " + sandbox.SocketDirContainer},
		{"policy", []Mount{tmpfs("/etc/openshell")}, "conflicts with " + sandbox.PolicyContainerYAMLPath},
		{"cache keeps its remedy", []Mount{tmpfs("/home/sandbox")}, "mount target /home/sandbox overlaps the box cache /home/sandbox/.cache"},
		{"operator", []Mount{tmpfs("/run/yoloctl")}, "mount target /run/yoloctl conflicts with"},
		{"native runtime", []Mount{tmpfs("/.openshell/native/x")}, "conflicts with /.openshell"},
		{"endpoint", []Mount{tmpfs("/opt/yoloctl")}, "mount target /opt/yoloctl conflicts with"},
		{"box data", []Mount{tmpfs("/var/lib/yoloctl")}, "conflicts with /var/lib/yoloctl/box-data"},
		{"skills", []Mount{tmpfs("/usr/local/share/yoloctl")}, "mount target /usr/local/share/yoloctl conflicts with"},
		{"sibling prefix", []Mount{tmpfs("/tmp/a"), tmpfs("/tmp/ab")}, ""},
		{"under tmp", []Mount{tmpfs("/tmp/yolo-ci")}, ""},
		{"overlapping binds keep their behavior", []Mount{{Source: "/h", Target: "/data"}, {Source: "/g", Target: "/data/sub"}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := validConfig()
			c.Mounts = test.mounts
			err := c.Validate()
			if test.want == "" && err != nil || test.want != "" && (err == nil || !strings.Contains(err.Error(), test.want)) {
				t.Fatalf("error = %v, want %q", err, test.want)
			}
			if err := ValidateMounts(c); (err == nil) != (test.want == "") {
				t.Fatalf("ValidateMounts disagrees with Validate: %v", err)
			}
		})
	}
	c := validConfig()
	c.Mounts = []Mount{tmpfs("/home/sandbox/.claude/tmp")}
	if err := ValidateTmpfsTarget(c, "/home/sandbox/.claude"); err == nil || err.Error() != "mount target /home/sandbox/.claude/tmp conflicts with /home/sandbox/.claude; choose another target" {
		t.Fatalf("account-state slot = %v", err)
	}
	c.Mounts = []Mount{{Source: "/h", Target: "/home/sandbox/.claude"}}
	if err := ValidateTmpfsTarget(c, "/home/sandbox/.claude"); err != nil {
		t.Fatalf("the managed bind itself was refused: %v", err)
	}
}

func TestTmpfsDriftByKindAndBytes(t *testing.T) {
	tmpfs := func(target, size string) Mount { return Mount{Type: MountTypeTmpfs, Target: target, Size: size} }
	bind := Mount{Source: "/h", Target: "/data", ReadOnly: true}
	actual := []Mount{bind, tmpfs("/tmp/yolo-ci", "8589934592")}
	for _, test := range []struct {
		name    string
		desired []Mount
		want    string
	}{
		{"unchanged in another unit and order", []Mount{tmpfs("/tmp/yolo-ci", "8g"), bind}, ""},
		{"explicit bind", []Mount{{Type: MountTypeBind, Source: "/h", Target: "/data", ReadOnly: true}, tmpfs("/tmp/yolo-ci", "8192m")}, ""},
		{"added", []Mount{bind, tmpfs("/tmp/yolo-ci", "8g"), tmpfs("/tmp/more", "1g")}, "extra mounts: 2 -> 3"},
		{"removed", []Mount{bind}, "extra mounts: 2 -> 1"},
		{"resized", []Mount{bind, tmpfs("/tmp/yolo-ci", "4g")}, "extra mount /tmp/yolo-ci changed"},
		{"moved", []Mount{bind, tmpfs("/tmp/other", "8g")}, "extra mount /tmp/other changed"},
		{"kind switch", []Mount{bind, {Source: "/h/ci", Target: "/tmp/yolo-ci"}}, "extra mount /tmp/yolo-ci changed"},
		{"bind to tmpfs", []Mount{tmpfs("/data", "1g"), tmpfs("/tmp/yolo-ci", "8g")}, "extra mount /data changed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := extraMountsRecreateReason(test.desired, actual); got != test.want {
				t.Fatalf("reason = %q, want %q", got, test.want)
			}
		})
	}
	readOnly := []Mount{bind, {Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8589934592", ReadOnly: true}}
	if got := extraMountsRecreateReason([]Mount{bind, tmpfs("/tmp/yolo-ci", "8g")}, readOnly); got != "extra mount /tmp/yolo-ci changed" {
		t.Fatalf("read-only tmpfs = %q", got)
	}
}

func TestTmpfsFormatSize(t *testing.T) {
	for n, want := range map[int64]string{
		8589934592: "8 GiB", 1610612736: "1536 MiB", 4096: "4 KiB", 1000: "1000 B", 1 << 40: "1 TiB",
	} {
		if got := FormatSize(n); got != want {
			t.Errorf("FormatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBuildMountsAllocatesTmpfsForTheBoxUser(t *testing.T) {
	c := validConfig()
	c.Mounts = []Mount{{Source: "/h", Target: "/data", ReadOnly: true}, {Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"}}
	mounts := mustBuildMounts(c)
	uid, gid := os.Getuid(), os.Getgid()
	tail := mounts[len(mounts)-2:]
	if tail[0] != (container.Mount{Source: "/h", Destination: "/data", ReadOnly: true, Opened: true}) ||
		tail[1] != (container.Mount{Destination: "/tmp/yolo-ci", Tmpfs: container.Tmpfs{Size: 8589934592, UID: uid, GID: gid}}) {
		t.Fatalf("mounts = %+v", tail)
	}
	c.Mounts[1].Size = "0"
	if _, err := buildMounts(c); err == nil {
		t.Fatal("an invalid size reached the runtime")
	}
}

// The confined and privileged launch options give each tmpfs to the numeric
// identity the entrypoint maps the box user to, and keep the read-only bind.
func TestRunOptionsGiveTmpfsToTheMappedBoxUser(t *testing.T) {
	c := validConfig()
	c.Mounts = []Mount{{Source: "/h", Target: "/ref", ReadOnly: true}, {Type: MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"}, {Type: MountTypeTmpfs, Target: "/scratch", Size: "1g"}}
	env, _, err := resolveLaunchEnvironment(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []*EndpointBinary{nil, {SHA256: strings.Repeat("a", 64)}} {
		opts, err := buildRunOptionsWithEnv(c, "image", endpoint, env)
		if err != nil {
			t.Fatal(err)
		}
		var tmpfs []container.Mount
		bind := false
		for _, m := range opts.Mounts {
			if m.IsTmpfs() {
				tmpfs = append(tmpfs, m)
			}
			bind = bind || m == (container.Mount{Source: "/h", Destination: "/ref", ReadOnly: true, Opened: true})
		}
		if len(tmpfs) != 2 || !bind || tmpfs[0].Tmpfs.Size != 8589934592 || tmpfs[1].Tmpfs.Size != 1073741824 {
			t.Fatalf("privileged=%v mounts = %+v", endpoint != nil, opts.Mounts)
		}
		for _, m := range tmpfs {
			if !slices.Contains(opts.Env, fmt.Sprintf("YOLOCTL_HOST_UID=%d", m.Tmpfs.UID)) || !slices.Contains(opts.Env, fmt.Sprintf("YOLOCTL_HOST_GID=%d", m.Tmpfs.GID)) {
				t.Fatalf("tmpfs owner %d:%d is not the mapped box user in %q", m.Tmpfs.UID, m.Tmpfs.GID, opts.Env)
			}
		}
	}
}

func TestStoppedReplacementVerifiesPreparedTmpfs(t *testing.T) {
	prepared := []container.Mount{{Source: "/h", Destination: "/ref", ReadOnly: true}, {Destination: "/tmp/yolo-ci", Tmpfs: container.Tmpfs{Size: 8589934592, UID: 1000, GID: 1000}}}
	actual := []container.DetailMount{{Source: "/h", Destination: "/ref", ReadOnly: true}, {Destination: "/tmp/yolo-ci", Tmpfs: true, TmpfsSize: 8589934592}}
	if err := verifyPreparedMounts(prepared, actual); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func([]container.DetailMount){
		"missing tmpfs": func(m []container.DetailMount) { m[1].Destination = "/tmp/other" },
		"other size":    func(m []container.DetailMount) { m[1].TmpfsSize = 4294967296 },
		"unknown size":  func(m []container.DetailMount) { m[1].TmpfsSize = 0 },
		"read-only":     func(m []container.DetailMount) { m[1].ReadOnly = true },
		"bind instead": func(m []container.DetailMount) {
			m[1] = container.DetailMount{Source: "/h/ci", Destination: "/tmp/yolo-ci"}
		},
		"tmpfs as bind": func(m []container.DetailMount) {
			m[0] = container.DetailMount{Destination: "/ref", ReadOnly: true, Tmpfs: true, TmpfsSize: 1}
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := slices.Clone(actual)
			mutate(changed)
			if err := verifyPreparedMounts(prepared, changed); err == nil || !strings.Contains(err.Error(), "stopped privileged replacement lacks its prepared") {
				t.Fatalf("accepted %s: %v", name, err)
			}
		})
	}
}

// The person's folders are mounted from what yoloctl opened. What lies in the VM
// below folders only root changes keeps its path.
func TestBuildMountsOpensThePersonsFolders(t *testing.T) {
	c := validConfig()
	c.Workdir = Workdir{Mode: WorkdirModeHost, Source: "/h/project", Canonical: "/h/project"}
	c.Mounts = []Mount{{Source: "/h/data", Target: "/data"}, {Source: "/var/lib/yoloctl/account-state/me/claude", Target: "/home/sandbox/.claude"}}
	var opened []string
	for _, m := range mustBuildMounts(c) {
		if m.Opened {
			opened = append(opened, m.Source)
		}
	}
	if !slices.Equal(opened, []string{"/h/project", "/h/data"}) {
		t.Fatalf("opened %q", opened)
	}
	c.Workdir, c.Mounts = NewEphemeralWorkdir(), nil
	if slices.ContainsFunc(mustBuildMounts(c), func(m container.Mount) bool { return m.Opened }) {
		t.Fatal("an ephemeral workdir lies in the VM")
	}
}
