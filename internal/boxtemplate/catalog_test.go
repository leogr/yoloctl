package boxtemplate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxrole"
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
	writeFiles(t, root, filepath.Join(TemplateCatalog, "architect"),
		File{ManifestFile, []byte("agent: claude\nfeatures: []\nprivileged: false\nrole: /workdir/reviewer\nvariants: [{name: other, agent: codex}]\n")})
	writeFiles(t, root, filepath.Join(TemplateCatalog, ".staging-receipt"))

	user, err := Load(root, "user/architect")
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := Load(root, "team-architect")
	if err != nil {
		t.Fatal(err)
	}
	if user.Settings.Agent != "claude" || shipped.Settings.Agent != "" || user.Digest == shipped.Digest {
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
	if _, err := Load(root, "../bad"); err == nil || !strings.Contains(err.Error(), "invalid template reference") {
		t.Fatalf("unexpected invalid-reference result: %v", err)
	}
}

func TestBuiltinRoleTemplates(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name, defaultSettings string
		variants              []string
		operator, pty         bool
	}{
		{name: "architect", variants: []string{"astra codex astra xhigh", "fable claude fable xhigh", "neon agy neon xhigh", "carbon agy carbon high"}, pty: true},
		{name: "coordinator", defaultSettings: "claude opus medium", variants: []string{"sol codex sol high"}, operator: true},
		{name: "dev", variants: []string{"opus claude opus xhigh", "sol codex sol xhigh", "neon agy neon high"}, pty: true},
		{name: "devops", variants: []string{"opus claude opus high", "sol codex sol high"}, operator: true},
		{name: "manager", defaultSettings: "claude opus medium", variants: []string{"sol codex sol high"}, operator: true},
		{name: "researcher", defaultSettings: "agy hydrogen high", variants: []string{"sonnet claude sonnet high"}},
	}
	var wantNames []string
	for _, test := range cases {
		wantNames = append(wantNames, "team-"+test.name)
		t.Run(test.name, func(t *testing.T) {
			template, err := Load(root, "team-"+test.name)
			if err != nil {
				t.Fatal(err)
			}
			checkGrants := func(s Settings) {
				t.Helper()
				features := []string{"yolo.team"}
				if test.operator {
					features = append(features, "yolo.space.operator")
				}
				var capabilities []string
				if test.pty {
					capabilities = []string{"fs.pty.allocate"}
				}
				if s.Role != test.name || !s.UnconfinedNetwork || s.Workdir.Mode != "host" || s.Workdir.Source != "" ||
					!slices.Equal(s.Features, features) || !slices.Equal(s.Capabilities, capabilities) {
					t.Fatalf("unexpected template grants or role: %+v", s)
				}
			}
			tuple := func(s Settings) string {
				return strings.TrimSpace(strings.Join([]string{s.Agent, s.Model, s.Effort}, " "))
			}
			checkGrants(template.Settings)
			if got := tuple(template.Settings); got != test.defaultSettings {
				t.Fatalf("default %q, want %q", got, test.defaultSettings)
			}
			var variants []string
			for _, variant := range template.Variants {
				checkGrants(variant.Settings)
				variants = append(variants, variant.Name+" "+tuple(variant.Settings))
			}
			if !slices.Equal(variants, test.variants) {
				t.Fatalf("variants %q, want %q", variants, test.variants)
			}
			role, err := assets.BoxTeamSkill.ReadFile("instructions-v1/roles/" + test.name + ".md")
			if err != nil || !strings.Contains(string(role), "You answer for:") {
				t.Fatalf("missing published role or date rule: %v", err)
			}
		})
	}
	got, err := TemplateReferences(root)
	if err != nil || !slices.Equal(got, wantNames) || !slices.EqualFunc(boxrole.Builtins(), wantNames, func(role, name string) bool { return "team-"+role == name }) {
		t.Fatalf("built-in list %v, role choices %v, want %v: %v", got, boxrole.Builtins(), wantNames, err)
	}
	for previous, remedy := range map[string]string{
		"architect":                 "yoloctl box template ls",
		"builtin/chat-reviewer":     "yoloctl box template ls",
		"builtin/project-developer": "yoloctl box template ls",
	} {
		if _, err := Load(root, previous); err == nil || !strings.Contains(err.Error(), remedy) {
			t.Errorf("retired %s: %v", previous, err)
		}
	}
}
