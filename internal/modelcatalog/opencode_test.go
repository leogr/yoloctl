package modelcatalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const openCodeRows = `{"data":[
 {"enabled":true,"providerID":"team","id":"gpt-6.2-sol","name":"Sol","family":"gpt","variants":[{"id":"low"}]},
 {"enabled":true,"providerID":"team","id":"gpt-6.10-sol","name":"Sol","family":"gpt","variants":[{"id":"low"},{"id":"high"}],"extra":"discard-me"},
 {"enabled":true,"providerID":"Team","id":"gpt-6.10-sol","name":"Other","variants":[]},
 {"enabled":true,"providerID":"Team","id":"sol","name":"Real","variants":[]},
 {"enabled":true,"providerID":"team","id":"org/nested:0","name":"One","variants":[{"id":"high"}]},
 {"enabled":true,"providerID":"ambiguous","id":"gpt-8-sol","name":"A"},
 {"enabled":true,"providerID":"ambiguous","id":"gemini-9-sol","name":"B"}
]}`

func TestOpenCodeList(t *testing.T) {
	data, err := NormalizeOpenCode([]byte(openCodeRows), "2.6.6", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	table := data.table()
	for input, want := range map[string]string{
		"team/sol": "team/gpt-6.10-sol", "Team/sol": "Team/sol", "team/org/nested:0": "team/org/nested:0",
		"ambiguous/sol": "", "github-copilot/sol": "", "sol": "", "team/gpt-6.2-sol": "team/gpt-6.2-sol",
	} {
		got := table.Resolve("OpenCode", input, "high")
		if got.Key != want || want != "" && got.Model != want || want == "" && got.Model != input || got.Effort != "high" || got.Version != "2.6.6" || got.Source != "OpenCode" {
			t.Fatal(input, got)
		}
		if (got.Level == "high") != (input == "team/sol" || input == "team/org/nested:0") {
			t.Fatal(input, got)
		}
	}
	if _, ok := table.Report("team", "", "Sol"); ok {
		t.Fatal("reversed duplicate label")
	}
	if m, ok := table.Report("team", "", "One"); !ok || m.ID != "team/org/nested:0" {
		t.Fatal(m)
	}
	if _, ok := table.Report("Team", "team/gpt-6.2-sol", "Sol"); ok {
		t.Fatal("crossed provider")
	}
	if table.Display("team/gpt-6.10-sol") != "Sol 6.10 (team/gpt-6.10-sol)" {
		t.Fatal(table.Models)
	}
	if _, ok := table.Report("team", "team/gpt-6.2-sol", "Sol"); !ok {
		t.Fatal("label hid an exact key")
	}
}

func TestOpenCodeCaptureIdentity(t *testing.T) {
	const platform = "linux/arm64"
	for _, s := range []string{"", "{}", `{"data":[]}`, strings.ReplaceAll(openCodeRows, "true", "false"), strings.Replace(openCodeRows, "gpt-6.2-sol", "gpt-6.10-sol", 1), strings.Replace(openCodeRows, "team", "team/other", 1)} {
		if _, err := NormalizeOpenCode([]byte(s), "2.6.6", platform); err == nil {
			t.Fatalf("invalid capture accepted %q", s)
		}
	}
	data, err := NormalizeOpenCode([]byte(openCodeRows), "2.6.6", platform)
	if err != nil {
		t.Fatal(err)
	}
	r := Registry{Root: t.TempDir()}
	image := "sha256:" + strings.Repeat("a", 64)
	if err := r.Save(image, platform, ImageModels{OpenCode: data}); err != nil {
		t.Fatal(err)
	}
	check := func(id, plat, want string) {
		t.Helper()
		got, err := r.OpenCode(image, id, plat)
		if err != nil || got.Resolve("OpenCode", "team/sol", "").Version != want {
			t.Fatal(id, plat, got, err)
		}
	}
	check("box", "linux/amd64", "")
	check("box", platform, "2.6.6")
	data.Version = "2.7.0"
	if err := r.SaveOpenCodeUpdate("box", platform, data); err != nil {
		t.Fatal(err)
	}
	check("box", platform, "2.7.0")
	check("other", platform, "2.6.6")
	path := filepath.Join(r.Root, openCodePath("containers", "box", platform))
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), "discard-me") {
		t.Fatal(err, string(raw))
	}
	if err := r.SaveOpenCodeUpdate("box", platform, nil); err != nil {
		t.Fatal(err)
	}
	check("box", platform, "")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	check("box", platform, "")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.OpenCode(image, "box", platform); err == nil {
		t.Fatal("unsafe update treated as missing")
	}
}
