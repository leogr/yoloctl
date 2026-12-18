package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
)

const codexReservedMount = "Codex reserves data_mounts.model-resolution. Remove that entry or the feature that declares it."

func TestCodexBoxSetRejectsMountBeforeEitherSavePath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: "codex", Account: "shared", Image: "img:1",
		Workdir: agentbox.NewEphemeralWorkdir("coder"),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	legacy := readManifest(t, cfg.Path()) + "\ndata_mounts:\n  model-resolution: ro\n"
	role, sameModel := "manager", cfg.Model
	calls := stubSetReconcile(t)
	for _, trial := range []struct {
		name, manifest string
		options        setOptions
	}{
		{"role-only", legacy, setOptions{Role: &role}},
		{"unchanged", legacy, setOptions{Model: &sameModel}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if err := os.WriteFile(cfg.Path(), []byte(trial.manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			err := runSet(t.Context(), io.Discard, cfg.Space, cfg.Name, trial.options)
			if err == nil || err.Error() != codexReservedMount {
				t.Fatalf("conflicting set returned %v", err)
			}
			if got := readManifest(t, cfg.Path()); got != trial.manifest || len(*calls) != 0 {
				t.Fatalf("conflicting set changed the declaration or reached reconcile: %d calls", len(*calls))
			}
		})
	}
}

func TestCodexBoxEditRefusesMountAndPreservesSavedDeclaration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: "codex", Account: "shared", Image: "img:1",
		Workdir: agentbox.NewEphemeralWorkdir("coder"),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '\\ndata_mounts:\\n  model-resolution: rw\\n' >> \"$1\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)
	before := readManifest(t, cfg.Path())
	err := runEdit(t.Context(), io.Discard, cfg.Space, cfg.Name)
	if err == nil || err.Error() != codexReservedMount {
		t.Fatalf("conflicting edit returned %v", err)
	}
	if got := readManifest(t, cfg.Path()); got != before {
		t.Fatal("conflicting edit changed the declaration")
	}
}
