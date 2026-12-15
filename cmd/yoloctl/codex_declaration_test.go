package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
)

const codexReservedMount = "The Codex default prompt needs data_mounts.model-resolution. To keep your mount, set --no-default-prompt."

func TestCodexBoxSetRejectsMountBeforeEitherSavePath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: "codex", Account: "shared", Image: "img:1",
		Workdir: agentbox.NewEphemeralWorkdir("coder"), NoDefaultPrompt: true,
		DataMounts: boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly},
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	valid := readManifest(t, cfg.Path())
	legacy := strings.Replace(valid, "no_default_prompt: true", "no_default_prompt: false", 1)
	if legacy == valid {
		t.Fatal("fixture did not contain the opt-out")
	}
	off := false
	role, sameModel := "manager", cfg.Model
	calls := stubSetReconcile(t)
	for _, trial := range []struct {
		name, manifest string
		options        setOptions
	}{
		{"re-enable", valid, setOptions{NoDefaultPrompt: &off}},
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

func TestCodexBoxSetCanDisableTeamSkillWithItsOwnRequirementsMount(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: "codex", Account: "shared", Image: "img:1",
		Workdir: agentbox.NewEphemeralWorkdir("coder"), NoTeamSkill: true,
		DataMounts: boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly},
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	disabled := readManifest(t, cfg.Path())
	calls := stubSetReconcile(t)
	enable := false
	if err := runSet(t.Context(), io.Discard, cfg.Space, cfg.Name, setOptions{NoTeamSkill: &enable}); err == nil || err.Error() != codexReservedMount {
		t.Fatalf("re-enabling the team over the person's mount returned %v", err)
	}
	if got := readManifest(t, cfg.Path()); got != disabled || len(*calls) != 0 {
		t.Fatal("the rejected set wrote the manifest or reached reconcile")
	}
	retained := strings.Replace(disabled, "no_team_skill: true", "no_team_skill: false", 1)
	if retained == disabled {
		t.Fatal("fixture did not contain the no-team setting")
	}
	if err := os.WriteFile(cfg.Path(), []byte(retained), 0o600); err != nil {
		t.Fatal(err)
	}
	disable := true
	if err := runSet(t.Context(), io.Discard, cfg.Space, cfg.Name, setOptions{NoTeamSkill: &disable}); err != nil {
		t.Fatalf("disabling the team did not keep the user's mount: %v", err)
	}
	saved, err := agentbox.Load(cfg.Space, cfg.Name)
	if err != nil || !saved.NoTeamSkill || saved.NoDefaultPrompt ||
		saved.DataMounts[agentnpm.CodexDataFolder] != boxdata.ReadOnly || len(*calls) != 1 {
		t.Fatalf("disabling the team did not preserve the prompt and mount: %+v, %v", saved, err)
	}
}
