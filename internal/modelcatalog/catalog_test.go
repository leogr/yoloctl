package modelcatalog

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const sampleCodex = `{
  "models": [
    {"slug":"gpt-6.2-sol","visibility":"list","supported_reasoning_levels":[{"effort":"medium"}]},
    {"slug":"gpt-6.10-sol","visibility":"list","supported_reasoning_levels":[{"effort":"ultra"},{"effort":"low"}]},
    {"slug":"gpt-6.10.0-sol","visibility":"list","supported_reasoning_levels":[{"effort":"high"}]},
    {"slug":"gpt-9.0-sol","visibility":"hide"},
    {"slug":"gpt-11.0-sol-preview","visibility":"list"},
    {"slug":"custom-gpt-99-sol","visibility":"list"},
    {"slug":"o3","visibility":"list","supported_reasoning_levels":[{"effort":"medium"},{"effort":"high"}]},
  {"slug":"gpt-6.1-terra","visibility":"list"}
  ]
}`

func TestNormalizeCodexModelFamilies(t *testing.T) {
	table, err := NormalizeCodex([]byte(sampleCodex), "0.175.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	sol := table.Families["sol"]
	if sol.ID != "gpt-6.10-sol" || !slices.Equal(sol.Efforts, []string{"low", "ultra"}) {
		t.Fatalf("sol = %+v", sol)
	}
	if table.Families["sol-preview"].ID != "gpt-11.0-sol-preview" || table.Families["terra"].ID != "gpt-6.1-terra" {
		t.Fatalf("families = %+v", table.Families)
	}
	if _, ok := table.Models["gpt-9.0-sol"]; ok || table.Models["gpt-6.2-sol"].ID != "gpt-6.2-sol" {
		t.Fatalf("exact visible model inventory = %+v", table.Models)
	}
}

func TestRegistrySharesVersionedTablesAcrossExactImages(t *testing.T) {
	root := t.TempDir()
	first := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	second := "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	third := "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	const platform = "linux/amd64"
	v1, err := NormalizeCodex([]byte(sampleCodex), "0.175.0", platform)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := NormalizeCodex([]byte(sampleCodex), "0.176.0", platform)
	if err != nil {
		t.Fatal(err)
	}
	initial := Registry{Root: root}
	for image, table := range map[string]*Catalog{first: v1, second: v2, third: v1} {
		if err := initial.Save(image, platform, ImageModels{CodexVersion: table.Version, Codex: table, AgyVersion: "1.5.25"}); err != nil {
			t.Fatal(err)
		}
	}
	tables, err := os.ReadDir(filepath.Join(root, "model-resolution", "codex"))
	if err != nil || len(tables) != 2 {
		t.Fatalf("three registrations should share two tables: %v, %v", tables, err)
	}
	restarted := Registry{Root: root}
	for image, want := range map[string]string{first: "0.175.0", second: "0.176.0", third: "0.175.0"} {
		installed, err := restarted.Load(image, platform)
		if err != nil {
			t.Fatal(err)
		}
		selection := installed.Selection(platform)
		if installed.Codex.Version != want || selection.CodexVersion != want || selection.AgyVersion != "1.5.25" || !selection.CodexCatalog {
			t.Fatalf("image %s: %+v", image, selection)
		}
	}
	if _, err := restarted.Load("yoloctl/agentbox:latest", platform); err == nil {
		t.Fatal("looked up a mutable tag")
	}
	if _, err := restarted.Load(first, "linux/arm64"); err == nil {
		t.Fatal("reused the table for another platform")
	}
}
