package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestParseTmpfsMountFlags(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	got, err := parseMountFlags([]string{"tmpfs:/tmp/yolo-ci:size=8g", "./tmpfs:/target", "/h/ref:/ref:ro"})
	if err != nil {
		t.Fatal(err)
	}
	want := []agentbox.Mount{
		{Type: agentbox.MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"},
		{Source: filepath.Join(cwd, "tmpfs"), Target: "/target"},
		{Source: "/h/ref", Target: "/ref", ReadOnly: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("mounts = %+v", got)
	}
	for spec, want := range map[string]string{
		"tmpfs:/tmp/a":                "expected tmpfs:TARGET:size=8g",
		"tmpfs:":                      "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:ro":             "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:size=8g:ro":     "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:mode=0700":      "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:size=8g,exec":   "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:size=8g,uid=0":  "expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:size=":          "size is required; expected tmpfs:TARGET:size=8g",
		"tmpfs:/tmp/a:size=0":         `size size "0" is not a positive size such as 8g; expected tmpfs:TARGET:size=8g`,
		"tmpfs:/tmp/a:size=shared":    `size size "shared" is not a positive size`,
		"tmpfs:tmp/a:size=8g":         `target "tmp/a" must be an absolute path; expected tmpfs:TARGET:size=8g`,
		"tmpfs:/:size=8g":             `target "/" would hide the whole filesystem`,
		"tmpfs:/tmp/../tmp/a:size=8g": `target "/tmp/../tmp/a" is not clean`,
		"tmpfs::size=8g":              "target is required",
	} {
		t.Run(spec, func(t *testing.T) {
			got, err := parseMountFlags([]string{"/h/ok:/ok", spec})
			if err == nil || got != nil || !strings.HasPrefix(err.Error(), `--mount "`+spec+`": `) || !strings.Contains(err.Error(), want) || !IsUserError(err) {
				t.Fatalf("parse = %+v, %v; want %q", got, err, want)
			}
		})
	}
	if !strings.Contains(mountFlagHelp, "source:target[:ro]") || !strings.Contains(mountFlagHelp, "tmpfs:TARGET:size=8g") {
		t.Fatalf("help = %q", mountFlagHelp)
	}
}

func seedMountBox(t *testing.T, mounts ...agentbox.Mount) string {
	t.Helper()
	cfg := &agentbox.Config{Name: "coder", Space: "default", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir(), Mounts: mounts}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return cfg.Path()
}

// box set --mount keys by target: it appends, resizes a tmpfs in place, keeps
// other mounts, and changes nothing for an equivalent request, which still
// reconciles.
func TestBoxSetTmpfsMount(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ref := canonicalTempDir(t)
	bind := agentbox.Mount{Source: ref, Target: "/ref", ReadOnly: true}
	path := seedMountBox(t, bind)
	stubMissingChangeState(t)
	var applied [][]agentbox.Mount
	old := setReconcile
	setReconcile = func(_ context.Context, _ *agentsession.BoxLock, _ io.Writer, _ *container.Client, cfg *agentbox.Config, _ string) error {
		applied = append(applied, slices.Clone(cfg.Mounts))
		return nil
	}
	t.Cleanup(func() { setReconcile = old })
	set := func(specs ...string) error {
		mounts, err := parseMountFlags(specs)
		if err != nil {
			return err
		}
		return runSet(t.Context(), io.Discard, "default", "coder", setOptions{Mounts: mounts, MountSpecs: specs})
	}

	if err := set("tmpfs:/tmp/yolo-ci:size=8g"); err != nil {
		t.Fatal(err)
	}
	want := []agentbox.Mount{bind, {Type: agentbox.MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"}}
	if saved, err := agentbox.Open(path); err != nil || !slices.Equal(saved.Mounts, want) {
		t.Fatalf("added = %+v, %v", saved, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := set("tmpfs:/tmp/yolo-ci:size=8192MiB", "tmpfs:/tmp/yolo-ci:size=8g"); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(info, after) {
		t.Fatalf("equivalent set rewrote the declaration: %v", err)
	}
	if err := set("tmpfs:/tmp/yolo-ci:size=4g"); err != nil {
		t.Fatal(err)
	}
	want[1].Size = "4g"
	if saved, err := agentbox.Open(path); err != nil || !slices.Equal(saved.Mounts, want) {
		t.Fatalf("resized = %+v, %v", saved, err)
	}
	if len(applied) != 2 || !slices.Equal(applied[1], want) {
		t.Fatalf("reconciled declarations = %+v", applied)
	}

	before := readManifest(t, path)
	for specs, refusal := range map[string]string{
		"tmpfs:/tmp/b:size=1g|tmpfs:/tmp/b:size=2g": `--mount "tmpfs:/tmp/b:size=2g": /tmp/b is also given as "tmpfs:/tmp/b:size=1g" in this request; pass one mount per target`,
		"tmpfs:/ref:size=1g":                        `--mount "tmpfs:/ref:size=1g": the box already declares a different mount at /ref; use yoloctl box edit coder --space default to change or remove it`,
		ref + ":/tmp/yolo-ci":                       "the box already declares a different mount at /tmp/yolo-ci; use yoloctl box edit coder --space default",
		"/elsewhere:/ref:ro":                        "the box already declares a different mount at /ref",
		"tmpfs:/ref/inner:size=1g":                  "mount target /ref/inner conflicts with /ref; choose another target",
		"tmpfs:/run/yoloctl:size=1g":                "mount target /run/yoloctl conflicts with",
		"tmpfs:/tmp/c:size=0":                       `--mount "tmpfs:/tmp/c:size=0": size size "0" is not a positive size`,
	} {
		t.Run(specs, func(t *testing.T) {
			if err := set(strings.Split(specs, "|")...); err == nil || !strings.Contains(err.Error(), refusal) {
				t.Fatalf("set = %v, want %q", err, refusal)
			}
			if after := readManifest(t, path); after != before || len(applied) != 2 {
				t.Fatalf("refused set saved or applied: %s", after)
			}
		})
	}
}

// A tmpfs at the agent's account-state destination is refused before
// normalization would replace it with the managed bind.
func TestTmpfsAtAccountStateRefusedBeforeNormalization(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{Name: "coder", Space: "default", Agent: "claude", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir()}
	dest := managedStateDest(cfg)
	if dest == "" {
		t.Fatal("claude has no managed state destination")
	}
	cfg.Mounts = []agentbox.Mount{{Type: agentbox.MountTypeTmpfs, Target: dest, Size: "1g"}}
	if err := requireResolvableManifest(t.Context(), cfg); err == nil || err.Error() != "mount target "+dest+" conflicts with "+dest+"; choose another target" {
		t.Fatalf("account-state tmpfs = %v", err)
	}
	if _, _, err := applyAgentStateMount(cfg); err == nil && !slices.ContainsFunc(cfg.Mounts, agentbox.Mount.IsTmpfs) {
		t.Fatal("normalization silently dropped the declared tmpfs")
	}
}

// A tmpfs never takes a host path: copy keeps it, host and operator requests
// forward it unchanged, import remaps and grants skip it, and an adjacent bind
// still goes through every check.
func TestTmpfsHasNoHostPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "tmpfs"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	token := "tmpfs:/tmp/yolo-ci:size=8g"
	req := controller.Request{Flags: map[string][]string{"mount": {token, "./tmpfs:/t"}}}
	if err := expandControllerPaths(&req, controllerPathTestDiskID); err != nil {
		t.Fatal(err)
	}
	canonical, _, err := canonicalizeMountArg(filepath.Join(cwd, "tmpfs"))
	if err != nil {
		t.Fatal(err)
	}
	if req.Flags["mount"][0] != token || req.Flags["mount"][1] != canonical+":/t" {
		t.Fatalf("forwarded mounts = %q", req.Flags["mount"])
	}
	bad := controller.Request{Flags: map[string][]string{"mount": {token, "missing-colon"}}}
	if err := expandControllerPaths(&bad, controllerPathTestDiskID); err == nil {
		t.Fatal("an adjacent invalid bind passed")
	}

	// A trigger's saved flags carry no host path for the tmpfs.
	if err := validateTriggerPaths("default", map[string][]string{"mount": {token}}, nil, false); err != nil {
		t.Fatalf("trigger tmpfs needed a grant: %v", err)
	}
	if err := validateTriggerPaths("default", map[string][]string{"mount": {"tmpfs:/tmp/a:size=8g,exec"}}, nil, false); err == nil {
		t.Fatal("trigger accepted a malformed tmpfs")
	}
	list, err := trigger.Parse("[{name: ci, on: box.started, run: {command: [box, set, --space=old, peer, --mount, " + token + ", --mount, /old/src:/src]}}]")
	if err != nil {
		t.Fatal(err)
	}
	rebound, err := rebindTriggers(list, "old", "new", func(p string) string { return strings.Replace(p, "/old", "/new", 1) })
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := parseTriggerCommand(rebound[0].Run.Command)
	if err != nil {
		t.Fatal(err)
	}
	if mounts, _ := cmd.Flags().GetStringArray("mount"); !slices.Equal(mounts, []string{token, "/new/src:/src"}) {
		t.Fatalf("rebound mounts = %q", mounts)
	}

	// An operator's own tmpfs is box memory, never the granted host folder
	// of the same name.
	grants := &spaceconfig.Config{Mounts: []spaceconfig.Mount{{Source: "/home/dev/code", Writable: true}}}
	operatorMounts := []container.DetailMount{
		{Source: "/home/dev/code/project", Destination: "/workdir/home/dev/code/project"},
		{Destination: "/home/dev/code/scratch", Tmpfs: true, TmpfsSize: 1 << 30},
	}
	if _, err := mapOperatorPath("/home/dev/code/scratch/out", "/workdir", operatorMounts, grants); err == nil || !strings.Contains(err.Error(), "is not mapped to a granted host directory") {
		t.Fatalf("operator tmpfs path = %v", err)
	}
	if got, err := mapOperatorPath("/home/dev/code/other", "/workdir", operatorMounts, grants); err != nil || got != "/home/dev/code/other" {
		t.Fatalf("covering grant = %q, %v", got, err)
	}

	src := &agentbox.Config{Name: "coder", Space: "default", Mounts: []agentbox.Mount{{Type: agentbox.MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"}, {Source: "/h", Target: "/h"}}}
	if kept := stripManagedStateMounts(src); !slices.Equal(kept, src.Mounts) {
		t.Fatalf("copy kept %+v", kept)
	}
	imported := &spaceconfig.Config{Mounts: []spaceconfig.Mount{{Source: "/h", Writable: true}}}
	if err := validateImportedGrants(src, imported); err != nil {
		t.Fatalf("import grant check looked up the tmpfs: %v", err)
	}
	src.Mounts[1].Source = "/ungranted"
	if err := validateImportedGrants(src, imported); err == nil {
		t.Fatal("an ungranted bind beside the tmpfs passed")
	}
	if hosts := agentboxHostMounts(src); len(hosts) != 1 || hosts[0].Path != "/ungranted" {
		t.Fatalf("host mounts = %+v", hosts)
	}
	if changed, err := canonicalizeUserMountSources(&agentbox.Config{Mounts: []agentbox.Mount{{Type: agentbox.MountTypeTmpfs, Target: "/tmp/x", Size: "1g"}}}); err != nil || changed {
		t.Fatalf("canonicalized a tmpfs: %v %v", changed, err)
	}
	if got, _ := completeGrantedMountSources(newAgentboxSetCmd(), nil, "tmpfs:/tmp"); got != nil {
		t.Fatalf("completed past the colon: %v", got)
	}
}

func TestTmpfsViews(t *testing.T) {
	d := &container.Details{Name: "coder", Image: "img", Status: "Up", Running: true, Labels: map[string]string{agentbox.LabelSpace: "dev"}, Mounts: []container.DetailMount{
		{Source: "/host/project", Destination: "/workdir"},
		{Destination: "/tmp/yolo-ci", Tmpfs: true, TmpfsSize: 8589934592},
		{Source: "/host/ref", Destination: "/ref", ReadOnly: true},
		{Destination: "/unknown", Tmpfs: true},
	}}
	var buf bytes.Buffer
	if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Mounts:\n  SOURCE         DESTINATION  MODE\n  /host/project  /workdir     rw\n  /host/ref      /ref         ro\n  tmpfs (8 GiB) → /tmp/yolo-ci\n  tmpfs (size unavailable) → /unknown\n",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("show lacks %q:\n%s", want, buf.String())
		}
	}
	buf.Reset()
	if err := writeAgentboxShowJSON(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, nil); err != nil {
		t.Fatal(err)
	}
	var shown struct {
		Mounts []json.RawMessage `json:"mounts"`
	}
	if err := json.Unmarshal(buf.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range shown.Mounts {
		var compact bytes.Buffer
		if err := json.Compact(&compact, m); err != nil {
			t.Fatal(err)
		}
		got = append(got, compact.String())
	}
	want := []string{
		`{"source":"/host/project","destination":"/workdir","read_only":false}`,
		`{"type":"tmpfs","destination":"/tmp/yolo-ci","read_only":false,"size_bytes":8589934592}`,
		`{"source":"/host/ref","destination":"/ref","read_only":true}`,
		`{"type":"tmpfs","destination":"/unknown","read_only":false}`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("show JSON mounts = %s", got)
	}

	if line := tmpfsMountLine(1610612736, "/scratch"); line != "tmpfs (1536 MiB) → /scratch" {
		t.Fatalf("line = %q", line)
	}
}

// Inspect keeps the declared and the runtime tmpfs apart and renders both as
// show does; JSON adds type and size_bytes and never a host source.
func TestInspectTmpfsDeclarationAndRuntime(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Space: "default", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir(), Mounts: []agentbox.Mount{
		{Source: "/h/ref", Target: "/ref", ReadOnly: true},
		{Type: agentbox.MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8192MiB"},
	}}
	m := buildInspectManifest(cfg)
	var buf bytes.Buffer
	writeInspectManifest(&buf, m)
	for _, want := range []string{"  Extra mount:  /h/ref -> /ref (ro)\n", "  Extra mount:  tmpfs (8 GiB) → /tmp/yolo-ci\n"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("declaration lacks %q:\n%s", want, buf.String())
		}
	}
	raw, err := json.Marshal(m.ExtraMounts)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"source":"/h/ref","destination":"/ref","read_only":true},{"type":"tmpfs","destination":"/tmp/yolo-ci","read_only":false,"size_bytes":8589934592}]`; string(raw) != want {
		t.Fatalf("declaration JSON = %s", raw)
	}
	rt := &inspectRuntime{Mounts: []inspectMount{
		{Source: "/h/project", Destination: "/workdir"},
		{Type: agentbox.MountTypeTmpfs, Destination: "/tmp/yolo-ci", SizeBytes: 4294967296},
	}}
	buf.Reset()
	writeInspectRuntime(&buf, rt)
	if want := "  Mounts:\n    SOURCE      DESTINATION  MODE\n    /h/project  /workdir     rw\n    tmpfs (4 GiB) → /tmp/yolo-ci\n"; !strings.Contains(buf.String(), want) {
		t.Fatalf("runtime lacks %q:\n%s", want, buf.String())
	}
}

// box edit takes the same declaration rules: a refused tmpfs leaves the saved
// manifest alone and applies nothing.
func TestBoxEditTmpfsRefusals(t *testing.T) {
	for block, want := range map[string]string{
		"mounts:\n  - {type: tmpfs, target: /tmp/yolo-ci, size: 8g, read_only: false}\n": "mounts[0].read_only does not apply to tmpfs",
		"mounts:\n  - {type: tmpfs, target: /tmp/yolo-ci, size: \"0\"}\n":                `mounts[0].size size "0" is not a positive size`,
		"mounts:\n  - {type: tmpfs, target: /workdir, size: 8g}\n":                       "mount target /workdir conflicts with /workdir; choose another target",
	} {
		name := want
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			path := seedMountBox(t)
			before := readManifest(t, path)
			calls := stubSetReconcile(t)
			script := filepath.Join(t.TempDir(), "editor.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >> \"$1\" <<'EOF'\n"+block+"EOF\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("EDITOR", script)
			if err := runEdit(t.Context(), io.Discard, "default", "coder"); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("edit = %v, want %q", err, want)
			}
			if after := readManifest(t, path); after != before || len(*calls) != 0 {
				t.Fatal("refused edit saved or applied")
			}
		})
	}
}
