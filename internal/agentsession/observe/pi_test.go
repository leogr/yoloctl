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
	if err != nil || got.Session != id || got.CompactedAt.IsZero() || got.Failure != nil {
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

func TestPiFailureEvidence(t *testing.T) {
	root := mountedRoot(t)
	uid, gid := os.Getuid(), os.Getgid()
	if err := PreparePiRecipe(root.dir, uid, gid); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root.dir, piRecipeDir, "session.json")
	const token = "Pi holder"
	for _, tc := range []struct {
		name    string
		failure string
		code    string
	}{
		{name: "refusal", failure: `{"code":"anthropic_refusal","at":"2026-12-11T00:00:00Z"}`, code: "anthropic_refusal"},
		{name: "unclassified", failure: `{"at":"2026-12-11T00:00:00Z"}`},
		{name: "missing time", failure: `{"code":"anthropic_refusal"}`},
		{name: "invalid time", failure: `{"at":"1900-01-01T00:00:00Z"}`},
		{name: "provider text", failure: `{"code":"private provider message","at":"2026-12-11T00:00:00Z"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Appendf(nil, `{"binding":%q,"session":%q,"failure":%s}`, PiRecipeBinding(token), strings.Repeat("a", 64), tc.failure)
			if err := os.WriteFile(path, body, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadPiRecipe(root.dir, token, uid)
			if tc.name == "refusal" || tc.name == "unclassified" {
				if err != nil || got.Failure == nil || got.Failure.At.IsZero() || got.Failure.Code != tc.code {
					t.Fatalf("failure report: %+v, %v", got, err)
				}
				if _, err := ReadPiRecipe(root.dir, "previous holder", uid); err == nil {
					t.Fatal("accepted another holder's failure")
				}
			} else if err == nil {
				t.Fatalf("accepted invalid failure evidence: %+v", got)
			}
		})
	}
}
