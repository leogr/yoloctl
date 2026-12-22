package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

type gcFixture struct {
	images     []container.Image
	details    map[string]container.ImageDetails
	boxes      []container.Container
	containers map[string]*container.Details
	parents    map[string]string
	nativeRefs map[string]container.NativeImageReference
	fail       string
	failRemove string
	removed    []string
}

func (f *gcFixture) ImagesList(context.Context, string) ([]container.Image, error) {
	if f.fail == "images" {
		return nil, errors.New("images failed")
	}
	return f.images, nil
}
func (f *gcFixture) InspectImages(_ context.Context, refs []string) ([]container.ImageDetails, error) {
	var out []container.ImageDetails
	for _, ref := range refs {
		if f.fail == ref {
			return nil, errors.New("image disappeared")
		}
		out = append(out, f.details[ref])
	}
	return out, nil
}
func (f *gcFixture) ListAllFull(ctx context.Context) ([]container.Container, error) {
	return f.List(ctx, "")
}
func (f *gcFixture) List(_ context.Context, filter string) ([]container.Container, error) {
	if filter != "" {
		panic("must include non-yoloctl containers")
	}
	if f.fail == "containers" {
		return nil, errors.New("containers failed")
	}
	return f.boxes, nil
}
func (f *gcFixture) Inspect(_ context.Context, name string) (*container.Details, error) {
	if f.fail == name {
		return nil, errors.New("container disappeared")
	}
	return f.containers[name], nil
}
func (f *gcFixture) ImageRemove(_ context.Context, ref string) error {
	if ref == f.failRemove {
		return context.Canceled
	}
	f.removed = append(f.removed, ref)
	return nil
}

func (f *gcFixture) SnapshotParent(_ context.Context, name string) (string, error) {
	parent, ok := f.parents[name]
	if !ok {
		return "", errors.New("snapshot unavailable")
	}
	return parent, nil
}

func (f *gcFixture) NativeImageReferences(_ context.Context, id string) (container.NativeImageReference, error) {
	refs, ok := f.nativeRefs[id]
	if !ok || f.fail == id {
		return container.NativeImageReference{}, errors.New("native container identity unavailable")
	}
	return refs, nil
}

func imageGCFixture() *gcFixture {
	f := &gcFixture{details: map[string]container.ImageDetails{}, containers: map[string]*container.Details{}, parents: map[string]string{}}
	for n, tag := range []string{"desired", "actual", "base", "obsolete", "foreign"} {
		id := "sha256:" + strings.Repeat(string(rune('a'+n)), 64)
		ref := agentboximage.ComposedImageRepo + ":" + tag
		f.images = append(f.images, container.Image{Repository: agentboximage.ComposedImageRepo, Tag: tag, ID: id})
		d := container.ImageDetails{ID: id, RepoTags: []string{"docker.io/" + ref}}
		d.RootFS.Type = "layers"
		d.RootFS.Layers = []string{id} // distinct unpacked roots, one layer each
		d.RepoDigests = []string{"docker.io/" + agentboximage.ComposedImageRepo + "@sha256:" + strings.Repeat(string(rune('1'+n)), 64)}
		if tag != "foreign" {
			d.Config.Labels = map[string]string{"yoloctl.kind": "composed"}
		}
		f.details[ref] = d
	}
	f.boxes = []container.Container{{Name: "stopped-external"}}
	// A legacy inspect row without a recorded digest uses the mutable name
	// in both fields. The snapshot parent supplies its retention identity.
	f.containers["stopped-external"] = &container.Details{Image: "local/moved:latest", ImageID: "local/moved:latest"}
	f.parents["stopped-external"] = f.images[1].ID
	return f
}

func TestImagePruneUsesActualStoppedContainersAndDesiredBases(t *testing.T) {
	f := imageGCFixture()
	refs := []string{"docker.io/" + agentboximage.ComposedImageRepo + ":desired", agentboximage.ComposedImageRepo + ":base"}
	want := []string{agentboximage.ComposedImageRepo + ":obsolete"}
	var out bytes.Buffer
	if n, err := collectImages(t.Context(), f, refs, &out, true, slog.LevelInfo); err != nil || n != 0 || len(f.removed) != 0 || !strings.Contains(out.String(), "No images removed") {
		t.Fatalf("dry run: %d, %v, %v, %s", n, err, f.removed, out.String())
	}
	if n, err := collectImages(t.Context(), f, refs, io.Discard, false, slog.LevelInfo); err != nil || n != 1 || !reflect.DeepEqual(f.removed, want) {
		t.Fatalf("prune: %d, %v, %v", n, err, f.removed)
	}
}

func TestImagePruneInventoryFailureRemovesNothing(t *testing.T) {
	for _, fail := range []string{"containers", "images", "stopped-external", agentboximage.ComposedImageRepo + ":foreign", "missing identity", "malformed list"} {
		t.Run(fail, func(t *testing.T) {
			f := imageGCFixture()
			f.fail = fail
			if fail == "missing identity" {
				f.containers["stopped-external"].ImageID = ""
				delete(f.parents, "stopped-external")
			}
			if fail == "malformed list" {
				f.images = append(f.images, container.Image{})
			}
			if _, err := collectImages(t.Context(), f, nil, io.Discard, false, slog.LevelInfo); err == nil || len(f.removed) != 0 {
				t.Fatalf("unsafe prune: %v, %v", err, f.removed)
			}
		})
	}
}

func TestImagePruneResolvesExternalAliases(t *testing.T) {
	f := imageGCFixture()
	alias := container.Image{Repository: "local/saved", Tag: "latest", ID: f.images[3].ID}
	f.images = append(f.images, alias)
	// nerdctl inspect returns just the inspected tag, not all aliases.
	detail := f.details[agentboximage.ComposedImageRepo+":obsolete"]
	detail.RepoTags = []string{"local/saved:latest"}
	f.details["local/saved:latest"] = detail
	refs := []string{agentboximage.ComposedImageRepo + ":desired", agentboximage.ComposedImageRepo + ":base", "local/saved"}
	if n, err := collectImages(t.Context(), f, refs, io.Discard, false, slog.LevelInfo); err != nil || n != 0 {
		t.Fatalf("lost desired alias: %d, %v, %v", n, err, f.removed)
	}
}

func TestImagePruneNerdctl24UsesRecordedManifestDigest(t *testing.T) {
	f := imageGCFixture()
	f.containers["stopped-external"].ImageID = "sha256:" + strings.Repeat("2", 64)
	f.parents = nil // the digest path must not need a snapshot lookup
	refs := []string{agentboximage.ComposedImageRepo + ":desired", agentboximage.ComposedImageRepo + ":base"}
	if n, err := collectImages(t.Context(), f, refs, io.Discard, false, slog.LevelInfo); err != nil || n != 1 || f.removed[0] != agentboximage.ComposedImageRepo+":obsolete" {
		t.Fatalf("nerdctl 2.4 digest retention: %d %v %v", n, err, f.removed)
	}
}

func TestImagePruneSkipsUntaggedEntries(t *testing.T) {
	f := imageGCFixture()
	f.images = append(f.images, container.Image{Repository: "<none>", Tag: "<none>", ID: "dangling"})
	if _, err := collectImages(t.Context(), f, nil, io.Discard, true, slog.LevelInfo); err != nil {
		t.Fatal(err)
	}
}

func TestImagePruneUnnamedContainerIdentifiesBlocker(t *testing.T) {
	f := imageGCFixture()
	f.boxes = append(f.boxes, container.Container{ID: "external-id"})
	if _, err := collectImages(t.Context(), f, nil, io.Discard, false, slog.LevelInfo); err == nil || !strings.Contains(err.Error(), "external-id") || len(f.removed) != 0 {
		t.Fatalf("unnamed container: %v; removed %v", err, f.removed)
	}
}

func TestImagePruneLegacyCandidateUsesExistingProtectionInventory(t *testing.T) {
	for _, protected := range []string{"none", "declaration", "container", "foreign alias", "inventory failure"} {
		t.Run(protected, func(t *testing.T) {
			defer bindCLITestLogger(t, io.Discard)()
			alias := "yoloctl/prepared/" + strings.Repeat("a", 64)
			other := "yoloctl/prepared/" + strings.Repeat("b", 64)
			id := "sha256:" + strings.Repeat("c", 64)
			f := &gcFixture{details: map[string]container.ImageDetails{}, containers: map[string]*container.Details{}, parents: map[string]string{}}
			for _, name := range []string{alias, other} {
				ref := name + ":latest"
				f.images = append(f.images, container.Image{Repository: name, Tag: "latest", ID: id})
				f.details[ref] = container.ImageDetails{ID: id, RepoTags: []string{ref}}
			}
			// The unrelated prepared alias uses another image, so it neither becomes
			// eligible nor independently protects the candidate under test.
			d := f.details[other+":latest"]
			d.ID = "sha256:" + strings.Repeat("d", 64)
			f.details[other+":latest"] = d
			var refs []string
			switch protected {
			case "declaration":
				refs = []string{alias}
			case "container":
				f.boxes = []container.Container{{Name: "external-stopped"}}
				f.containers["external-stopped"] = &container.Details{Image: alias, ImageID: id}
			case "foreign alias":
				refs = []string{"private/keep:latest"}
				f.images = append(f.images, container.Image{Repository: "private/keep", Tag: "latest", ID: id})
				f.details["private/keep:latest"] = container.ImageDetails{ID: id, RepoTags: []string{"private/keep:latest"}}
			case "inventory failure":
				f.fail = "containers"
			}
			_, err := collectImages(t.Context(), f, refs, io.Discard, false, slog.LevelInfo, alias)
			if protected == "inventory failure" {
				if err == nil {
					t.Fatal("ignored inventory failure")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if protected == "none" {
				if !reflect.DeepEqual(f.removed, []string{alias + ":latest"}) {
					t.Fatal(f.removed)
				}
			} else if len(f.removed) != 0 {
				t.Fatal("removed protected alias", f.removed)
			}
		})
	}
}

func TestImageCleanupReportsRemovedRefAtTheCallersLevel(t *testing.T) {
	for _, test := range []struct {
		name      string
		level     slog.Level
		verbosity prettylog.Verbosity
		showRef   bool
	}{
		{"automatic at info", slog.LevelDebug, prettylog.Normal, false},
		{"automatic at debug", slog.LevelDebug, prettylog.Trace, true},
		{"explicit at info", slog.LevelInfo, prettylog.Normal, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := imageGCFixture()
			repo := agentboximage.ComposedImageRepo
			f.failRemove = repo + ":obsolete"
			var output bytes.Buffer
			logger := prettylog.New(&output, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: test.verbosity})
			defer logging.SetLogger(logger)()
			n, err := collectImages(t.Context(), f, []string{repo + ":base"}, io.Discard, false, test.level)
			if closeErr := logger.Close(); closeErr != nil {
				t.Fatal(closeErr)
			}
			if n != 1 || !reflect.DeepEqual(f.removed, []string{repo + ":desired"}) ||
				!errors.Is(err, context.Canceled) || err.Error() != "remove image "+f.failRemove+": context canceled" {
				t.Fatalf("partial removal = %d, %v, %v", n, f.removed, err)
			}
			if got := strings.Contains(output.String(), "removed unreferenced composed image "+repo+":desired"); got != test.showRef {
				t.Fatalf("per-image log = %q, want removed ref visible: %v", output.String(), test.showRef)
			}
		})
	}
}

func TestImagePruneUnnamedContainerNativeReferences(t *testing.T) {
	const id = "0tk329eehy2mkaxbroovfu8hk"
	obsolete := agentboximage.ComposedImageRepo + ":obsolete"
	manifestDigest := "sha256:" + strings.Repeat("4", 64)
	for _, tc := range []struct {
		name                  string
		image, digest, parent string
		hasSnapshot, scratch  bool
		unavailable           bool
		wantRemoved           bool
		wantErr               bool
	}{
		{name: "executor without references", wantRemoved: true},
		{name: "image consumer", image: obsolete},
		{name: "snapshot consumer", parent: "sha256:" + strings.Repeat("d", 64), hasSnapshot: true},
		{name: "mutable image with snapshot", image: "local/moved:latest", parent: "sha256:" + strings.Repeat("d", 64), hasSnapshot: true},
		{name: "recorded digest only", digest: manifestDigest},
		{name: "mutable image with recorded digest", image: "local/moved:latest", digest: manifestDigest},
		{name: "scratch snapshot", image: "local/moved:latest", hasSnapshot: true, scratch: true},
		{name: "failed exact inspection", unavailable: true, wantErr: true},
		{name: "unknown parent", parent: "unknown", hasSnapshot: true, wantErr: true},
		{name: "invalid recorded digest", digest: "unknown", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := imageGCFixture()
			f.boxes = append(f.boxes, container.Container{ID: id})
			if tc.scratch {
				image := f.details[obsolete]
				image.RootFS.Layers = nil
				f.details[obsolete] = image
			}
			if !tc.unavailable {
				refs := container.NativeImageReference{Image: tc.image, Digest: tc.digest}
				if tc.hasSnapshot {
					refs.SnapshotParent = &tc.parent
				}
				f.nativeRefs = map[string]container.NativeImageReference{id: refs}
			}
			refs := []string{agentboximage.ComposedImageRepo + ":desired", agentboximage.ComposedImageRepo + ":base"}
			n, err := collectImages(t.Context(), f, refs, io.Discard, false, slog.LevelInfo)
			if (err != nil) != tc.wantErr {
				t.Fatalf("cleanup error = %v, want error %v", err, tc.wantErr)
			}
			var want []string
			if tc.wantRemoved {
				want = []string{obsolete}
			}
			if n != len(want) || !reflect.DeepEqual(f.removed, want) {
				t.Fatalf("removed %d %v, want %v", n, f.removed, want)
			}
		})
	}
}
