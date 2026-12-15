package controller

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/safepath"
)

func registeredImageModels(ctx context.Context, records *modelcatalog.ImageSelections, image, platform string, refresh bool, capture func() (modelcatalog.ImageModels, error)) *modelcatalog.PreparedModels {
	models, _ := captureRegisteredImageModels(ctx, records, image, platform, refresh, false, capture)
	return models
}

func TestPreparedImageModelsKeepExactRegistrationAcrossTagMovement(t *testing.T) {
	ctx := t.Context()
	cache := modelcatalog.Registry{Root: t.TempDir()}
	first := "sha256:" + strings.Repeat("a", 64)
	second := "sha256:" + strings.Repeat("b", 64)
	const platform = "linux/amd64"
	tag := first
	captures := 0
	observe := func(registry *modelcatalog.ImageSelections, pin, version string) *modelcatalog.PreparedModels {
		return registeredImageModels(ctx, registry, pin, platform, false, func() (modelcatalog.ImageModels, error) {
			captures++
			return modelcatalog.ImageModels{CodexVersion: version}, nil
		})
	}
	initial := cache.RestoreSelections(ctx)
	current := observe(initial, tag, "0.175.0")
	tag = second
	replacement := observe(initial, tag, "0.176.0")
	reopened := observe(cache.RestoreSelections(ctx), first, "unexpected")
	if current == nil || replacement == nil || reopened == nil ||
		current.CodexVersion != "0.175.0" || replacement.CodexVersion != "0.176.0" ||
		reopened.CodexVersion != current.CodexVersion || captures != 2 {
		t.Fatalf("wrong registration after tag replacement or restart: %+v, %+v, %+v, captures=%d", current, replacement, reopened, captures)
	}
}

func TestImageModelsReadInstalledPackageAndNativeMetadata(t *testing.T) {
	root := t.TempDir()
	release, err := nativerelease.Lookup("antigravity")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, document string) {
		t.Helper()
		if err := safepath.WriteFile(root, strings.TrimPrefix(name, "/"), []byte(document), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(agentnpm.PackageJSON(agentnpm.CodexPackage), `{"version":"0.175.0"}`)
	write(release.MetadataPath(), `{"version":"1.5.25"}`)
	read := func() modelcatalog.ImageModels {
		t.Helper()
		models, err := readImageModels(root, "linux/amd64", true, true)
		if err != nil {
			t.Fatal(err)
		}
		return models
	}
	models := read()
	if models.CodexVersion != "0.175.0" || models.Codex != nil || models.AgyVersion != "1.5.25" {
		t.Fatalf("missing capture should keep the versions available: %+v", models)
	}
	write(agentnpm.CodexArtifact, `{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}`)
	models = read()
	if models.Codex != nil || models.CodexVersion != "0.175.0" {
		t.Fatalf("capture without a producer version was accepted: %+v", models)
	}
	write(agentnpm.CodexCaptureManifest, `{"version":"0.175.0"}`)
	models = read()
	if models.Codex == nil || models.Codex.Families["sol"].ID != "gpt-6.2-sol" || models.Codex.Version != "0.175.0" {
		t.Fatalf("catalog lacks installed provenance: %+v", models)
	}
	write(agentnpm.PackageJSON(agentnpm.CodexPackage), `{"version":"0.176.0"}`)
	models = read()
	if models.Codex != nil || models.CodexVersion != "0.176.0" || models.AgyVersion != "1.5.25" {
		t.Fatalf("later package edit made an old catalog look current: %+v", models)
	}
}

func TestCanceledPreparedImageModelsDoNotRegister(t *testing.T) {
	cache := modelcatalog.Registry{Root: t.TempDir()}
	image := "sha256:" + strings.Repeat("a", 64)
	const platform = "linux/amd64"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	selections := cache.RestoreSelections(ctx)
	got := registeredImageModels(ctx, selections, image, platform, false, func() (modelcatalog.ImageModels, error) {
		cancel()
		return modelcatalog.ImageModels{CodexVersion: "0.175.0"}, nil
	})
	if _, err := cache.Load(image, platform); got != nil || err == nil {
		t.Fatalf("canceled capture published metadata: %+v, load error=%v", got, err)
	}
	if _, ok := selections.Lookup(image, platform); ok {
		t.Fatal("canceled capture left a cache hit")
	}
}

func TestPreparedImageModelsReuseConfirmedAbsence(t *testing.T) {
	const platform = "linux/amd64"
	image := "sha256:" + strings.Repeat("a", 64)
	for _, test := range []struct {
		name  string
		codex bool
	}{
		{name: "missing managed manifest", codex: true},
		{name: "unlabelled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			registry := modelcatalog.Registry{Root: t.TempDir()}
			root := t.TempDir()
			captures := 0
			capture := func() (modelcatalog.ImageModels, error) {
				captures++
				return readImageModels(root, platform, test.codex, false)
			}
			selections := registry.RestoreSelections(ctx)
			if got := registeredImageModels(ctx, selections, image, platform, false, capture); got != nil {
				t.Fatalf("absent metadata produced a selection: %+v", got)
			}
			for _, cache := range []*modelcatalog.ImageSelections{selections, registry.RestoreSelections(ctx)} {
				if got := registeredImageModels(ctx, cache, image, platform, false, capture); got != nil || captures != 1 {
					t.Errorf("warm preparation inspected the image again: %+v, captures=%d", got, captures)
				}
				if _, ok := cache.Lookup(image, "linux/arm64"); ok {
					t.Error("reused absent metadata for a different platform")
				}
			}
			if got := registeredImageModels(ctx, selections, image, platform, true, capture); got != nil || captures != 2 {
				t.Fatalf("explicit rebuild did not refresh the empty selection: %+v, captures=%d", got, captures)
			}
		})
	}
}

func TestPreparedImageModelsCapturesIncompleteCodexInputsOnThePin(t *testing.T) {
	ctx := t.Context()
	registry := modelcatalog.Registry{Root: t.TempDir()}
	image := "sha256:" + strings.Repeat("a", 64)
	const platform = "linux/amd64"
	const version = "1.2.3"
	if err := registry.Save(image, platform, modelcatalog.ImageModels{CodexVersion: version}); err != nil {
		t.Fatal(err)
	}
	selections := registry.RestoreSelections(ctx)
	captures := 0
	capture := func() (modelcatalog.ImageModels, error) {
		captures++
		requirements := "# retained base requirements\n"
		return modelcatalog.ImageModels{CodexVersion: version, CodexSystemRequirements: &requirements}, nil
	}
	for range 2 {
		models, err := captureRegisteredImageModels(ctx, selections, image, platform, false, true, capture)
		if err != nil || models == nil || !models.CodexRequirements || models.CodexInputs == nil {
			t.Fatalf("pinned requirements unavailable: %+v, %v", models, err)
		}
	}
	if captures != 1 {
		t.Fatalf("pinned image inspected %d times", captures)
	}
}

func TestPreparedImageModelsRetriesFailedMetadataRead(t *testing.T) {
	ctx := t.Context()
	registry := modelcatalog.Registry{Root: t.TempDir()}
	root := t.TempDir()
	image := "sha256:" + strings.Repeat("a", 64)
	const platform = "linux/amd64"
	manifest := filepath.Join(root, agentnpm.PackageJSON(agentnpm.CodexPackage))
	// A directory at the manifest path is a failed read, not a missing file.
	if err := os.MkdirAll(manifest, 0o700); err != nil {
		t.Fatal(err)
	}
	captures := 0
	capture := func() (modelcatalog.ImageModels, error) {
		captures++
		return readImageModels(root, platform, true, false)
	}
	selections := registry.RestoreSelections(ctx)
	if got := registeredImageModels(ctx, selections, image, platform, false, capture); got != nil {
		t.Fatalf("failed inspection produced a selection: %+v", got)
	}
	if _, ok := selections.Lookup(image, platform); ok {
		t.Fatal("failed inspection left a cache hit")
	}
	if _, err := registry.Load(image, platform); !os.IsNotExist(err) {
		t.Fatalf("failed inspection wrote a registration: %v", err)
	}
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if got := registeredImageModels(ctx, selections, image, platform, false, capture); got != nil || captures != 2 {
		t.Fatalf("next preparation did not retry the read: %+v, captures=%d", got, captures)
	}
	if _, ok := selections.Lookup(image, platform); !ok {
		t.Fatal("confirmed absence after retry was not cached")
	}
}

func TestPreparedImageModelsDoesNotReinspectUnlabelledLocalImage(t *testing.T) {
	ctx := t.Context()
	f := newLocalRetainFixture(t, false, false)
	registry := modelcatalog.Registry{Root: t.TempDir()}
	retain := func() int {
		t.Helper()
		before := f.images.gets
		pin, err := f.backend.Build(ctx, f.recipe(t), f.phase)
		if err != nil || pin.Models != nil {
			t.Fatalf("retain of unlabelled image: %+v, %v", pin, err)
		}
		if err := f.backend.Release(ctx, pin); err != nil {
			t.Fatal(err)
		}
		return f.images.gets - before
	}
	ordinaryReads := retain() // Backend without model inspection.
	f.backend.modelSelections = registry.RestoreSelections(ctx)
	if got := retain(); got != ordinaryReads+1 {
		t.Fatalf("cold inspection performed %d reads beyond normal retain, want 1", got-ordinaryReads)
	}
	if got := retain(); got != ordinaryReads {
		t.Errorf("warm retain re-entered image inspection: %d extra reads", got-ordinaryReads)
	}
	f.backend.modelSelections = registry.RestoreSelections(ctx)
	if got := retain(); got != ordinaryReads {
		t.Errorf("first retain after restoration re-entered image inspection: %d extra reads", got-ordinaryReads)
	}
}

func TestPreparedImageModelsWarmLocalRetainsUseRestoredSelections(t *testing.T) {
	first := newLocalRetainFixture(t, false, false)
	replacement := newLocalRetainFixture(t, true, false)
	root := t.TempDir()
	registry := modelcatalog.Registry{Root: filepath.Join(root, "cache")}
	models := []string{"gpt-6.2-sol", "gpt-6.3-sol"}
	versions := []string{"0.175.0", "0.176.0"}
	for i, f := range []localRetainFixture{first, replacement} {
		recipe := f.recipe(t)
		version := versions[i]
		catalog, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"`+models[i]+`","visibility":"list"}]}`), version, recipe.Platform)
		if err != nil {
			t.Fatal(err)
		}
		if err := registry.Save(f.target.Digest.String(), recipe.Platform, modelcatalog.ImageModels{
			CodexVersion: version, Codex: catalog, CodexSystemRequirements: &models[i],
		}); err != nil {
			t.Fatal(err)
		}
	}
	restored := registry.RestoreSelections(t.Context())
	// Both runs retain an existing local image under the same public name.
	// With the backing files unavailable after restoration, only the in-memory
	// registration for the selected target can supply the catalog.
	if err := os.Rename(registry.Root, filepath.Join(root, "restored")); err != nil {
		t.Fatal(err)
	}
	for i, f := range []localRetainFixture{first, replacement} {
		f.backend.modelSelections = restored
		pin, err := f.backend.Build(t.Context(), f.recipe(t), f.phase)
		if err != nil || pin.Digest != f.target.Digest.String() ||
			pin.Models == nil || pin.Models.CodexVersion != versions[i] || !pin.Models.CodexCatalog ||
			pin.Models.CodexInputs == nil || pin.Models.CodexInputs.SystemRequirements != models[i] ||
			pin.Models.CodexInputs.Catalog.Families["sol"].ID != models[i] {
			t.Fatalf("warm retain lost the restored exact selection: %+v, %v", pin, err)
		}
		if err := f.backend.Release(t.Context(), pin); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparedImageModelsRecaptureRepairsSharedTable(t *testing.T) {
	const platform = "linux/amd64"
	const version = "0.175.0"
	registry := modelcatalog.Registry{Root: t.TempDir()}
	first := "sha256:" + strings.Repeat("a", 64)
	second := "sha256:" + strings.Repeat("b", 64)
	catalog, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}`), version, platform)
	if err != nil {
		t.Fatal(err)
	}
	result := modelcatalog.ImageModels{CodexVersion: version, Codex: catalog}
	for _, image := range []string{first, second} {
		if err := registry.Save(image, platform, result); err != nil {
			t.Fatal(err)
		}
	}
	restored := registry.RestoreSelections(t.Context())
	tables := filepath.Join(registry.Root, "model-resolution", "codex")
	files, err := os.ReadDir(tables)
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one shared table: %v, %v", files, err)
	}
	if err := os.WriteFile(filepath.Join(tables, files[0].Name()), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Load(first, platform); err == nil {
		t.Fatal("damage was not detected")
	}
	cold := registry.RestoreSelections(t.Context())
	for _, image := range []string{first, second} {
		if _, ok := cold.Lookup(image, platform); ok {
			t.Fatal("controller restored a damaged registration")
		}
	}
	captures := 0
	fresh := registeredImageModels(t.Context(), restored, first, platform, true, func() (modelcatalog.ImageModels, error) {
		captures++
		return result, nil
	})
	if fresh == nil || !fresh.CodexCatalog || captures != 1 {
		t.Fatalf("explicit rebuild did not recapture: %+v, captures=%d", fresh, captures)
	}
	for _, image := range []string{first, second} {
		if next, err := registry.Load(image, platform); err != nil || next.Codex.Families["sol"].ID != "gpt-6.2-sol" {
			t.Fatalf("shared on-disk table was not repaired for %s: %+v, %v", image, next, err)
		}
	}
}

func TestPreparedImageModelsDoNotOverflowThePrivateReply(t *testing.T) {
	models := &modelcatalog.PreparedModels{
		ImageSelection: modelcatalog.ImageSelection{Platform: "linux/amd64", CodexRequirements: true},
		CodexInputs: &modelcatalog.CodexProjectionInputs{
			SystemRequirements: strings.Repeat("x", MaxFrame),
		},
	}
	pin := PinnedImage{Digest: "sha256:" + strings.Repeat("a", 64), Models: models}
	var wire bytes.Buffer
	call := func(context.Context, ImageRequest) (ImageReply, error) { return ImageReply{Pin: pin}, nil }
	if err := serveImageCheckpoint(t.Context(), &wire, call, ImageRequest{Action: "acquire"}); err != nil {
		t.Fatal(err)
	}
	output := wire.Bytes()[4:]
	reply, err := receivedImageOutcome(t.Context(), output, nil)
	if err != nil || len(output) > MaxFrame || reply.Pin.Digest != pin.Digest ||
		reply.Pin.Models == nil || !reply.Pin.Models.CodexRequirements || reply.Pin.Models.CodexInputs != nil {
		t.Fatalf("oversized optional data prevented consumption of the pinned image: len=%d, %v", len(output), err)
	}
	if models.CodexInputs == nil {
		t.Fatal("omitting optional reply data changed the controller's cached model inputs")
	}
}
