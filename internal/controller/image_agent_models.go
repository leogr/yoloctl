package controller

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	cd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/containerd/containerd/v2/core/mount"
	"github.com/containerd/platforms"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/opencontainers/image-spec/identity"
)

// preparedImageModels runs inside the existing private image job. All model
// data is advisory. An unavailable artifact must not fail the image itself.
func (b *NativeImageBackend) preparedImageModels(ctx context.Context, pin PinnedImage, platform string, refresh bool) (*modelcatalog.PreparedModels, error) {
	plat, err := platforms.Parse(platform)
	if err != nil {
		return nil, err
	}
	plat = platforms.Normalize(plat)
	platform = platforms.Format(plat)
	if cached, ok := b.modelSelections.Lookup(pin.Digest, platform); !refresh && ok && (cached == nil || cached.CodexVersion == "" || cached.CodexRequirements) {
		return cached, nil
	}
	ctx = leases.WithLease(imageContext(ctx), pin.Lease)
	name, err := canonicalImage(pin.Reference)
	if err != nil {
		return nil, err
	}
	image, err := b.Containerd.ImageService().Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if image.Target.Digest.String() != pin.Digest {
		return nil, errors.New("prepared model metadata image moved")
	}
	spec, err := cd.NewImageWithPlatform(b.Containerd, image, platforms.OnlyStrict(plat)).Spec(ctx)
	if err != nil {
		return nil, err
	}
	codex := spec.Config.Labels[agentnpm.CodexCatalogLabel] == "1"
	openCode := spec.Config.Labels[modelcatalog.OpenCodeCatalogLabel] == "1"
	pi := spec.Config.Labels[agentnpm.PiCatalogLabel] == "1"
	agy := spec.Config.Labels[nativerelease.AgyVersionLabel] == "1"
	requirements := codex && spec.Config.Labels[agentnpm.CodexRequirementsLabel] == "1"
	return captureRegisteredImageModels(ctx, b.modelSelections, pin.Digest, platform, refresh, requirements, func() (modelcatalog.ImageModels, error) {
		var models modelcatalog.ImageModels
		if !codex && !agy && !pi && !openCode {
			return models, nil
		}

		// The private build has already unpacked the selected image. Mount
		// its snapshot in read-only view mode without creating a workload.
		snapshots := b.Containerd.SnapshotService("")
		view := "yoloctl-models-" + pin.JobID
		mounts, err := snapshots.View(ctx, view, identity.ChainID(spec.RootFS.DiffIDs).String())
		if err != nil {
			return models, err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), imageValidateFailSafe)
			defer cancel()
			_ = snapshots.Remove(cleanup, view)
		}()
		err = mount.WithReadonlyTempMount(ctx, mounts, func(root string) error {
			var readErr error
			models, readErr = readImageModels(root, platform, codex, agy)
			if openCode && readErr == nil {
				models.OpenCode, readErr = readOpenCodeModels(root, platform)
			}
			if pi && readErr == nil {
				models.Pi, _ = modelcatalog.CapturePi(platform, func(paths ...string) ([]byte, error) {
					var data []byte
					for _, path := range paths {
						raw, err := safepath.ReadFile(root, strings.TrimPrefix(path, "/"), modelcatalog.ImageMetadataLimit)
						if err != nil {
							return nil, err
						}
						data = append(data, raw...)
					}
					return data, nil
				})
			}
			if requirements && readErr == nil {
				models.CodexSystemRequirements, readErr = readCodexSystemRequirements(root)
			}
			return errors.Join(readErr, ctx.Err())
		})
		return models, err
	})
}

func readCodexSystemRequirements(root string) (*string, error) {
	raw, err := safepath.ReadFile(root, strings.TrimPrefix(agentnpm.CodexRequirementsPath, "/"), modelcatalog.ImageMetadataLimit)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	base := string(raw)
	return &base, nil
}

func captureRegisteredImageModels(ctx context.Context, records *modelcatalog.ImageSelections, image, platform string, refresh, requireCodex bool, capture func() (modelcatalog.ImageModels, error)) (*modelcatalog.PreparedModels, error) {
	if !refresh {
		if cached, ok := records.Lookup(image, platform); ok && (!requireCodex || cached != nil && cached.CodexRequirements) {
			return cached, nil
		}
		if requireCodex {
			saved, err := records.LookupRegistration(image, platform)
			if err != nil {
				return nil, fmt.Errorf("read registered model inputs: %w", err)
			}
			if saved != nil && saved.CodexSystemRequirements != nil {
				return saved.Prepared(platform), nil
			}
		}
	}
	models, err := capture()
	if err := errors.Join(err, ctx.Err()); err != nil {
		return nil, err
	}
	if err := records.Register(image, platform, models); err != nil {
		return nil, fmt.Errorf("register prepared model inputs: %w", err)
	}
	return models.Prepared(platform), nil
}

func readImageModels(root, platform string, codex, agy bool) (modelcatalog.ImageModels, error) {
	var models modelcatalog.ImageModels
	var readErr error
	read := func(path string) []byte {
		raw, err := safepath.ReadFile(root, strings.TrimPrefix(path, "/"), modelcatalog.ImageMetadataLimit)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			readErr = errors.Join(readErr, err)
		}
		return raw
	}
	if codex {
		if version, err := modelcatalog.InstalledVersion(read(agentnpm.PackageJSON(agentnpm.CodexPackage))); err == nil {
			models.CodexVersion = version
			if captured, err := modelcatalog.InstalledVersion(read(agentnpm.CodexCaptureManifest)); err == nil && captured == version {
				models.Codex, _ = modelcatalog.NormalizeCodex(read(agentnpm.CodexArtifact), version, platform)
			}
		}
	}
	if agy {
		release, err := nativerelease.Lookup("antigravity")
		if err != nil {
			return models, errors.Join(readErr, err)
		}
		models.AgyVersion, _ = modelcatalog.InstalledVersion(read(release.MetadataPath()))
	}
	return models, readErr
}

// Missing or unusable captures supply no names. Never ignore an unsafe
// file or follow a link when looking at an image supplied by a user.
func readOpenCodeModels(root, platform string) (*modelcatalog.OpenCodeCatalog, error) {
	read := func(path string) ([]byte, error) {
		data, err := safepath.ReadFile(root, strings.TrimPrefix(path, "/"), modelcatalog.ImageMetadataLimit)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return data, err
	}
	raw, err := read(modelcatalog.OpenCodeArtifact)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	packageJSON, err := read(agentnpm.PackageJSON(modelcatalog.OpenCodePackage))
	if err != nil {
		return nil, err
	}
	version, err := modelcatalog.InstalledVersion(packageJSON)
	if err != nil {
		return nil, nil
	}
	table, _ := modelcatalog.DecodeOpenCodeCapture(raw, version, platform)
	return table, nil
}
