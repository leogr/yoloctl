package controller

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/nativerelease"
)

// A recipe names the installer; the controller writes its own verified bytes
// beside the recipe's files, or refuses without writing any.
func TestBuildContextTakesTheNamedInstallerFromTheController(t *testing.T) {
	oci := map[string][]byte{"oci/0/tool": []byte("feature")}
	dir := t.TempDir()
	r := ImageRecipe{Files: oci, NativeReleaseInstaller: strings.Repeat("0", 64)}
	var failure *ImageBuildFailure
	if err := writeBuildContext(dir, []byte("FROM base\n"), r); !errors.As(err, &failure) {
		t.Fatalf("a named installer the controller cannot supply: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, nativerelease.InstallerContextFile)); !os.IsNotExist(err) {
		t.Fatalf("an installer was written after the refusal: %v", err)
	}

	installer, err := browserbridge.NativeReleaseInstaller()
	if err != nil {
		t.Skip("run make browser-embed to package the native installer")
	}
	dir = t.TempDir()
	r.NativeReleaseInstaller = browserbridge.NativeReleaseInstallerDigest()
	if err := writeBuildContext(dir, []byte("FROM base\n"), r); err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(dir, nativerelease.InstallerContextFile)
	got, err := os.ReadFile(written)
	if err != nil || !bytes.Equal(got, installer) {
		t.Fatalf("written installer differs from the packaged bytes: %v", err)
	}
	if info, err := os.Stat(written); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("installer mode: %v, %v", info, err)
	}
	if tool, err := os.ReadFile(filepath.Join(dir, "oci/0/tool")); err != nil || string(tool) != "feature" {
		t.Fatalf("OCI file beside the installer: %q, %v", tool, err)
	}
	if r.Files[nativerelease.InstallerContextFile] != nil {
		t.Fatal("writing the context changed the recipe's files")
	}
}
