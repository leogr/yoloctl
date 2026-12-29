package controller

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/containerd/containerd/v2/core/content"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/containerd/v2/core/leases"
	"github.com/containerd/errdefs"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/imagename"
	digest "github.com/opencontainers/go-digest"
)

// countRegistryRequests replaces the network of the registry client: every
// attempt to reach any registry is counted and fails.
func countRegistryRequests(t *testing.T) *atomic.Int32 {
	t.Helper()
	var asked atomic.Int32
	refuse := func(transport *http.Transport) *http.Transport {
		transport.Proxy = nil
		transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
			asked.Add(1)
			return nil, errors.New("the test has no registry")
		}
		return transport
	}
	registry, signIn := newRegistryTransport, http.DefaultTransport
	newRegistryTransport = func() *http.Transport { return refuse(registry()) }
	http.DefaultTransport = refuse(signIn.(*http.Transport).Clone())
	t.Cleanup(func() { newRegistryTransport, http.DefaultTransport = registry, signIn })
	return &asked
}

func TestNoRegistryIsAskedForOurImages(t *testing.T) {
	asked := countRegistryRequests(t)
	f := newLocalRetainFixture(t, false, false)
	job := strings.Repeat("a", 64)
	calls := map[string]func(string) error{
		"resolve": func(ref string) error { _, _, err := f.backend.Resolve(t.Context(), ref); return err },
		"remote":  func(ref string) error { _, _, err := f.backend.ResolveRemote(t.Context(), ref); return err },
		"pull": func(ref string) error {
			r := recipe("pull")
			r.Builder, r.BaseReference, r.Dockerfile = "pull/1", ref, []byte("FROM "+ref)
			_, err := f.backend.Build(t.Context(), r, f.phase)
			return err
		},
	}
	for _, ref := range []string{
		imagename.Base, imagename.OldBase, "docker.io/" + imagename.OldBase, "index.docker.io/" + imagename.OldBase,
		"yoloctl/agentbox", "yoloctl/agentbox:mine", "localhost/yoloctl/agentbox:mine",
		imagename.Composed + ":0123456789ab", "yoloctl/agentbox-composed:0123456789ab",
		imagename.Prepared(job), "yoloctl/prepared/" + job,
		// The reference parser keeps the case of a host.
		"Localhost/yoloctl/agentbox:ubuntu-24.04", "Localhost/yoloctl/agentbox:mine", "LOCALHOST/yoloctl/prepared/" + job,
		"Docker.io/" + imagename.OldBase, "Docker.io/yoloctl/agentbox", "Index.docker.io/" + imagename.OldBase,
	} {
		for name, call := range calls {
			if err := call(ref); err == nil {
				t.Errorf("%s %s: found an image", name, ref)
			}
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d registry requests for our own images", n)
	}
	if f.leases.creates != 0 || f.images.creates != 0 {
		t.Fatal("a refused lookup left something behind")
	}
	// The counter works: any other image is still looked up, also in a
	// repository that only resembles ours.
	for _, ref := range []string{"yoloctl/other:one", "localhost/myrepo:base", "ghcr.io/yoloctl/agentbox:one"} {
		before := asked.Load()
		if err := calls["resolve"](ref); err == nil || asked.Load() == before {
			t.Errorf("%s was not looked up: %v", ref, err)
		}
	}
}

func TestIncompleteOwnImageCountsAsMissing(t *testing.T) {
	for _, ref := range []string{imagename.Base, "docker.io/" + imagename.OldBase, "docker.io/yoloctl/agentbox:mine"} {
		f := newLocalRetainFixture(t, true, false)
		f.images.values[ref] = images.Image{Name: ref, Target: f.target}
		if _, _, err := f.backend.ResolveLocal(t.Context(), ref); err != nil {
			t.Fatalf("%s is complete: %v", ref, err)
		}
		f.content.missing = f.layer.Digest
		if _, _, err := f.backend.ResolveLocal(t.Context(), ref); !errdefs.IsNotFound(err) {
			t.Errorf("%s without a layer = %v, want missing", ref, err)
		}
	}
}

func TestBuildReadsItsInputsFromItsOwnLease(t *testing.T) {
	asked := countRegistryRequests(t)
	f := newLocalRetainFixture(t, true, false)
	private := imagename.Prepared(strings.Repeat("b", 64)) + ":latest"
	f.images.values[private] = images.Image{Name: private, Target: f.target}
	r := recipe("inputs")
	_, platform, err := f.backend.ResolveLocal(t.Context(), private)
	if err != nil {
		t.Fatal(err)
	}
	r.Platform = platform
	r.Images = []imagejob.ImageInput{
		{Reference: "docker.io/" + imagename.OldBase, Source: private, Platform: platform, Digest: f.target.Digest.String()},
		{Reference: localRetainSource, Platform: platform, Digest: f.target.Digest.String()},
		{Reference: "docker.io/library/absent:latest", Platform: platform, Digest: r.BaseDigest},
	}
	ctx := imageContext(t.Context())
	lease, err := f.backend.Containerd.LeasesService().Create(ctx, leases.WithID("yoloctl-image-"+f.phase.JobID))
	if err != nil {
		t.Fatal(err)
	}
	inputs, err := f.backend.retainInputs(ctx, lease, r)
	if err != nil || !inputs[0].Retained || !inputs[1].Retained || inputs[2].Retained {
		t.Fatalf("inputs = %+v, %v", inputs, err)
	}
	if r.Images[0].Retained || f.images.creates != 0 {
		t.Fatal("retaining inputs changed the recipe or made another image name")
	}

	store, err := f.backend.buildInputs(ctx, lease)
	if err != nil {
		t.Fatal(err)
	}
	// BuildKit's session calls it without our containerd namespace.
	raw, err := content.ReadBlob(t.Context(), store, f.layer)
	if err != nil || string(raw) != "finite local image layer" {
		t.Fatalf("layer = %q, %v", raw, err)
	}
	if _, err := store.Info(t.Context(), f.target.Digest); err != nil {
		t.Fatal(err)
	}
	other := f.layer
	other.Digest = digest.Digest(r.BaseDigest)
	if _, err := store.ReaderAt(t.Context(), other); !errdefs.IsNotFound(err) {
		t.Fatalf("content outside the lease = %v", err)
	}
	if _, err := store.Writer(t.Context()); err == nil {
		t.Fatal("a build can write to the space's image store")
	}
	if err := store.Delete(t.Context(), f.layer.Digest); err == nil {
		t.Fatal("a build can delete from the space's image store")
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d registry requests", n)
	}
}

func TestOwnInputStopsTheBuildWhenItCannotBeBound(t *testing.T) {
	base := "docker.io/" + imagename.OldBase
	for _, mode := range []string{"absent", "changed", "platform"} {
		t.Run(mode, func(t *testing.T) {
			f := newLocalRetainFixture(t, false, false)
			f.images.values[base] = images.Image{Name: base, Target: f.target}
			r := recipe("own")
			input := imagejob.ImageInput{Reference: base, Platform: r.Platform, Digest: f.target.Digest.String()}
			switch mode {
			case "absent":
				delete(f.images.values, base)
			case "changed":
				input.Digest = r.BaseDigest
			case "platform":
				input.Platform = "linux/s390x"
			}
			r.Images = []imagejob.ImageInput{input}
			ctx := imageContext(t.Context())
			lease, err := f.backend.Containerd.LeasesService().Create(ctx, leases.WithID("yoloctl-image-"+f.phase.JobID))
			if err != nil {
				t.Fatal(err)
			}
			if inputs, err := f.backend.retainInputs(ctx, lease, r); err == nil {
				t.Fatalf("build goes on with %+v", inputs)
			}
		})
	}
}

// A recipe takes its platform from here and compares it with a Dockerfile's.
func TestResolvedPlatformIsTheOneRecipesCompare(t *testing.T) {
	f := newLocalRetainFixture(t, true, false)
	for _, ref := range []string{"scratch", localRetainSource} {
		if _, platform, err := f.backend.Resolve(t.Context(), ref); err != nil || platform != imagejob.NativePlatform() {
			t.Errorf("%s = %s, %v, want %s", ref, platform, err, imagejob.NativePlatform())
		}
	}
}
