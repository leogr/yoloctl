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
		if err := prepareCodexProjection(c, opts, models, nil); err != nil {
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
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir("team"),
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
		assertModel(cfg, "gpt-6.2-sol")
		if err := ObserveCodexTeam(cfg, details); err != nil {
			t.Fatalf("read-only view refused the installed projection: %v", err)
		}
		// In the absence of the whole private directory, the accessor
		// would return empty. The verified v1 bind must report damage.
		observedTeamError = &PromptTextDamage{Box: cfg.Name, Space: cfg.Space}
		team = ""
		if err := RefreshCodexTeam(cfg, details); !errors.Is(err, observedTeamError) {
			t.Fatalf("launch accepted the missing private publication: %v", err)
		}
		assertTeam(dev)
		cfg.Model = "gpt-6.1-terra"
		before := readFile()
		if err := cfg.Save(); !errors.Is(err, observedTeamError) || !bytes.Equal(before, readFile()) {
			t.Fatalf("save replaced the last verified requirements after the private publication went missing: %v", err)
		}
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
		assertModel(cfg, "gpt-6.1-terra")
		team = manager
		if err := ObserveCodexTeam(cfg, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
			t.Fatalf("read-only view missed the stale project selection: %v", err)
		}
		if err := RefreshCodexTeam(cfg, details); err != nil {
			t.Fatal(err)
		}
		assertTeam(manager)
		unchanged := readFile()
		if err := RefreshCodexTeam(cfg, details); err != nil || !bytes.Equal(unchanged, readFile()) {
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
		if err := RefreshCodexTeam(cfg, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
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
		if err := RefreshCodexTeam(cfg, details); err != nil {
			t.Fatal(err)
		}
		assertTeam(manager)

		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
		const occupied = "an independently owned file"
		if err := os.WriteFile(file, []byte(occupied), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := RefreshCodexTeam(cfg, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() || string(readFile()) != occupied {
			t.Fatalf("launch overwrote an unknown file: %v", err)
		}
		var notice bytes.Buffer
		if err := prepareCodexProjection(cfg, opts, pinned, &notice); err != nil || !slices.Contains(opts.Env, codexProjectionEnabled) || string(readFile()) == occupied || notice.String() != fmt.Sprintf(codexRequirementsOverwriteNotice+"\n", cfg.Name) {
			t.Fatalf("authorized replacement %v %q", err, notice.String())
		}
	})

	t.Run("replacement preview keeps the current projection until one valid publication", func(t *testing.T) {
		cfg := &Config{
			Name: "preview", Space: "work", Agent: "codex", Account: "shared", ID: NewIdentity(),
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir("preview"),
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		oldTeam, oldInstaller := readInstalledCodexTeamText, installBrowserPeersFn
		t.Cleanup(func() { readInstalledCodexTeamText, installBrowserPeersFn = oldTeam, oldInstaller })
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
			Image: "local/codex:fixture", Workdir: NewEphemeralWorkdir("unassigned"),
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
		if err := RefreshCodexTeam(reloaded, &wrongRun); err == nil {
			t.Fatal("adopted an unassigned projection for a different image")
		}
		wrongRun = *details
		wrongRun.Mounts = nil
		if err := RefreshCodexTeam(reloaded, &wrongRun); err == nil {
			t.Fatal("adopted an unassigned projection without its live bind")
		}

		for _, invalid := range [][]byte{
			nil,
			[]byte(`{"sha256":"` + codexRequirementsDigest(requirements) + `"}`),
			[]byte(`{"declaration":"","sha256":"wrong"}`),
		} {
			if invalid == nil {
				if err := os.Remove(ownerPath); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(ownerPath, invalid, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := RefreshCodexTeam(reloaded, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
				t.Fatalf("adopted unverified requirements: %v", err)
			}
		}
		if err := os.WriteFile(ownerPath, owner, 0o600); err != nil {
			t.Fatal(err)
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
		restore(alternateOwner, previousBytes)
		if err := RefreshCodexTeam(reloaded, details); err == nil || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
			t.Fatalf("assignment replaced bytes outside its verified digest: %v", err)
		}
		restore(owner, requirements)
		for _, action := range []string{"save", "recreate"} {
			t.Run(action+" before launch", func(t *testing.T) {
				trial := *reloaded
				trial.Model = "sol"
				switch action {
				case "save":
					if err := trial.Save(); err != nil {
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
				restore(owner, requirements)
			})
		}
		if err := RefreshCodexTeam(reloaded, details); err != nil {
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
		if err := RefreshCodexTeam(reloaded, details); err == nil {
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
