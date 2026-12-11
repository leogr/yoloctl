//go:build linux

package observe

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiRecipeEvidenceIsBoundToOneHolder(t *testing.T) {
	root := mountedRoot(t)
	uid, gid := os.Getuid(), os.Getgid()
	if err := PreparePiRecipe(root.dir, uid, gid); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root.dir, piRecipeDir, "session.json")
	const token = "current holder token"
	id := strings.Repeat("a", 64)
	body := fmt.Appendf(nil, `{"binding":%q,"session":%q,"compacted_at":"2026-12-11T00:00:00Z"}`, PiRecipeBinding(token), id)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadPiRecipe(root.dir, token, uid)
	if err != nil || got.Session != id || got.CompactedAt.IsZero() {
		t.Fatalf("current evidence: %+v, %v", got, err)
	}
	if _, err := ReadPiRecipe(root.dir, "another holder token", uid); err == nil {
		t.Fatal("accepted a previous holder's evidence")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPiRecipe(root.dir, token, uid); err == nil {
		t.Fatal("accepted a non-private report")
	}
	if err := PreparePiRecipe(root.dir, uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPiRecipe(root.dir, token, uid); err == nil {
		t.Fatal("accepted removed evidence after a replacement launch")
	}
}
