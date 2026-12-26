package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
)

func unmatchedMapping(old string, folders ...string) string {
	slices.Sort(folders)
	return "--mount-map " + old + ": this backup has no such host folder. Nothing was imported.\n" +
		"Its host folders are:\n  " + strings.Join(folders, "\n  ") + "\n" +
		"Run the import again with one of them, or a folder above it, as OLD."
}

// A mapping with no match would leave the new space on the original project.
func TestImportRefusesAMappingWithoutAMatch(t *testing.T) {
	manifest, seed := spacearchive.Manifest{}, &controller.StoreBundle{}
	c, err := spaceconfig.New("original", "/home/ann/project", "trial")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "source-uuid"
	boot, settings, err := spaceconfig.Split(c, 1000, 1000, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	boot.Mounts = append(boot.Mounts, spaceconfig.Mount{Source: "/srv/notes"})
	manifest.Bootstrap, seed.Settings = *boot, *settings
	account, err := strictyaml.Marshal(account.New("original", "trial"))
	if err != nil {
		t.Fatal(err)
	}
	seed.Accounts = map[string][]byte{"trial": account}
	state, err := layout.AccountStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	box := agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "coder", Space: "original", Agent: "claude", Account: "trial", Image: "img:1",
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/home/ann/alias", Canonical: "/home/ann/project/app"},
		Mounts: []agentbox.Mount{
			{Source: "/srv/notes/2026", Target: "/notes"},
			{Source: state + "/trial/claude", Target: "/home/sandbox/.claude"},
			{Type: agentbox.MountTypeTmpfs, Target: "/scratch", Size: "1g"},
		},
		Triggers: trigger.List{{Name: "later", On: trigger.BoxStarted, Run: trigger.Action{Command: []string{"box", "create", "helper", "--workdir", "/opt/later", "--mount", "/opt/data:/data"}}}},
	}
	raw, err := strictyaml.Marshal(&box)
	if err != nil {
		t.Fatal(err)
	}
	seed.Boxes = map[string][]byte{"coder": raw}
	folders := []string{"/home/ann/project", "/home/ann/project/app", "/srv/notes", "/srv/notes/2026", "/opt/later", "/opt/data"}
	check := func(maps ...string) error {
		cmd := newSpaceImportCmd()
		for _, m := range maps {
			if err := cmd.Flags().Set("mount-map", m); err != nil {
				t.Fatal(err)
			}
		}
		return checkImportMappings(cmd, manifest, seed)
	}
	for _, accepted := range [][]string{
		nil,
		{"/home/ann/project=/n"},
		{"/home/ann=/n"},             // a folder above
		{"/=/n"},                     // above all of them
		{"/home/ann/project/app=/n"}, // a box's own workdir
		{"/srv/notes/2026=/n"},       // a box's bind
		{"/opt/later=/n", "/opt/data=/m"},
		{"/srv=/n", "/srv/notes=/m"}, // the longer one wins, both match
		{"no pair"},                  // refused later with its own message
	} {
		if err := check(accepted...); err != nil {
			t.Errorf("%q: %v", accepted, err)
		}
	}
	for old, maps := range map[string][]string{
		"/home/ann/porject":     {"/home/ann/project=/n", "/home/ann/porject=/m"},
		"/home/ann/proj":        {"/home/ann/proj=/n"}, // no whole folder name
		"/home/ann/project/lib": {"/home/ann/project/lib=/n"},
		"/home/ann/alias":       {"/home/ann/alias=/n"}, // backups hold resolved paths
		state:                   {state + "=/n"},        // in the VM, not on the host
	} {
		err := check(maps...)
		if err == nil || err.Error() != unmatchedMapping(old, folders...) || !IsUserError(err) {
			t.Errorf("%q: got %v", maps, err)
		}
	}
	// Names from someone else's backup cannot control the terminal.
	manifest.Bootstrap.Mounts[1].Source = "/srv/\x1b[2J\nfake\u202e"
	err = check("/a\rb=/n")
	if err == nil || !strings.Contains(err.Error(), "--mount-map /a\\rb: ") || !strings.Contains(err.Error(), "\n  /srv/\\x1b[2J\\nfake\\u202e\n") {
		t.Fatalf("got %q", err)
	}
}

// "/" is above every host folder. A longer OLD wins, and the account state in
// the VM stays where it is.
func TestImportMapsEveryHostFolderFromTheRoot(t *testing.T) {
	root, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, restore, notes := filepath.Join(root, "project"), filepath.Join(root, "restore"), filepath.Join(root, "notes")
	for _, dir := range []string{project, restore + project + "/ref", notes} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	c, err := spaceconfig.New("original", project, "trial")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "source-uuid"
	boot, settings, err := spaceconfig.Split(c, 1000, 1000, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	rawAccount, err := strictyaml.Marshal(account.New("original", "trial"))
	if err != nil {
		t.Fatal(err)
	}
	state, err := account.StatePath("trial", "claude")
	if err != nil {
		t.Fatal(err)
	}
	box := agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "coder", Space: "original", Agent: "claude", Account: "trial", Image: "img:1",
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: project, Canonical: project},
		Mounts: []agentbox.Mount{
			{Source: project + "/ref", Target: "/ref"},
			{Source: project + "/notes", Target: "/notes"},
			{Source: state, Target: "/home/sandbox/.claude"},
		},
	}
	raw, err := strictyaml.Marshal(&box)
	if err != nil {
		t.Fatal(err)
	}
	seed := &controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{"trial": rawAccount}, Boxes: map[string][]byte{"coder": raw}}
	cmd := newSpaceImportCmd()
	cmd.SetContext(t.Context())
	for _, flag := range [][2]string{{"backend", "lima"}, {"mount-map", "/=" + restore}, {"mount-map", project + "/notes=" + notes}} {
		if err := cmd.Flags().Set(flag[0], flag[1]); err != nil {
			t.Fatal(err)
		}
	}
	manifest := spacearchive.Manifest{Bootstrap: *boot}
	if err := checkImportMappings(cmd, manifest, seed); err != nil {
		t.Fatal(err)
	}
	imported, err := prepareImportedSpaceWith(cmd, "restored", manifest, seed, importPreparation{checkCatalog: func(*spaceconfig.Config) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	got, err := agentbox.ParseManifest(seed.Boxes["coder"])
	if err != nil {
		t.Fatal(err)
	}
	if want := restore + project; seed.Settings.DefaultWorkdir != want || imported.Mounts[0].Source != want || got.Workdir.Canonical != want {
		t.Errorf("default %s, grant %s, workdir %s, want %s", seed.Settings.DefaultWorkdir, imported.Mounts[0].Source, got.Workdir.Canonical, want)
	}
	for i, want := range []string{restore + project + "/ref", notes, state} {
		if got.Mounts[i].Source != want {
			t.Errorf("mount %s, want %s", got.Mounts[i].Source, want)
		}
	}
}

// The whole command refuses before it reviews host definitions or writes.
func TestSpaceImportWithAnUnmatchedMappingCreatesNothing(t *testing.T) {
	fakeLima(t)
	config, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive := hostArchiveFixture(t, project)
	if err := os.MkdirAll(config, 0o700); err != nil {
		t.Fatal(err)
	}
	before := listTree(t, config)
	for _, extra := range [][]string{nil, {"--preview"}} {
		args := append([]string{"restored", archive, "--backend", "lima", "--mount-map", "/home/ann/porject=" + t.TempDir()}, extra...)
		err := runSpaceCommand(t, newSpaceImportCmd(), args...)
		if err == nil || !strings.Contains(err.Error(), "--mount-map /home/ann/porject: this backup has no such host folder. Nothing was imported.") {
			t.Fatalf("%q: got %v", extra, err)
		}
	}
	if after := listTree(t, config); !slices.Equal(after, before) {
		t.Fatalf("files changed from %q to %q", before, after)
	}
}

// A share that would be a file is refused as in space create, before the import
// publishes anything.
func TestSpaceImportSharesOnlyFolders(t *testing.T) {
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "settings")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := spaceconfig.New("original", project, "trial")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "source-uuid"
	boot, settings, err := spaceconfig.Split(c, 1000, 1000, "source-generation")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range [][2]string{{"workdir", file}, {"mount-map", project + "=" + file}} {
		cmd := newSpaceImportCmd()
		cmd.SetContext(t.Context())
		for _, set := range [][2]string{{"backend", "lima"}, flag} {
			if err := cmd.Flags().Set(set[0], set[1]); err != nil {
				t.Fatal(err)
			}
		}
		seed := &controller.StoreBundle{Schema: 1, Settings: *settings}
		_, err := prepareImportedSpaceWith(cmd, "restored", spacearchive.Manifest{Bootstrap: *boot}, seed, importPreparation{checkCatalog: func(*spaceconfig.Config) error { return nil }})
		if want := file + " is a file, and a space shares only folders. Put it in a folder of its own and share that folder."; err == nil || err.Error() != want {
			t.Errorf("--%s: %v", flag[0], err)
		}
	}
}

func listTree(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	if err := filepath.WalkDir(root, func(p string, _ os.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return paths
}
