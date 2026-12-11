package agentbox

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestRoleVisibilityAndLegacyMount(t *testing.T) {
	cfg := &Config{
		Name: "ivy", Agent: "codex", Account: "personal",
		Role: "dev", Mounts: []Mount{{Source: "/home/project", Target: "/data"}},
	}
	if warning := RoleReadWarning(cfg); warning != "" {
		t.Fatal(warning)
	}
	cfg.NoTeamSkill = true
	if RoleReadWarning(cfg) == "" {
		t.Fatal("expected a warning for a hidden built-in")
	}
	for path, visible := range map[string]bool{
		"/data/team": true, "/workdir/team": true, "/usr/local/team": true,
		"/data-other/team": false, "/host/private/team": false,
	} {
		cfg.Role = path
		if warning := RoleReadWarning(cfg); (warning == "") != visible {
			t.Errorf("%s visibility = %q", path, warning)
		}
	}
	state := ActualState{SkillMountsKnown: true}
	for _, m := range boxSkillMounts(cfg, false) {
		state.SkillMounts = append(state.SkillMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	state.SkillMounts = append(state.SkillMounts, Mount{
		Source: boxskills.Root + "/roles/ivy/old", Target: boxskills.Role, ReadOnly: true,
	})
	if skillMountsChanged(cfg, state) {
		t.Fatal("retained legacy role mount was treated as a reason to recreate")
	}
}

func TestRetireLegacyRolePromptFromCurrentMount(t *testing.T) {
	role := legacyRoleFixture()
	cfg := &Config{Name: "ivy", Space: "work", Agent: "agy", NoDefaultPrompt: true, DefaultRole: role}
	root := t.TempDir()
	writeLegacyRoleFixture(t, root, cfg)
	dir := filepath.Join(root, "roles", cfg.Name, role.Digest)
	legacy := filepath.Join(dir, boxskills.PromptLeaf)
	if err := os.WriteFile(legacy, []byte("legacy"), 0o400); err != nil {
		t.Fatal(err)
	}
	mount := container.DetailMount{Source: dir, Destination: boxskills.Role, ReadOnly: true}
	for _, wrong := range []container.DetailMount{
		{Source: dir, Destination: boxskills.Role},
		{Source: filepath.Join(root, "roles", "other", role.Digest), Destination: boxskills.Role, ReadOnly: true},
		{Source: dir + "/child", Destination: boxskills.Role, ReadOnly: true},
	} {
		if err := RetireLegacyRolePrompt(root, cfg, &container.Details{MountsObserved: true, Mounts: []container.DetailMount{wrong}}); err == nil {
			t.Fatalf("accepted an unconfirmed role bind: %+v", wrong)
		}
		if _, err := os.Stat(legacy); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := RetireLegacyRolePrompt(root, cfg, &container.Details{MountsObserved: true, Mounts: []container.DetailMount{mount}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy role prompt survived: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "role.md"))
	if err != nil || string(data) != role.Text {
		t.Fatalf("role changed: %q, %v", data, err)
	}
}

func TestRetireLegacyRolePromptRequiresMountObservation(t *testing.T) {
	cfg := validConfig()
	role := legacyRoleFixture()
	cfg.DefaultRole = role
	root := t.TempDir()
	writeLegacyRoleFixture(t, root, cfg)
	legacy := filepath.Join(root, "roles", cfg.Name, role.Digest, boxskills.PromptLeaf)
	if err := os.WriteFile(legacy, []byte("legacy"), 0o400); err != nil {
		t.Fatal(err)
	}
	fixture := fixtureLiveInspector(t, cfg, nil, nil)
	for _, tc := range []struct {
		name, mounts  string
		wantUncertain bool
	}{{"omitted", "", true}, {"null", `,"Mounts":null`, true}, {"empty", `,"Mounts":[]`, false}} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Appendf(nil, `[{"Name":%q%s}]`, cfg.Name, tc.mounts)
			if err := os.WriteFile(filepath.Join(os.Getenv("WORKDIR_TEST_FIXTURE"), "inspect.json"), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			details, err := fixture.Client.Inspect(t.Context(), cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			err = RetireLegacyRolePrompt(root, cfg, details)
			if (err != nil) != tc.wantUncertain {
				t.Fatalf("unexpected mount result: %v", err)
			}
			if tc.wantUncertain && !strings.Contains(err.Error(), "yoloctl box inspect "+cfg.Name) {
				t.Fatalf("missing inspection advice: %v", err)
			}
			if data, err := os.ReadFile(legacy); err != nil || string(data) != "legacy" {
				t.Fatalf("unverified mount touched the legacy prompt: %q, %v", data, err)
			}
		})
	}
}

func legacyRoleFixture() *boxrole.Snapshot {
	const text = "Review only.\n"
	return &boxrole.Snapshot{Source: "user/reviewer", Text: text, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}
}

func writeLegacyRoleFixture(t *testing.T, root string, cfg *Config) {
	t.Helper()
	dir := filepath.Join("roles", cfg.Name, cfg.DefaultRole.Digest)
	uid, gid := spaceenv.Identity()
	if err := safepath.PrivateDirectory(root, dir, uid, gid); err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFileOwned(root, filepath.Join(dir, "role.md"), []byte(cfg.DefaultRole.Text), 0400, uid, gid); err != nil {
		t.Fatal(err)
	}
}
