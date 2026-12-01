package boxtemplate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/hostcatalog"
)

func TestPublishItemExchangesCompleteGroup(t *testing.T) {
	root := t.TempDir()
	lock, err := hostcatalog.Acquire(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	key := Key{Kind: TemplateKind, Name: "reviewer"}
	oldFiles := []File{{ManifestFile, []byte("agent: codex\n")}, {boxrole.FileName, []byte("Original role\n")}}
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
	if err != nil || loaded.Role != nil || loaded.Settings.Agent != "claude" || loaded.Digest != next.Digest {
		t.Fatalf("fresh reader saw mixed group: %+v (%v)", loaded, err)
	}
}
