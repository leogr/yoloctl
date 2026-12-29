package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/imagejob"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestImagePrepareHostCLI(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	saveSpaceLookupFixture(t, "lab")
	oldLookup := controllerSpaceLookup
	t.Cleanup(func() { controllerSpaceLookup = oldLookup })
	lookups := 0
	controllerSpaceLookup = func(_ context.Context, space string) (vmhost.Instance, bool, error) {
		lookups++
		return vmhost.Instance{Name: space, Status: "Stopped"}, true, nil
	}
	var output bytes.Buffer
	run := func(args ...string) error {
		cmd := newClientRootCmd()
		cmd.SetOut(&output)
		cmd.SetErr(io.Discard)
		cmd.SetArgs(append([]string{"image", "prepare", "--space", "lab"}, args...))
		return cmd.ExecuteContext(t.Context())
	}
	if err := run("--help"); err != nil || !strings.Contains(output.String(), "image prepare writer --space lab") {
		t.Fatalf("help = %s, %v", &output, err)
	}
	for _, args := range [][]string{{"writer", "another"}, {"../writer"}, {"--agent", "claude"}} {
		if err := run(args...); err == nil || lookups != 0 {
			t.Fatalf("invalid args %q reached the controller: %v", args, err)
		}
	}
	var stopped vmapi.SpaceStoppedError
	if err := run("writer"); !errors.As(err, &stopped) || lookups != 1 {
		t.Fatalf("stopped space: %v, %d lookups", err, lookups)
	}
	req := controller.Request{ID: "image-prepare-fixture", Method: "image.prepare", Space: "lab", Args: []string{"writer"}, Dash: -1}
	if err := controller.Authorize(controller.Principal{Box: "operator", Incarnation: "fixture"}, req, "lab", controllerOperations); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("operator admission: %v", err)
	}
}

func prepareBoxFixture(t *testing.T, image string, features ...string) *agentbox.Config {
	t.Helper()
	cfg := &agentbox.Config{Name: "writer", Space: "lab", Agent: "none", Account: "none", Image: image,
		Workdir: agentbox.NewEphemeralWorkdir(), Features: features}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestImagePrepareDeclarationErrors(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	prepareBoxFixture(t, "local/base:one")
	_, err := renderImagePreparation("lab", "missing")
	if !IsUserError(err) || !strings.Contains(err.Error(), `box "missing" has no declaration in space "lab"`) || !strings.Contains(err.Error(), "yoloctl box list --space lab") {
		t.Fatalf("missing leaf: %v", err)
	}
	path, err := layout.BoxPath("lab", "writer")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("unknown_field: broken\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := renderImagePreparation("lab", "writer"); err == nil || !strings.Contains(err.Error(), "unknown_field") {
		t.Fatalf("malformed declaration: %v", err)
	}
	if err := os.Rename(filepath.Dir(path), filepath.Dir(path)+".unavailable"); err != nil {
		t.Fatal(err)
	}
	if _, err := renderImagePreparation("lab", "writer"); IsUserError(err) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing declaration store: %v", err)
	}
}

func TestImagePrepareRecipeParity(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, tc := range []struct {
		name, image, agent, account string
		features                    []string
		privileged                  bool
	}{
		{name: "managed base", image: agentboximage.RefAgentbox},
		{name: "policy only", image: agentboximage.RefAgentbox, features: []string{"pypi"}},
		{name: "Claude with extras", image: agentboximage.RefAgentbox, agent: "claude", account: "work", features: []string{"go", "github"}},
		{name: "native installer", image: agentboximage.RefAgentbox, agent: "agy", account: "work"},
		{name: "privileged setup", image: agentboximage.RefAgentbox, privileged: true},
		{name: "custom base", image: "local/base:one"},
		{name: "custom composition", image: "local/base:one", features: []string{"go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.agent == "agy" {
				if _, err := browserbridge.NativeReleaseInstaller(); err != nil {
					t.Skip("run make browser-embed to package the native installer")
				}
			}
			cfg := prepareBoxFixture(t, tc.image, tc.features...)
			if tc.agent != "" {
				cfg.Agent, cfg.Account = tc.agent, tc.account
			}
			cfg.Privileged = tc.privileged
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			rendered, err := renderImagePreparation(cfg.Space, cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := rendered.BuildContext(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			drift, _, err := agentbox.ResolvedImage(cfg)
			if err != nil || prepared.DesiredRef != drift {
				t.Fatalf("image prepare selected %q, drift selected %q: %v", prepared.DesiredRef, drift, err)
			}
			candidates, err := agentbox.RuntimeFeatures(cfg)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := cfg.FeaturePlan()
			if err != nil {
				t.Fatal(err)
			}
			creation, err := agentboximage.PrepareComposed(t.Context(), cfg.Image, candidates, agentboximage.Options{FeaturePlan: plan})
			if err != nil || !sameContext(prepared, creation) || prepared.Recipe.Force {
				t.Fatalf("image prepare and creation recipes differ: %v", err)
			}
			if tc.agent == "agy" && prepared.Recipe.NativeReleaseInstaller != browserbridge.NativeReleaseInstallerDigest() {
				t.Fatal("image preparation omitted the packaged native installer digest")
			}
		})
	}
}

func lockImagePrepareFeature(t *testing.T, cfg *agentbox.Config) *atomic.Int32 {
	t.Helper()
	const metadata = `{"id":"fixture","version":"1.0.0","options":{"mode":{"type":"string","default":"default"}}}`
	var archive bytes.Buffer
	tarWriter := tar.NewWriter(&archive)
	for name, content := range map[string]string{"devcontainer-feature.json": metadata, "install.sh": "#!/bin/sh\nexit 0\n"} {
		if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tarWriter, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	layer := ocifeature.Descriptor{MediaType: "application/vnd.devcontainers.layer.v1+tar", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(archive.Bytes())), Size: int64(archive.Len())}
	manifest := fmt.Sprintf(`{"schemaVersion":2,"config":{"mediaType":"application/vnd.devcontainers"},"layers":[{"mediaType":%q,"digest":%q,"size":%d}]}`, layer.MediaType, layer.Digest, layer.Size)
	manifestDigest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(manifest)))
	downloads := new(atomic.Int32)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unlock, err := spacelock.TryAcquire(r.Context(), cfg.Space, true)
		if err != nil {
			t.Error("OCI download did not release the space guard", err)
			http.Error(w, "space guard held", http.StatusInternalServerError)
			return
		}
		defer unlock()
		downloads.Add(1)
		switch r.URL.Path {
		case "/v2/features/fixture/manifests/" + manifestDigest:
			_, _ = io.WriteString(w, manifest)
		case "/v2/features/fixture/blobs/" + layer.Digest:
			_, _ = w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	http.DefaultTransport = server.Client().Transport
	ref := strings.TrimPrefix(server.URL, "https://") + "/features/fixture:1"
	cfg.Features = []string{ref}
	cfg.FeatureOptions = map[string]map[string]string{ref: {"mode": "locked-value"}}
	cfg.FeatureLocks = []ocifeature.Lock{{Ref: ref, Digest: manifestDigest, Layer: layer, Metadata: metadata}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	return downloads
}

func TestImagePrepareDeferredGate(t *testing.T) {
	refused := errors.New("test refusal")
	for _, tc := range []struct {
		name, box, image, refusal string
		features                  []string
		cold, oci                 bool
		change                    string
		wantJobs                  int
	}{
		{name: "bare retain", wantJobs: 1},
		{name: "named retain", box: "writer", image: "local/base:one", features: []string{"go"}, wantJobs: 1},
		{name: "bare build", cold: true, wantJobs: 1},
		{name: "custom pull", box: "writer", image: "local/base:one", cold: true, wantJobs: 1},
		{name: "custom composition", box: "writer", image: "local/base:one", features: []string{"go"}, cold: true, wantJobs: 1},
		{name: "locked OCI context", box: "writer", image: "local/base:one", cold: true, oci: true, wantJobs: 1},
		{name: "managed composition", box: "writer", features: []string{"go"}, cold: true, wantJobs: 2},
		{name: "held desired before preparation", refusal: "check-desired"},
		{name: "invalid local target", refusal: "resolve-local"},
		{name: "denied apply", box: "writer", features: []string{"go"}, cold: true, refusal: "gate", wantJobs: 2},
		{name: "held base at expansion", box: "writer", features: []string{"go"}, cold: true, refusal: "expand", wantJobs: 2},
		{name: "new recipe with base now present", box: "writer", features: []string{"go"}, cold: true, change: "edit", wantJobs: 3},
		{name: "deleted during preparation", box: "writer", features: []string{"go"}, cold: true, change: "delete", wantJobs: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("YOLOCTL_HOME", t.TempDir())
			f := newNativeWorkerImageFixture(t)
			f.missing, f.allowBuild = tc.cold, tc.cold
			if tc.refusal == "resolve-local" {
				f.localErr = refused
			}
			basePresent := false
			var cfg *agentbox.Config
			if tc.box != "" {
				base := tc.image
				if base == "" {
					base = agentboximage.RefAgentbox
				}
				cfg = prepareBoxFixture(t, base, tc.features...)
			}
			var downloads *atomic.Int32
			if tc.oci {
				downloads = lockImagePrepareFeature(t, cfg)
			}
			current, err := renderImagePreparation("lab", tc.box)
			if err != nil {
				t.Fatal(err)
			}
			desired := current.Rendered.DesiredRef
			f.afterAcquire = func() {
				unlock, err := spacelock.TryAcquire(t.Context(), "lab", true)
				if err != nil {
					t.Fatal("image acquisition did not release the space guard", err)
				}
				defer unlock()
				if len(f.recipes) != 2 {
					return
				}
				switch tc.change {
				case "edit":
					cfg.Features = []string{"github"}
					if err := cfg.Save(); err != nil {
						t.Fatal(err)
					}
					desired, _, err = agentbox.ResolvedImage(cfg)
					if err != nil {
						t.Fatal(err)
					}
					basePresent = true
				case "delete":
					if err := cfg.Delete(); err != nil {
						t.Fatal(err)
					}
				}
			}
			var checks []string
			gates := 0
			recorder := &imagePublicationRecorder{}
			if tc.refusal == "expand" {
				recorder.err = refused
			}
			f.state.call = func(ctx context.Context, r controller.ImageRequest) (controller.ImageReply, error) {
				f.executing = spaceOperationHeld(ctx)
				if basePresent && r.Action == "resolve-local" && r.Reference == agentboximage.RefAgentbox {
					target := f.target
					return controller.ImageReply{LocalTarget: &target, Digest: target.Digest, Platform: f.platform}, nil
				}
				switch r.Action {
				case "check-desired":
					if !f.executing || gates != 0 {
						t.Fatal("desired-image check ran outside the locked preflight")
					}
					checks = append(checks, r.Reference)
					if tc.refusal == "check-desired" {
						return controller.ImageReply{}, refused
					}
					return controller.ImageReply{}, nil
				case "preparing":
					if r.Box != tc.box {
						t.Fatalf("preparing progress uses box %q, want %q", r.Box, tc.box)
					}
				case "publish":
					if gates != 1 || len(recorder.writes) == 0 {
						t.Fatal("image published before apply and footprint expansion")
					}
				}
				return f.call(ctx, r)
			}
			ctx := context.WithValue(t.Context(), controllerRequestKey{}, "image-prepare-fixture")
			ctx = controller.WithEffectRecorder(ctx, recorder)
			ctx = controller.WithEffectGate(ctx, func(ctx context.Context, intent controller.EffectIntent) error {
				gates++
				var reads []controller.Resource
				if tc.box != "" {
					reads = append(reads, boxResource(tc.box))
				}
				writes := []controller.Resource{{Kind: controller.ResourceImages, Name: desired}}
				if !spaceOperationHeld(ctx) || intent.Scope == nil || intent.Scope.Global || !slices.Equal(intent.Scope.Reads, reads) || !slices.Equal(intent.Scope.Writes, writes) {
					t.Fatalf("incorrect locked footprint: %+v", intent.Scope)
				}
				if tc.refusal == "gate" {
					return refused
				}
				return nil
			})
			args := []string{"image", "prepare", "--space", "lab"}
			if tc.box != "" {
				args = append(args, tc.box)
			}
			req := controller.Request{ID: "image-prepare-fixture", Method: "image.prepare", Space: "lab", Dash: -1}
			err = runPreparedControllerWorker(ctx, controller.WorkerInput{Request: req}, f.state, func(ctx context.Context, _ controller.WorkerInput) error {
				cmd := newRootCmd()
				cmd.SilenceErrors = true
				cmd.SetArgs(args)
				return cmd.ExecuteContext(ctx)
			})
			if len(f.recipes) != tc.wantJobs {
				t.Fatalf("got %d jobs, want %d: %v (%v)", len(f.recipes), tc.wantJobs, err, f.actions)
			}
			if tc.refusal != "" || tc.change == "delete" {
				if len(f.publications) != 0 || tc.refusal != "" && !errors.Is(err, refused) || tc.change == "delete" && !IsUserError(err) {
					t.Fatalf("refusal was lost or published an image: %v, %v", err, f.publications)
				}
				if (tc.refusal == "check-desired" || tc.refusal == "resolve-local" || tc.change == "delete") && gates != 0 {
					t.Fatal("entered apply after a preflight refusal")
				}
				return
			}
			if err != nil || gates != 1 || len(checks) != 2 && tc.change != "edit" {
				t.Fatalf("normal apply: %v, %d gates, checks %v", err, gates, checks)
			}
			var expected []string
			if tc.cold {
				if len(tc.features) != 0 && tc.image == "" && tc.change == "" {
					expected = append(expected, agentboximage.RefAgentbox)
				}
				expected = append(expected, desired)
			} else if f.recipes[0].Builder != imagejob.LocalRetainBuilder {
				t.Fatal("local image was not retained", f.recipes[0].Builder)
			}
			if !slices.Equal(f.publications, expected) {
				t.Fatalf("publications %v, want %v", f.publications, expected)
			}
			var writes []controller.Resource
			for _, ref := range expected {
				writes = append(writes, controller.Resource{Kind: controller.ResourceImages, Name: ref})
			}
			if !slices.Equal(recorder.writes, writes) {
				t.Fatalf("expanded footprint %v, want %v", recorder.writes, writes)
			}
			if tc.oci {
				recipe := f.recipes[0]
				if downloads.Load() != 2 || string(recipe.Files["oci/0/install.sh"]) != "#!/bin/sh\nexit 0\n" || !bytes.Contains(recipe.Dockerfile, []byte("MODE='locked-value'")) {
					t.Fatalf("OCI plan did not survive revalidation: %d downloads, files %v", downloads.Load(), recipe.Files)
				}
			}
			if tc.change == "edit" && !slices.Equal(checks, []string{current.Rendered.DesiredRef, desired, desired}) {
				t.Fatalf("changed declaration was not rechecked: %v", checks)
			}
		})
	}
}
