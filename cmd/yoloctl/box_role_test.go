package main

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
)

func TestBoxSetRoleReplacesLegacyAndAcceptsAgentless(t *testing.T) {
	const text = "Local instructions"
	cfg := &agentbox.Config{Agent: "none", Account: "none", DefaultRole: &boxrole.Snapshot{
		Source: "user/dev", Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), Text: text,
	}}
	next := "/workdir/reviewer"
	if changed, err := applySetOptions(cfg, setOptions{Role: &next}); err != nil || !changed ||
		cfg.DefaultRole != nil || cfg.Role != next {
		t.Fatalf("legacy migration: %+v, %v", cfg, err)
	}
	if changed, err := applySetOptions(cfg, setOptions{Role: new(string)}); err != nil || !changed || cfg.Role != "" {
		t.Fatalf("explicit clear: %+v, %v", cfg, err)
	}
	bad := "relative/reviewer"
	if changed, err := applySetOptions(cfg, setOptions{Role: &bad}); err == nil || changed || cfg.Role != "" {
		t.Fatalf("invalid role changed the declaration: %+v, %v", cfg, err)
	}
}
