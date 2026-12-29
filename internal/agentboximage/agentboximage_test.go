package agentboximage

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

func TestAgentboxContextExists(t *testing.T) {
	if _, err := assets.AgentboxContexts.ReadFile(agentboxContext + "/Dockerfile"); err != nil {
		t.Fatalf("base image context %q: %v", agentboxContext, err)
	}
}

// TestProfileNpmPackageMatchesFeature asserts every built-in agent profile's
// npm_package — the package `yoloctl agent update` / the runtime autoupdate
// refreshes — matches the npm package its CLI FEATURE installs into the
// feature-composed image. Drift would mean the composed image bakes one CLI but
// autoupdate refreshes a different one (the v2.x-claude class of silent bug).
//
// The build source of truth is the feature's Install, while the runtime-update
// source of truth is the profile's npm_package. The two agreeing is the
// invariant.
func TestProfileNpmPackageMatchesFeature(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profiles, err := agentprofile.All()
	if err != nil {
		t.Fatalf("agentprofile.All: %v", err)
	}
	for _, p := range profiles {
		if p.NpmPackage == "" {
			continue
		}
		// Inspect the actual recipe: a Dockerfile installer may pair npm with
		// image-owned configuration, just as an npm installer may
		// supply only the package. Both must install the update package.
		recipe, err := features.GenerateDockerfile(p.Image, p.RequiresFeatures)
		if err != nil {
			t.Fatalf("profile %q install recipe: %v", p.Name, err)
		}
		want := "npm install -g " + p.NpmPackage + "@latest --prefix=" + features.NPMGlobalPrefix + " "
		if !strings.Contains(recipe, want) {
			t.Errorf("profile %q npm_package %q has no matching latest npm install in requires_features %v; "+
				"the composed image and autoupdate would install different packages",
				p.Name, p.NpmPackage, p.RequiresFeatures)
		}
	}
}

func TestProfileNativeReleaseMatchesFeature(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	profiles, err := agentprofile.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range profiles {
		if p.NativeRelease == "" {
			continue
		}
		release, err := nativerelease.Lookup(p.NativeRelease)
		if err != nil {
			t.Fatal(err)
		}
		recipe, err := features.GenerateDockerfile(p.Image, p.RequiresFeatures)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(recipe, release.Dockerfile()) {
			t.Fatalf("profile %s installs a different native distribution from its updater", p.Name)
		}
	}
}

func TestNativeInstallerCrossesTheWorkerCheckpointAsADigest(t *testing.T) {
	if _, err := browserbridge.NativeReleaseInstaller(); err != nil {
		t.Skip("run make browser-embed to package the native installer")
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	agy, err := features.Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	agy.Name = "team-agy"
	if err := features.SaveUser(agy); err != nil {
		t.Fatal(err)
	}
	digest := browserbridge.NativeReleaseInstallerDigest()
	// The copy has another name; the recipe names the context file all the same.
	for _, name := range []string{"agy", "team-agy"} {
		candidates := []string{name}
		dockerfile, err := features.GenerateDockerfile(RefAgentbox, candidates)
		if err != nil {
			t.Fatal(err)
		}
		manual, named, err := FeatureBuildFiles(t.Context(), dockerfile, ocifeature.Plan{})
		if err != nil || named != digest || manual[nativerelease.InstallerContextFile] != nil {
			t.Fatalf("%s: manual context names %q (want %q), carries bytes %t: %v", name, named, digest, manual[nativerelease.InstallerContextFile] != nil, err)
		}
		// The prepared recipe crosses the worker checkpoint: digest only.
		prepared, err := PrepareComposed(t.Context(), RefAgentbox, candidates, Options{})
		if err != nil || prepared.Recipe.NativeReleaseInstaller != digest || prepared.Recipe.Files[nativerelease.InstallerContextFile] != nil ||
			!strings.Contains(string(prepared.Recipe.Dockerfile), nativerelease.DigestLine(digest)) {
			t.Fatalf("%s: prepared recipe: installer %q, bytes %t: %v", name, prepared.Recipe.NativeReleaseInstaller, prepared.Recipe.Files[nativerelease.InstallerContextFile] != nil, err)
		}
	}
}

// A refresh keeps the recipe, and with it the tag: only the build argument
// changes, before any installer runs. Download caches survive.
func TestRefreshKeepsTheManagedBaseRecipe(t *testing.T) {
	ordinary, err := PrepareManagedBase(false)
	if err != nil {
		t.Fatal(err)
	}
	refresh, err := PrepareManagedBase(true)
	if err != nil {
		t.Fatal(err)
	}
	dockerfile := string(refresh.Recipe.Dockerfile)
	if refresh.DesiredRef != RefAgentbox || !refresh.Recipe.Force || refresh.Recipe.NoCache || dockerfile != string(ordinary.Recipe.Dockerfile) {
		t.Fatal("refresh must replace the same tag from the same recipe and retain downloads")
	}
	if refresh.Recipe.Files["yoloctl-entrypoint.sh"] == nil || !strings.Contains(dockerfile, "FROM ubuntu:24.04") {
		t.Fatal("the embedded context is incomplete")
	}
	assertRefreshArgument(t, dockerfile)
}

func assertRefreshArgument(t *testing.T, dockerfile string) {
	t.Helper()
	arg := strings.Index(dockerfile, "\nARG "+imageRefreshArg+"\n")
	run := strings.Index(dockerfile, "\nRUN ")
	if arg < 0 || run <= arg || strings.Contains(dockerfile, "ENV "+imageRefreshArg) {
		t.Fatal("refresh ARG must precede installers without persisting runtime ENV")
	}
}
