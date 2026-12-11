package agentbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/pelletier/go-toml/v2"
)

func TestCodexProjectionPreservesExistingSystemRequirementsMount(t *testing.T) {
	for _, target := range []string{"/etc", "/etc/codex", agentnpm.CodexRequirementsPath} {
		cfg := &Config{Name: "coder", Space: "work", Agent: "codex", Mounts: []Mount{{Source: "/workdir/codex", Target: target}}}
		selected, err := CodexProjectionMountSelected(cfg)
		if err != nil || selected {
			t.Fatalf("overlap at %s enabled the implicit Codex mount: %v, %v", target, selected, err)
		}
	}
}

func TestCodexProjectionUsesTheBoxAndItsSelectedImage(t *testing.T) {
	const isolated = "YOLOCTL_TEST_CODEX_PROJECTION_NATIVE"
	if os.Getenv(isolated) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCodexProjectionUsesTheBoxAndItsSelectedImage$")
		cmd.Env = append(os.Environ(), isolated+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture failed: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	config := filepath.Join(disk, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: NewIdentity(), DiskUUID: "fixture",
		DiskMount: disk, ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"),
		UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	registry := modelcatalog.Registry{Root: t.TempDir()}
	registryOpens := 0
	codexRegistryRoot = func() (string, error) {
		registryOpens++
		return registry.Root, nil
	}
	first := "sha256:" + strings.Repeat("a", 64)
	second := "sha256:" + strings.Repeat("b", 64)
	base := "allowed_approval_policies = [\"never\"]\n"
	newTable := func(version string, models string) *modelcatalog.Catalog {
		t.Helper()
		table, err := modelcatalog.NormalizeCodex([]byte(models), version, "linux/amd64")
		if err != nil {
			t.Fatal(err)
		}
		return table
	}
	old := newTable("0.175.0", `{"models":[{"slug":"gpt-6.2-sol","visibility":"list"},{"slug":"gpt-6.1-terra","visibility":"list"}]}`)
	replacement := newTable("0.176.0", `{"models":[{"slug":"gpt-6.3-sol","visibility":"list"}]}`)
	for image, table := range map[string]*modelcatalog.Catalog{first: old, second: replacement} {
		if err := registry.Save(image, table.Platform, modelcatalog.ImageModels{
			CodexVersion: table.Version, Codex: table, CodexSystemRequirements: &base,
		}); err != nil {
			t.Fatal(err)
		}
	}
	selections := registry.RestoreSelections(t.Context())
	coder := &Config{
		Name: "coder", Space: "work", Agent: "codex", Account: "shared", Model: "sol", Effort: "high", ID: NewIdentity(),
		Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir("coder"),
	}
	if err := coder.Save(); err != nil {
		t.Fatal(err)
	}
	reviewer := &Config{Name: "reviewer", Space: "work", Agent: "codex", Account: "shared", Model: "terra", ID: NewIdentity()}
	allocate := func(c *Config, image string) *container.RunOptions {
		t.Helper()
		a := LiveApplier{VerifyStorage: func(context.Context) error { return nil }}
		opts := &container.RunOptions{Image: image, Env: []string{agentnpm.CodexRequirementsEnv + "=1"}}
		if err := a.addDataMountRunOptions(t.Context(), c, opts); err != nil {
			t.Fatal(err)
		}
		models, found := selections.Lookup(image, "linux/amd64")
		if !found {
			t.Fatal("fixture lost prepared inputs")
		}
		registryOpens = 0
		if err := prepareCodexProjection(c, opts, models); err != nil {
			t.Fatal(err)
		}
		if registryOpens != 0 {
			t.Fatalf("allocation reopened the image registry %d times", registryOpens)
		}
		return opts
	}
	create := func(c *Config, image string, enabled bool) {
		t.Helper()
		opts := allocate(c, image)
		want := agentnpm.CodexRequirementsEnv + "=0"
		if enabled {
			want = agentnpm.CodexRequirementsEnv + "=1"
		}
		if !slices.Equal(opts.Env, []string{want}) {
			t.Fatalf("allocation set %v, want %s", opts.Env, want)
		}
	}
	assertModel := func(c *Config, want string) {
		t.Helper()
		rel, err := layout.BoxDataLeafRelative(c.Name, agentnpm.CodexDataFolder)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(disk, rel, agentnpm.CodexRequirementsFile))
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if string(raw) != base {
				t.Fatalf("box %s did not restore original requirements: %s", c.Name, raw)
			}
			return
		}
		var projection struct {
			Models struct {
				NewThread struct {
					Model string `toml:"model"`
				} `toml:"new_thread"`
			} `toml:"models"`
		}
		if err := toml.Unmarshal(raw, &projection); err != nil || projection.Models.NewThread.Model != want {
			t.Fatalf("box %s did not project %s: %s (%v)", c.Name, want, raw, err)
		}
	}
	create(coder, first, true)
	create(reviewer, first, true)
	assertModel(coder, "gpt-6.2-sol")
	assertModel(reviewer, "gpt-6.1-terra")

	coder.Model = "gpt-6.2-sol"
	if err := coder.refreshSavedCodexProjection(); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "gpt-6.2-sol")
	coder.AgentExtraArgs = []string{"--config", "model_reasoning_effort=low"}
	if err := coder.refreshSavedCodexProjection(); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "")
	coder.Model, coder.AgentExtraArgs = "sol", nil
	if err := coder.refreshSavedCodexProjection(); err != nil {
		t.Fatal(err)
	}
	state, err := ReadCodexProjection(coder)
	if err != nil || state == nil {
		t.Fatalf("projection before update: %+v, %v", state, err)
	}
	if err := coder.PublishCodexUpdate(*state, "runtime", nil); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "")
	updated := newTable("0.177.0", `{"models":[{"slug":"gpt-6.4-sol","visibility":"list"}]}`)
	if err := coder.PublishCodexUpdate(*state, "runtime", updated); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "gpt-6.4-sol")
	create(coder, second, true)
	assertModel(coder, "gpt-6.3-sol")
	assertModel(reviewer, "gpt-6.1-terra")

	for _, retire := range []string{"save", "replace"} {
		t.Run(retire, func(t *testing.T) {
			coder.DataMounts = nil
			create(coder, second, true)
			_, rel, receipt, err := codexProjectionPaths(coder)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(disk, rel)
			if err := os.Chmod(path, 0o600); err != nil {
				t.Fatal(err)
			}
			const owned = "# owner's unreadable-as-Codex fixture bytes\n"
			if err := os.WriteFile(path, []byte(owned), 0o600); err != nil {
				t.Fatal(err)
			}
			coder.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadWrite}
			if retire == "replace" {
				create(coder, second, false)
			}
			coder.Model = "gpt-6.3-sol"
			if err := coder.Save(); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || string(raw) != owned {
				t.Fatalf("save overwrote explicitly mounted requirements: %q, %v", raw, err)
			}
			if _, err := os.Stat(filepath.Join(disk, receipt)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("retired projection receipt is still present: %v", err)
			}
			coder.Model = "sol"
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		})
	}
	t.Run("removed explicit folder declaration preserves its file", func(t *testing.T) {
		coder.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadWrite}
		coder.Model, coder.Effort = "", ""
		if err := coder.Save(); err != nil {
			t.Fatal(err)
		}
		create(coder, second, false)
		_, rel, receipt, err := codexProjectionPaths(coder)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(disk, rel)
		const owned = "# retained owner file after the explicit mount is removed\n"
		if err := os.WriteFile(path, []byte(owned), 0o600); err != nil {
			t.Fatal(err)
		}
		coder.DataMounts = nil
		if err := coder.Save(); err != nil {
			t.Fatal(err)
		}
		opts := allocate(coder, second)
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != owned {
			t.Fatalf("replacement overwrote the owner's retained requirements: %q, %v", raw, err)
		}
		if slices.Contains(opts.Env, agentnpm.CodexRequirementsEnv+"=1") {
			t.Fatal("replacement activated the link to a user-owned file")
		}
		if _, err := os.Stat(filepath.Join(disk, receipt)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retained owner's file has a projection receipt: %v", err)
		}
		if err := os.Rename(path, path+".saved"); err != nil {
			t.Fatal(err)
		}
		create(coder, second, true)
		assertModel(coder, "")
		saved, err := os.ReadFile(path + ".saved")
		if err != nil || string(saved) != owned {
			t.Fatalf("saved requirements changed during repair: %q, %v", saved, err)
		}
	})

	t.Run("explicit read-only ownership keeps the bind but disables projection", func(t *testing.T) {
		implicit := allocate(coder, second)
		coder.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}
		if err := coder.Save(); err != nil {
			t.Fatal(err)
		}
		explicit := allocate(coder, second)
		if !slices.Equal(implicit.Mounts, explicit.Mounts) ||
			!slices.Contains(implicit.Env, agentnpm.CodexRequirementsEnv+"=1") ||
			!slices.Contains(explicit.Env, agentnpm.CodexRequirementsEnv+"=0") {
			t.Fatalf("recreate did not apply the new owner with the same bind: implicit %+v; explicit %+v", implicit, explicit)
		}
		_, _, statePath, err := codexProjectionPaths(coder)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(disk, codexRequirementsOwnerPath(statePath))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("explicit read-only mount retained the former file ownership: %v", err)
		}
	})

	t.Run("first allocation regenerates a projection in a restored leaf", func(t *testing.T) {
		imported := &Config{
			Name: "imported", Space: "work", Agent: "codex", Account: "shared",
			Model: "sol", Effort: "high", ID: NewIdentity(),
		}
		storage, rel, _, err := codexProjectionPaths(imported)
		if err != nil {
			t.Fatal(err)
		}
		// The archive preserves the folder and other files, but omits the
		// verified generated requirements file and both controller receipts.
		if err := storage.Ensure(imported.Name, []string{agentnpm.CodexDataFolder}); err != nil {
			t.Fatal(err)
		}
		notes := filepath.Join(disk, filepath.Dir(rel), "notes")
		if err := os.WriteFile(notes, []byte("imported notes"), 0o600); err != nil {
			t.Fatal(err)
		}
		create(imported, second, true)
		assertModel(imported, "gpt-6.3-sol")
		state, err := ReadCodexProjection(imported)
		if err != nil || state == nil || state.Effort != "high" {
			t.Fatalf("first allocation lost the imported effort: %+v, %v", state, err)
		}
		if raw, err := os.ReadFile(notes); err != nil || string(raw) != "imported notes" {
			t.Fatalf("first allocation changed other data in the restored leaf: %q, %v", raw, err)
		}
	})

	t.Run("missing projection receipt can be rebuilt with unchanged generated bytes", func(t *testing.T) {
		_, _, receipt, err := codexProjectionPaths(reviewer)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(disk, receipt)); err != nil {
			t.Fatal(err)
		}
		reviewer.Model = "sol"
		create(reviewer, second, true)
		assertModel(reviewer, "gpt-6.3-sol")
	})
}
