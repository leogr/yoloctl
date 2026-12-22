package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func upgradeFixtureBytes(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentbox", "testdata", "upgrade", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPreviousBuildCapabilityFromCapturedVersionReplies(t *testing.T) {
	for _, tc := range []struct{ name, bundle string }{
		{"base/version.json", strings.Repeat("a", 32)},
		{"release/version.json", strings.Repeat("b", 32)},
	} {
		raw := upgradeFixtureBytes(t, tc.name)
		if old, err := previousBuildNeedsTeam(raw, tc.bundle); err != nil || !old {
			t.Fatalf("old version: %v %v", old, err)
		}
		raw = bytes.TrimSpace(raw)
		for _, item := range []struct {
			field  string
			old    bool
			failed bool
		}{
			{`,"yolo_team":true`, false, false},
			{`,"yolo_team":false`, false, true},
			{`,"yolo_team":null`, false, true},
			{`,"yolo_team":"true"`, false, true},
		} {
			answer := append(append(bytes.Clone(raw[:len(raw)-1]), []byte(item.field)...), '}')
			old, err := previousBuildNeedsTeam(answer, tc.bundle)
			if old != item.old || (err != nil) != item.failed {
				t.Fatalf("capability %s: %v %v", item.field, old, err)
			}
		}
		for _, bad := range [][]byte{raw[:len(raw)-1], []byte(`{}`), append(bytes.Clone(raw), []byte(`{}`)...)} {
			if old, err := previousBuildNeedsTeam(bad, tc.bundle); old || err == nil {
				t.Fatalf("invalid version established absence of marker: %v %v", old, err)
			}
		}
		if old, err := previousBuildNeedsTeam(raw, "different"); old || err == nil {
			t.Fatal("mismatched bundle authorized addition")
		}
		dev := bytes.Replace(raw, []byte(`"v0.5.0-608-gdf91933d7"`), []byte(`"dev"`), 1)
		if old, err := previousBuildNeedsTeam(dev, tc.bundle); !old || err != nil {
			t.Fatalf("local build did not use capability: %v %v", old, err)
		}
	}
}

func TestUpgradeSourceSelectionBoundOnce(t *testing.T) {
	oldRead := readInstalledUpgradeVersion
	t.Cleanup(func() { readInstalledUpgradeVersion = oldRead })
	source := &spaceconfig.Bootstrap{Name: "work", DiskID: "disk", DiskUUID: "uuid", Bundle: strings.Repeat("a", 32), Generation: "source"}
	var reader retainedChatReader
	calls := 0
	readInstalledUpgradeVersion = func(_ context.Context, b *spaceconfig.Bootstrap, _ io.Writer) ([]byte, error) {
		calls++
		if !sameUpgradeVMSelection(source, b) {
			t.Fatal("version read on wrong guest")
		}
		return upgradeFixtureBytes(t, "base/version.json"), nil
	}
	for range 2 {
		if err := reader.observeSource(t.Context(), source, "current", io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 || !reader.upgradeAddTeam {
		t.Fatalf("probe calls=%d needs team=%v", calls, reader.upgradeAddTeam)
	}
	changed := *source
	changed.Generation = "someone-else"
	if err := reader.observeSource(t.Context(), &changed, "current", io.Discard); err == nil {
		t.Fatal("source selection change accepted")
	}
	ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, &reader)
	if add, err := upgradeTeamDecision(ctx, source); add || err == nil {
		t.Fatal("unbound source decision used")
	}
	target := *source
	target.Bundle, target.Generation = "current", "target"
	if err := bindUpgradeSelection(ctx, &target); err != nil {
		t.Fatal(err)
	}
	if add, err := upgradeTeamDecision(ctx, &target); !add || err != nil {
		t.Fatalf("target decision: %v %v", add, err)
	}
	if err := reader.observeSource(ctx, &target, "current", io.Discard); err != nil || calls != 1 {
		t.Fatalf("probed selected target: %d %v", calls, err)
	}
	target.Generation = "later"
	if add, err := upgradeTeamDecision(ctx, &target); add || err == nil {
		t.Fatal("source decision used on another target")
	}
	reader = retainedChatReader{}
	if err := reader.observeSource(t.Context(), source, source.Bundle, io.Discard); err != nil || reader.upgradeAddTeam || calls != 1 {
		t.Fatal("matching build was probed or gained team")
	}
	reader = retainedChatReader{}
	readInstalledUpgradeVersion = func(context.Context, *spaceconfig.Bootstrap, io.Writer) ([]byte, error) {
		return nil, io.ErrUnexpectedEOF
	}
	if err := reader.observeSource(t.Context(), source, "current", io.Discard); err == nil || reader.upgradeSource != nil || reader.upgradeAddTeam {
		t.Fatal("failed probe became a source decision")
	}
}

func TestUpgradeDeclarationPublicationAndRepeat(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := layout.BoxPath("work", "released")
	if err != nil {
		t.Fatal(err)
	}
	raw := append(upgradeFixtureBytes(t, "release/released.yaml"), []byte("obsolete: [one, two]\n")...)
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	admissions := 0
	admit := func() error { admissions++; return nil }
	row, err := upgradeOneDeclaration(t.Context(), "work", "released", managedchat.Box{}, nil, false, admit)
	if err != nil || row.Kept != "" || !row.UnknownSettings || row.ID != "" || admissions != 1 {
		t.Fatalf("upgrade result: %+v %v admissions=%d", row, err, admissions)
	}
	current, err := manifestio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.ParseManifest(current)
	if err != nil || cfg.ID != "" || len(cfg.Features) != 1 || cfg.Features[0] != "yolo.chat.skill" {
		t.Fatalf("current declaration: %+v %v", cfg, err)
	}
	row, err = upgradeOneDeclaration(t.Context(), "work", "released", managedchat.Box{}, nil, false, admit)
	if err != nil || row.UnknownSettings || row.Kept != "" || admissions != 1 {
		t.Fatalf("repeat %+v %v admissions=%d", row, err, admissions)
	}
	after, err := manifestio.Read(path)
	if err != nil || !bytes.Equal(after, current) {
		t.Fatal("repeat changed file")
	}
	// Recheck the locked original at publication. A changed declaration is
	// retained exactly as it stands, and does not receive a success notice.
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	changed := append(bytes.Clone(raw), []byte("resources: {cpus: '2'}\n")...)
	row, err = upgradeOneDeclaration(t.Context(), "work", "released", managedchat.Box{}, nil, false, func() error { return manifestio.Write(path, changed, 0600) })
	if err != nil || row.Kept == "" || row.AddedTeam || row.UnknownSettings {
		t.Fatalf("changed declaration report %+v %v", row, err)
	}
	now, _ := manifestio.Read(path)
	if !bytes.Equal(now, changed) {
		t.Fatal("intervening declaration was overwritten")
	}
	oldWriter := writeUpgradedDeclaration
	t.Cleanup(func() { writeUpgradedDeclaration = oldWriter })
	writeUpgradedDeclaration = func(string, []byte, os.FileMode) error { return errors.New("fixture write failure") }
	row, err = upgradeOneDeclaration(t.Context(), "work", "released", managedchat.Box{}, nil, false, admit)
	if err != nil || row.Kept == "" || row.UnknownSettings {
		t.Fatalf("failed publication result %+v %v", row, err)
	}
	now, _ = manifestio.Read(path)
	if !bytes.Equal(now, changed) {
		t.Fatal("failed write changed bytes")
	}
}

func TestCorrectiveUpgradeSavePreservesMissingIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := layout.BoxPath("work", "released")
	if err != nil {
		t.Fatal(err)
	}
	raw := append(upgradeFixtureBytes(t, "release/released.yaml"), []byte("obsolete: true\n")...)
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	previous, parseErr := agentbox.ParseManifest(raw)
	if parseErr == nil {
		t.Fatal("fixture accepted by strict reader")
	}
	replacement := upgradeFixtureBytes(t, "release/released.yaml")
	cfg, err := agentbox.ParseUpgradeManifest(replacement)
	if err != nil {
		t.Fatal(err)
	}
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	cfg.ID = strings.Repeat("a", 32)
	if handled, err := correctiveBoxEdit(ctx, "work", "released", raw, previous, cfg, parseErr); !handled || err == nil {
		t.Fatal("corrective edit permitted identity assignment")
	}
	cfg.ID = ""
	if handled, err := correctiveBoxEdit(ctx, "work", "released", raw, previous, cfg, parseErr); !handled || err != nil {
		t.Fatalf("corrective save %v %v", handled, err)
	}
	stored, err := agentbox.Load("work", "released")
	if err != nil || stored.ID != "" {
		t.Fatalf("repaired declaration %+v %v", stored, err)
	}
}

func TestUpgradePrivateWorkerMethodsRefuseOperators(t *testing.T) {
	ctx := context.WithValue(t.Context(), controllerPrincipalKey{}, controller.Principal{Box: "operator", Incarnation: "fixture"})
	for _, method := range []string{upgradeDeclarationsMethod, upgradeStopMethod, upgradeReviewInventoryMethod} {
		op, ok := controllerOperations[method]
		if !ok || op.BoxAllowed {
			t.Fatalf("%s operation allows operators: %+v", method, op)
		}
	}
	req := controller.Request{Method: upgradeDeclarationsMethod, Space: "work", Flags: map[string][]string{addTeamUpgradeFlag: {"true"}}}
	if err := runControllerDeclarationUpgrade(ctx, req, io.Discard, io.Discard); err == nil {
		t.Fatal("operator declaration upgrade accepted")
	}
	target := upgradeFinalStopTarget{Name: "worker"}
	raw, _ := json.Marshal(target)
	req = controller.Request{Method: upgradeStopMethod, Space: "work", Flags: map[string][]string{upgradeStopFlag: {string(raw)}}}
	if err := runControllerUpgradeStop(ctx, req, io.Discard, io.Discard); err == nil {
		t.Fatal("operator upgrade stop accepted")
	}
}

// The production document revision covers raw bytes and catalog identity.
// This test runs the real controller document reader and apply dispatcher
// against a disposable store, with the native runtime paths excluded.
func TestCorrectiveDocumentEditRejectsStaleRevisionAndPreservesCurrentRole(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, err := layout.SpaceBundleDir("work")
	if err != nil {
		t.Fatal(err)
	}
	path, err := layout.BoxPath("work", "released")
	if err != nil {
		t.Fatal(err)
	}
	raw := append(upgradeFixtureBytes(t, "release/released.yaml"), []byte("role: /workdir/current-role\nrole_text: |\n    existing role text\nobsolete: true\n")...)
	raw = bytes.Replace(raw, []byte("/var/lib/yoloctl/agentboxes/released"), []byte("/srv/elsewhere"), 1)
	logging.BeginCommand()
	wire, _ := captureCLIRecords(t)
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	saveSpaceForTest(t, "work", t.TempDir())
	oldDoc, oldRevalidate := controllerDocumentFn, revalidateOperatorFn
	defer func() { controllerDocumentFn, revalidateOperatorFn = oldDoc, oldRevalidate }()
	controllerDocumentFn = func(kind, name, digest string) (editDocument, error) {
		return controllerDocumentAt(root, "fixture-generation", kind, name, digest)
	}
	revalidateOperatorFn = func(context.Context) error { return nil }
	before, err := controllerDocumentFn("box", "released", "catalog-a")
	if err != nil || !bytes.Equal(before.Data, raw) {
		t.Fatalf("document get: %+v %v", before, err)
	}
	var gateCalls int
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { gateCalls++; return nil })
	apply := func(data []byte, digest string) error {
		payload, err := json.Marshal(editDocument{Revision: before.Revision, Data: data})
		if err != nil {
			t.Fatal(err)
		}
		_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: "work", Args: []string{"released"}, Payload: payload}, digest)
		return err
	}
	// The editor's copy of this unreadable box already lacks the source line
	// its older build wrote.
	replacement := bytes.Replace(agentbox.EditableManifest(raw), []byte("obsolete: true\n"), nil, 1)
	if err := apply(replacement, "catalog-a"); err == nil || !strings.Contains(err.Error(), agentbox.ErrSchemaOne.Error()) {
		t.Fatalf("unconverted corrective input: %v", err)
	}
	replacement = bytes.Replace(replacement, []byte("schema_version: 1"), []byte("schema_version: 2"), 1)
	if err := apply(replacement, "catalog-b"); err == nil || !strings.Contains(err.Error(), "changed while editing") {
		t.Fatalf("stale catalog revision: %v", err)
	}
	editedRole := bytes.Replace(replacement, []byte("existing role text"), []byte("edited role text"), 1)
	if err := apply(editedRole, "catalog-a"); err == nil || !strings.Contains(err.Error(), "role_text is written by yoloctl") {
		t.Fatalf("hand-edited role text: %v", err)
	}
	if gateCalls != 0 {
		t.Fatal("refused edit reached effect admission")
	}
	if err := apply(replacement, "catalog-a"); err != nil {
		t.Fatal(err)
	}
	if gateCalls != 1 {
		t.Fatalf("corrective edit admitted %d times", gateCalls)
	}
	if got := ignoredSourceNotices(t, wire); !slices.Equal(got, []string{ignoredSourceNotice("released", "/srv/elsewhere")}) {
		t.Fatalf("notices %q", got)
	}
	cfg, err := agentbox.Load("work", "released")
	if err != nil || cfg.ID != "" || cfg.RoleText == nil || *cfg.RoleText != "existing role text\n" {
		t.Fatalf("corrected selection %+v %v", cfg, err)
	}
	if err := apply(replacement, "catalog-a"); err == nil || !strings.Contains(err.Error(), "changed while editing") {
		t.Fatalf("stale byte revision: %v", err)
	}
}

func TestUpgradeCustomFeatureCollisionRepair(t *testing.T) {
	const child = "YOLOCTL_TEST_UPGRADE_COLLISION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestUpgradeCustomFeatureCollisionRepair$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("collision repair: %v\n%s", err, out)
		}
		return
	}
	oldFeature := upgradeFixtureBytes(t, "base/collision-catalog/features/yolo.team.yaml")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	hostDir, err := layout.FeaturesDir()
	if err != nil {
		t.Fatal(err)
	}
	collision := filepath.Join(hostDir, "yolo.team.yaml")
	if err := os.MkdirAll(hostDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(collision, oldFeature, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadUpgradeFeatures("work"); err == nil || !strings.Contains(err.Error(), collision) || !strings.Contains(err.Error(), "all its references") {
		t.Fatalf("early collision: %v", err)
	}
	if _, err := features.LoadUserFeatures(); err == nil {
		t.Fatal("current catalog accepted old colliding definition")
	}
	// Simulate the selected controller still carrying this definition. The
	// source host catalog and private worker snapshot are distinct directories.
	store, _ := roomRuntimeFixture(t)
	store.Space = "work"
	for _, dir := range []string{"config/accounts", "config/boxes", ".controller"} {
		if err := os.MkdirAll(filepath.Join(store.Disk, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	hostRoot := filepath.Dir(hostDir)
	native := spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: hostRoot, UID: store.UID, GID: store.GID, Bundle: "current", Generation: "current"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	private := t.TempDir()
	spaceenv.UseCatalogSnapshot(private)
	if err := os.Mkdir(filepath.Join(private, "features"), 0700); err != nil {
		t.Fatal(err)
	}
	renamed := bytes.Replace(oldFeature, []byte("name: yolo.team"), []byte("name: team-tools"), 1)
	for _, dir := range []string{hostDir, filepath.Join(private, "features")} {
		if err := os.WriteFile(filepath.Join(dir, "team-tools.yaml"), renamed, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(private, "features", "yolo.team.yaml"), oldFeature, 0600); err != nil {
		t.Fatal(err)
	}
	// The selected worker reads its private copy and names the file on the host.
	if _, err := loadUpgradeFeatures("work"); err == nil || !strings.HasPrefix(err.Error(), collision+" conflicts") {
		t.Fatalf("worker collision: %v", err)
	}
	if err := account.New("work", "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	raw := upgradeFixtureBytes(t, "base/declarations/custom-collision.yaml")
	path, err := layout.BoxPath("work", "custom-collision")
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	previous, parseErr := agentbox.ParseUpgradeManifest(raw)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	cfg, err := agentbox.ParseUpgradeManifest(bytes.Replace(raw, []byte("- yolo.team"), []byte("- team-tools"), 1))
	if err != nil {
		t.Fatal(err)
	}
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
	handled, err := correctiveBoxEdit(ctx, "work", cfg.Name, raw, previous, cfg, parseErr)
	if err != nil || !handled {
		t.Fatalf("corrective collision: %v %v", handled, err)
	}
	got, err := agentbox.Load("work", cfg.Name)
	if err != nil || got.ID != cfg.ID || len(got.Features) != 1 || got.Features[0] != "team-tools" {
		t.Fatalf("corrected custom declaration: %+v %v", got, err)
	}
	current, err := os.ReadFile(collision)
	if err != nil || !bytes.Equal(current, oldFeature) {
		t.Fatal("corrective edit modified the source catalog")
	}
	if _, err := os.Stat(filepath.Join(private, "features", "yolo.team.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("worker retained colliding definition: %v", err)
	}
	if err := os.Rename(collision, filepath.Join(hostRoot, "saved-custom-feature.yaml")); err != nil {
		t.Fatal(err)
	}
	user, err := features.LoadUserFeatures()
	if err != nil {
		t.Fatal(err)
	}
	row, err := upgradeOneDeclaration(ctx, "work", cfg.Name, managedchat.Box{}, user, false, func() error { return nil })
	if err != nil || row.Kept != "" || row.AddedTeam || row.UnknownSettings {
		t.Fatalf("retry changed renamed custom feature: %+v %v", row, err)
	}
}

func TestUpgradePreviousSessionWritersOnDisk(t *testing.T) {
	for _, build := range []string{"v0.5.0", "c002090ed"} {
		t.Run(build, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if err := account.New("work", "fixture").Save(); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"keep", "new", "unmanaged", "unset"} {
				raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentbox", "testdata", "session-schema", build, name+".yaml"))
				if err != nil {
					t.Fatal(err)
				}
				path, err := layout.BoxPath("work", name)
				if err != nil {
					t.Fatal(err)
				}
				if err := manifestio.Write(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := agentbox.Load("work", name); !errors.Is(err, agentbox.ErrSchemaOne) {
					t.Fatalf("ordinary read: %v", err)
				}
				v1 := inspectImportCatalog(t.Context(), catalogProbe{Boxes: map[string][]byte{name: raw}})
				if !strings.Contains(v1.Boxes[name].Problem, "schema_version 1") {
					t.Fatal(v1.Boxes[name])
				}
				writes := 0
				for attempt := 0; attempt < 2; attempt++ {
					row, err := upgradeOneDeclaration(t.Context(), "work", name, managedchat.Box{}, nil, false, func() error { writes++; return nil })
					if err != nil || row.Kept != "" || row.UnknownSettings || writes != 1 {
						t.Fatalf("%s attempt %d: %+v writes=%d %v", name, attempt, row, writes, err)
					}
					got, err := agentbox.Load("work", name)
					want := name
					if want == "unset" {
						want = ""
					}
					if err != nil || got.SessionDefault() != want || got.Workdir != agentbox.NewEphemeralWorkdir() {
						t.Fatalf("%s: %+v %v", name, got, err)
					}
					if build == "c002090ed" && name == "keep" {
						if got.Model != "opus" || !strings.Contains(row.ModelNotice, "box set keep --space work --model=PROVIDER/MODEL") {
							t.Fatalf("stored key: %q %+v", got.Model, row)
						}
						current, err := manifestio.Read(path)
						if err != nil {
							t.Fatal(err)
						}
						reading := inspectImportCatalog(t.Context(), catalogProbe{Resolve: true, Boxes: map[string][]byte{name: current}})
						if box := reading.Boxes[name]; box.Problem != "" || box.ModelNotice != row.ModelNotice || len(reading.Resolved[name]) == 0 {
							t.Fatalf("catalog: %+v", box)
						}
					} else if row.ModelNotice != "" {
						t.Fatalf("unexpected notice: %+v", row)
					}
				}
			}
		})
	}
}

// The upgrade and the import with a catalog keep a stored OpenCode model with
// a # sign as it is and name its correction once.
func TestUpgradeKeepsAnOpenCodeModelWithAHash(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := account.New("work", "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "agentbox", "testdata", "session-schema", "c002090ed", "keep.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(bytes.Replace(raw, []byte("agent: pi"), []byte("agent: opencode"), 1), []byte("model: opus"), []byte("model: p/m#fast"), 1)
	path, err := layout.BoxPath("work", "keep")
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	const notice = "Box keep needs an OpenCode model in the form provider/model without a # sign. Run yoloctl box set keep --space work --model=PROVIDER/MODEL with the provider and model you want."
	for range 2 {
		row, err := upgradeOneDeclaration(t.Context(), "work", "keep", managedchat.Box{}, nil, false, func() error { return nil })
		if err != nil || row.Kept != "" || row.ModelNotice != notice {
			t.Fatalf("upgrade: %+v %v", row, err)
		}
	}
	if got, err := agentbox.Load("work", "keep"); err != nil || got.Model != "p/m#fast" {
		t.Fatalf("upgrade changed the model: %+v %v", got, err)
	}
	current, err := manifestio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	reading := inspectImportCatalog(t.Context(), catalogProbe{Resolve: true, Boxes: map[string][]byte{"keep": current}})
	if box := reading.Boxes["keep"]; box.Problem != "" || box.ModelNotice != notice || !bytes.Contains(reading.Resolved["keep"], []byte("model: p/m#fast")) {
		t.Fatalf("import: %+v\n%s", box, reading.Resolved["keep"])
	}
}
