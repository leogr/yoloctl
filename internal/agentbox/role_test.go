package agentbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
)

func TestDefaultRoleMountIsPrivateAndEntersDrift(t *testing.T) {
	role, err := boxrole.New("user/reviewer", []byte("Review only.\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Name: "ivy", Agent: "none", Account: "none", NoTeamSkill: true, NoDefaultPrompt: true, DefaultRole: role}
	parent := t.TempDir()
	for range 2 {
		if err := publishDefaultRole(parent, cfg); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(parent, boxRoleDirectory(cfg), boxrole.FileName)
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != role.Text {
		t.Fatalf("published content: %q, %v", raw, err)
	}
	mode, err := os.Stat(file)
	if err != nil || mode.Mode().Perm() != 0400 {
		t.Fatalf("role access: %v, %v", mode, err)
	}
	mounts := boxSkillMounts(cfg, false)
	if len(mounts) != 1 || mounts[0].Destination != boxskills.Role || !mounts[0].ReadOnly ||
		!isBoxSkillMount(container.DetailMount{Source: mounts[0].Source, Destination: mounts[0].Destination, ReadOnly: true}) {
		t.Fatalf("incorrect mount with skill and prompt opted out: %+v", mounts)
	}
	state := ActualState{SkillMountsKnown: true, SkillMounts: []Mount{{
		Source: mounts[0].Source, Target: mounts[0].Destination, ReadOnly: true,
	}}}
	if skillMountsChanged(cfg, state) {
		t.Fatal("applied role reported as drift")
	}
	cfg.DefaultRole = nil
	if !skillMountsChanged(cfg, state) || len(boxSkillMounts(cfg, false)) != 0 {
		t.Fatal("old role could stay mounted after clearing the declaration")
	}
}

func TestRetireLegacyRolePromptFromCurrentMount(t *testing.T) {
	role, err := boxrole.New("user/reviewer", []byte("Review only.\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Name: "ivy", Space: "work", Agent: "agy", NoDefaultPrompt: true, DefaultRole: role}
	root := t.TempDir()
	if err := publishDefaultRole(root, cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxRoleDirectory(cfg))
	legacy := filepath.Join(dir, boxskills.PromptLeaf)
	if err := os.WriteFile(legacy, []byte("legacy"), 0o400); err != nil {
		t.Fatal(err)
	}
	mount := container.DetailMount{Source: dir, Destination: boxskills.Role, ReadOnly: true}
	wrong := mount
	wrong.ReadOnly = false
	if err := RetireLegacyRolePrompt(root, cfg, &container.Details{MountsObserved: true, Mounts: []container.DetailMount{wrong}}); err == nil {
		t.Fatal("retired a prompt through an unconfirmed role bind")
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := RetireLegacyRolePrompt(root, cfg, &container.Details{MountsObserved: true, Mounts: []container.DetailMount{mount}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy role prompt survived: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, boxrole.FileName))
	if err != nil || string(data) != role.Text {
		t.Fatalf("role changed: %q, %v", data, err)
	}
}

func TestRetireLegacyRolePromptRequiresMountObservation(t *testing.T) {
	cfg := validConfig()
	role, err := boxrole.New("user/reviewer", []byte("Review only.\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultRole = role
	root := t.TempDir()
	if err := publishDefaultRole(root, cfg); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(root, boxRoleDirectory(cfg), boxskills.PromptLeaf)
	if err := os.WriteFile(legacy, []byte("legacy"), 0o400); err != nil {
		t.Fatal(err)
	}
	fixture := fixtureLiveInspector(t, cfg, nil, nil)
	for _, tc := range []struct {
		name, mounts string
		wantRecreate bool
	}{{"omitted", "", false}, {"null", `,"Mounts":null`, false}, {"empty", `,"Mounts":[]`, true}} {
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
			var recreate *SkillMountChange
			if err == nil || errors.As(err, &recreate) != tc.wantRecreate {
				t.Fatalf("incorrect mount refusal: %v", err)
			}
			if !tc.wantRecreate && !strings.Contains(err.Error(), "yoloctl box inspect "+cfg.Name) {
				t.Fatalf("missing inspection advice: %v", err)
			}
			if data, err := os.ReadFile(legacy); err != nil || string(data) != "legacy" {
				t.Fatalf("unverified mount touched the legacy prompt: %q, %v", data, err)
			}
		})
	}
}
