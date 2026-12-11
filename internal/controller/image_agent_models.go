package controller

import (
	"context"
	"errors"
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
func (b *NativeImageBackend) preparedImageModels(ctx context.Context, pin PinnedImage, platform string, refresh bool) *modelcatalog.PreparedModels {
	plat, err := platforms.Parse(platform)
	if err != nil {
		return nil
	}
	plat = platforms.Normalize(plat)
	platform = platforms.Format(plat)
	ctx = leases.WithLease(imageContext(ctx), pin.Lease)
	return registeredImageModels(ctx, b.modelSelections, pin.Digest, platform, refresh, func() (modelcatalog.ImageModels, error) {
		var models modelcatalog.ImageModels
		name, err := canonicalImage(pin.Reference)
		if err != nil {
			return models, err
		}
		image, err := b.Containerd.ImageService().Get(ctx, name)
		if err != nil {
			return models, err
		}
		if image.Target.Digest.String() != pin.Digest {
			return models, errors.New("prepared model metadata image moved")
		}
		spec, err := cd.NewImageWithPlatform(b.Containerd, image, platforms.OnlyStrict(plat)).Spec(ctx)
		if err != nil {
			return models, err
		}
		codex := spec.Config.Labels[agentnpm.CodexCatalogLabel] == "1"
		agy := spec.Config.Labels[nativerelease.AgyVersionLabel] == "1"
		requirements := codex && spec.Config.Labels[agentnpm.CodexRequirementsLabel] == "1"
		if !codex && !agy {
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

func registeredImageModels(ctx context.Context, records *modelcatalog.ImageSelections, image, platform string, refresh bool, capture func() (modelcatalog.ImageModels, error)) *modelcatalog.PreparedModels {
	if !refresh {
		if cached, ok := records.Lookup(image, platform); ok {
			return cached
		}
	}
	models, err := capture()
	if err != nil || ctx.Err() != nil {
		return nil
	}
	if err := records.Register(image, platform, models); err != nil {
		return nil
	}
	return models.Prepared(platform)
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
