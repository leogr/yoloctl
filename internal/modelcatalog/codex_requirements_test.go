package modelcatalog

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestResolveCodexModelUsesTheInstalledCatalog(t *testing.T) {
	table, err := NormalizeCodex([]byte(sampleCodex), "0.175.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		model, effort string
		want, reason  string
	}{
		{model: "sol", effort: "ultra", want: "gpt-6.10-sol"},
		{model: "o3", effort: "medium", want: "o3"},
		{model: "o3", effort: "ultra", reason: "choose high, medium"},
		{model: "gpt-6.2-sol", effort: "medium", want: "gpt-6.2-sol"},
		{model: "provider/saved-model", effort: "high", want: "provider/saved-model"},
		{effort: "xhigh"},
		{model: "unknown", reason: "set a full model ID"},
		{model: "sol", effort: "medium", reason: "choose low, ultra"},
	} {
		got, err := table.ResolveCodexModel(test.model, test.effort)
		if test.reason == "" {
			if err != nil || got != test.want {
				t.Errorf("model %q and effort %q: got %q, %v", test.model, test.effort, got, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("model %q and effort %q: got %q, %v", test.model, test.effort, got, err)
		}
	}
	if _, err := (*Catalog)(nil).ResolveCodexModel("sol", "ultra"); err == nil {
		t.Fatal("selected a family without installed catalog evidence")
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
