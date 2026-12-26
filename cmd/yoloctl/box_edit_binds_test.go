package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// editBox saves cfg, applies change to its text as the host's box edit does
// and returns the declaration saved afterwards.
func editBox(t *testing.T, cfg *agentbox.Config, change func(string) string) (*agentbox.Config, error) {
	t.Helper()
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	before, err := strictyaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	after := change(string(before))
	if after == string(before) {
		t.Fatalf("the edit changes nothing:\n%s", before)
	}
	apply, _ := editFixture(t, before)
	editErr := apply(controller.Principal{}, []byte(after))
	saved, err := agentbox.Load(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatalf("load after the edit (%v): %v", editErr, err)
	}
	return saved, editErr
}

// editBoxTo is editBox with the edited declaration as a whole.
func editBoxTo(t *testing.T, cfg, next *agentbox.Config) (*agentbox.Config, error) {
	t.Helper()
	body, err := strictyaml.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	return editBox(t, cfg, func(string) string { return string(body) })
}

// fakeVMCommands lets every command in the VM succeed and returns their log.
func fakeVMCommands(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "commands.log")
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("VM_COMMANDS", log)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$VM_COMMANDS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return log
}

// An edited workdir is the folder the box gets, not only the one shown.
func TestBoxEditChangesTheWorkdir(t *testing.T) {
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	link := filepath.Join(canonicalTempDir(t), "link")
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	host := agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: first, Canonical: first}
	replace := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	for _, tc := range []struct {
		name    string
		workdir agentbox.Workdir
		change  func(string) string
		want    agentbox.Workdir
		refused string
	}{
		{"source", host, replace("source: "+first, "source: "+second), agentbox.Workdir{Mode: host.Mode, Source: second, Canonical: second}, ""},
		{"source through a link", host, replace("source: "+first, "source: "+link), agentbox.Workdir{Mode: host.Mode, Source: link, Canonical: second}, ""},
		{"canonical removed", host, replace("    canonical: "+first+"\n", ""), host, ""},
		{"both", host, func(s string) string { return strings.ReplaceAll(s, first, second) }, agentbox.Workdir{Mode: host.Mode, Source: second, Canonical: second}, ""},
		{"ephemeral to host", agentbox.NewEphemeralWorkdir(), replace("mode: ephemeral\n", "mode: host\n    source: "+second+"\n"), agentbox.Workdir{Mode: host.Mode, Source: second, Canonical: second}, ""},
		{"host to ephemeral", host, replace("mode: host\n    source: "+first+"\n    canonical: "+first+"\n", "mode: ephemeral\n"), agentbox.NewEphemeralWorkdir(), ""},
		{"another setting", agentbox.Workdir{Mode: host.Mode, Source: link}, replace("workdir:\n", "unconfined_network: true\nworkdir:\n"), agentbox.Workdir{Mode: host.Mode, Source: link}, ""},
		{"a port that can't be served", host, replace("workdir:\n", "ports:\n    - target: 53\n      published: 53\n      protocol: udp\nworkdir:\n"), host, "ports[0]: a box port is always TCP on 127.0.0.1"},
		{"relative", host, replace("source: "+first, "source: elsewhere"), host, "must be an absolute path"},
		{"managed storage", host, replace("source: "+first, "source: /var/lib/yoloctl/account-state"), host, "intersects"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionStepFixture(t, "opencode")
			saveSpaceForTest(t, "work", first, spaceconfig.Mount{Source: first, Writable: true}, spaceconfig.Mount{Source: second, Writable: true})
			f.cfg.Workdir = tc.workdir
			f.inSync()
			f.actual.WorkdirSource, f.actual.WorkdirDest = f.cfg.WorkdirSource(), f.cfg.Workdir.ContainerPath()
			// The check before a replacement asks for the grants of these folders.
			var checked []string
			preflightManagedReconcile = func(_ context.Context, _ *container.Client, cfg *agentbox.Config) (func(bool) error, error) {
				checked = hostMountPaths(agentboxHostMounts(cfg))
				return nil, nil
			}
			saved, err := editBox(t, f.cfg, tc.change)
			if tc.want.IsHost() && tc.want.Canonical != tc.workdir.Canonical && (!slices.Equal(checked, []string{second}) || len(f.inner.calls) != 1) {
				t.Fatalf("checked %q, container calls %v", checked, f.inner.calls)
			}
			if tc.refused == "" && err != nil || tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)) {
				t.Fatalf("edit: %v, want %q", err, tc.refused)
			}
			if saved.Workdir != tc.want {
				t.Fatalf("saved %+v, want %+v", saved.Workdir, tc.want)
			}
		})
	}
}

// The host resolves a changed workdir: the controller cannot follow its links.
func TestHostResolvesAnEditedWorkdir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	link := filepath.Join(canonicalTempDir(t), "link")
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	doc := func(source string) []byte {
		return []byte("schema_version: 1\nagent_session: {resume: last}\nworkdir:\n  mode: host\n  source: " + source + "\n  canonical: " + first + "\n")
	}
	for source, want := range map[string]string{first: "", link: second, "elsewhere": "", "[": ""} {
		if got, err := resolveEditedWorkdir(doc(first), doc(source), controllerPathTestDiskID); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", source, got, err, want)
		}
	}
	if _, err := resolveEditedWorkdir(doc(first), doc(layout.AccountDiskMount(controllerPathTestDiskID)), controllerPathTestDiskID); err == nil || !strings.Contains(err.Error(), "intersects") {
		t.Errorf("managed storage: %v", err)
	}
	// What the host resolved wins over what the controller would find.
	cfg := &agentbox.Config{Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/var/project"}}
	if err := settleEditedBinds(&agentbox.Config{}, cfg, second, nil); err != nil || cfg.Workdir != (agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/var/project", Canonical: second}) {
		t.Errorf("settled %+v %v", cfg.Workdir, err)
	}
}

// Changing only the agent is enough: the last agent's own mount goes with it.
// A mount the person made or changed keeps its checks.
func TestBoxEditChangesTheAgent(t *testing.T) {
	project := canonicalTempDir(t)
	user := agentbox.Mount{Source: project, Target: "/srv/project"}
	for _, tc := range []struct {
		name     string
		explicit bool // the saved own mount says type: bind
		change   func(*agentbox.Config)
		want     []agentbox.Mount
		refused  string
	}{
		{name: "codex, type: bind", explicit: true, change: func(c *agentbox.Config) { c.Agent = "codex" }, want: []agentbox.Mount{user}},
		{name: "own mount made read-only", change: func(c *agentbox.Config) {
			c.Agent = "codex"
			c.Mounts[0].ReadOnly = true
		}, refused: "intersects"},
		{name: "own mount's type misspelled", change: func(c *agentbox.Config) {
			c.Agent = "codex"
			c.Mounts[0].Type = "bindd"
		}, refused: "bindd"},
		{name: "codex", change: func(c *agentbox.Config) { c.Agent = "codex" }, want: []agentbox.Mount{user}},
		{name: "none", change: func(c *agentbox.Config) { c.Agent, c.Account = "none", "none" }, want: []agentbox.Mount{user}},
		{name: "own mount changed too", change: func(c *agentbox.Config) {
			c.Agent = "codex"
			c.Mounts[0].Target = "/srv/state"
		}, refused: "intersects"},
		{name: "same agent", change: func(c *agentbox.Config) { c.UnconfinedNetwork = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionStepFixture(t, "claude")
			saveSpaceForTest(t, "work", project, spaceconfig.Mount{Source: project, Writable: true})
			f.actual = agentbox.ActualState{}
			if _, _, err := applyAgentStateMount(f.cfg); err != nil {
				t.Fatal(err)
			}
			if tc.explicit {
				f.cfg.Mounts[0].Type = agentbox.MountTypeBind
			}
			f.cfg.Mounts = append(f.cfg.Mounts, user)
			if tc.want == nil {
				tc.want = f.cfg.Mounts
			}
			next := *f.cfg
			next.Mounts = append([]agentbox.Mount(nil), f.cfg.Mounts...)
			tc.change(&next)
			saved, err := editBoxTo(t, f.cfg, &next)
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) || !slices.Equal(saved.Mounts, f.cfg.Mounts) {
					t.Fatalf("got %v, saved %+v", err, saved.Mounts)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			mounts := slices.DeleteFunc(saved.Mounts, func(m agentbox.Mount) bool {
				own, ok := generatedStateMount(saved)
				return ok && saved.Agent != "claude" && m == own
			})
			if saved.Agent != next.Agent || !slices.Equal(mounts, tc.want) {
				t.Fatalf("saved %s %+v, want %+v", saved.Agent, mounts, tc.want)
			}
		})
	}
}

// A corrective edit of a declaration that cannot be read changes the workdir
// and the account the same way. It never changes an agent that still exists.
func TestCorrectiveEditSettlesTheBinds(t *testing.T) {
	fakeVMCommands(t)
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	const broken = "unknown_setting: true\n"
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := sessionStepFixture(t, "claude")
			saveSpaceForTest(t, "work", first, spaceconfig.Mount{Source: first, Writable: true}, spaceconfig.Mount{Source: second, Writable: true})
			f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: first, Canonical: first}
			if _, _, err := applyAgentStateMount(f.cfg); err != nil {
				t.Fatal(err)
			}
			if err := f.cfg.Save(); err != nil {
				t.Fatal(err)
			}
			body, err := strictyaml.Marshal(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			path, err := layout.BoxPath("work", "coder")
			if err != nil {
				t.Fatal(err)
			}
			stored := string(body) + broken
			if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
				t.Fatal(err)
			}
			apply, _ := editFixture(t, []byte(stored))
			edited := strings.Replace(string(body), "source: "+first, "source: "+second, 1)
			edited = strings.Replace(edited, "agent: claude", "agent: "+agent, 1)
			err = apply(controller.Principal{}, []byte(edited))
			saved, _ := os.ReadFile(path)
			if agent != "claude" {
				if err == nil || !strings.Contains(err.Error(), "cannot change the box identity or agent") || string(saved) != stored {
					t.Fatalf("got %v, saved:\n%s", err, saved)
				}
				return
			}
			if err != nil || !strings.Contains(string(saved), "canonical: "+second) || strings.Contains(string(saved), first) {
				t.Fatalf("got %v, saved:\n%s", err, saved)
			}
		})
	}
}

// A box of the removed Gemini agent keeps its name, account and settings, and
// gets an agent that exists. Its declaration may still be of schema 1.
func TestCorrectiveEditReplacesTheRemovedGeminiAgent(t *testing.T) {
	fakeVMCommands(t)
	project := canonicalTempDir(t)
	own := agentbox.Mount{Source: "/var/lib/yoloctl/account-state/main/gemini", Target: "/home/sandbox/.gemini"}
	typed := agentbox.Mount{Source: project, Target: own.Target}
	user := agentbox.Mount{Source: project, Target: "/srv/project"}
	for _, tc := range []struct {
		name, schema, agent, refused string
		mounts, want                 []agentbox.Mount
	}{
		{name: "from schema 1", schema: "schema_version: 1", agent: "codex"},
		{name: "from schema 2", schema: "schema_version: 2", agent: "codex"},
		{name: "same agent", schema: "schema_version: 1", agent: "gemini", refused: "the Gemini CLI was removed"},
		{name: "unknown agent", schema: "schema_version: 1", agent: "nobody", refused: "nobody"},
		{name: "own mount", schema: "schema_version: 1", agent: "codex", mounts: []agentbox.Mount{own, user}, want: []agentbox.Mount{user}},
		{name: "own mount, schema 2", schema: "schema_version: 2", agent: "codex", mounts: []agentbox.Mount{own, user}, want: []agentbox.Mount{user}},
		{name: "own mount, agent with the same folder", schema: "schema_version: 1", agent: "agy", mounts: []agentbox.Mount{own, user}, want: []agentbox.Mount{user}},
		{name: "typed source", schema: "schema_version: 1", agent: "codex", mounts: []agentbox.Mount{typed}, want: []agentbox.Mount{typed}},
		{name: "typed target", schema: "schema_version: 1", agent: "codex", mounts: []agentbox.Mount{{Source: own.Source, Target: "/srv/state"}}, refused: "intersects"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sessionStepFixture(t, "claude")
			saveSpaceForTest(t, "work", project, spaceconfig.Mount{Source: project, Writable: true})
			f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: project, Canonical: project}
			f.cfg.Mounts = tc.mounts
			body, err := strictyaml.Marshal(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			path, err := layout.BoxPath("work", "coder")
			if err != nil {
				t.Fatal(err)
			}
			stored := strings.Replace(string(body), "agent: claude", "agent: gemini", 1)
			stored = strings.Replace(stored, "schema_version: 2", tc.schema, 1)
			if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
				t.Fatal(err)
			}
			apply, _ := editFixture(t, []byte(stored))
			err = apply(controller.Principal{}, []byte(strings.Replace(string(body), "agent: claude", "agent: "+tc.agent, 1)))
			if tc.refused != "" {
				if saved, _ := os.ReadFile(path); err == nil || !strings.Contains(err.Error(), tc.refused) || string(saved) != stored {
					t.Fatalf("got %v, saved:\n%s", err, saved)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			saved, err := agentbox.Load("work", "coder")
			if err != nil || saved.Agent != tc.agent || saved.ID != f.cfg.ID || saved.Account != f.cfg.Account || saved.Workdir != f.cfg.Workdir || !slices.Equal(saved.Mounts, tc.want) {
				t.Fatalf("saved %+v, %v", saved, err)
			}
		})
	}
}

// Mounts that cannot be read hide nothing else: the same edit that repairs
// them can change the workdir. The box never keeps the old folder in silence.
// A further folder is resolved once, as by every command that saves one.
func TestCorrectiveEditOfUnreadableMountsChangesTheWorkdir(t *testing.T) {
	fakeVMCommands(t)
	first, second := canonicalTempDir(t), canonicalTempDir(t)
	link := filepath.Join(canonicalTempDir(t), "link")
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	for _, granted := range []bool{true, false} {
		f := sessionStepFixture(t, "claude")
		grants := []spaceconfig.Mount{{Source: first, Writable: true}}
		if granted {
			grants = append(grants, spaceconfig.Mount{Source: second, Writable: true})
		}
		saveSpaceForTest(t, "work", first, grants...)
		f.cfg.Workdir, f.cfg.Mounts = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: first, Canonical: first}, nil
		body, err := strictyaml.Marshal(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		path, err := layout.BoxPath("work", "coder")
		if err != nil {
			t.Fatal(err)
		}
		stored := string(body) + "mounts: bad\n"
		if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
			t.Fatal(err)
		}
		f.cfg.Workdir.Source, f.cfg.Mounts = link, []agentbox.Mount{{Source: link, Target: "/srv/data"}}
		if body, err = strictyaml.Marshal(f.cfg); err != nil {
			t.Fatal(err)
		}
		apply, effects := editFixture(t, []byte(stored))
		err = apply(controller.Principal{}, body)
		if !granted {
			if after, _ := os.ReadFile(path); err == nil || !strings.Contains(err.Error(), second) || string(after) != stored || *effects != 0 {
				t.Fatalf("a folder that is not shared: %v, effects %d, saved:\n%s", err, *effects, after)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		saved, err := agentbox.Load("work", "coder")
		if err != nil {
			t.Fatal(err)
		}
		if want := (agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: link, Canonical: second}); saved.Workdir != want || saved.ID != f.cfg.ID {
			t.Fatalf("saved %+v, want %+v", saved.Workdir, want)
		}
		if !slices.Contains(saved.Mounts, agentbox.Mount{Source: second, Target: "/srv/data"}) {
			t.Fatalf("saved mounts %+v", saved.Mounts)
		}
	}
}
