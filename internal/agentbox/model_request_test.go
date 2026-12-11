package agentbox

import (
	"testing"

	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestManagedModelManifestYAML(t *testing.T) {
	const base = "agent: claude\n"
	for _, tc := range []struct {
		yaml, model, effort string
	}{
		{yaml: base},
		{yaml: base + "model: vendor/model\neffort: medium\n", model: "vendor/model", effort: "medium"},
	} {
		var cfg Config
		if err := strictyaml.Decode([]byte(tc.yaml), &cfg); err != nil {
			t.Fatal(err)
		}
		raw, err := strictyaml.Marshal(&cfg)
		if err != nil {
			t.Fatal(err)
		}
		var loaded Config
		if err := strictyaml.Decode(raw, &loaded); err != nil {
			t.Fatal(err)
		}
		if cfg.Model != tc.model || cfg.Effort != tc.effort || loaded.Model != cfg.Model || loaded.Effort != cfg.Effort {
			t.Fatalf("model and effort failed to round trip: %+v", loaded)
		}
	}
}
