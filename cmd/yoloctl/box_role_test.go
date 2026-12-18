package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

func TestBoxSetRoleAcceptsAgentless(t *testing.T) {
	cfg := &agentbox.Config{Agent: "none", Account: "none"}
	next := "/workdir/reviewer"
	if changed, err := applySetOptions(cfg, setOptions{Role: &next}); err != nil || !changed ||
		cfg.Role != next {
		t.Fatalf("role selection: %+v, %v", cfg, err)
	}
	if changed, err := applySetOptions(cfg, setOptions{Role: new(string)}); err != nil || !changed || cfg.Role != "" {
		t.Fatalf("explicit clear: %+v, %v", cfg, err)
	}
	bad := "relative/reviewer"
	if changed, err := applySetOptions(cfg, setOptions{Role: &bad}); err == nil || changed || cfg.Role != "" {
		t.Fatalf("invalid role changed the declaration: %+v, %v", cfg, err)
	}
}
