package agentbox

import (
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
)

func TestDeclarationIdentitySurvivesEditsButNotNameReuse(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := &Config{Name: "coder", Space: "work", Image: "img:1"}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	id := c.ID
	if id == "" {
		t.Fatal("missing declaration identity")
	}
	c.ID = "" // removing the field in an editor cannot reset membership
	if err := c.Save(); err != nil || c.ID != id {
		t.Fatal("edit reset identity", err)
	}
	c.ID = NewIdentity()
	if err := c.Save(); err == nil {
		t.Fatal("identity was editable")
	}
	if err := c.Delete(); err != nil {
		t.Fatal(err)
	}
	replacement := &Config{Name: "coder", Space: "work", Image: "img:1"}
	if err := replacement.Save(); err != nil || replacement.ID == id {
		t.Fatal("name reuse inherited identity", err)
	}
}

func TestOrdinaryLegacySavesDoNotMintDeclarationIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := &Config{Name: "legacy", Space: "work", Image: "img:1"}
	path, err := layout.BoxPath(c.Space, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, []byte("schema_version: 2\nname: legacy\nspace: work\nimage: img:1\n"), fileMode); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.Save(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(c.Path())
		if err != nil || c.ID != "" || strings.Contains(string(raw), "\nid:") {
			t.Fatal("ordinary save introduced an identity field", err)
		}
		c, err = Load("work", "legacy")
		if err != nil {
			t.Fatal(err)
		}
		c.Image = "img:2"
	}
	// The enrollment service, rather than Save, explicitly requests identity.
	c.ID = NewIdentity()
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	id := c.ID
	c.ID = ""
	if err := c.Save(); err != nil || c.ID != id {
		t.Fatal("ordinary edit lost explicitly enrolled identity", err)
	}
}

func TestLegacyCodexModelSaveWithUnchangedTriggersDoesNotAssignIdentity(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := &Config{SchemaVersion: SchemaVersion, Name: "legacy", Space: "work", Agent: "codex", Account: "shared", Image: "img:1", Model: "sol", Triggers: trigger.List{{Name: "check", On: trigger.BoxStarted, Run: trigger.Action{Recipe: "workdir-changes"}}}}
	path, err := layout.BoxPath(c.Space, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := strictyaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, fileMode); err != nil {
		t.Fatal(err)
	}
	c, err = Load(c.Space, c.Name)
	if err != nil {
		t.Fatal(err)
	}
	c.Model = "terra"
	if err := c.Save(); err != nil || c.ID != "" {
		t.Fatalf("pair save assigned identity %q: %v", c.ID, err)
	}
	c.Triggers[0].Name = "changed"
	if err := c.Save(); err != nil || layout.ValidateIdentity(c.ID) != nil {
		t.Fatalf("trigger change did not assign identity: %q, %v", c.ID, err)
	}
}
