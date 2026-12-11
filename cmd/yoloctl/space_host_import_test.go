package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostdefinitions"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestHostImportPreviewKeepsLocalCatalogAndShowsPolicy(t *testing.T) {
	limaHome := fakeLima(t)
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacyRole := hostdefinitions.Key{Kind: hostdefinitions.Role, Name: "old-reviewer"}
	legacyMarkdown := []byte("# Reviewer\nKeep these archived instructions.\n")
	roleFiles := []hostdefinitions.File{{
		Name: "role.md", Size: int64(len(legacyMarkdown)), SHA256: importSHA(legacyMarkdown), Data: legacyMarkdown,
	}}
	metadata, err := json.Marshal(roleFiles)
	if err != nil {
		t.Fatal(err)
	}
	archive := hostArchiveFixture(t, project, hostdefinitions.Item{Key: legacyRole, Files: roleFiles, SHA256: importSHA(metadata)})
	archiveFile, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = archiveFile.Close() }()
	parts := t.TempDir()
	statePart, err := os.Create(filepath.Join(parts, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = statePart.Close() }()
	hostPart, err := os.Create(filepath.Join(parts, "host"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hostPart.Close() }()
	if _, _, err := spacearchive.ReadWithHost(t.Context(), archiveFile, statePart, hostPart); err != nil {
		t.Fatal(err)
	}
	library, err := hostdefinitions.Read(t.Context(), hostPart)
	if err != nil {
		t.Fatal(err)
	}
	var diff bytes.Buffer
	printHostDefinitionDiff(&diff, legacyRole.String(), nil, library.Items)
	if !strings.Contains(diff.String(), "Keep these archived instructions.") {
		t.Fatalf("diff omitted archived Markdown: %s", &diff)
	}
	const capability = "capabilities/build.yaml"
	const local = "name: build\ngrants:\n  workdir:\n    write: true\n"
	if err := safepath.WriteFile(root, capability, []byte(local), 0600); err != nil {
		t.Fatal(err)
	}
	const recipePath = "recipes/unused.yaml"
	const localRecipe = "version: 1\nscreens: {codex: local-future-set}\nsteps: []\n"
	if err := safepath.WriteFile(root, recipePath, []byte(localRecipe), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(options ...string) (hostImportReview, error) {
		t.Helper()
		cmd := newSpaceImportCmd()
		cmd.SetContext(t.Context())
		var out bytes.Buffer
		cmd.SetOut(&out)
		flags := append([]string{"restored", archive, "--backend", "lima"}, options...)
		cmd.SetArgs(flags)
		err := cmd.Execute()
		if err != nil {
			return hostImportReview{}, err
		}
		var result hostImportReview
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("preview output %q: %v", out.String(), err)
		}
		return result, nil
	}
	initial, err := run("--preview", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if len(initial.Items) != 3 || !strings.Contains(initial.Archive["shell"].Policy, "/workdir") ||
		initial.Archive["shell"].Policy == initial.Local["shell"].Policy {
		t.Fatalf("preview omitted changed grants: %+v", initial)
	}
	roleIndex := slices.IndexFunc(initial.Items, func(item hostdefinitions.Comparison) bool { return item.Key == legacyRole })
	if roleIndex < 0 || !slices.Equal(initial.Items[roleIndex].Choices, []hostdefinitions.Choice{hostdefinitions.Skip}) ||
		!strings.Contains(initial.Definitions[legacyRole.String()].Problem, "diff box-role/old-reviewer") {
		t.Fatalf("legacy role needs a skip-only review with a recovery path: %+v", initial)
	}
	for _, decision := range initial.Plan.Decisions {
		if decision.Choice != "" {
			t.Fatalf("preview decided a conflict: %+v", decision)
		}
	}
	for i := range initial.Plan.Decisions {
		switch initial.Plan.Decisions[i].Kind {
		case hostdefinitions.Capability:
			initial.Plan.Decisions[i].Choice = hostdefinitions.KeepMine
		case hostdefinitions.Recipe, hostdefinitions.Role:
			initial.Plan.Decisions[i].Choice = hostdefinitions.Skip
		}
	}
	plan := filepath.Join(t.TempDir(), "host-review.json")
	writePlan := func(choices hostdefinitions.Plan) {
		t.Helper()
		raw, err := json.Marshal(choices)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plan, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePlan(initial.Plan)
	selected, err := run("--preview", "--json", "--host-plan", plan)
	if err != nil {
		t.Fatal(err)
	}
	checkLocal := func(choice hostdefinitions.Choice, result hostImportReview) {
		t.Helper()
		reading := result.Selected["shell"]
		writable := false
		for _, grant := range reading.Grants {
			for _, filesystem := range grant.Capability.Filesystem {
				writable = writable || filesystem.Path == "/workdir" && filesystem.Access == "read_write"
			}
		}
		if reading.Policy == "" || reading.Policy != result.Local["shell"].Policy || !writable || result.Problems != "" {
			t.Fatalf("%s preview did not show the local write grant: %+v", choice, result)
		}
	}
	checkLocal(hostdefinitions.KeepMine, selected)
	for i := range initial.Plan.Decisions {
		initial.Plan.Decisions[i].Choice = hostdefinitions.Skip
	}
	writePlan(initial.Plan)
	skipped, err := run("--preview", "--json", "--host-plan", plan)
	if err != nil {
		t.Fatal(err)
	}
	checkLocal(hostdefinitions.Skip, skipped)
	got, err := os.ReadFile(filepath.Join(root, capability))
	if err != nil || string(got) != local {
		t.Fatalf("review changed local bytes: %q, %v", got, err)
	}
	for _, path := range []string{
		filepath.Join(root, ".host-imports"), filepath.Join(root, ".host-catalog.lock"),
		filepath.Join(root, "spaces", "restored"), filepath.Join(root, "tui.yaml"), filepath.Join(root, "box-roles"),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("review created %s: %v", path, err)
		}
	}
	body, err := os.ReadFile(filepath.Join(limaHome, "calls"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if fields := strings.Fields(line); len(fields) != 0 && fields[0] != "list" {
			t.Fatalf("review performed a VM effect: %q", body)
		}
	}

	// Exercise the real validation worker and host publication, then stop in
	// the fake backend before allocation or start can affect a real VM.
	for i := range initial.Plan.Decisions {
		if initial.Plan.Decisions[i].Kind != hostdefinitions.Role {
			initial.Plan.Decisions[i].Choice = hostdefinitions.Replace
		}
	}
	writePlan(initial.Plan)
	blocked, err := run("--preview", "--json", "--host-plan", plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(blocked.Problems, "recipe/unused: requires unavailable screen-set/archive-future-set") {
		t.Fatalf("preview missed the replacement's required screen set: %q", blocked.Problems)
	}
	for i := range initial.Plan.Decisions {
		if initial.Plan.Decisions[i].Kind == hostdefinitions.Recipe {
			initial.Plan.Decisions[i].Choice = hostdefinitions.Skip
		}
	}
	writePlan(initial.Plan)
	replacement, err := run("--preview", "--json", "--host-plan", plan)
	if err != nil {
		t.Fatal(err)
	}
	if replacement.Plan.ReviewSHA256 != initial.Plan.ReviewSHA256 ||
		!slices.Equal(replacement.Plan.Decisions, initial.Plan.Decisions) {
		t.Fatalf("preview changed the evaluated plan: got %+v, want %+v", replacement.Plan, initial.Plan)
	}
	if replacement.Problems != "" || replacement.Selected["shell"].Policy != replacement.Archive["shell"].Policy {
		t.Fatalf("Replace with unrelated Skip did not show the archive's policy: %+v", replacement)
	}
	writePlan(replacement.Plan)
	t.Setenv("FAKE_LIMA_FAIL", "disk create")
	err = runSpaceCommand(t, newSpaceImportCmd(), "restored", archive, "--backend", "lima", "--host-plan", plan)
	if err == nil || !strings.Contains(err.Error(), "allocate import disk") {
		t.Fatalf("import did not reach synthetic disk failure: %v", err)
	}
	receipt, err := hostdefinitions.LoadReceipt(root, "restored")
	if err != nil || !receipt.Pending() || len(receipt.Publications) != 1 || receipt.Publications[0].Status != "published" {
		t.Fatalf("expected a pending receipt with one confirmed Replace: %+v, %v", receipt, err)
	}
	got, err = os.ReadFile(filepath.Join(root, recipePath))
	if err != nil || string(got) != localRecipe {
		t.Fatalf("Skip changed the existing recipe: %q, %v", got, err)
	}
	if err := runSpaceCommand(t, newSpaceImportCmd(), "restored", "--abandon=restore"); err == nil || !strings.Contains(err.Error(), "native state") {
		t.Fatalf("abandon crossed the native bootstrap boundary: %v", err)
	}
	got, err = os.ReadFile(filepath.Join(root, capability))
	if err != nil || !strings.Contains(string(got), "allocate: true") {
		t.Fatalf("replacement was lost: %q, %v", got, err)
	}
}

func TestHostImportValidatesRetainedDependencies(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		"agents/trial-agent.yaml":     "name: trial-agent\nimage: fixture:latest\ncommand: fixture\nrequires_features: [trial-feature]\n",
		"features/trial-feature.yaml": "name: trial-feature\nrequires_capabilities: [missing-capability]\n",
	} {
		if err := safepath.WriteFile(root, name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	incoming, err := localHostDefinitions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	reading, err := inspectImportSnapshot(t.Context(), t.TempDir(), incoming.Items, catalogProbe{
		Items: []hostdefinitions.Key{{Kind: hostdefinitions.Agent, Name: "trial-agent"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "feature/trial-feature: requires unavailable capability/missing-capability"
	if got := importCatalogProblems(reading); got == nil || got.Error() != want {
		t.Fatalf("retained dependency: got %v, want %q", got, want)
	}
}

func hostArchiveFixture(t *testing.T, project string, extra ...hostdefinitions.Item) string {
	t.Helper()
	disk := t.TempDir()
	c, err := spaceconfig.New("original", project, "trial")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "fixture-uuid"
	boot, settings, err := spaceconfig.Split(c, os.Getuid(), os.Getgid(), "archive-generation")
	if err != nil {
		t.Fatal(err)
	}
	boot.VM.Backend = "lima"
	rawAccount, err := strictyaml.Marshal(account.New("original", "trial"))
	if err != nil {
		t.Fatal(err)
	}
	opts := shellOpts("shell", "none")
	opts.Space = "original"
	opts.workdir, _, err = agentbox.NewHostWorkdir(project)
	if err != nil {
		t.Fatal(err)
	}
	// The catalog is resolved during import, so the fixture declares the
	// custom grant after constructing an ordinary shell.
	box, _, err := buildAgentboxConfig(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	box.SchemaVersion = agentbox.SchemaVersion
	box.Account = "none"
	box.Capabilities = []string{"build"}
	rawBox, err := strictyaml.Marshal(box)
	if err != nil {
		t.Fatal(err)
	}
	store := controller.StoreBundle{
		Schema: 1, Settings: *settings, Accounts: map[string][]byte{"trial": rawAccount},
		Boxes: map[string][]byte{"shell": rawBox},
	}
	if _, err := controller.PublishStore(disk, boot, store); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(disk, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := safepath.WriteFile(root, "capabilities/build.yaml", []byte("name: build\ngrants:\n  pty:\n    allocate: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(root, "recipes/unused.yaml", []byte("version: 1\nscreens: {codex: archive-future-set}\nsteps: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	incoming, err := localHostDefinitions(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	incoming.Items = append(incoming.Items, extra...)
	scratch := t.TempDir()
	open := func(name string) *os.File {
		t.Helper()
		f, err := os.Create(filepath.Join(scratch, name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	state, host := open("state"), open("host")
	if err := spacearchive.WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	if err := hostdefinitions.Write(t.Context(), host, incoming); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(scratch, "fixture.tar.gz")
	if err := writeExclusiveArchive(archive, func(out io.Writer) error {
		return spacearchive.WriteWithHost(t.Context(), out, *boot, state, host)
	}); err != nil {
		t.Fatal(err)
	}
	return archive
}
