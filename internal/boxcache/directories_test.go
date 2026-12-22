package boxcache

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestFeatureCacheDirectoriesSurviveClearWithoutFollowingLinks(t *testing.T) {
	root, uid, gid := cacheFixture(t)
	if err := ensure(root, "one", uid, gid); err != nil {
		t.Fatal(err)
	}
	dirs := []string{"cargo/git", "cargo/registry"}
	if err := prepareDirectories(t.Context(), root, "one", uid, gid, dirs); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(root, "one/cargo/git"))
	if err != nil {
		t.Fatal(err)
	}
	st := before.Sys().(*syscall.Stat_t)
	if before.Mode().Perm() != 0o700 || st.Uid != uint32(uid) || st.Gid != uint32(gid) {
		t.Fatal("wrong directory owner/mode", before, st)
	}
	if err := os.WriteFile(filepath.Join(root, "one/cargo/git/cached"), make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	freed, err := clear(t.Context(), root, "one", uid, gid, dirs...)
	if err != nil || freed < 8192 {
		t.Fatal("clear", freed, err)
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(root, "one", dir))
		if err != nil || len(entries) != 0 {
			t.Fatal(dir, entries, err)
		}
	}
	outside := t.TempDir()
	if err := os.Remove(filepath.Join(root, "one/cargo/git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "one/cargo/git")); err != nil {
		t.Fatal(err)
	}
	if err := prepareDirectories(t.Context(), root, "one", uid, gid, []string{"cargo/git/escape"}); err == nil {
		t.Fatal("followed a cache component link")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatal("outside directory changed", entries, err)
	}
}

func TestFeatureCacheDirectoriesValidateBeforeEffectsAndKeepMissingMissing(t *testing.T) {
	root, uid, gid := cacheFixture(t)
	if err := prepareDirectories(t.Context(), root, "missing", uid, gid, []string{"cargo/git"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created missing cache", err)
	}
	if err := ensure(root, "one", uid, gid); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(root, "one/keep")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", ".", "..", "../account", "/home", "cargo/../git", "cargo//git", "cargo/./git"} {
		if _, err := clear(t.Context(), root, "one", uid, gid, dir); err == nil {
			t.Fatal("accepted", dir)
		}
		if _, err := os.Stat(keep); err != nil {
			t.Fatal("cleared before invalid-path refusal", dir, err)
		}
	}
}

func TestClearEmptyCacheRestoresNewFeatureDirectories(t *testing.T) {
	root, uid, gid := cacheFixture(t)
	if err := ensure(root, "empty", uid, gid); err != nil {
		t.Fatal(err)
	}
	freed, err := clear(t.Context(), root, "empty", uid, gid, "cargo/git", "cargo/registry")
	if err != nil || freed != 0 {
		t.Fatal("new directory allocation is not freed bytes", freed, err)
	}
	for _, dir := range []string{"cargo/git", "cargo/registry"} {
		if _, err := os.Stat(filepath.Join(root, "empty", dir)); err != nil {
			t.Fatal(err)
		}
	}
}

// The rust feature's directories keep a published manager, its proxy links
// and a toolchain across a retained start, and an explicit clear restores
// them empty, private to the space user.
func TestRustCacheDirectoriesRetainToolchainsUntilClear(t *testing.T) {
	root, uid, gid := cacheFixture(t)
	if err := ensure(root, "rust", uid, gid); err != nil {
		t.Fatal(err)
	}
	dirs := []string{"cargo/bin", "cargo/git", "cargo/registry", "rustup"}
	if err := prepareDirectories(t.Context(), root, "rust", uid, gid, dirs); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(root, "rust")
	files := map[string]string{
		"cargo/bin/rustup": "manager",
		"rustup/toolchains/1.99.0-x86_64-unknown-linux-gnu/bin/cargo": "cargo",
		"cargo/registry/index/entry":                                  "index",
	}
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(leaf, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(leaf, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("rustup", filepath.Join(leaf, "cargo/bin/cargo")); err != nil {
		t.Fatal(err)
	}
	if err := prepareDirectories(t.Context(), root, "rust", uid, gid, dirs); err != nil {
		t.Fatal("retained start", err)
	}
	for name, content := range files {
		if got, err := os.ReadFile(filepath.Join(leaf, name)); err != nil || string(got) != content {
			t.Fatal("retained start lost", name, err)
		}
	}
	if target, err := os.Readlink(filepath.Join(leaf, "cargo/bin/cargo")); err != nil || target != "rustup" {
		t.Fatal("retained start lost the proxy link", target, err)
	}
	if _, err := clear(t.Context(), root, "rust", uid, gid, dirs...); err != nil {
		t.Fatal(err)
	}
	for _, dir := range append([]string{"cargo"}, dirs...) {
		info, err := os.Lstat(filepath.Join(leaf, dir))
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatal(dir, info, err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != uint32(uid) || st.Gid != uint32(gid) {
			t.Fatal(dir, "owner", st.Uid, st.Gid)
		}
		if dir == "cargo" {
			continue
		}
		if entries, err := os.ReadDir(filepath.Join(leaf, dir)); err != nil || len(entries) != 0 {
			t.Fatal(dir, "not empty after clear", entries, err)
		}
	}
}

func TestCacheVerificationLeavesMissingComponentsMissing(t *testing.T) {
	root, uid, gid := cacheFixture(t)
	dirs := []string{"cargo/git", "cargo/registry"}
	if err := ensureOrVerify(root, "one", uid, gid, false); err != nil {
		t.Fatal(err)
	}
	if err := checkDirectories(t.Context(), root, "one", uid, gid, dirs, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("verification created the cache parent: %v", err)
	}
	if err := ensure(root, "one", uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := checkDirectories(t.Context(), root, "one", uid, gid, dirs, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, "one/cargo")); !os.IsNotExist(err) {
		t.Fatalf("verification created a feature directory: %v", err)
	}
	if err := prepareDirectories(t.Context(), root, "one", uid, gid, dirs); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(root, "one")
	child := filepath.Join(leaf, "cargo/git")
	if err := os.Chmod(child, 0o755); err != nil {
		t.Fatal(err)
	}
	want := prepareDirectories(t.Context(), root, "one", uid, gid, dirs)
	if err := checkDirectories(t.Context(), root, "one", uid, gid, dirs, false); err == nil || want == nil || err.Error() != want.Error() {
		t.Fatalf("verify bad component = %v, prepare = %v", err, want)
	}
	if err := checkDirectories(t.Context(), root, "one", uid, gid, nil, false); err != nil {
		t.Fatalf("clear's leaf-only verification refused a component it will clear: %v", err)
	}
	if got, err := os.Stat(child); err != nil || got.Mode().Perm() != 0o755 {
		t.Fatalf("verification changed the component: %v %v", got, err)
	}
	if err := os.Chmod(leaf, 0o755); err != nil {
		t.Fatal(err)
	}
	want = ensure(root, "one", uid, gid)
	if err := ensureOrVerify(root, "one", uid, gid, false); err == nil || want == nil || err.Error() != want.Error() {
		t.Fatalf("verify bad leaf = %v, ensure = %v", err, want)
	}
	if err := checkDirectories(t.Context(), root, "one", uid, gid, nil, false); err == nil || err.Error() != want.Error() {
		t.Fatalf("clear preflight bad leaf = %v, want %v", err, want)
	}
	if got, err := os.Stat(leaf); err != nil || got.Mode().Perm() != 0o755 {
		t.Fatalf("verification changed the leaf: %v %v", got, err)
	}
}
