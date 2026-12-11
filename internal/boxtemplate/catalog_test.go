package boxtemplate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root, rel string, files ...File) string {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(path, file.Name), file.Data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestQualifiedTemplateInventory(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, filepath.Join(TemplateCatalog, "chat-reviewer"),
		File{ManifestFile, []byte("agent: claude\nfeatures: []\nprivileged: false\nrole: /workdir/reviewer\nvariants: [{name: other, agent: codex}]\n")})
	writeFiles(t, root, filepath.Join(TemplateCatalog, ".staging-receipt"))

	user, err := Load(root, "user/chat-reviewer")
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := Load(root, "builtin/chat-reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if user.Settings.Agent != "claude" || shipped.Settings.Agent != "codex" || user.Digest == shipped.Digest {
		t.Fatalf("qualified reference selected the wrong template: user=%+v built-in=%+v", user.Settings, shipped.Settings)
	}
	if !user.Settings.Has("features") || !user.Settings.Has("privileged") || user.Settings.Has("account") || user.Settings.Role != "/workdir/reviewer" || shipped.Settings.Role != "architect" {
		t.Fatalf("presence or sibling role lost: %+v", user)
	}
	items, err := Inventory(root)
	if err != nil || len(items) != 1 || len(items[0].Files) != 1 || items[0].Digest != user.Digest {
		t.Fatalf("inventory: %+v, %v", items, err)
	}
	want := []Key{{Kind: "agent-profile", Name: "claude"}, {Kind: "agent-profile", Name: "codex"}}
	if !slices.Equal(items[0].Dependencies, want) {
		t.Fatalf("unexpected dependencies: %+v", items[0].Dependencies)
	}
}

func TestTemplateRejectsInstanceStateAndLinkedRole(t *testing.T) {
	root := t.TempDir()
	for _, manifest := range []string{
		"id: already-allocated\n",
		"workdir: {mode: host, canonical: /approved}\n",
		"workdir: {mode: ephemeral, source: /elsewhere}\n",
		"agent: codex\n---\nagent: claude\n",
	} {
		path := writeFiles(t, root, filepath.Join(TemplateCatalog, "bad"), File{ManifestFile, []byte(manifest)})
		if _, err := Load(root, "user/bad"); err == nil {
			t.Fatalf("accepted %q at %s", manifest, path)
		}
	}
	path := writeFiles(t, root, filepath.Join(TemplateCatalog, "bad"), File{ManifestFile, []byte("{}\n")})
	if err := os.Symlink(ManifestFile, filepath.Join(path, "role.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, "user/bad"); err == nil {
		t.Fatal("accepted a linked role")
	}
	if _, err := Load(root, "../bad"); err == nil || !strings.Contains(err.Error(), "qualified") {
		t.Fatalf("unexpected invalid-reference result: %v", err)
	}
}
