package main

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

func TestRemovedGeminiBoxNamesRemedy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, tc := range []struct {
		name     string
		features []string
	}{
		{name: "default features", features: []string{"gemini", "github"}},
		{name: "no explicit features"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{
				Name: "dev", Space: "default", Agent: "gemini", Account: "personal",
				Image: "yoloctl/agentbox:ubuntu-24.04", Features: tc.features,
			}
			err := requireResolvableManifest(t.Context(), cfg)
			if err == nil {
				t.Fatal("Gemini box resolved after removal")
			}
			for _, want := range []string{"Gemini CLI was removed", "yoloctl box edit", "yoloctl box destroy"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			cfg.Agent = "pi"
			cfg.Features = []string{"github"}
			if err := requireResolvableManifest(t.Context(), cfg); err != nil {
				t.Fatalf("edited box did not resolve: %v", err)
			}
		})
	}
}
