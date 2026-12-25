package agentbox

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func upgradeFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "upgrade", name))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestUpgradeProjectionFrozenInputs(t *testing.T) {
	raw := upgradeFixture(t, "edited/nested-unknown.yaml")
	user := map[string]features.Feature{"fixture-tool": {Name: "fixture-tool"}, "yolo.team": {Name: "yolo.team"}}
	// The captured base's retired feature may be read as a current user
	// definition; it must survive in that catalog, in its original position.
	user["yolo.team.skill"] = features.Feature{Name: "yolo.team.skill"}
	p, err := ProjectUpgradeManifest(raw, user, true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Changed || !p.AddedTeam || !slices.Equal(p.DroppedFeatures, []string{"no-such-fixture-tool"}) {
		t.Fatalf("projection = %+v", p)
	}
	wantFeatures := []string{"yolo.chat.skill", "yolo.team.skill", "fixture-tool", "ghcr.io/example/tool:1", "yolo.team"}
	if !slices.Equal(p.Config.Features, wantFeatures) {
		t.Fatalf("features = %v", p.Config.Features)
	}
	c := p.Config
	if c.ID != "00000000000000000000000000000006" || c.Agent != "codex" || c.Account != "fixture" || c.Model != "sol" || c.Effort != "high" || c.Role != "dev" || c.Env["no_team_skill"].Literal != "retained-map-key" || len(c.FeatureLocks) != 1 || len(c.Mounts) != 3 || !c.Mounts[2].IsTmpfs() || len(c.Triggers) != 2 {
		t.Fatalf("retained declaration fields differ: %+v", c)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.Triggers[0].Run.Command, []string{"box", "ls"}) || c.Triggers[1].Run.Inputs["box"].From != "box.name" || *c.Triggers[1].Run.Inputs["no_team_skill"].Literal != "retained literal" || c.Triggers[1].When["box.name"] != "mixed" {
		t.Fatal("retained trigger fields changed")
	}
	rewritten, err := strictyaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rewritten, []byte("obsolete")) || bytes.Contains(rewritten, []byte("old-shape")) {
		t.Fatal("discarded fields were serialized")
	}
	strict, err := ParseManifest(rewritten)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, strict) {
		t.Fatal("strict round trip changed retained data")
	}
	twice, err := ProjectUpgradeManifest(rewritten, user, true)
	if err != nil || twice.Changed || twice.AddedTeam || len(twice.DroppedFeatures) != 0 {
		t.Fatalf("repeat = %+v %v", twice, err)
	}
	if _, err := ParseManifest(raw); err == nil {
		t.Fatal("ordinary strict reader accepted incompatible input")
	}
}

func TestUpgradeProjectionPreservesTriggerAliasesAndMerges(t *testing.T) {
	raw := upgradeFixture(t, "edited/alias-action.yaml")
	p, err := ProjectUpgradeManifest(raw, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Config.Validate(); err != nil {
		t.Fatal(err)
	}
	runs := p.Config.Triggers
	if len(runs) != 2 || runs[0].Run.Recipe != "fixture-recipe" || runs[0].Run.Inputs["target"].From != "box.name" || *runs[0].Run.Inputs["literal"].Literal != "retained literal" || !slices.Equal(runs[1].Run.Command, []string{"box", "ls"}) {
		t.Fatalf("trigger projection: %+v", runs)
	}
	raw = bytes.Replace(raw, []byte("  recipe: fixture-recipe"), []byte("  recipe: fixture-recipe\n  recipe: other"), 1)
	if _, err := ProjectUpgradeManifest(raw, nil, false); err == nil {
		t.Fatal("duplicate current action field was discarded")
	}
}

func TestUpgradeProjectionRejectsInvalidRetainedFields(t *testing.T) {
	for _, name := range []string{"tmpfs-explicit-false", "tmpfs-explicit-null", "tmpfs-empty-source", "tmpfs-merged-false", "bind-size", "null-helper", "wrong-schema", "wrong-known-type", "duplicate-id", "equal-duplicate-id", "trailing-document"} {
		t.Run(name, func(t *testing.T) {
			raw := upgradeFixture(t, "edited/"+name+".yaml")
			if _, err := ProjectUpgradeManifest(raw, nil, true); err == nil {
				t.Fatal("invalid retained declaration accepted")
			}
		})
	}
	raw := upgradeFixture(t, "edited/command-with-inputs.yaml")
	p, err := ProjectUpgradeManifest(raw, nil, true)
	if err == nil && p.Config.Validate() == nil {
		t.Fatal("empty command input map lost before validation")
	}
}

func TestUpgradeIdentityFrozenAndConflicting(t *testing.T) {
	raw := upgradeFixture(t, "release/released.yaml")
	identity, err := ReadUpgradeIdentity(raw, "work", "released")
	if err != nil || identity.ID != "" || identity.Agent != "none" {
		t.Fatalf("release identity %+v %v", identity, err)
	}
	for _, name := range []string{"duplicate-id", "equal-duplicate-id", "trailing-document"} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadUpgradeIdentity(upgradeFixture(t, "edited/"+name+".yaml"), "work", "solo"); err == nil {
				t.Fatal("non-unique identity accepted")
			}
		})
	}
	// A different invalid field can be corrected without losing identity.
	raw = upgradeFixture(t, "edited/wrong-known-type.yaml")
	identity, err = ReadUpgradeIdentity(raw, "work", "solo")
	if err != nil || identity.ID != "00000000000000000000000000000004" {
		t.Fatalf("repair identity %+v %v", identity, err)
	}
	if _, err := ReadUpgradeIdentity([]byte("name: solo\nspace: work\n<<: {id: abc}\n"), "work", "solo"); err == nil {
		t.Fatal("identity-bearing merge accepted for repair")
	}
	raw = bytes.Replace(raw, []byte("agent: codex\n"), nil, 1)
	id, err := ReadUpgradeIdentity(raw, "work", "solo")
	if err != nil || id.Agent != "" {
		t.Fatalf("omitted generic agent: %+v %v", id, err)
	}
}

func TestUpgradeProjectionReleasedAndSourceEligibility(t *testing.T) {
	user := map[string]features.Feature{"yolo.team": {Name: "yolo.team"}}
	for _, tc := range []struct {
		name  string
		added bool
	}{
		{"release/released.yaml", true},
		{"base/declarations/chat-only.yaml", true},
		{"base/declarations/opted-out.yaml", true},
		{"base/declarations/profile-only.yaml", false},
		{"base/declarations/legacy-role.yaml", false},
		{"base/declarations/ordinary.yaml", true},
		{"base/declarations/solo.yaml", false},
		{"base/declarations/team-only.yaml", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := upgradeFixture(t, tc.name)
			p, err := ProjectUpgradeManifest(raw, user, true)
			if err != nil || p.AddedTeam != tc.added {
				t.Fatalf("project = %+v %v", p, err)
			}
			q, err := ProjectUpgradeManifest(raw, user, false)
			if err != nil || q.AddedTeam || slices.Contains(q.Config.Features, "yolo.team") {
				t.Fatalf("inventory = %+v %v", q, err)
			}
			if due := DeclaredTeamUpgradeDue(raw); due != tc.added {
				t.Fatalf("the message of a kept box says due = %v", due)
			}
			raw = bytes.Replace(raw, []byte("schema_version: 1"), []byte("schema_version: 2"), 1)
			if p, err := ProjectUpgradeManifest(raw, user, true); err != nil || p.AddedTeam || DeclaredTeamUpgradeDue(raw) {
				t.Fatalf("schema 2 = %+v %v", p, err)
			}
		})
	}
}

// This assertion exercises the current build's schema after the P4 foundation.
func TestUpgradeProjectionDropsRetiredFieldsAndKeepsCurrentRole(t *testing.T) {
	for _, file := range []string{"base/declarations/legacy-role.yaml", "edited/legacy-role-malformed.yaml", "base/declarations/opted-out.yaml", "edited/current-role.yaml"} {
		t.Run(file, func(t *testing.T) {
			p, err := ProjectUpgradeManifest(upgradeFixture(t, file), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := strictyaml.Marshal(p.Config)
			if err != nil {
				t.Fatal(err)
			}
			for _, old := range []string{"default_role:", "no_team_skill:", "no_default_prompt:", "yolo.team.skill"} {
				if bytes.Contains(raw, []byte(old)) {
					t.Fatalf("retired field %s survived", old)
				}
			}
			if strings.Contains(file, "current-role") && !bytes.Contains(raw, []byte("Current custom role remains verbatim.")) {
				t.Fatal("current stored role text was lost")
			}
		})
	}
}

func TestOrdinarySavedDeclarationReportsUpgradeRemedy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path, err := layout.BoxPath("work", "legacy")
	if err != nil {
		t.Fatal(err)
	}
	base := "schema_version: 2\nname: legacy\nspace: work\nimage: img:1\n"
	for _, tc := range []struct {
		field  string
		remedy bool
	}{
		{"no_team_skill: true\n", true},
		{"role: [wrong]\n", false},
	} {
		raw := []byte(base + tc.field)
		if err := manifestio.Write(path, raw, fileMode); err != nil {
			t.Fatal(err)
		}
		if _, err := ParseManifest(raw); err == nil {
			t.Fatal("ordinary strict parser accepted " + tc.field)
		}
		if _, err := Load("work", "legacy"); err == nil || strings.Contains(err.Error(), "yoloctl space upgrade work") != tc.remedy {
			t.Fatalf("field %q: %v", tc.field, err)
		}
	}
}
