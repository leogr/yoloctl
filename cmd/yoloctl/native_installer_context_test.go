package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/workercheckpoint"
)

// feature show displays agy's recipe and feature copy saves it, as before
// the installer port.
func TestAgyFeatureShowsAndCopies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f, err := features.Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeFeatureShowJSON(&out, f, true); err != nil {
		t.Fatal(err)
	}
	var view struct{ Install struct{ Dockerfile string } }
	if err := json.Unmarshal(out.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !nativerelease.NeedsInstaller(view.Install.Dockerfile) {
		t.Fatalf("feature show agy: %q", view.Install.Dockerfile)
	}
	out.Reset()
	if err := writeFeatureShow(&out, "agy"); err != nil || !strings.Contains(out.String(), nativerelease.InstallerContextFile) {
		t.Fatalf("feature show agy text: %v\n%s", err, out.String())
	}
	if err := copyFeature("agy", "team-agy"); err != nil {
		t.Fatal(err)
	}
	copied, err := features.Lookup("team-agy")
	if err != nil || copied.Install == nil || copied.Install.Dockerfile != f.Install.Dockerfile {
		t.Fatalf("copied agy recipe: %+v, %v", copied.Install, err)
	}
}

// A prepared agy recipe crosses the worker checkpoint with the installer's
// digest, not its bytes, so a 1 MiB OCI context file still fits, as on the
// base. The controller adds the bytes when it writes the build context.
func TestPreparedAgyRecipeLeavesRoomForOCIContext(t *testing.T) {
	installer, err := browserbridge.NativeReleaseInstaller()
	if err != nil {
		t.Skip("run make browser-embed to package the native installer")
	}
	prepared, err := agentboximage.PrepareComposed(t.Context(), agentboximage.RefAgentbox, []string{"agy"}, agentboximage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	recipe := prepared.Recipe
	recipe.BaseDigest, recipe.Platform = "sha256:"+strings.Repeat("a", 64), "linux/amd64"
	if recipe.Files == nil {
		recipe.Files = map[string][]byte{}
	}
	recipe.Files["oci/0/tool"] = make([]byte, 1<<20)
	if _, err := recipe.Identity(); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(controller.ImageRequest{Action: "acquire", Recipe: recipe})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("installer %d bytes; acquire request %d of %d bytes", len(installer), len(body), workercheckpoint.MaxFrame)
	// Base64 of the OCI file, plus room for the Dockerfile and the JSON.
	budget := (1<<20)*4/3 + 64<<10
	if len(body) > workercheckpoint.MaxFrame || len(body) > budget {
		t.Fatalf("acquire request of %d bytes carries more than the OCI file", len(body))
	}
}
