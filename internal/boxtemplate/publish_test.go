package boxtemplate

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/hostcatalog"
	"golang.org/x/sys/unix"
)

func TestPublishItemExchangesCompleteGroup(t *testing.T) {
	root := t.TempDir()
	lock, err := hostcatalog.Acquire(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	key := Key{Kind: TemplateKind, Name: "reviewer"}
	oldFiles := []File{{ManifestFile, []byte("agent: codex\nrole: dev\n")}}
	old, err := AddItem(lock, key, oldFiles)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := key.Directory()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := OpenCatalog(root, key.Kind)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = catalog.Close() }()
	before, err := openItemAt(catalog, key.Name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = before.Close() }()
	const stage = ".replace-receipt"
	writeFiles(t, root, filepath.Join(filepath.Dir(rel), stage), File{ManifestFile, []byte("agent: claude\n")})
	if _, err := PublishItem(lock, key, "", stage); err == nil {
		t.Fatal("add replaced an existing group")
	}
	if _, err := PublishItem(lock, key, "stale", stage); err == nil {
		t.Fatal("replace accepted a stale digest")
	}
	if _, err := AddItem(lock, Key{Kind: TemplateKind, Name: "Reviewer"}, oldFiles); err == nil {
		t.Fatal("add allowed a case collision")
	}
	next, err := PublishItem(lock, key, old.Digest, stage)
	if err != nil {
		t.Fatal(err)
	}
	if next.Digest == old.Digest || len(next.Files) != 1 {
		t.Fatalf("published group = %+v", next)
	}
	for i, file := range oldFiles {
		raw, err := readCatalogFile(before, file.Name)
		if err != nil || string(raw) != string(file.Data) {
			t.Fatalf("open reader lost old file %d: %s (%v)", i, raw, err)
		}
		raw, err = os.ReadFile(filepath.Join(root, filepath.Dir(rel), stage, file.Name))
		if err != nil || string(raw) != string(file.Data) {
			t.Fatalf("recovery stage lost old file %d: %s (%v)", i, raw, err)
		}
	}
	loaded, err := Load(root, "user/reviewer")
	if err != nil || loaded.Settings.Role != "" || loaded.Settings.Agent != "claude" || loaded.Digest != next.Digest {
		t.Fatalf("fresh reader saw mixed group: %+v (%v)", loaded, err)
	}
}

// A catalog accepted for ordinary copy must still be a real directory under
// the locked root. An alias cannot make copy publish outside that root.
func TestAddItemRefusesCatalogSymlink(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, TemplateCatalog)); err != nil {
		t.Fatal(err)
	}
	lock, err := hostcatalog.Acquire(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	key := Key{Kind: TemplateKind, Name: "reviewer"}
	files := []File{{ManifestFile, []byte("agent: codex\nrole: dev\n")}}
	if _, err := AddItem(lock, key, files); err == nil {
		t.Fatal("copy followed the catalog symlink")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside catalog changed: %v, %v", entries, err)
	}
}

func TestAddItemCatalogAdmission(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    os.FileMode
		refused bool
	}{
		{"private", 0700, false},
		{"readable", 0755, false},
		{"group-writable", 0775, true},
		{"other-writable", 0702, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			parent := filepath.Join(root, TemplateCatalog)
			if err := os.Mkdir(parent, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, tc.mode); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(parent)
			if err != nil {
				t.Fatal(err)
			}
			lock, err := hostcatalog.Acquire(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Close() }()
			key := Key{Kind: TemplateKind, Name: "reviewer"}
			files := []File{{ManifestFile, []byte("agent: codex\n")}}
			_, err = AddItem(lock, key, files)
			if (err != nil) != tc.refused {
				t.Fatalf("copy in %04o: %v, want refusal %v", tc.mode, err, tc.refused)
			}
			after, err := os.Stat(parent)
			if err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
				t.Fatalf("catalog changed: %v, %v", after, err)
			}
			entries, err := os.ReadDir(parent)
			if err != nil {
				t.Fatal(err)
			}
			if tc.refused && len(entries) != 0 {
				t.Fatalf("refusal left files: %v", entries)
			}
		})
	}
}

func TestAddItemCreatesPrivateCatalogUnderOrdinaryUmasks(t *testing.T) {
	for _, mask := range []int{0022, 0077} {
		t.Run(fmt.Sprintf("%04o", mask), func(t *testing.T) {
			root := t.TempDir()
			old := unix.Umask(mask)
			defer unix.Umask(old)
			lock, err := hostcatalog.Acquire(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Close() }()
			key := Key{Kind: TemplateKind, Name: "reviewer"}
			builtin, err := ReadTemplateItem(root, "team-manager")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := AddItem(lock, key, builtin.Files); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(root, TemplateCatalog))
			if err != nil {
				t.Fatal(err)
			}
			st := info.Sys().(*syscall.Stat_t)
			if info.Mode().Perm() != 0700 || int(st.Uid) != os.Geteuid() || int(st.Gid) != os.Getegid() {
				t.Fatalf("created catalog mode=%04o uid=%d gid=%d", info.Mode().Perm(), st.Uid, st.Gid)
			}
		})
	}
}
