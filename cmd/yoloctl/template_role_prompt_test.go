package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestTemplateRolePromptPublication(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeLima(t)
	stubStoppedSpaceResolver(t)
	dir := canonicalTempDir(t)
	space, err := spaceconfig.New("default", dir, "shared")
	if err != nil {
		t.Fatal(err)
	}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	role := filepath.Join("/workdir", dir)
	file := filepath.Join(dir, "ROLE.md")
	flags := []string{"box", "create", "role-preview", "--template", "team-dev", "--variant", "sol", "--role", role, "--agent", "none", "--account", "none", "--model=", "--effort=", "--manifest-only"}
	var digest string
	for _, text := range []string{"one", "two"} {
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		out, _, err := execCmd(t, newRootCmd(), "", append(flags, "--preview", "--json")...)
		if err != nil {
			t.Fatal(err)
		}
		var preview templatePreview
		if err := json.Unmarshal([]byte(out), &preview); err != nil || preview.RoleText == nil || *preview.RoleText != text || preview.Digest == digest {
			t.Fatalf("role preview %+v, %v", preview, err)
		}
		if digest != "" {
			if _, _, err := execCmd(t, newRootCmd(), "", append(flags, "--expect-preview", digest)...); err == nil || !strings.Contains(err.Error(), "preview changed") {
				t.Fatalf("stale preview %v", err)
			}
		}
		digest = preview.Digest
	}
	if _, _, err := execCmd(t, newRootCmd(), "", append(flags, "--expect-preview", digest)...); err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.Load("default", "role-preview")
	if err != nil || cfg.RoleText == nil || *cfg.RoleText != "two" {
		t.Fatalf("saved role %v %v", cfg, err)
	}
}
