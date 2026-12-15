package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/session"
)

func TestTemplateRolePromptPublication(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, boxskills.PromptSet), 0755); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: "worker", Role: "dev", DefaultRole: &boxrole.Snapshot{Source: "legacy", Text: "old content"}}
	file := filepath.Join(root, boxskills.PromptSet, cfg.Name, boxskills.PromptLeaf)
	for _, test := range []struct{ role, expected string }{
		{"dev", "`" + boxrole.BuiltinRoot + "/dev/ROLE.md`"},
		{"/workdir/team reviewer", "`/workdir/team reviewer/ROLE.md`"},
		{"/workdir/team`reviewer", "`` /workdir/team`reviewer/ROLE.md ``"},
		{"", ""},
	} {
		cfg.Role = test.role
		if err := publishBoxPrompt(root, cfg); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if strings.Contains(text, "old content") || strings.Contains(text, "Your role:") != (test.expected != "") ||
			(test.expected != "" && !strings.Contains(text, test.expected)) {
			t.Fatalf("incorrect AGENTS.md for %q: %s", cfg.Role, text)
		}
	}
}

func TestLegacyPromptWithoutTeamOmitsBuiltinRolePointer(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, boxskills.PromptSet), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: "coder", Agent: "claude", NoTeamSkill: true}
	for _, role := range []string{"dev", boxrole.BuiltinRoot + "/manager", "/workdir/custom/manager"} {
		cfg.Role = role
		if err := publishBoxPrompt(root, cfg); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(root, boxskills.PromptSet, cfg.Name, boxskills.PromptLeaf))
		if err != nil {
			t.Fatal(err)
		}
		want := strings.HasPrefix(role, "/workdir/")
		if strings.Contains(string(raw), "Your role: read") != want || !strings.Contains(string(raw), "# yoloctl") {
			t.Fatalf("unexpected legacy prompt with role %q: %s", role, raw)
		}
	}
}

func TestTemplateRoleRetirementOnRetainedStart(t *testing.T) {
	for _, tc := range []struct {
		name, role string
		optOut     bool
	}{
		{name: "reassign", role: "dev"},
		{name: "clear"},
		{name: "clear with prompt opt-out", optOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const roleText = "Original frozen role.\n"
			root := t.TempDir()
			cfg := claudeBox()
			cfg.NoDefaultPrompt = tc.optOut
			cfg.DefaultRole = &boxrole.Snapshot{Source: "legacy", Text: roleText, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(roleText)))}
			rel := filepath.Join("roles", cfg.Name, cfg.DefaultRole.Digest)
			if err := safepath.PrivateDirectory(root, rel, os.Getuid(), os.Getgid()); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, rel)
			for _, leaf := range []string{"role.md", boxskills.PromptLeaf} {
				if err := os.WriteFile(filepath.Join(dir, leaf), []byte(roleText), 0o400); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(root, boxskills.PromptSet), 0o755); err != nil {
				t.Fatal(err)
			}
			state := fmt.Sprintf(`"Id":%q,"State":{"Status":"running","Running":true,"Pid":42,"StartedAt":"2026-11-14T10:00:00.1Z"},"Mounts":[{"Source":%q,"Destination":%q,"RW":false}]`, expectedRunID, dir, boxskills.Role)
			ctx, client, engineCalls := expectingRun(t, state)
			sessionViewFixture(t, cfg)
			viewResolver := newBoxStateResolver
			newBoxStateResolver = func() boxstate.Resolver {
				r := viewResolver()
				r.ProbeSession = func(context.Context, string, string, bool) boxstate.SessionInfo {
					return boxstate.SessionInfo{State: boxstate.SessionNone}
				}
				return r
			}
			if err := runSet(ctx, io.Discard, cfg.Space, cfg.Name, setOptions{Role: &tc.role}); err != nil {
				t.Fatal(err)
			}
			if calls := engineCalls(); calls != "" {
				t.Fatalf("role-only set called the runtime: %s", calls)
			}
			oldPrompt, oldGuard, oldBinary, oldHolder := prepareSessionPromptFn, guardFreshSessionImageFn, ensureVMBinaryFn, startHolderUnitFn
			oldLauncher, oldDamage := boxLauncherFn, damagedProgramSetFn
			t.Cleanup(func() {
				prepareSessionPromptFn, guardFreshSessionImageFn, ensureVMBinaryFn, startHolderUnitFn = oldPrompt, oldGuard, oldBinary, oldHolder
				boxLauncherFn, damagedProgramSetFn = oldLauncher, oldDamage
			})
			guardFreshSessionImageFn = func(context.Context, string, string) error { return nil }
			ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
			boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
				return agentbox.LauncherSupport{NeedsRecreate: true}, nil
			}
			damagedProgramSetFn = func(string) error { return nil }
			var output strings.Builder
			t.Cleanup(bindCLITestLogger(t, &output))
			prepareSessionPromptFn = func(ctx context.Context, client *container.Client, saved *agentbox.Config) (agentbox.TeamLaunch, error) {
				if saved.DefaultRole != nil || saved.Role != tc.role {
					t.Fatalf("start did not load role-only save: %+v", saved)
				}
				return agentbox.TeamLaunch{}, prepareAgentPrompt(ctx, client, root, saved)
			}
			atHolder := errors.New("reached holder start on the retained run")
			startHolderUnitFn = func(context.Context, *container.Client, session.UnitSpec) error { return atHolder }
			if _, err := ensureAgentSession(held(ctx), client, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); !errors.Is(err, atHolder) {
				t.Fatalf("retained session did not reach holder start: %v", err)
			}
			if !strings.Contains(output.String(), agentbox.RecreateWarning(cfg.Name)) {
				t.Fatalf("retained session omitted the pre-launcher warning: %s", output.String())
			}
			if _, err := os.Lstat(filepath.Join(dir, boxskills.PromptLeaf)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("legacy AGENTS.md survived startup: %v", err)
			}
			if raw, err := os.ReadFile(filepath.Join(dir, "role.md")); err != nil || string(raw) != roleText {
				t.Fatalf("legacy role.md changed: %q, %v", raw, err)
			}
			raw, err := os.ReadFile(filepath.Join(root, boxskills.PromptSet, cfg.Name, boxskills.PromptLeaf))
			if tc.optOut {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("opt-out left the new prompt: %q, %v", raw, err)
				}
				return
			}
			if err != nil || strings.Contains(string(raw), roleText) || strings.Contains(string(raw), "Your role:") != (tc.role != "") ||
				(tc.role != "" && !strings.Contains(string(raw), boxrole.BuiltinRoot+"/dev/ROLE.md")) {
				t.Fatalf("incorrect per-box AGENTS.md: %q, %v", raw, err)
			}
		})
	}
}
