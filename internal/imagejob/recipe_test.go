package imagejob

import (
	"strings"
	"testing"
)

func TestCanonicalContextValidatesPathsAndIncludesModes(t *testing.T) {
	r := Recipe{Builder: "1", Platform: "linux/amd64", BaseDigest: "sha256:" + strings.Repeat("a", 64), Dockerfile: []byte("FROM scratch"), Files: map[string][]byte{"install.sh": []byte("echo hi")}}
	x, err := r.Identity()
	if err != nil {
		t.Fatal(err)
	}
	r.FileModes = map[string]uint32{"install.sh": 0755}
	y, err := r.Identity()
	if err != nil || x != y {
		t.Fatal("default mode is not canonical", err)
	}
	r.FileModes["install.sh"] = 0644
	y, _ = r.Identity()
	if x == y {
		t.Fatal("mode absent from input identity")
	}
	for _, name := range []string{"../escape", "/absolute", "Dockerfile", "a/../b", "a//b"} {
		bad := Copy(r)
		bad.Files[name] = []byte("data")
		if _, err := bad.Identity(); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

// The named installer is part of the identity only when present, so every
// other recipe keeps its identity; its bytes never travel in the files.
func TestNativeReleaseInstallerIsIdentityWhenNamed(t *testing.T) {
	r := Recipe{Builder: "1", Platform: "linux/amd64", BaseDigest: "sha256:" + strings.Repeat("a", 64), Dockerfile: []byte("FROM scratch")}
	plain, err := r.Identity()
	if err != nil {
		t.Fatal(err)
	}
	r.NativeReleaseInstaller = strings.Repeat("b", 64)
	first, err := r.Identity()
	if err != nil || first == plain {
		t.Fatalf("named installer not in the identity: %v", err)
	}
	r.NativeReleaseInstaller = strings.Repeat("c", 64)
	if second, _ := r.Identity(); second == first {
		t.Fatal("a different installer kept the identity")
	}
	for _, bad := range []string{"B" + strings.Repeat("b", 63), strings.Repeat("b", 63), "sha256:" + strings.Repeat("b", 64)} {
		r.NativeReleaseInstaller = bad
		if _, err := r.Identity(); err == nil {
			t.Fatalf("accepted installer digest %q", bad)
		}
	}
	r.NativeReleaseInstaller = strings.Repeat("b", 64)
	r.Files = map[string][]byte{"yoloctl-native-release-install": []byte("bytes")}
	if _, err := r.Identity(); err == nil {
		t.Fatal("accepted installer bytes in the recipe files beside its digest")
	}
}
