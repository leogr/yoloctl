package agentbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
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
	var observedTeamError error
	observeCodexTeamText = func(*Config, *container.Details) error { return observedTeamError }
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
		Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir(),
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
		if err := prepareCodexProjection(c, opts, models, nil); err != nil {
			t.Fatal(err)
		}
		if registryOpens != 0 {
			t.Fatalf("allocation reopened the image registry %d times", registryOpens)
		}
		return opts
	}
	create := func(c *Config, image string, enabled bool) *container.RunOptions {
		t.Helper()
		opts := allocate(c, image)
		want := agentnpm.CodexRequirementsEnv + "=0"
		if enabled {
			want = agentnpm.CodexRequirementsEnv + "=1"
		}
		if !slices.Equal(opts.Env, []string{want}) {
			t.Fatalf("allocation set %v, want %s", opts.Env, want)
		}
		if enabled {
			state, err := ReadCodexProjection(c)
			if err != nil || state == nil || state.Model != "" || state.Effort != "" || state.RequestedModel != "" || state.RequestedEffort != "" {
				t.Fatalf("allocation resolved managed settings before launch: %+v %v", state, err)
			}
			if err := RefreshCodexTeam(c, codexProjectionDetails(c, opts, "created"), nil); err != nil {
				t.Fatal(err)
			}
		}
		return opts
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
	t.Run("copied profile keeps personal arguments separate from managed publication", func(t *testing.T) {
		p, err := agentprofile.Lookup("codex")
		if err != nil {
			t.Fatal(err)
		}
		p.Name = "copy-codex"
		defaults := slices.Clone(p.DefaultArgs)
		native := []string{"--model", "native-id"}
		cfg := &Config{Name: "copied", Space: "work", Agent: p.Name, Account: "shared", Effort: "high", ID: NewIdentity(), Image: coder.Image, Workdir: NewEphemeralWorkdir()}
		const prompt = "Installed prompt."
		read := readInstalledCodexTeamText
		readInstalledCodexTeamText = func(*Config) (string, error) { return prompt, nil }
		t.Cleanup(func() { readInstalledCodexTeamText = read })
		var run *container.Details
		for i, tc := range []struct {
			model        string
			profile, box []string
		}{
			{"", native, nil},
			{"sol", native, nil},
			{"sol", nil, native},
			{"", nil, native},
			{"sol", []string{"--config"}, []string{"model_reasoning_effort=low"}},
			{"sol", []string{"--"}, native},
		} {
			p.DefaultArgs = slices.Concat(defaults, tc.profile)
			if err := p.Save(); err != nil {
				t.Fatal(err)
			}
			cfg.Model, cfg.AgentExtraArgs = tc.model, tc.box
			_, file, receipt, err := codexProjectionPaths(cfg)
			if err != nil {
				t.Fatal(err)
			}
			var before []codexFileSnapshot
			if run != nil {
				before = snapshotCodexFiles(t, filepath.Join(disk, file), filepath.Join(disk, receipt), filepath.Join(disk, codexRequirementsOwnerPath(receipt)))
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			assertCodexFilesUnchanged(t, before)
			if run == nil {
				run = codexProjectionDetails(cfg, create(cfg, first, true), "copied-run")
			} else if err := RefreshCodexTeam(cfg, run, nil); err != nil {
				t.Fatal(err)
			}
			wantModel, wantEffort, reason := "", "high", ""
			if tc.model != "" {
				wantModel = "gpt-6.2-sol"
			}
			state, err := ReadCodexProjection(cfg)
			if err != nil || state == nil || state.Model != wantModel || state.Effort != wantEffort || state.Reason != reason || state.NativeOption != "" || state.RequestedModel != tc.model || state.RequestedEffort != cfg.Effort || !state.TeamText || state.Image != first || state.Version != old.Version {
				t.Fatalf("case %d: receipt %+v (%v)", i, state, err)
			}
			raw, err := os.ReadFile(filepath.Join(disk, file))
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Policies []string `toml:"allowed_approval_policies"`
				Prompt   string   `toml:"additional_developer_instructions"`
				Models   struct {
					Thread struct {
						Model  string `toml:"model"`
						Effort string `toml:"model_reasoning_effort"`
					} `toml:"new_thread"`
				} `toml:"models"`
			}
			if err := toml.Unmarshal(raw, &doc); err != nil || !slices.Equal(doc.Policies, []string{"never"}) || doc.Prompt != prompt || doc.Models.Thread.Model != wantModel || doc.Models.Thread.Effort != wantEffort {
				t.Fatalf("case %d: requirements %s (%v)", i, raw, err)
			}
		}
		cfg.Agent = "missing-copy"
		state := CodexProjection{RequestedModel: cfg.Model, RequestedEffort: cfg.Effort, Reason: "unverified"}
		if reason := cfg.CodexProjectionReason(state, registry); reason != "" {
			t.Fatalf("unverified advice %q", reason)
		}
		state.RuntimeUpdate = true
		if reason := cfg.CodexProjectionReason(state, registry); reason != codexUpdateRemedy(cfg) {
			t.Fatalf("lost catalog diagnostic %q", reason)
		}
		baseOnly := *cfg
		baseOnly.Agent = "copy-codex"
		baseOnly.Model, baseOnly.Effort = "", ""
		if err := RefreshCodexTeam(&baseOnly, run, nil); err != nil {
			t.Fatal(err)
		}
		if st, err := ReadCodexProjection(&baseOnly); err != nil || st.Model != "" || st.Effort != "" || !st.TeamText {
			t.Fatalf("resume retained a managed request: %+v %v", st, err)
		}
	})
	opts := create(coder, first, true)
	create(reviewer, first, true)
	assertModel(coder, "gpt-6.2-sol")
	assertModel(reviewer, "gpt-6.1-terra")
	details := codexProjectionDetails(coder, opts, "runtime")
	_, file, receipt, err := codexProjectionPaths(coder)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(disk, file), filepath.Join(disk, receipt), filepath.Join(disk, codexRequirementsOwnerPath(receipt))}
	// The save is deliberately blind to the publication and the installed
	// prompt. Launch alone applies the current request, including overrides.
	checkSaved := func(want string) {
		t.Helper()
		before := snapshotCodexFiles(t, paths...)
		if err := coder.Save(); err != nil {
			t.Fatal(err)
		}
		assertCodexFilesUnchanged(t, before)
		if err := RefreshCodexTeam(coder, details, nil); err != nil {
			t.Fatal(err)
		}
		assertModel(coder, want)
	}
	coder.Model = "terra"
	checkSaved("gpt-6.1-terra")
	coder.AgentExtraArgs = []string{"--config", "model_reasoning_effort=low"}
	checkSaved("gpt-6.1-terra")
	coder.Model, coder.AgentExtraArgs = "sol", nil
	checkSaved("gpt-6.2-sol")
	state, err := ReadCodexProjection(coder)
	if err != nil || state == nil {
		t.Fatalf("projection before update: %+v, %v", state, err)
	}
	published := snapshotCodexFiles(t, paths[0], paths[2])
	if err := coder.PublishCodexUpdate(*state, "runtime", nil, registry); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	assertModel(coder, "gpt-6.2-sol")
	invalid, err := ReadCodexProjection(coder)
	if err != nil || invalid.Version != state.Version || invalid.RuntimeTable != "" || !invalid.RuntimeUpdate || coder.CodexUpdateReason(*invalid, registry) == "" {
		t.Fatalf("invalidation lost the publication: %+v, %v", invalid, err)
	}

	// Failed or canceled installation leaves the catalog unavailable. A
	// proven unchanged installation restores the previous receipt only.
	if err := coder.RestoreCodexUpdate(*state); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	restored, err := ReadCodexProjection(coder)
	if err != nil || *restored != *state {
		t.Fatalf("restore %+v %v", restored, err)
	}
	coder.Model = "gpt-6.4-sol"
	if err := coder.Save(); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	if err := coder.PublishCodexUpdate(*state, "runtime", nil, registry); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	// Install B before launch, without changing either published file.
	updated := newTable("0.177.0", `{"models":[{"slug":"gpt-6.4-sol","visibility":"list"}]}`)
	if err := coder.PublishCodexUpdate(*state, "runtime", updated, registry); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	selected, err := ReadCodexProjection(coder)
	if err != nil || selected.RuntimeVersion != updated.Version || selected.Version != state.Version || coder.CodexUpdateReason(*selected, registry) != "" {
		t.Fatalf("selection changed publication: %+v, %v", selected, err)
	}
	// Losing the superseded image table cannot invalidate a verified
	// image base or a later container selection.
	oldTable, err := registry.SaveCodexTable(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(registry.Root, oldTable)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Load(first, old.Platform); err == nil {
		t.Fatal("strict capture verification accepted a missing table")
	}
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "gpt-6.4-sol")
	baseOnly := *coder
	baseOnly.Model, baseOnly.Effort = "", ""
	if err := RefreshCodexTeam(&baseOnly, details, nil); err != nil {
		t.Fatal(err)
	}
	if cleared, err := ReadCodexProjection(coder); err != nil || cleared == nil || cleared.Model != "" || cleared.Effort != "" {
		t.Fatalf("resume retained fresh inputs: %+v, %v", cleared, err)
	}
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveCodexTable(old); err != nil {
		t.Fatal(err)
	}
	migrated, err := ReadCodexProjection(coder)
	if err != nil || migrated.RuntimeVersion != updated.Version || migrated.Version != updated.Version {
		t.Fatalf("new publication %+v %v", migrated, err)
	}
	// The selected table itself can disappear. It supplies no lookup
	// evidence, and must never uncover A. An unsafe read still refuses.
	selectedPath := filepath.Join(registry.Root, migrated.RuntimeTable)
	if err := os.Remove(selectedPath); err != nil {
		t.Fatal(err)
	}
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, coder.Model)
	if err := os.Symlink("untrusted", selectedPath); err != nil {
		t.Fatal(err)
	}
	if err := RefreshCodexTeam(coder, details, nil); err == nil || !strings.Contains(err.Error(), codexUpdateRemedy(coder)) {
		t.Fatalf("unsafe update table: %v", err)
	}
	if err := os.Remove(selectedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveCodexTable(updated); err != nil {
		t.Fatal(err)
	}
	// Older selected-runtime receipts used the published version for
	// catalog identity. The next launch carries it into runtime_version.
	legacySelection := *migrated
	legacySelection.RuntimeVersion = ""
	if err := coder.RestoreCodexUpdate(legacySelection); err != nil {
		t.Fatal(err)
	}
	if coder.CodexUpdateReason(legacySelection, registry) != "" {
		t.Fatal("old selector lost its version proof")
	}
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	migrated, err = ReadCodexProjection(coder)
	if err != nil || migrated.RuntimeVersion != updated.Version {
		t.Fatalf("old selection was not retained: %+v %v", migrated, err)
	}
	// A failed capture (or a cancellation after invalidation) leaves the
	// preceding publication in place until the next launch.
	published = snapshotCodexFiles(t, paths[0], paths[2])
	if err := coder.PublishCodexUpdate(*migrated, "runtime", nil, registry); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, coder.Model)
	unavailable, err := ReadCodexProjection(coder)
	if err != nil || unavailable.Version != "" || unavailable.Model != coder.Model || unavailable.RequestedModel != coder.Model || coder.CodexUpdateReason(*unavailable, registry) == "" {
		t.Fatalf("unavailable projection %+v %v", unavailable, err)
	}
	published = snapshotCodexFiles(t, paths[0], paths[2])
	if err := coder.PublishCodexUpdate(*unavailable, "runtime", updated, registry); err != nil {
		t.Fatal(err)
	}
	assertCodexFilesUnchanged(t, published)
	recaptured, err := ReadCodexProjection(coder)
	if err != nil || recaptured.Version != "" || coder.CodexUpdateReason(*recaptured, registry) != "" {
		t.Fatalf("recapture changed publication or remained unavailable: %+v %v", recaptured, err)
	}
	if err := RefreshCodexTeam(coder, details, nil); err != nil {
		t.Fatal(err)
	}
	assertModel(coder, "gpt-6.4-sol")
	coder.Model = "sol"
	if err := coder.Save(); err != nil {
		t.Fatal(err)
	}
	create(coder, second, true)
	assertModel(coder, "gpt-6.3-sol")
	assertModel(reviewer, "gpt-6.1-terra")

	t.Run("model save still validates mounts and manifest writes", func(t *testing.T) {
		cfg := *coder
		cfg.Model = "terra"
		cfg.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}
		before := snapshotCodexFiles(t, paths...)
		if err := cfg.Save(); !errors.Is(err, errCodexRequirementsExplicitMount) {
			t.Fatalf("invalid mount save %v", err)
		}
		assertCodexFilesUnchanged(t, before)
		cfg.DataMounts = nil
		cfg.path = filepath.Join(t.TempDir(), "manifest.yaml")
		if err := os.Mkdir(cfg.path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Save(); err == nil {
			t.Fatal("save succeeded despite manifest I/O failure")
		}
		assertCodexFilesUnchanged(t, before)
		// A readable original declaration whose parent cannot be written
		// reaches the manifest publication and fails there.
		if os.Geteuid() != 0 {
			dir, err := os.MkdirTemp(config, "write-failure-")
			if err != nil {
				t.Fatal(err)
			}
			cfg.path = filepath.Join(dir, "box.yaml")
			raw, err := os.ReadFile(coder.Path())
			if err != nil {
				t.Fatal(err)
			}
			if err := manifestio.Write(cfg.path, raw, fileMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(dir, 0700); err != nil {
					t.Error(err)
				}
			})
			if err := cfg.Save(); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("manifest write failure %v", err)
			}
			current, err := os.ReadFile(cfg.path)
			if err != nil || !bytes.Equal(raw, current) {
				t.Fatalf("failed save changed the original declaration: %v", err)
			}
			assertCodexFilesUnchanged(t, before)
		}
	})
	t.Run("explicit and masked mounts never permit allocation", func(t *testing.T) {
		pinned, _ := selections.Lookup(first, "linux/amd64")
		cfg := *coder
		opts := &container.RunOptions{Image: first}
		cfg.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}
		if err := prepareCodexProjection(&cfg, opts, pinned, nil); !errors.Is(err, errCodexRequirementsExplicitMount) {
			t.Fatal(err)
		}
		labels := map[string]string{LabelPromptText: "solo:" + PromptTextVersion(ModeSolo)}
		if !codexRequirementsOwnershipChanged(&cfg, labels, []string{codexProjectionEnabled}) || codexRequirementsOwnershipChanged(&cfg, nil, opts.Env) {
			t.Fatal("missing explicit mount drift")
		}
		cfg.DataMounts = nil
		if !codexRequirementsOwnershipChanged(&cfg, labels, opts.Env) {
			t.Fatal("missing managed link drift")
		}
		opts.Mounts = []container.Mount{{Source: "/workdir/own-mask", Destination: "/etc/codex"}}
		if err := prepareCodexProjection(&cfg, opts, pinned, nil); !errors.Is(err, errCodexRequirementsMasked) {
			t.Fatal(err)
		}
	})

	t.Run("previous version requirements", func(t *testing.T) {
		pinned, _ := selections.Lookup(first, "linux/amd64")
		exercisePreviousRequirements(t, first, pinned)
		exercisePreviousLaunchRequirements(t, first)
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

	t.Run("one publication follows the installed prompt through create save and launch", func(t *testing.T) {
		cfg := &Config{
			Name: "team", Space: "work", Agent: "codex", Account: "shared", Model: "sol", Effort: "high", ID: NewIdentity(),
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir(),
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		dev := "yoloctl prompt v1 (solo, " + PromptTextVersion(ModeSolo) + ")\n\n## Your role: dev\nRead `team.md`.\n"
		manager := "yoloctl prompt v1 (solo, " + PromptTextVersion(ModeSolo) + ")\n\n## Your role: manager\nUse the manager’s role.\n"
		team := dev
		read := readInstalledCodexTeamText
		require := requireCodexTeamInstallation
		requireCodexTeamInstallation = func(*Config) error { return observedTeamError }
		readInstalledCodexTeamText = func(box *Config) (string, error) {
			if box.ID != cfg.ID {
				t.Fatal("writer read the wrong private publication")
			}
			return team, nil
		}
		t.Cleanup(func() {
			readInstalledCodexTeamText = read
			requireCodexTeamInstallation = require
		})

		opts := &container.RunOptions{Image: first}
		applier := LiveApplier{VerifyStorage: func(context.Context) error { return nil }}
		if err := applier.addDataMountRunOptions(t.Context(), cfg, opts); err != nil {
			t.Fatal(err)
		}
		if err := prepareCodexProjection(cfg, opts, nil, nil); !errors.Is(err, ErrCodexRequirementsUnsupported) {
			t.Fatalf("enabled team launch accepted an unsupported image: %v", err)
		}
		pinned, _ := selections.Lookup(first, "linux/amd64")
		dropped := *pinned
		dropped.CodexInputs = nil
		dropped.Platform = "linux/arm64"
		if err := prepareCodexProjection(cfg, opts, &dropped, nil); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
			t.Fatalf("missing exact image registration: %v", err)
		}
		dropped.Platform = pinned.Platform
		if err := prepareCodexProjection(cfg, opts, &dropped, nil); err != nil || !slices.Contains(opts.Env, codexProjectionEnabled) {
			t.Fatalf("dropped reply inputs did not use the exact registry selection: %+v, %v", opts.Env, err)
		}
		details := &container.Details{
			ID: "team-container", Name: cfg.Name, ImageID: first, Env: slices.Clone(opts.Env), MountsObserved: true,
			Labels: map[string]string{
				LabelPromptText: "solo:" + PromptTextVersion(ModeSolo), LabelSpace: cfg.Space, LabelAgentbox: cfg.Name, LabelAgent: cfg.Agent,
			},
		}
		for _, mount := range opts.Mounts {
			details.Mounts = append(details.Mounts, container.DetailMount{Source: mount.Source, Destination: mount.Destination, ReadOnly: mount.ReadOnly})
		}
		_, rel, receipt, err := codexProjectionPaths(cfg)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(disk, rel)
		readFile := func() []byte {
			t.Helper()
			got, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		assertTeam := func(want string) {
			t.Helper()
			raw := readFile()
			var data map[string]any
			if err := toml.Unmarshal(raw, &data); err != nil {
				t.Fatal(err)
			}
			value, present := data["additional_developer_instructions"]
			if want == "" && present || want != "" && value != want {
				t.Fatalf("projection selected unexpected team text: %#v", data)
			}
		}
		assertTeam(dev)
		if st, err := ReadCodexProjection(cfg); err != nil || st.Model != "" || st.Effort != "" || !st.TeamText {
			t.Fatalf("base publication: %+v, %v", st, err)
		}
		if err := RefreshCodexTeam(cfg, details, nil); err != nil {
			t.Fatal(err)
		}
		assertModel(cfg, "gpt-6.2-sol")
		if err := ObserveCodexTeam(cfg, details); err != nil {
			t.Fatalf("read-only view refused the installed projection: %v", err)
		}
		// In the absence of the whole private directory, the accessor
		// would return empty. The verified v1 bind must report damage.
		observedTeamError = &PromptTextDamage{Box: cfg.Name, Space: cfg.Space}
		team = ""
		if err := RefreshCodexTeam(cfg, details, nil); !errors.Is(err, observedTeamError) {
			t.Fatalf("launch accepted the missing private publication: %v", err)
		}
		assertTeam(dev)
		cfg.Model = "gpt-6.1-terra"
		before := readFile()
		installed := readInstalledCodexTeamText
		readInstalledCodexTeamText = func(*Config) (string, error) { return "", observedTeamError }
		files := snapshotCodexFiles(t, file, filepath.Join(disk, receipt), filepath.Join(disk, codexRequirementsOwnerPath(receipt)))
		if err := cfg.Save(); err != nil || !bytes.Equal(before, readFile()) {
			t.Fatalf("save replaced the last verified requirements after the private publication went missing: %v", err)
		}
		assertCodexFilesUnchanged(t, files)
		readInstalledCodexTeamText = installed
		saved, err := Load(cfg.Space, cfg.Name)
		if err != nil || saved.Model != cfg.Model {
			t.Fatalf("save lost the requested model after the publication error: %+v, %v", saved, err)
		}
		observedTeamError, team = nil, dev

		cfg.Role = "manager"
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		assertTeam(dev)
		assertModel(cfg, "gpt-6.2-sol")
		if err := RefreshCodexTeam(cfg, details, nil); err != nil {
			t.Fatal(err)
		}
		assertModel(cfg, "gpt-6.1-terra")
		team = manager
		if err := ObserveCodexTeam(cfg, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
			t.Fatalf("read-only view missed the stale project selection: %v", err)
		}
		if err := RefreshCodexTeam(cfg, details, nil); err != nil {
			t.Fatal(err)
		}
		assertTeam(manager)
		assertModel(cfg, "gpt-6.1-terra")
		unchanged := readFile()
		if err := RefreshCodexTeam(cfg, details, nil); err != nil || !bytes.Equal(unchanged, readFile()) {
			t.Fatalf("unchanged launch appended or changed the requirements: %v", err)
		}

		for _, bad := range []string{
			"additional_developer_instructions = 3",
			"invalid TOML",
		} {
			broken := *pinned
			broken.CodexInputs = &modelcatalog.CodexProjectionInputs{SystemRequirements: bad, Catalog: old}
			if err := prepareCodexProjection(cfg, opts, &broken, nil); !errors.Is(err, errCodexRequirementsIncompatible) ||
				slices.Contains(opts.Env, codexProjectionEnabled) || !bytes.Equal(unchanged, readFile()) {
				t.Fatalf("incompatible image changed the active projection: %v", err)
			}
		}

		// Interrupt between writing the complete file and publishing its
		// receipt, then retry with the old receipt and its verified owner.
		receiptPath := filepath.Join(disk, receipt)
		if err := os.Rename(receiptPath, receiptPath+".saved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(receiptPath, 0o700); err != nil {
			t.Fatal(err)
		}
		state, err = ReadMatchingCodexProjection(cfg, second, details.ID)
		if err == nil || state != nil {
			t.Fatalf("unreadable receipt accepted: %+v, %v", state, err)
		}
		if err := RefreshCodexTeam(cfg, details, nil); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
			t.Fatalf("unverified launch returned %v", err)
		}
		team = dev
		baseline := &modelcatalog.ImageModels{CodexVersion: old.Version, CodexSystemRequirements: &base}
		err = writeCodexProjection(cfg, CodexProjection{Image: first, Platform: old.Platform, Declaration: cfg.ID}, baseline, old, "", nil)
		if err == nil || !strings.Contains(err.Error(), "Could not write startup instructions for team at "+receiptPath) {
			t.Fatalf("failed receipt returned %v", err)
		}
		assertTeam(dev)
		if err := os.Remove(receiptPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(receiptPath+".saved", receiptPath); err != nil {
			t.Fatal(err)
		}
		if state, err := ReadMatchingCodexProjection(cfg, first, details.ID); err != nil || state != nil {
			t.Fatalf("read-only view accepted the old receipt: %+v, %v", state, err)
		}
		team = manager
		var recoveredNotice bytes.Buffer
		if err := RefreshCodexTeam(cfg, details, &recoveredNotice); err != nil || recoveredNotice.Len() != 0 {
			t.Fatalf("interrupted publication recovery: %v, %q", err, recoveredNotice.String())
		}
		assertTeam(manager)

		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
		const occupied = "an independently owned file"
		if err := os.WriteFile(file, []byte(occupied), 0o600); err != nil {
			t.Fatal(err)
		}
		selection, err := ReadCodexUpdateProjection(cfg, details)
		if err != nil || selection == nil {
			t.Fatalf("maintenance could not select installation with foreign bytes: %+v %v", selection, err)
		}
		var notice bytes.Buffer
		// The failed allocation previews above disabled opts.Env, but the
		// retained details still carry the original managed link.
		if err := RefreshCodexTeam(cfg, details, &notice); err != nil || string(readFile()) == occupied || notice.String() != fmt.Sprintf(codexRequirementsOverwriteNotice+"\n", cfg.Name) {
			t.Fatalf("authorized launch overwrite %v %q", err, notice.String())
		}
		notice.Reset()
		if err := RefreshCodexTeam(cfg, details, &notice); err != nil || notice.Len() != 0 {
			t.Fatalf("verified repeat %v %q", err, notice.String())
		}
	})

	t.Run("replacement preview keeps the current projection until one valid publication", func(t *testing.T) {
		cfg := &Config{
			Name: "preview", Space: "work", Agent: "codex", Account: "shared", ID: NewIdentity(),
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir(),
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		oldTeam, oldInstaller := readInstalledCodexTeamText, installBrowserPeersFn
		oldVerify, oldVerifyDirs := verifyCacheDirectory, verifyFeatureCacheDirectories
		t.Cleanup(func() {
			readInstalledCodexTeamText, installBrowserPeersFn = oldTeam, oldInstaller
			verifyCacheDirectory, verifyFeatureCacheDirectories = oldVerify, oldVerifyDirs
		})
		// This projection fixture has no separate cache in its simulated VM.
		verifyCacheDirectory = func(string, int, int) error { return nil }
		verifyFeatureCacheDirectories = func(context.Context, string, int, int, []string) error { return nil }
		team := ""
		readInstalledCodexTeamText = func(*Config) (string, error) { return team, nil }
		installBrowserPeersFn = func(context.Context) (string, error) { return "", nil }
		allocate(cfg, first)
		_, relative, _, err := codexProjectionPaths(cfg)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(disk, relative)
		stat := func() os.FileInfo {
			t.Helper()
			info, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			return info
		}
		read := func() []byte {
			t.Helper()
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			return content
		}
		prior, priorInode := read(), stat()
		pinned, _ := selections.Lookup(second, "linux/amd64")
		bad := *pinned
		bad.CodexInputs = &modelcatalog.CodexProjectionInputs{
			SystemRequirements: "additional_developer_instructions = 3",
			Catalog:            pinned.CodexInputs.Catalog,
		}
		candidate := &bad
		ctx := agentboximage.WithPreparedImage(t.Context(), func(ctx context.Context, _ agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
			if !agentboximage.IsImagePreview(ctx) {
				t.Fatal("replacement qualification selected an image outside preview mode")
			}
			return agentboximage.RuntimeImage{Reference: second, Models: candidate}, true, nil
		})
		applier := LiveApplier{}
		if err := applier.PreflightRecreate(ctx, cfg, nil); !errors.Is(err, errCodexRequirementsIncompatible) {
			t.Fatalf("conflicting selected requirements passed preflight: %v", err)
		}
		candidate = pinned
		if err := applier.PreflightRecreate(ctx, cfg, nil); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(prior, read()) || !os.SameFile(priorInode, stat()) {
			t.Fatal("replacement preview changed the verified projection")
		}
		inputs, err := readPromptInputs(Mode(cfg), readEmbeddedPrompt)
		if err != nil {
			t.Fatal(err)
		}
		rendered, err := renderPrompt(inputs, cfg)
		if err != nil {
			t.Fatal(err)
		}
		team = string(rendered)
		allocate(cfg, second)
		published := stat()
		var data map[string]any
		if err := toml.Unmarshal(read(), &data); err != nil || data["additional_developer_instructions"] != team || os.SameFile(priorInode, published) {
			t.Fatalf("replacement did not publish the selected instructions once: %v", err)
		}
		allocate(cfg, second)
		if !os.SameFile(published, stat()) {
			t.Fatal("repeating the allocation replaced the already-published file")
		}
	})

	t.Run("first trigger assigns the retained projection to the box identity", func(t *testing.T) {
		cfg := &Config{
			Name: "unassigned", Space: "work", Agent: "codex", Account: "shared",
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir(),
		}
		path, err := layout.BoxPath(cfg.Space, cfg.Name)
		if err != nil {
			t.Fatal(err)
		}
		cfg.SchemaVersion = SchemaVersion
		raw, err := strictyaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := manifestio.Write(path, raw, fileMode); err != nil {
			t.Fatal(err)
		}
		cfg, err = Load(cfg.Space, cfg.Name)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ID != "" {
			t.Fatalf("legacy declaration identity: %q", cfg.ID)
		}
		read := readInstalledCodexTeamText
		readInstalledCodexTeamText = func(*Config) (string, error) {
			return "yoloctl prompt v1 (solo, " + PromptTextVersion(ModeSolo) + ")\n\nRead the team note.\n", nil
		}
		t.Cleanup(func() { readInstalledCodexTeamText = read })
		opts := allocate(cfg, first)
		details := &container.Details{
			ID: "retained-container", Name: cfg.Name, ImageID: first, Env: opts.Env, MountsObserved: true,
			Labels: map[string]string{
				LabelPromptText: "solo:" + PromptTextVersion(ModeSolo), LabelSpace: cfg.Space, LabelAgentbox: cfg.Name, LabelAgent: cfg.Agent,
			},
		}
		for _, mount := range opts.Mounts {
			details.Mounts = append(details.Mounts, container.DetailMount{Source: mount.Source, Destination: mount.Destination, ReadOnly: mount.ReadOnly})
		}
		_, file, receipt, err := codexProjectionPaths(cfg)
		if err != nil {
			t.Fatal(err)
		}
		ownerPath := filepath.Join(disk, codexRequirementsOwnerPath(receipt))
		readBytes := func(path string) []byte {
			t.Helper()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		requirements := readBytes(filepath.Join(disk, file))
		cfg.Triggers = trigger.List{{Name: "check", On: trigger.BoxStarted, Run: trigger.Action{Recipe: "workdir-changes"}}}
		if err := cfg.Save(); err != nil || layout.ValidateIdentity(cfg.ID) != nil {
			t.Fatalf("first trigger did not assign a persisted identity: %q, %v", cfg.ID, err)
		}
		reloaded, err := Load(cfg.Space, cfg.Name)
		if err != nil || reloaded.ID != cfg.ID {
			t.Fatalf("read assigned declaration: %+v, %v", reloaded, err)
		}
		owner := readBytes(ownerPath)
		var pendingOwner codexRequirementsOwner
		if err := json.Unmarshal(owner, &pendingOwner); err != nil || pendingOwner.Declaration == nil || *pendingOwner.Declaration != "" ||
			pendingOwner.AssignedDeclaration != cfg.ID || pendingOwner.AssignedSHA != codexRequirementsDigest(requirements) {
			t.Fatalf("first trigger did not preserve the old owner and assigned ID: %+v, %v", pendingOwner, err)
		}
		if err := ObserveCodexTeam(reloaded, details); err != nil || !bytes.Equal(owner, readBytes(ownerPath)) {
			t.Fatalf("inspection retired or rewrote the retained owner: %v", err)
		}

		wrongRun := *details
		wrongRun.ImageID = second
		if err := RefreshCodexTeam(reloaded, &wrongRun, nil); err == nil {
			t.Fatal("adopted an unassigned projection for a different image")
		}
		wrongRun = *details
		wrongRun.Mounts = nil
		if err := RefreshCodexTeam(reloaded, &wrongRun, nil); err == nil {
			t.Fatal("adopted an unassigned projection without its live bind")
		}

		receiptPath := filepath.Join(disk, receipt)
		requirementsPath := filepath.Join(disk, file)
		oldReceipt := readBytes(receiptPath)
		previousBytes := []byte("# Older complete requirements\n")
		pendingOwner.PreviousSHA = codexRequirementsDigest(previousBytes)
		alternateOwner, err := json.Marshal(pendingOwner)
		if err != nil {
			t.Fatal(err)
		}
		restore := func(owner, file []byte) {
			t.Helper()
			if err := os.Chmod(requirementsPath, 0o600); err != nil {
				t.Fatal(err)
			}
			for path, body := range map[string][]byte{ownerPath: owner, receiptPath: oldReceipt, requirementsPath: file} {
				if err := os.WriteFile(path, body, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(requirementsPath, 0o400); err != nil {
				t.Fatal(err)
			}
		}
		for i, invalid := range [][]byte{nil, []byte(`{"sha256":"` + codexRequirementsDigest(requirements) + `"}`), []byte(`{"declaration":"","sha256":"wrong"}`)} {
			restore(owner, requirements)
			if invalid == nil {
				if err := os.Remove(ownerPath); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(ownerPath, invalid, 0o600); err != nil {
				t.Fatal(err)
			}
			var notice bytes.Buffer
			if err := RefreshCodexTeam(reloaded, details, &notice); err != nil || notice.String() != fmt.Sprintf(codexRequirementsOverwriteNotice+"\n", reloaded.Name) {
				t.Fatalf("unverified owner %d: %v %q", i, err, notice.String())
			}
		}
		restore(alternateOwner, previousBytes)
		var notice bytes.Buffer
		if err := RefreshCodexTeam(reloaded, details, &notice); err != nil || notice.String() != fmt.Sprintf(codexRequirementsOverwriteNotice+"\n", reloaded.Name) {
			t.Fatalf("assignment replaced unverified bytes: %v %q", err, notice.String())
		}
		restore(owner, requirements)

		for _, action := range []string{"save", "recreate"} {
			t.Run(action+" before launch", func(t *testing.T) {
				trial := *reloaded
				trial.Model = "sol"
				switch action {
				case "save":
					before := snapshotCodexFiles(t, requirementsPath, receiptPath, ownerPath)
					if err := trial.Save(); err != nil {
						t.Fatal(err)
					}
					assertCodexFilesUnchanged(t, before)
					if err := RefreshCodexTeam(&trial, details, nil); err != nil {
						t.Fatal(err)
					}
					assertModel(&trial, "gpt-6.2-sol")
				case "recreate":
					create(&trial, second, true)
					assertModel(&trial, "gpt-6.3-sol")
				}
				st, err := ReadCodexProjection(&trial)
				if err != nil || st == nil || st.Declaration != trial.ID || st.RequestedModel != trial.Model {
					t.Fatalf("%s did not record the new identity and model: %+v, %v", action, st, err)
				}
				var finalized codexRequirementsOwner
				if err := json.Unmarshal(readBytes(ownerPath), &finalized); err != nil ||
					finalized.Declaration == nil || *finalized.Declaration != trial.ID || finalized.AssignedDeclaration != "" {
					t.Fatalf("%s did not finalize the assigned owner: %+v, %v", action, finalized, err)
				}
				if err := reloaded.Save(); err != nil {
					t.Fatal(err)
				}
				restore(owner, requirements)
			})
		}
		if err := RefreshCodexTeam(reloaded, details, nil); err != nil {
			t.Fatal(err)
		}
		var proof codexRequirementsOwner
		if err := json.Unmarshal(readBytes(ownerPath), &proof); err != nil || proof.Declaration == nil || *proof.Declaration != cfg.ID {
			t.Fatalf("launch did not record the assigned owner: %+v, %v", proof, err)
		}
		if state, err := ReadMatchingCodexProjection(reloaded, first, details.ID); err != nil || state == nil || state.Declaration != cfg.ID ||
			!bytes.Equal(requirements, readBytes(filepath.Join(disk, file))) {
			t.Fatalf("launch did not retain the projection with the assigned ID: %+v, %v", state, err)
		}
		reloaded.ID = NewIdentity()
		if err := RefreshCodexTeam(reloaded, details, nil); err == nil {
			t.Fatal("adopted a previously assigned owner using another declaration")
		}
	})
}

func TestComposeCodexRequirementsRoundTrip(t *testing.T) {
	base := []byte("# image bytes\nadditional_developer_instructions = 'Image instruction'\n[models.new_thread]\nservice_tier = 'fast'\n[network]\nenabled = true\n")
	team := "yoloctl prompt v1 (solo, " + PromptTextVersion(ModeSolo) + ")\n\n# Working inside yoloctl\nUse `team.md` before saying \"done\".\n"
	for _, trial := range []struct {
		model, effort string
	}{
		{"gpt-6.2-sol", "high"},
		{},
	} {
		file, err := composeCodexRequirements(base, trial.model, trial.effort, team)
		if err != nil {
			t.Fatal(err)
		}
		var data struct {
			Instructions string `toml:"additional_developer_instructions"`
			Network      struct{ Enabled bool }
		}
		if err := toml.Unmarshal(file, &data); err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := toml.Unmarshal(file, &doc); err != nil {
			t.Fatal(err)
		}
		thread := doc["models"].(map[string]any)["new_thread"].(map[string]any)
		if data.Instructions != "Image instruction\n\n"+team || !data.Network.Enabled || thread["service_tier"] != "fast" {
			t.Fatalf("combined requirements: %#v", doc)
		}
		if model, _ := thread["model"].(string); model != trial.model {
			t.Fatalf("model contribution = %q, want %q", model, trial.model)
		}
		if effort, _ := thread["model_reasoning_effort"].(string); effort != trial.effort {
			t.Fatalf("effort contribution = %q, want %q", effort, trial.effort)
		}
	}
	if file, err := composeCodexRequirements(base, "", "", ""); err != nil || !bytes.Equal(file, base) {
		t.Fatalf("unchanged image bytes were re-encoded: %v", err)
	}
	if file, err := composeCodexRequirements(base, "", "", strings.Repeat("x", modelcatalog.ImageMetadataLimit)); !errors.Is(err, errCodexRequirementsIncompatible) || file != nil {
		t.Fatalf("oversized combined requirements accepted: %v", err)
	}
}

func codexProjectionDetails(c *Config, opts *container.RunOptions, id string) *container.Details {
	details := &container.Details{ID: id, Name: c.Name, ImageID: opts.Image, Env: slices.Clone(opts.Env), MountsObserved: true,
		Labels: map[string]string{LabelPromptText: Mode(c) + ":" + PromptTextVersion(Mode(c)), LabelSpace: c.Space, LabelAgentbox: c.Name, LabelAgent: c.Agent}}
	for _, mount := range opts.Mounts {
		details.Mounts = append(details.Mounts, container.DetailMount{Source: mount.Source, Destination: mount.Destination, ReadOnly: mount.ReadOnly})
	}
	return details
}

type codexFileSnapshot struct {
	path string
	data []byte
	info os.FileInfo
}

func snapshotCodexFiles(t *testing.T, paths ...string) []codexFileSnapshot {
	t.Helper()
	var snapshots []codexFileSnapshot
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		snapshots = append(snapshots, codexFileSnapshot{path: path, data: data, info: info})
	}
	return snapshots
}

func assertCodexFilesUnchanged(t *testing.T, snapshots []codexFileSnapshot) {
	t.Helper()
	for _, snapshot := range snapshots {
		data, err := os.ReadFile(snapshot.path)
		if err != nil || !bytes.Equal(data, snapshot.data) {
			t.Fatalf("changed publication bytes at %s: %v", snapshot.path, err)
		}
		info, err := os.Stat(snapshot.path)
		if err != nil || !os.SameFile(info, snapshot.info) {
			t.Fatalf("replaced publication at %s: %v", snapshot.path, err)
		}
	}
}
