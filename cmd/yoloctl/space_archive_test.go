package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"gopkg.in/yaml.v3"
)

func TestArchivePublicationPrivateExclusiveAndFailureAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup.tar.gz")
	write := func(w io.Writer) error { _, err := io.WriteString(w, "private backup"); return err }
	if err := writeExclusiveArchive(path, write); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("private backup: %v %v", st, err)
	}
	if err := writeExclusiveArchive(path, write); err == nil {
		t.Fatal("replaced backup")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := writeExclusiveArchive(link, write); err == nil {
		t.Fatal("replaced symlink")
	}
	failed := filepath.Join(dir, "failed")
	streamErr := errors.New("stream interrupted")
	var count int64
	err = writeExclusiveArchive(failed, func(w io.Writer) error {
		dst := spacearchive.CountWrites(interruptedArchiveWrite{w, streamErr}, func(n int64) { count += n })
		return write(dst)
	})
	if !errors.Is(err, streamErr) || count != 3 {
		t.Fatalf("partial stream write: count %d, error %v", count, err)
	}
	if _, err := os.Lstat(failed); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published partial backup", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("left temporary backup", entries, err)
	}
}

type interruptedArchiveWrite struct {
	io.Writer
	err error
}

func (w interruptedArchiveWrite) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p[:min(len(p), 3)])
	if err != nil {
		return n, err
	}
	return n, w.err
}

func TestSpaceExportProgressPlainOutput(t *testing.T) {
	var stderr bytes.Buffer
	logger := prettylog.New(&stderr, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: prettylog.Normal})
	t.Cleanup(logging.SetLogger(logger))
	step := logger.StartStep("Exporting space dev")
	progress := spaceExportProgress{}
	progress.report("Receiving space data", 321, 0)
	progress.archive(spacearchive.Checking, 512, 2048)
	progress.archive(spacearchive.Writing, 1024, 2048)
	progress.archive(spacearchive.Writing, 2048, 2048)
	progress.show("Publishing archive")
	step.Done()
	got := stderr.String()
	for _, line := range []string{
		"Receiving space data · 321B",
		"Checking space data · 512B / 2.0KiB (25%)",
		"Writing archive · 1.0KiB / 2.0KiB (50%)",
		"Writing archive · 2.0KiB / 2.0KiB (100%)",
		"Publishing archive",
		"Exporting space dev: done",
	} {
		_, after, found := strings.Cut(got, line)
		if !found {
			t.Fatalf("missing %q in order:\n%s", line, stderr.String())
		}
		got = after
	}
}

func TestImportRemapsGrantsAndCreatesIndependentIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// Space creation persists canonical grants; reproduce that contract even
	// when the host's temporary directory is a symlink (e.g. /var on macOS).
	old, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	next, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Import also accepts a symlink spelling of the destination workdir.
	nextAlias := filepath.Join(t.TempDir(), "destination")
	if err := os.Symlink(next, nextAlias); err != nil {
		t.Fatal(err)
	}
	legacy, err := spaceconfig.New("original", old, "trial")
	if err != nil {
		t.Fatal(err)
	}
	legacy.AccountDiskUUID = "source-uuid"
	source, settings, err := spaceconfig.Split(legacy, 1000, 1000, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	source.VM.Backend = "firecracker"
	source.VM.Image = filepath.Join(t.TempDir(), "source-image")
	source.VM.CPUs = 7
	source.VM.NestedVirtualization = "off"
	cpuProbes := stubHostCPU(t, resources.HostCPU{Logical: 64}, nil)
	opts := shellOpts("shell", "none")
	opts.Space = "original"
	opts.OpenShellHelper = "rust"
	opts.Features = []string{"yolo.chat.skill"}
	opts.SessionCommand = []string{"aircd", "serve", "--config", "/workdir/chat with spaces,commas/server.toml"}
	opts.workdir, _, err = agentbox.NewHostWorkdir(old)
	if err != nil {
		t.Fatal(err)
	}
	box, _, err := buildAgentboxConfig(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	box.SchemaVersion = agentbox.SchemaVersion
	box.Account = "none"
	if err := os.Mkdir(filepath.Join(old, "ref"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(next, "ref"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A bind moves with the grants; a tmpfs has no host path to move.
	tmpfs := agentbox.Mount{Type: agentbox.MountTypeTmpfs, Target: "/tmp/yolo-ci", Size: "8g"}
	box.Mounts = []agentbox.Mount{{Source: filepath.Join(old, "ref"), Target: "/ref", ReadOnly: true}, tmpfs}
	boxRaw, _ := yaml.Marshal(box)
	accountRaw, _ := yaml.Marshal(account.New("original", "trial"))
	seed := &controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{"trial": accountRaw}, Boxes: map[string][]byte{"shell": boxRaw}}
	// A declaration written by 12fbbfb1a, with its binds under the grant.
	fixture, err := os.ReadFile("../../internal/agentbox/testdata/mounts-12fbbfb1a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"data", "project"} {
		for _, root := range []string{old, next} {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	fixture = bytes.ReplaceAll(bytes.Replace(fixture, []byte("name: coder"), []byte("name: previous"), 1), []byte("/home/me"), []byte(old))
	previousCfg, err := agentbox.ParseUpgradeManifest(bytes.Replace(fixture, []byte("space: default"), []byte("space: original"), 1))
	if err != nil {
		t.Fatal(err)
	}
	seed.Boxes["previous"], err = yaml.Marshal(previousCfg)
	if err != nil {
		t.Fatal(err)
	}
	pi := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "pi", Space: "original", ID: agentbox.NewIdentity(), Agent: "pi", Account: "trial", Image: "ubuntu:24.04", Model: "opus", Workdir: agentbox.NewEphemeralWorkdir()}
	seed.Boxes["pi"], err = yaml.Marshal(pi)
	if err != nil {
		t.Fatal(err)
	}
	open := *pi
	open.Name, open.ID, open.Agent, open.Model = "open", agentbox.NewIdentity(), "opencode", "p/m#fast"
	seed.Boxes["open"], err = yaml.Marshal(&open)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"omitted", "keep-go"} {
		variant := *box
		variant.Name, variant.ID = name, agentbox.NewIdentity()
		variant.OpenShellHelper = nil
		if name == "keep-go" {
			variant.OpenShellHelper = new(agentbox.HelperFamily("go"))
		}
		raw, err := yaml.Marshal(&variant)
		if err != nil {
			t.Fatal(err)
		}
		seed.Boxes[name] = raw
	}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	if err := cmd.Flags().Set("backend", "lima"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("workdir", nextAlias); err != nil {
		t.Fatal(err)
	}
	notices := map[string]string{}
	boot, err := prepareImportedSpaceWith(cmd, "duplicate", spacearchive.Manifest{Bootstrap: *source}, seed, importPreparation{notices: notices})
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 2 || !strings.Contains(notices["pi"], "box set pi --space duplicate --model=PROVIDER/MODEL") ||
		notices["open"] != "Box open needs an OpenCode model in the form provider/model without a # sign. Run yoloctl box set open --space duplicate --model=PROVIDER/MODEL with the provider and model you want." {
		t.Fatalf("import notices: %v", notices)
	}
	if got, err := agentbox.ParseManifest(seed.Boxes["open"]); err != nil || got.Model != "p/m#fast" {
		t.Fatalf("import changed the OpenCode model: %v %v", got, err)
	}
	if got, err := agentbox.ParseManifest(seed.Boxes["pi"]); err != nil || got.Model != "opus" {
		t.Fatalf("import changed model: %v %v", got, err)
	}
	if boot.VM.NestedVirtualization != "off" {
		t.Fatal("nested preference was not retained")
	}
	if boot.DiskID == source.DiskID || boot.DiskUUID != "" || !boot.Initializing || boot.Generation == source.Generation {
		t.Fatal("source disk or generation reused", boot)
	}
	wantHome := ""
	if runtime.GOOS == "darwin" {
		wantHome, err = layout.NewLimaHome()
		if err != nil {
			t.Fatal(err)
		}
	}
	if boot.VM.LimaHome != wantHome {
		t.Fatalf("import retained source Lima placement: %s", boot.VM.LimaHome)
	}
	if boot.VM.CPUs != 7 || *cpuProbes != 0 {
		t.Fatalf("import must keep archived CPUs without measuring: %d, %d probes", boot.VM.CPUs, *cpuProbes)
	}
	if boot.Name != "duplicate" || boot.VM.Backend != "lima" || boot.Mounts[0].Source != next || seed.Settings.DefaultWorkdir != next {
		t.Fatal("mapping missing", boot, seed.Settings)
	}
	restored, err := agentbox.ParseManifest(seed.Boxes["shell"])
	if err != nil || restored.Workdir.Canonical != next || restored.OpenShellHelper == nil || *restored.OpenShellHelper != "rust" {
		t.Fatal("box mapping", restored, err)
	}
	if !slices.Equal(restored.Mounts, []agentbox.Mount{{Source: filepath.Join(next, "ref"), Target: "/ref", ReadOnly: true}, tmpfs}) {
		t.Fatalf("imported mounts = %+v", restored.Mounts)
	}
	previous := string(seed.Boxes["previous"])
	if !strings.Contains(previous, "mounts:\n    - source: "+next+"/data\n      target: /data\n    - source: "+next+"/ref\n      target: /ref\n      read_only: true\n") ||
		strings.Contains(previous, "type:") || strings.Contains(previous, "size:") {
		t.Fatalf("previous-version binds were not remapped in their own format:\n%s", previous)
	}
	for _, name := range []string{"omitted", "keep-go"} {
		got, err := agentbox.ParseManifest(seed.Boxes[name])
		if err != nil {
			t.Fatal(err)
		}
		if name == "omitted" && got.OpenShellHelper != nil || name == "keep-go" && (got.OpenShellHelper == nil || *got.OpenShellHelper != "go") {
			t.Fatalf("import of %s changed its helper selector", name)
		}
	}
	if !slices.Equal(restored.Features, opts.Features) || !slices.Equal(restored.SessionCommand, opts.SessionCommand) {
		t.Fatalf("cross-backend import lost AIRC features or literal session argv: %+v", restored)
	}
	argv, _, err := resolveSessionArgv(t.Context(), restored)
	if err != nil || !slices.Equal(argv, opts.SessionCommand) {
		t.Fatalf("restored AIRC session would launch %q: %v", argv, err)
	}
	if _, err := seed.Documents(boot); err != nil {
		t.Fatal("invalid destination declarations", err)
	}
	composed, err := seed.Settings.Compose(boot)
	if err != nil {
		t.Fatal(err)
	}
	restored.Workdir, _, err = agentbox.NewHostWorkdir(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateImportedGrants(restored, composed); err == nil {
		t.Fatal("accepted bind outside remapped grants")
	}
}

func TestImportChecksFoldersBeforeImage(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	for _, flag := range [][2]string{{"backend", "lima"}, {"vm-image", project}} {
		if err := cmd.Flags().Set(flag[0], flag[1]); err != nil {
			t.Fatal(err)
		}
	}
	// Without host definitions, a bad image used to hide a missing grant.
	seed := &controller.StoreBundle{Schema: 1, Settings: spaceconfig.Settings{SchemaVersion: 1, DefaultAccount: "trial", DefaultWorkdir: project}}
	var m spacearchive.Manifest
	missing := filepath.Join(project, "missing")
	m.Bootstrap.Mounts = []spaceconfig.Mount{{Source: missing, Writable: true}}
	if _, err := prepareImportedSpace(cmd, "copy", m, seed); err == nil || !strings.Contains(err.Error(), "host grant "+missing+" is missing") {
		t.Fatalf("missing folder: %v", err)
	}
	m.Bootstrap.Mounts[0].Source = project
	catalogErr := errors.New("catalog rejected")
	options := importPreparation{checkCatalog: func(*spaceconfig.Config) error { return catalogErr }}
	if _, err := prepareImportedSpaceWith(cmd, "copy", m, seed, options); !errors.Is(err, catalogErr) {
		t.Fatalf("catalog: %v", err)
	}
	if _, err := prepareImportedSpace(cmd, "copy", m, seed); err == nil || !strings.Contains(err.Error(), "does not accept an image bundle") {
		t.Fatalf("valid folder: %v", err)
	}
}

func TestImportSharedFileMemory(t *testing.T) {
	for _, backend := range []string{"libkrun", "lima", "firecracker"} {
		for _, choice := range []string{"", "allow", "refuse"} {
			t.Run(backend+"/"+choice, func(t *testing.T) {
				wire, _ := captureCLIRecords(t)
				got := importedVMSettings(spaceconfig.VMSettings{Backend: "libkrun", SharedFileMemory: choice}, backend)
				records := readCLIRecords(t, wire)
				if backend == "libkrun" || choice == "" {
					if got.SharedFileMemory != choice || len(records) != 0 {
						t.Fatalf("changed choice or unexpected notice: %+v %v", got, records)
					}
				} else if got.SharedFileMemory != "" || len(records) != 1 || !strings.Contains(records[0].Message, choice+`" will not apply`) {
					t.Fatalf("expected warning and cleared choice: %+v %v", got, records)
				}
			})
		}
	}
}

func TestImportSelectsDestinationLimaHome(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := spaceconfig.New("source", project, "personal")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "source-uuid"
	source, settings, err := spaceconfig.Split(c, 1000, 20, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	source.VM.Backend = "lima"
	source.VM.LimaHome = "/other-host/old-lima-home"
	if err := source.Validate(); err != nil {
		t.Fatal(err)
	}
	accountRaw, err := yaml.Marshal(account.New("source", "personal"))
	if err != nil {
		t.Fatal(err)
	}
	seed := &controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{"personal": accountRaw}, Boxes: map[string][]byte{}}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	if err := cmd.Flags().Set("backend", "lima"); err != nil {
		t.Fatal(err)
	}
	boot, err := prepareImportedSpace(cmd, "restored", spacearchive.Manifest{Bootstrap: *source}, seed)
	if err != nil {
		t.Fatal(err)
	}
	want := ""
	if runtime.GOOS == "darwin" {
		want, err = layout.NewLimaHome()
		if err != nil {
			t.Fatal(err)
		}
	}
	if boot.VM.LimaHome != want || boot.VM.LimaHome == source.VM.LimaHome {
		t.Fatalf("source placement reused: %q", boot.VM.LimaHome)
	}
}

// The destination keeps the name of a destroyed account and does not create
// it. Starting the box refuses it: TestRequireAccountForLifecycle.
func TestImportKeepsABoxWhoseAccountWasDestroyed(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := spaceconfig.New("source", project, "personal")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "source-uuid"
	source, settings, err := spaceconfig.Split(c, 1000, 1000, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	box, err := yaml.Marshal(agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "coder", Space: "source", Agent: "claude", Account: "personal", Image: "img:1",
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: project, Canonical: project}})
	if err != nil {
		t.Fatal(err)
	}
	seed := &controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{}, Boxes: map[string][]byte{"coder": box}}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	if err := cmd.Flags().Set("backend", "lima"); err != nil {
		t.Fatal(err)
	}
	boot, err := prepareImportedSpace(cmd, "copy", spacearchive.Manifest{Bootstrap: *source}, seed)
	if err != nil {
		t.Fatal(err)
	}
	got, err := agentbox.ParseManifest(seed.Boxes["coder"])
	if err != nil {
		t.Fatal(err)
	}
	if boot.Name != "copy" || got.Account != "personal" || seed.Settings.DefaultAccount != "personal" || len(seed.Accounts) != 0 {
		t.Fatalf("box account %q, default %q, accounts %d", got.Account, seed.Settings.DefaultAccount, len(seed.Accounts))
	}
}
