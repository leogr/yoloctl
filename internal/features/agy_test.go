package features

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
)

// The agy recipe is static text, so it can be shown and copied. The rendered
// image records the selected installer wherever a recipe names its context
// file, so a copy under another name builds with it too.
func TestNativeInstallerDigestFollowsTheContextFileNotTheName(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	agy, err := Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	if !nativerelease.NeedsInstaller(agy.Install.Dockerfile) {
		t.Fatalf("agy's public recipe does not name the installer: %q", agy.Install.Dockerfile)
	}
	agy.Name = "team-agy"
	if err := SaveUser(agy); err != nil {
		t.Fatal(err)
	}
	line := nativerelease.DigestLine(browserbridge.NativeReleaseInstallerDigest())
	for _, name := range []string{"agy", "team-agy"} {
		dockerfile, err := GenerateDockerfile("base", []string{name})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(dockerfile, line) != 1 {
			t.Fatalf("%s: rendered recipe lacks one installer digest line:\n%s", name, dockerfile)
		}
	}
	dockerfile, err := GenerateDockerfile("base", []string{"gemini"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dockerfile, "native release installer") {
		t.Fatalf("a recipe without the installer records one:\n%s", dockerfile)
	}
}
