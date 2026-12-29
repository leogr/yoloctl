package controller

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/containerd/errdefs"
	"github.com/distribution/reference"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/imagename"
	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// inputStore names the content store that serves a build its local images.
const inputStore = "yoloctl-inputs"

// registryRefusal ends a registry lookup for an image yoloctl builds itself.
func registryRefusal(name string) error {
	return fmt.Errorf("image %s is built in this space and never comes from a registry", name)
}

// contextName is the key under which BuildKit's frontend looks up the named
// context of an image or a stage.
func contextName(ref string) (string, error) {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(reference.FamiliarString(named), ":latest"), nil
}

// inputContext binds a named context to one image in the build's input store.
func inputContext(target string) string { return "oci-layout://" + inputStore + "@" + target }

// retainInputs puts every input of r that lies in this VM under the job's
// lease, and marks those the build reads from there. An external image that
// does not lie here keeps its registry address with the exact digest.
func (b *NativeImageBackend) retainInputs(ctx context.Context, lease leases.Lease, r ImageRecipe) ([]imagejob.ImageInput, error) {
	inputs := append([]imagejob.ImageInput(nil), r.Images...)
	if len(inputs) == 0 && r.BaseReference != "" && r.BaseReference != "scratch" {
		canonical, err := imagejob.CanonicalReference(r.BaseReference)
		if err != nil {
			return nil, err
		}
		inputs = []imagejob.ImageInput{{Reference: canonical, Source: r.BaseReference, Digest: r.BaseDigest, Platform: r.Platform}}
	}
	uses := map[string]int{}
	for _, input := range inputs {
		uses[input.Reference]++
	}
	for i, input := range inputs {
		// The lease holds the content of this space's own platform only. For
		// another one an external image keeps its registry address; one of ours
		// has no other source.
		own := imagename.Reserved(input.Reference)
		native := uses[input.Reference] == 1 && input.Platform == r.Platform
		if own && !native {
			return nil, &ImageBuildFailure{Cause: fmt.Errorf("image %s is available only for %s in this space", input.Reference, r.Platform)}
		}
		source := input.Source
		if source == "" {
			source = input.Reference
		}
		name, err := canonicalImage(source)
		if err != nil {
			return nil, err
		}
		image, err := b.Containerd.ImageService().Get(ctx, name)
		switch {
		case errdefs.IsNotFound(err) && own:
			return nil, registryRefusal(input.Reference)
		case errdefs.IsNotFound(err):
			continue
		case err != nil:
			return nil, err
		case image.Target.Digest.String() != input.Digest && own:
			return nil, fmt.Errorf("image %s changed while its build was prepared; run the command again", input.Reference)
		case image.Target.Digest.String() != input.Digest:
			// The requested registry index may differ from a native-only
			// local tag. The source policy still requires the exact digest.
			continue
		}
		if err := b.walkPin(ctx, lease, image.Target, true); err != nil {
			return nil, err
		}
		inputs[i].Retained = native
	}
	return inputs, nil
}

// buildInputs lets a build read the image content its own lease holds, and
// nothing else. BuildKit calls it through the build's session, so each call
// selects our containerd namespace itself.
type buildInputs struct {
	store content.Store
	kept  map[digest.Digest]bool
}

func (b *NativeImageBackend) buildInputs(ctx context.Context, lease leases.Lease) (buildInputs, error) {
	resources, err := b.Containerd.LeasesService().ListResources(ctx, lease)
	if err != nil {
		return buildInputs{}, err
	}
	kept := map[digest.Digest]bool{}
	for _, resource := range resources {
		if resource.Type == "content" {
			kept[digest.Digest(resource.ID)] = true
		}
	}
	return buildInputs{store: b.Containerd.ContentStore(), kept: kept}, nil
}

func (s buildInputs) check(d digest.Digest) error {
	if !s.kept[d] {
		return fmt.Errorf("content %s is not an input of this build: %w", d, errdefs.ErrNotFound)
	}
	return nil
}

func (s buildInputs) Info(ctx context.Context, d digest.Digest) (content.Info, error) {
	if err := s.check(d); err != nil {
		return content.Info{}, err
	}
	return s.store.Info(imageContext(ctx), d)
}

func (s buildInputs) ReaderAt(ctx context.Context, desc ocispec.Descriptor) (content.ReaderAt, error) {
	if err := s.check(desc.Digest); err != nil {
		return nil, err
	}
	return s.store.ReaderAt(imageContext(ctx), desc)
}

var errBuildInputs = errors.Join(errors.New("a build only reads its input images by digest"), errdefs.ErrPermissionDenied)

func (buildInputs) Update(context.Context, content.Info, ...string) (content.Info, error) {
	return content.Info{}, errBuildInputs
}
func (buildInputs) Walk(context.Context, content.WalkFunc, ...string) error { return errBuildInputs }
func (buildInputs) Delete(context.Context, digest.Digest) error             { return errBuildInputs }
func (buildInputs) Status(context.Context, string) (content.Status, error) {
	return content.Status{}, errBuildInputs
}
func (buildInputs) ListStatuses(context.Context, ...string) ([]content.Status, error) {
	return nil, errBuildInputs
}
func (buildInputs) Abort(context.Context, string) error { return errBuildInputs }
func (buildInputs) Writer(context.Context, ...content.WriterOpt) (content.Writer, error) {
	return nil, errBuildInputs
}
