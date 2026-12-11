package modelcatalog

import (
	"slices"
	"testing"
)

func TestNormalizeAgyUsesBaseSlugsAndNumericFamilies(t *testing.T) {
	catalog, err := NormalizeAgy([]byte(`{"command":{"data":{"models":[
		{"id":"gemini-4-neon-xhigh","label":"Gemini 4 Neon (XHigh)"},
		{"id":"gemini-5.9-neon-high"},
		{"id":"gemini-5.10-neon-low"},
		{"id":"gemini-5.10-neon-high"},
		{"id":"claude-opus-5-5-high"},
		{"id":"claude-opus-5-10-medium"},
		{"id":"gemini-pro-orchestrator-neon"},
		{"id":" invalid"}
	]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := AgyCatalog{"claude-opus-5-10", "claude-opus-5-5", "gemini-4-neon", "gemini-5.10-neon", "gemini-5.9-neon", "gemini-pro-orchestrator-neon"}
	if !slices.Equal(catalog, want) {
		t.Fatalf("normalized = %v, want %v", catalog, want)
	}
	for request, expected := range map[string]string{
		"neon": "gemini-5.10-neon", "opus": "claude-opus-5-10",
		"gemini-4-neon": "gemini-4-neon", "gemini-4-neon-xhigh": "gemini-4-neon-xhigh",
		"Gemini 4 Neon (XHigh)": "Gemini 4 Neon (XHigh)", "": "",
	} {
		if got, ok := catalog.ResolveAgyModel(request); !ok || got != expected {
			t.Errorf("ResolveAgyModel(%q) = %q, want %q", request, got, expected)
		}
	}
	var seed AgyCatalog
	if got, ok := seed.ResolveAgyModel("hydrogen"); !ok || got != "gemini-4-hydrogen" {
		t.Errorf("seed Hydrogen resolved to %q", got)
	}
	if _, err := NormalizeAgy([]byte(`{"type":"error","message":"sign in required"}`)); err == nil {
		t.Fatal("logged-out listing returned a usable catalog")
	}
}

func TestAgyLiteralModelCanEncodeItsEffort(t *testing.T) {
	for _, model := range []string{"gemini-4-neon-xhigh", "Gemini 4 Neon (XHigh)", "Claude Opus 5.5 (Medium)"} {
		if !AgyModelHasEffort(model) {
			t.Errorf("%q did not encode its effort", model)
		}
	}
	for _, model := range []string{"gemini-4-neon", "Gemini 4 Neon", "Orchestrator (Neon)", ""} {
		if AgyModelHasEffort(model) {
			t.Errorf("%q unexpectedly encoded effort", model)
		}
	}
}
