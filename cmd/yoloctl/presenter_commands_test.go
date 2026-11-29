package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestPinCommandWritesTheSpaceAsThePaletteWouldUseIt(t *testing.T) {
	root := newClientRootCmd()
	for _, c := range []struct {
		in, space, want string
		ok              bool
	}{
		{"box exec review -- git status --short", "dev", "box exec review --space dev -- git status --short", true},
		{"box exec review -- yoloctl box list --space prod", "dev", "box exec review --space dev -- yoloctl box list --space prod", true},
		{"box destroy review", "dev", "box destroy review --space dev", true},
		{"box exec --space prod review -- ls", "dev", "box exec --space prod review -- ls", true},
		{"box exec --space=prod review -- ls", "dev", "box exec --space=prod review -- ls", true},
		{"follow -- progress.md", "dev", "follow --space dev -- progress.md", true},
		{"box list --all-spaces", "dev", "box list --all-spaces", true},
		{"box list --all-spaces=true", "dev", "box list --all-spaces=true", true},
		{"box list --all-spaces=false", "dev", "box list --all-spaces=false --space dev", true},
		{"box list --all-spaces --all-spaces=false", "dev", "box list --all-spaces --all-spaces=false --space dev", true},
		{"box list --all-spaces=false --all-spaces", "dev", "box list --all-spaces=false --all-spaces", true},
		{"follow --host -- /h/notes.md", "dev", "follow --host -- /h/notes.md", true},
		{"follow --host=false -- notes.md", "dev", "follow --host=false --space dev -- notes.md", true},
		{"follow --host --host=false -- notes.md", "dev", "follow --host --host=false --space dev -- notes.md", true},
		{"follow --host=false --host -- /h/notes.md", "dev", "follow --host=false --host -- /h/notes.md", true},
		{"space list", "dev", "space list", true},
		{"version", "dev", "version", true},
		{"box exec review -- ls", "", "box exec review -- ls", true},
		{"box exec review --help", "dev", "box exec review --help --space dev", true},
		{"box", "dev", "box", true},
		{"nosuchcommand", "dev", "", false},
		{"box exec review --no-such-flag -- ls", "dev", "", false},
	} {
		got, ok := pinCommand(root, strings.Fields(c.in), c.space)
		if ok != c.ok || ok && strings.Join(got, " ") != c.want {
			t.Fatalf("%q in %q: %q %v", c.in, c.space, strings.Join(got, " "), ok)
		}
	}
}

// Hidden commands and flags are not part of the fence's vocabulary.
func TestPinCommandRefusesHiddenCommandsAndFlags(t *testing.T) {
	root := newClientRootCmd()
	var hiddenCmd []string
	for _, c := range root.Commands() {
		if c.Hidden && c.Runnable() {
			hiddenCmd = append([]string{}, c.Name())
			break
		}
	}
	if hiddenCmd == nil {
		t.Skip("no hidden top-level command in this build")
	}
	if _, ok := pinCommand(root, hiddenCmd, "dev"); ok {
		t.Fatalf("hidden %v pinned", hiddenCmd)
	}
	exec := findByPath(root, "box", "exec")
	exec.Flags().Bool("zz-private", false, "")
	_ = exec.Flags().MarkHidden("zz-private")
	if _, ok := pinCommand(root, []string{"box", "exec", "review", "--zz-private", "--", "ls"}, "dev"); ok {
		t.Fatal("a hidden flag was accepted")
	}
	if got, ok := pinCommand(root, []string{"box", "exec", "review", "--", "--zz-private"}, "dev"); !ok || !slices.Contains(got, "--zz-private") {
		t.Fatal("a word after -- is the box's, not a flag")
	}
}

func showView(t *testing.T, mode, space, base, root, workdir string) presenterView {
	t.Helper()
	c := filelink.Context{Mode: mode, Space: space, Base: base, Root: root}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return presenterView{root: newClientRootCmd(), space: space, navigation: &c, workdir: workdir}
}

func card(t *testing.T, v presenterView, line string) markdownview.CommandCard {
	t.Helper()
	argv, ok := markdownview.CommandArgv(line)
	if !ok {
		t.Fatalf("%q is not a command", line)
	}
	c, ok := v.commands()(markdownview.CommandFence{Argv: argv})
	if !ok {
		t.Fatalf("%q has no card", line)
	}
	return c
}

// Show names the file the command opens, never the file a link from the
// document would: a relative path means the space's default workdir.
func TestShowNamesTheFileTheCommandOpens(t *testing.T) {
	v := showView(t, "vm", "dev", "/project/docs", "/project", "/project")
	for _, c := range []struct{ line, path, dest string }{
		{"follow --space dev -- notes.md", "/project/notes.md", "../notes.md"},
		{"follow -- notes.md", "/project/notes.md", "../notes.md"},
		{"follow --space dev -- docs/notes.md", "/project/docs/notes.md", "notes.md"},
		{"follow --space dev -- /project/docs/steps.md", "/project/docs/steps.md", "steps.md"},
		{"follow --space dev -- a%20b.md", "/project/a%20b.md", "../a%2520b.md"},
		{"follow --space=dev notes.md", "/project/notes.md", "../notes.md"},
		// Pinned after a bare path: the copied line is "follow PATH --space dev".
		{"follow notes.md", "/project/notes.md", "../notes.md"},
		{"follow /project/docs/steps.md", "/project/docs/steps.md", "steps.md"},
		{"follow notes.md --space dev", "/project/notes.md", "../notes.md"},
	} {
		got := card(t, v, c.line)
		if got.Chip.Kind != markdownview.IntentLocalFile || got.Chip.Value != c.dest || got.Label != "▤ Show "+filepath.Base(c.path) || !strings.Contains(got.Chip.Extra, c.path) {
			t.Fatalf("%q: %+v", c.line, got)
		}
		if target, err := v.navigation.Resolve(got.Chip.Value); err != nil || target.Path != c.path {
			t.Fatalf("%q: the view would open %v %v", c.line, target.Path, err)
		}
	}
}

func TestShowIsOfferedOnlyForTheSameFile(t *testing.T) {
	vm := showView(t, "vm", "dev", "/project/docs", "/project", "/project")
	host := showView(t, "host", "", "/home/me/steps", "/home/me", "")
	unknown := showView(t, "vm", "dev", "/project/docs", "/project", "")
	outside := presenterView{root: vm.root, space: "dev"}
	for _, c := range []struct {
		v    presenterView
		line string
	}{
		{vm, "follow --space prod -- notes.md"},           // another space
		{vm, "follow --host -- /project/notes.md"},        // another mode
		{vm, "follow --space dev -- /etc/hosts"},          // outside the grant
		{vm, "follow --space dev -- ../../etc/hosts"},     // leaves the root
		{vm, "follow --space dev --format text -- a.md"},  // a format the link cannot carry
		{vm, "follow --space dev --host -- a.md"},         // two modes
		{vm, "box logs review -f"},                        // not a file view
		{host, "follow --host -- notes.md"},               // relative host path
		{host, "follow --space dev -- /home/me/notes.md"}, // a host file naming a VM space
		{unknown, "follow --space dev -- notes.md"},       // default workdir not known
		{vm, "follow --space dev -- ~/notes.md"},          // the CLI's home
		{vm, "follow --space dev -- ~"},                   // the home itself
		{vm, "follow notes.md other.md"},                  // two paths
		{vm, "follow notes.md -- other.md"},               // a path before --
		{vm, "follow notes.md --space prod"},              // another space, after the path
		{vm, "follow notes.md --format text"},             // a format, after the path
		{outside, "follow --space dev -- /project/a.md"},  // no request channel
	} {
		if got := card(t, c.v, c.line); got.Chip.Kind != markdownview.IntentNone || got.Label != "" {
			t.Fatalf("%q: %+v", c.line, got)
		}
	}
	if got := card(t, host, "follow --host -- /home/me/notes.md"); got.Chip.Value != "../notes.md" {
		t.Fatalf("absolute host path: %+v", got)
	}
}

// A host Follow pins the TUI window's space, and none outside a TUI.
func TestFollowPresenterSpace(t *testing.T) {
	nav := filelink.Context{Mode: "host", Base: "/h", Root: "/h"}
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(config.SpaceEnv, "work")
	if v := followPresenter(newClientRootCmd(), true, "", "/h", nav, true); v.space != "work" || v.navigation == nil || v.standalone {
		t.Fatalf("host in a TUI: %+v", v)
	}
	if v := followPresenter(newClientRootCmd(), false, "dev", "/project", filelink.Context{Mode: "vm", Space: "dev", Base: "/project", Root: "/project"}, true); v.space != "dev" || v.workdir != "/project" {
		t.Fatalf("VM file: %+v", v)
	}
	t.Setenv("YOLOCTL_TUI", "")
	v := followPresenter(newClientRootCmd(), true, "", "/h", nav, false)
	if v.space != "" || !v.standalone {
		t.Fatalf("standalone host: %+v", v)
	}
	// Outside a TUI a file the card could show gets a note, never a chip.
	if c := card(t, v, "follow --host -- /h/notes.md"); c.Chip.Kind != markdownview.IntentNone || c.Label != "" || c.Note != "Open in the full yoloctl TUI to show notes.md" {
		t.Fatalf("standalone card: %+v", c)
	}
}

// A host Follow in a dev window keeps an explicit host target: Show and Copy
// both name the host file, through the real window-to-view wiring.
func TestHostFollowKeepsItsHostTarget(t *testing.T) {
	t.Setenv("YOLOCTL_TUI", "1")
	t.Setenv(config.SpaceEnv, "dev")
	nav := filelink.Context{Mode: "host", Base: "/h", Root: "/h"}
	v := followPresenter(newClientRootCmd(), true, "", "/h", nav, true)
	c := card(t, v, "follow --host -- /h/notes.md")
	if c.Line != "follow --host -- /h/notes.md" || c.Chip.Value != "notes.md" {
		t.Fatalf("host card: %+v", c)
	}
	if c := card(t, v, "box exec review -- ls"); c.Line != "box exec review --space dev -- ls" {
		t.Fatalf("box command in a host file: %+v", c)
	}
}
