package modelcatalog

import (
	"reflect"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestResolveCodexModelUsesTheInstalledCatalog(t *testing.T) {
	table, err := NormalizeCodex([]byte(sampleCodex), "0.175.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ model, effort, submitted, key, level string }{
		{"sol", "ultra", "gpt-6.10-sol", "gpt-6.10-sol", "ultra"},
		{"o3", "medium", "o3", "o3", "medium"},
		{"o3", "ultra", "o3", "o3", ""},
		{"gpt-6.2-sol", "medium", "gpt-6.2-sol", "gpt-6.2-sol", "medium"},
		{"provider/saved-model", "high", "provider/saved-model", "", ""},
		{"", "xhigh", "", "", ""},
		{"unknown", "", "unknown", "", ""},
		{"sol", "medium", "gpt-6.10-sol", "gpt-6.10-sol", ""},
	} {
		got := table.Resolve("Codex", tt.model, tt.effort)
		want := Resolution{Model: tt.submitted, Effort: tt.effort, Key: tt.key, Level: tt.level, Source: "Codex", Version: table.Version}
		if got != want {
			t.Errorf("%+v: got %+v, want %+v", tt, got, want)
		}
	}
	if got := (*Catalog)(nil).Resolve("Codex", "sol", "ultra"); got != (Resolution{Model: "sol", Effort: "ultra"}) {
		t.Fatal(got)
	}
}

func TestCatalogExactAndUniqueReport(t *testing.T) {
	table, err := NormalizeCodex([]byte(`{"models":[
		{"slug":"gpt-6.2-sol","visibility":"list","display_name":"Sol"},
		{"slug":"gpt-6.3-sol","visibility":"list","display_name":"Sol"},
		{"slug":"sol","visibility":"list","display_name":"Sol literal"}
	]}`), "1.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	if r := table.Resolve("Codex", "sol", ""); r.Key != "sol" {
		t.Fatal(r)
	}
	if _, ok := table.Report("", "", "Sol"); ok {
		t.Fatal("ambiguous label")
	}
	if m, ok := table.Report("", "gpt-6.2-sol", "Sol"); !ok || m.ID != "gpt-6.2-sol" {
		t.Fatal(m)
	}
	if m, ok := table.Report("", "", "Sol literal"); !ok || m.ID != "sol" {
		t.Fatal(m)
	}
	if got := table.Display("gpt-6.2-sol"); got != "Sol 6.2" {
		t.Fatal(got)
	}
	table.Models["provider/gpt-6.2-sol"] = Model{ID: "provider/gpt-6.2-sol", Family: "sol", Number: "6.2"}
	if got := table.Display("gpt-6.2-sol"); got != "Sol 6.2 (gpt-6.2-sol)" {
		t.Fatal(got)
	}
}

func TestCodexRequirementsPreserveSystemPolicy(t *testing.T) {
	original := []byte(`allowed_approval_policies = ["never"]
[models.new_thread]
model = "native-model"
model_reasoning_effort = "low"
service_tier = "fast"
[network]
enabled = true
`)
	var data map[string]any
	if err := toml.Unmarshal(original, &data); err != nil {
		t.Fatal(err)
	}
	if err := ApplyCodexNewThread(data, "gpt-6.2-sol", "ultra"); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"allowed_approval_policies": []any{"never"},
		"models": map[string]any{"new_thread": map[string]any{
			"model": "gpt-6.2-sol", "model_reasoning_effort": "ultra", "service_tier": "fast",
		}},
		"network": map[string]any{"enabled": true},
	}
	if !reflect.DeepEqual(data, want) {
		t.Fatalf("requirements = %#v", data)
	}
	if err := ApplyCodexNewThread(data, "", ""); err != nil || !reflect.DeepEqual(data, want) {
		t.Fatalf("empty request changed the requirements: %#v, %v", data, err)
	}
}

func TestCodexRequirementsHandlesEmptyAndIncompatibleSystemFiles(t *testing.T) {
	doc := make(map[string]any)
	want := map[string]any{
		"models": map[string]any{"new_thread": map[string]any{"model_reasoning_effort": "xhigh"}},
	}
	if err := ApplyCodexNewThread(doc, "", "xhigh"); err != nil || !reflect.DeepEqual(doc, want) {
		t.Fatalf("effort-only projection: %#v, %v", doc, err)
	}
	for _, invalid := range []map[string]any{
		{"models": true},
		{"models": map[string]any{"new_thread": 1}},
	} {
		if err := ApplyCodexNewThread(invalid, "gpt-6.2-sol", ""); err == nil {
			t.Fatalf("incompatible requirements accepted: %#v", invalid)
		}
	}
}

func TestEffortMappingIsIndependent(t *testing.T) {
	for _, table := range []*Catalog{nil, {Version: "1.2"}} {
		for _, model := range []string{"", "provider/unknown"} {
			got := table.Resolve("Pi", model, "medium", "low", "medium")
			if got.Key != "" || got.Level != "medium" || got.Model != model || got.Effort != "medium" {
				t.Fatal(got)
			}
			if got := table.Resolve("Pi", model, "other", "low", "medium"); got.Level != "" || got.Effort != "other" {
				t.Fatal(got)
			}
		}
	}
}
