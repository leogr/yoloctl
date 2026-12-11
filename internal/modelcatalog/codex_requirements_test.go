package modelcatalog

import (
	"bytes"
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
	projected, err := CodexRequirements(original, "gpt-6.2-sol", "ultra")
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := toml.Unmarshal(projected, &data); err != nil {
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
	if native, err := CodexRequirements(original, "", ""); err != nil || !bytes.Equal(native, original) {
		t.Fatalf("native requirements were changed: %q, %v", native, err)
	}
}

func TestCodexRequirementsHandlesEmptyAndIncompatibleSystemFiles(t *testing.T) {
	var data struct {
		Models struct {
			NewThread struct {
				Model  string `toml:"model"`
				Effort string `toml:"model_reasoning_effort"`
			} `toml:"new_thread"`
		} `toml:"models"`
	}
	out, err := CodexRequirements(nil, "", "xhigh")
	if err != nil {
		t.Fatal(err)
	}
	if err := toml.Unmarshal(out, &data); err != nil || data.Models.NewThread.Model != "" || data.Models.NewThread.Effort != "xhigh" {
		t.Fatalf("effort-only projection: %q, %v", out, err)
	}
	for _, invalid := range []string{"models = true", "[models]\nnew_thread = 1", "invalid TOML"} {
		if output, err := CodexRequirements([]byte(invalid), "gpt-6.2-sol", ""); err == nil || output != nil {
			t.Fatalf("incompatible requirements %q replaced: %q, %v", invalid, output, err)
		}
	}
}
