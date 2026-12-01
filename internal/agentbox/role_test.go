package agentbox

import (
	"os"
	"path/filepath"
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
