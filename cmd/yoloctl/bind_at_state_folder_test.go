package main

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

const codexStateDest = "/home/sandbox/.codex"

func refusedAtStateFolder(err error, dest string) bool {
	return err != nil && IsUserError(err) && strings.Contains(err.Error(), "mount target "+dest+" conflicts with "+dest+"; choose another target")
}

// The agent's state folder holds the account's own mount, so a requested bind
// there would be dropped without a word.
func TestCreateAndCopyRefuseABindAtTheStateFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := account.New("default", "default").Save(); err != nil {
		t.Fatal(err)
	}
	stubStoppedSpaceResolver(t)
	dir, extra := canonicalTempDir(t), canonicalTempDir(t)
	saveSpaceForTest(t, "default", dir)
	create := func(name string, args ...string) error {
		_, _, err := execCmd(t, newAgentboxCreateCmd(), "", append([]string{name, "--workdir", dir, "--manifest-only"}, args...)...)
		return err
	}
	for _, target := range []string{claudeStateDest, claudeStateDest + "/", "/home/sandbox/./.claude"} {
		if err := create("refused", "--agent", "claude", "--mount", extra+":"+target); !refusedAtStateFolder(err, claudeStateDest) {
			t.Errorf("create at %s: %v", target, err)
		}
	}
	if _, err := agentbox.Load("default", "refused"); err == nil {
		t.Error("a refused create saved a declaration")
	}
	if err := create("shell", "--agent", "none", "--account", "none", "--mount", extra+":"+claudeStateDest); err != nil {
		t.Errorf("a box without an agent: %v", err)
	}
	if err := create("source", "--agent", "claude", "--mount", extra+":"+codexStateDest); err != nil {
		t.Fatalf("another agent's folder: %v", err)
	}
	copyTo := func(name string, args ...string) error {
		_, _, err := execCmd(t, newAgentboxCopyCmd(), "", append([]string{"source", name, "--manifest-only"}, args...)...)
		return err
	}
	if err := copyTo("same"); err != nil {
		t.Errorf("copy with the same agent: %v", err)
	}
	if err := copyTo("switched", "--agent", "codex"); !refusedAtStateFolder(err, codexStateDest) {
		t.Errorf("copy with another agent: %v", err)
	}
}

func TestSetRefusesABindAtTheStateFolder(t *testing.T) {
	f := sessionStepFixture(t, "claude")
	if _, _, err := applyAgentStateMount(f.cfg); err != nil {
		t.Fatal(err)
	}
	own, _ := generatedStateMount(f.cfg)
	for target, refused := range map[string]bool{claudeStateDest: true, claudeStateDest + "/": true, codexStateDest: false} {
		cfg := *f.cfg
		_, err := applySetOptions(&cfg, setOptions{Mounts: []agentbox.Mount{{Source: "/srv/project", Target: target}}})
		if refused != refusedAtStateFolder(err, claudeStateDest) || !refused && err != nil {
			t.Errorf("%s: %v", target, err)
		}
	}
	if changed, err := applySetOptions(f.cfg, setOptions{Mounts: []agentbox.Mount{own}}); changed || err != nil {
		t.Errorf("the box's own mount again: %v %v", changed, err)
	}
}

func TestBoxEditRefusesABindAtTheStateFolder(t *testing.T) {
	project := canonicalTempDir(t)
	at := func(target string) agentbox.Mount { return agentbox.Mount{Source: project, Target: target} }
	for _, tc := range []struct {
		name    string
		saved   []agentbox.Mount // beside the box's own
		change  func(*agentbox.Config)
		refused string
	}{
		{"new", nil, func(c *agentbox.Config) { c.Mounts = append(c.Mounts, at(claudeStateDest)) }, claudeStateDest},
		{"new, other spelling", nil, func(c *agentbox.Config) { c.Mounts = append(c.Mounts, at(claudeStateDest+"/")) }, claudeStateDest},
		{"own source changed", nil, func(c *agentbox.Config) { c.Mounts[0].Source = project }, claudeStateDest},
		{"saved earlier", []agentbox.Mount{at(claudeStateDest + "/")}, func(c *agentbox.Config) { c.UnconfinedNetwork = true }, ""},
		{"own removed", nil, func(c *agentbox.Config) { c.Mounts = nil }, ""},
		{"saved, then the agent whose folder it is", []agentbox.Mount{at(codexStateDest)}, func(c *agentbox.Config) { c.Agent = "codex" }, codexStateDest},
		{"another folder", nil, func(c *agentbox.Config) { c.Mounts = append(c.Mounts, at("/srv/project")) }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionStepFixture(t, "claude")
			saveSpaceForTest(t, "work", project, spaceconfig.Mount{Source: project, Writable: true})
			f.actual = agentbox.ActualState{}
			if _, _, err := applyAgentStateMount(f.cfg); err != nil {
				t.Fatal(err)
			}
			f.cfg.Mounts = append(f.cfg.Mounts, tc.saved...)
			next := *f.cfg
			next.Mounts = append([]agentbox.Mount(nil), f.cfg.Mounts...)
			tc.change(&next)
			_, err := editBoxTo(t, f.cfg, &next)
			if tc.refused == "" && err != nil || tc.refused != "" && !refusedAtStateFolder(err, tc.refused) {
				t.Fatalf("got %v, want a refusal at %q", err, tc.refused)
			}
		})
	}
}
