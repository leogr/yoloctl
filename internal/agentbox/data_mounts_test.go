package agentbox

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestDataMountDeclarationRoundTrip(t *testing.T) {
	const base = "name: trial\nspace: default\naccount: none\n"
	for _, extra := range []string{"", "data_mounts:\n  tools: ro\n  state: rw\n"} {
		var c Config
		if err := strictyaml.Decode([]byte(base+extra), &c); err != nil {
			t.Fatal(err)
		}
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
		data, err := strictyaml.Marshal(&c)
		if err != nil {
			t.Fatal(err)
		}
		var got Config
		if err := strictyaml.Decode(data, &got); err != nil || !reflect.DeepEqual(got.DataMounts, c.DataMounts) {
			t.Fatalf("data_mounts after round trip: %+v, %v", got.DataMounts, err)
		}
	}
	for _, extra := range []string{"bad/folder: rw", "../state: ro", "state: invalid", "state: true"} {
		var c Config
		err := strictyaml.Decode([]byte(base+"data_mounts:\n  "+extra+"\n"), &c)
		if err == nil && c.Validate() == nil {
			t.Fatalf("accepted %s", extra)
		}
	}
}

func TestDataMountsAreResolvedWithFeaturesAndReportBothOwners(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := layout.FeaturesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.yaml"), []byte("name: fixture\ndata_mounts:\n  feature-folder: ro\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &Config{Name: "trial", Space: "default", Features: []string{"fixture", "fixture"}, DataMounts: boxdata.Declarations{"box-folder": "rw"}}
	got, err := ResolveDataMounts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := []DataMount{
		{Folder: "box-folder", Mode: "rw", Origin: `box "trial"`, Target: path.Join(layout.BoxDataGuestRoot, "box-folder")},
		{Folder: "feature-folder", Mode: "ro", Origin: `feature "fixture"`, Target: path.Join(layout.BoxDataGuestRoot, "feature-folder")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	mounts, err := dataMountsForDisk(cfg.Name, "/native", got)
	if err != nil || len(mounts) != 2 || mounts[0].Source != "/native/box-data/trial/box-folder" || mounts[0].ReadOnly || mounts[1].Source != "/native/box-data/trial/feature-folder" || !mounts[1].ReadOnly {
		t.Fatalf("binds %+v, %v", mounts, err)
	}
	cfg.DataMounts["feature-folder"] = "ro"
	_, err = ResolveDataMounts(cfg)
	if err == nil || !strings.Contains(err.Error(), `box "trial" and feature "fixture"`) || !strings.Contains(err.Error(), "remove or rename") {
		t.Fatalf("collision: %v", err)
	}
}

func TestDataMountReservedTargets(t *testing.T) {
	for _, target := range []string{"/", "/var/lib", layout.BoxDataGuestRoot, layout.BoxDataGuestRoot + "/leaf"} {
		cfg := &Config{Name: "trial", Space: "default", Mounts: []Mount{{Source: "/workdir/tools", Target: target}}}
		if err := ValidateDataMountDeclaration(cfg); err != nil {
			t.Fatalf("rejected an existing target with no selected folders: %v", err)
		}
		cfg.DataMounts = boxdata.Declarations{"leaf": "rw"}
		if err := ValidateDataMountDeclaration(cfg); err == nil {
			t.Fatalf("accepted overlapping target %s", target)
		}
	}
	cfg := &Config{Name: "trial", Space: "default", DataMounts: boxdata.Declarations{"leaf": "rw"}, Mounts: []Mount{{Source: "/workdir/tools", Target: layout.BoxDataGuestRoot + "-other"}}}
	if err := ValidateDataMountDeclaration(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestCodexGeneratedDataMountRequiresNativeAllocation(t *testing.T) {
	cfg := &Config{Name: "trial", Space: "default", Agent: "codex"}
	legacy, err := resolveDataMounts(cfg, false)
	if err != nil || len(legacy) != 0 {
		t.Fatalf("legacy mount resolution: %+v, %v", legacy, err)
	}
	plain, err := resolveDataMounts(cfg, true)
	if err != nil || len(plain) != 1 || plain[0].Folder != "model-resolution" || plain[0].Mode != boxdata.ReadOnly {
		t.Fatalf("plain native Codex mount resolution: %+v, %v", plain, err)
	}
	cfg.Features = []string{participantChatFeature}
	native, err := resolveDataMounts(cfg, true)
	if err != nil || len(native) != 3 || native[0].Folder != "airc" || native[0].Mode != boxdata.ReadWrite ||
		native[1].Folder != "chat-member" || native[1].Mode != boxdata.ReadOnly ||
		native[2].Folder != "model-resolution" || native[2].Mode != boxdata.ReadOnly {
		t.Fatalf("native mount resolution: %+v, %v", native, err)
	}
	cfg.Features = nil
	cfg.DataMounts = boxdata.Declarations{"retained": boxdata.ReadOnly}
	legacy, err = resolveDataMounts(cfg, false)
	if err != nil || len(legacy) != 1 || legacy[0].Folder != "retained" {
		t.Fatalf("explicit declaration outside native allocation: %+v, %v", legacy, err)
	}
}

func TestCodexRequirementsReserveExplicitFolderAndOrdinaryMounts(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := layout.FeaturesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "retained.yaml"), []byte("name: retained\ndata_mounts:\n  model-resolution: ro\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Name: "trial", Space: "default", Agent: "codex", Account: "shared", Image: "img:1"}
	for _, test := range []struct {
		name     string
		extra    func(*Config)
		expected error
	}{
		{"read-only", func(c *Config) { c.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly} }, errCodexRequirementsExplicitMount},
		{"writable", func(c *Config) { c.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadWrite} }, errCodexRequirementsExplicitMount},
		{"feature", func(c *Config) { c.Features = []string{"retained"} }, errCodexRequirementsExplicitMount},
		{"ordinary mount", func(c *Config) { c.Mounts = []Mount{{Source: "/workdir/shared", Target: "/etc"}} }, errCodexRequirementsMasked},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := cfg
			test.extra(&c)
			if _, err := ResolveDataMounts(&c); err != nil {
				t.Fatalf("raw old mount resolution refused: %v", err)
			}
			if err := ValidateDataMountDeclaration(&c); !errors.Is(err, test.expected) {
				t.Fatalf("policy validation returned %v, want %v", err, test.expected)
			}
			if err := c.Save(); !errors.Is(err, test.expected) || c.ID != "" {
				t.Fatalf("save validation assigned identity or returned %v", err)
			}
			c.NoTeamSkill = true
			if err := ValidateDataMountDeclaration(&c); err != nil {
				t.Fatalf("no-team declaration did not allow the mount: %v", err)
			}
			c.NoTeamSkill = false
			if err := ValidateDataMountDeclaration(&c); !errors.Is(err, test.expected) {
				t.Fatalf("re-enabling the team allowed a conflicting mount: %v", err)
			}
			c.NoDefaultPrompt = true
			if err := ValidateDataMountDeclaration(&c); err != nil {
				t.Fatalf("prompt opt-out did not allow the mount: %v", err)
			}
			c.Agent, c.NoDefaultPrompt = "claude", false
			if err := ValidateDataMountDeclaration(&c); err != nil {
				t.Fatalf("another agent could not keep its mount: %v", err)
			}
		})
	}
}
