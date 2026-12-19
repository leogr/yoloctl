package agentbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestPromptTextApprovedInputs(t *testing.T) {
	const rule = "2. **Keep work in the project folder** under `/workdir`. Most other places in the box are lost when it is recreated. You can use the temporary folders the project's TEAM.md allows."
	const custom = "/outside/{sha12}`/manager"
	content := "Literal {sha12}, {role} and {role_text}.\n"
	for _, mode := range []string{ModeSolo, ModeTeam} {
		in, err := readPromptInputs(mode, readEmbeddedPrompt)
		if err != nil {
			t.Fatal(err)
		}
		if mode == ModeTeam && !bytes.Contains(in.files[0], []byte(rule)) {
			t.Fatal("missing rule 2")
		}
		for _, role := range append(boxrole.Builtins(), "", custom) {
			for _, agent := range []string{"codex", "claude", "pi", "opencode", "agy"} {
				t.Run(mode+"/"+agent+"/"+role, func(t *testing.T) {
					root := t.TempDir()
					c := promptTextFixtureConfig()
					c.Agent, c.Role = agent, role
					if mode == ModeSolo {
						c.Features = nil
					}
					if role == custom {
						c.RoleText = &content
					}
					d := installPromptTextFixture(t, root, c)
					version := PromptTextVersion(mode)
					if version != in.version() || d.Labels[LabelPromptText] != mode+":"+version {
						t.Fatalf("label %v", d.Labels)
					}
					text := string(promptTextFixtureRead(t, root, c, boxskills.PromptLeaf))
					if !strings.HasPrefix(text, "yoloctl prompt v1 ("+mode+", "+version+")\n") || len(text) > 24000 || strings.Contains(text, rule) != (mode == ModeTeam) {
						t.Fatalf("wrong %s prompt: %s", mode, text)
					}
					if role == custom {
						if !strings.Contains(text, "## Your role: `` "+custom+" ``\n"+content) {
							t.Fatal("non-literal custom text")
						}
					} else if role != "" {
						body := in.files[1+slices.Index(boxrole.Builtins(), role)]
						if !strings.HasSuffix(text, "## Your role: "+role+"\n"+strings.TrimSuffix(string(body), "\n")+"\n") {
							t.Fatal("role mismatch")
						}
					} else if strings.Contains(text, "## Your role:") {
						t.Fatal("unexpected role")
					}
					wantFacts := mode == ModeTeam && (role == "manager" || role == "coordinator")
					path := filepath.Join(boxskills.PromptSource(root, c.Name), c.Name)
					before, err := os.Stat(filepath.Join(path, boxskills.PromptLeaf))
					if err != nil {
						t.Fatal(err)
					}
					for range 2 {
						launch, err := preparePromptLaunch(root, c, d)
						if err != nil || launch.Role != role || launch.File != boxskills.PromptFile(c.Name) || launch.PendingRole || (launch.Selector != "") != wantFacts {
							t.Fatalf("launch %+v, %v", launch, err)
						}
						after, err := os.Stat(filepath.Join(path, boxskills.PromptLeaf))
						if err != nil || !os.SameFile(before, after) {
							t.Fatal("session rewrote the frozen prompt")
						}
					}
					if wantFacts {
						var sel promptTextSelector
						if err := json.Unmarshal(promptTextFixtureRead(t, root, c, promptTextFactsFile), &sel); err != nil || sel.Root != c.Workdir.ContainerPath() || sel.Adapter != agent || sel.Role != role || sel.Prompt != (selectorPrompt{mode, version, version}) {
							t.Fatalf("selector: %+v %v", sel, err)
						}
					} else if _, err := os.Stat(filepath.Join(path, promptTextFactsFile)); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("unexpected selector: %v", err)
					}
					for profile, hook := range map[string]string{"agy": ".agents/hooks.json", "opencode": "opencode.mjs", "pi": "pi.mjs"} {
						_, err := os.Stat(filepath.Join(path, hook))
						if (err == nil) != (agent == profile && (profile == "pi" || wantFacts)) {
							t.Fatalf("wrong hook %s: %v", hook, err)
						}
					}
				})
			}
		}
	}
}

func promptTextFixtureConfig() *Config {
	return &Config{
		Name: "worker", Space: "dev", ID: strings.Repeat("a", 32), Agent: "codex", Role: "dev", Features: []string{boxskills.TeamFeature},
		Workdir: Workdir{Mode: WorkdirModeHost, Canonical: "/home/project"},
	}
}

func promptTextFixtureOptions(root string, c *Config, chat bool) container.RunOptions {
	labels := map[string]string{LabelAgentbox: c.Name, LabelSpace: c.Space, LabelAgent: c.Agent}
	if chat {
		labels[managedchat.RoleLabel] = "member"
	}
	return container.RunOptions{
		Labels:  labels,
		Command: sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity"),
		Mounts: []container.Mount{
			{Source: filepath.Join(root, boxskills.Sets, boxskills.Set(true, Mode(c) == ModeTeam, false)), Destination: boxskills.Skills, ReadOnly: true},
			{Source: filepath.Join(root, boxskills.PromptSet), Destination: boxskills.Prompt, ReadOnly: true},
			{Source: c.Workdir.MountSource(), Destination: c.Workdir.ContainerPath(), ReadOnly: true},
		},
	}
}

func promptTextFixtureDetails(c *Config, opts container.RunOptions) *container.Details {
	d := &container.Details{Name: c.Name, Labels: opts.Labels, Command: opts.Command, MountsObserved: true}
	for _, m := range opts.Mounts {
		d.Mounts = append(d.Mounts, container.DetailMount{Source: m.Source, Destination: m.Destination, ReadOnly: m.ReadOnly})
	}
	return d
}

func installPromptTextFixture(t *testing.T, root string, c *Config) *container.Details {
	t.Helper()
	opts := promptTextFixtureOptions(root, c, false)
	opts.Mounts[1].Source = boxskills.PromptSource(root, c.Name)
	ok, err := installPromptText(root, c, &opts, readEmbeddedPrompt)
	if err != nil || !ok {
		t.Fatalf("install: %t, %v", ok, err)
	}
	return promptTextFixtureDetails(c, opts)
}

func promptTextFixtureRead(t *testing.T, root string, c *Config, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(boxskills.PromptSource(root, c.Name), c.Name, file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertPromptTextDamage(t *testing.T, c *Config, err error) {
	t.Helper()
	want := "The startup instructions in " + c.Name + " are damaged. Save files kept only in the container before running yoloctl box recreate " + c.Name + " --space " + c.Space + "."
	var damage *PromptTextDamage
	if !errors.As(err, &damage) || damage.Error() != want && !strings.Contains(damage.Error(), "select the role again") {
		t.Fatalf("damage = %v, want %s", err, want)
	}
}

func TestPromptTextRetainsVersionAndRepairsInterruptedSelection(t *testing.T) {
	root := t.TempDir()
	c := promptTextFixtureConfig()
	opts := promptTextFixtureOptions(root, c, false)
	opts.Mounts[1].Source = boxskills.PromptSource(root, c.Name)
	const change = "An older installation.\n"
	ok, err := installPromptText(root, c, &opts, func(name string) ([]byte, error) {
		raw, err := readEmbeddedPrompt(name)
		if name == "roles/manager.md" {
			raw = append(raw, change...)
		}
		return raw, err
	})
	if !ok || err != nil {
		t.Fatal(err)
	}
	d := promptTextFixtureDetails(c, opts)
	c.Role = "manager"
	start, err := preparePromptLaunch(root, c, d)
	if err != nil || !start.PendingRole || start.Role != "dev" || start.Selector != "" || start.Version == PromptTextVersion(ModeTeam) {
		t.Fatalf("pending: %+v, %v", start, err)
	}
	stage, err := stagePromptRole(root, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Discard()
	if err := os.Rename(filepath.Join(root, stage.record+".next"), filepath.Join(root, stage.record)); err != nil {
		t.Fatal(err)
	}
	if _, err := preparePromptLaunch(root, c, d); err == nil || !strings.Contains(err.Error(), "select the role again: yoloctl box set worker --role manager --space dev") {
		t.Fatalf("pair damage: %v", err)
	}
	if r, err := readPromptRecord(root, c); err != nil || r.MatchesRole(c) {
		t.Fatalf("broken pair matched: %v", err)
	}
	stage.Discard()
	retry, err := stagePromptRole(root, c)
	if err != nil {
		t.Fatal(err)
	}
	defer retry.Discard()
	if err := retry.Publish(); err != nil {
		t.Fatal(err)
	}
	choice, err := preparePromptLaunch(root, c, d)
	if err != nil || choice.Version != start.Version || choice.PendingRole || choice.Selector == "" || !bytes.Contains(promptTextFixtureRead(t, root, c, boxskills.PromptLeaf), []byte(change)) {
		t.Fatalf("did not use frozen manager: %+v %v", choice, err)
	}
	var selector promptTextSelector
	if err := json.Unmarshal(promptTextFixtureRead(t, root, c, promptTextFactsFile), &selector); err != nil {
		t.Fatal(err)
	}
	selector.Prompt.Offered = "old"
	old, err := json.Marshal(selector)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(boxskills.PromptSource(root, c.Name), c.Name, promptTextFactsFile)
	if err := os.WriteFile(path, old, 0644); err != nil {
		t.Fatal(err)
	}
	RefreshPromptSelectors(root)
	if err := json.Unmarshal(promptTextFixtureRead(t, root, c, promptTextFactsFile), &selector); err != nil || selector.Prompt.Offered != PromptTextVersion(ModeTeam) || selector.Prompt.Installed != start.Version {
		t.Fatalf("startup update %+v, %v", selector, err)
	}
}

func TestPromptLaunchBeforeAndAfterPendingClearAndRefresh(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		c := promptTextFixtureConfig()
		c.Role = "manager"
		original, updated := "Original custom instructions.", "Updated custom instructions."
		if refresh {
			c.Role, c.RoleText = "/workdir/project/role", &original
		}
		root := t.TempDir()
		d := installPromptTextFixture(t, root, c)
		installed := c.Role
		old := promptTextFixtureRead(t, root, c, boxskills.PromptLeaf)
		if refresh {
			c.RoleText = &updated
		} else {
			c.Role = ""
		}
		before, err := preparePromptLaunch(root, c, d)
		if err != nil || before.Role != installed || !before.PendingRole || !bytes.Equal(old, promptTextFixtureRead(t, root, c, boxskills.PromptLeaf)) {
			t.Fatalf("pending launch: %+v, %v", before, err)
		}
		retry, err := stagePromptRole(root, c)
		if err != nil {
			t.Fatal(err)
		}
		if err := retry.Publish(); err != nil {
			t.Fatal(err)
		}
		retry.Discard()
		after, err := preparePromptLaunch(root, c, d)
		current := promptTextFixtureRead(t, root, c, boxskills.PromptLeaf)
		if err != nil || after.Version != before.Version || after.Role != c.Role || after.PendingRole || after.Selector != "" || bytes.Equal(old, current) || refresh && !bytes.Contains(current, []byte(updated)) {
			t.Fatalf("installed launch: %+v, %v", after, err)
		}
	}
}

// These files came from the installers at a95644f78 and df91933d7.
// The old format is inspected only by this test, never by a new launch.
func TestPromptTextPreviousVersionKeepsItsFrozenRule(t *testing.T) {
	for _, version := range []string{"c2a24db43ec1", "fba8601ef1bc"} {
		for _, box := range []string{"worker", "disabled"} {
			root := t.TempDir()
			dir := filepath.Join(root, "team-text", box)
			if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "team-text-"+version, box))); err != nil {
				t.Fatal(err)
			}
			read := func(name string) []byte {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			in := promptInputs{files: [][]byte{read("stable.md"), read("roles.md"), read("variants.txt")}}
			if in.version() != version {
				t.Fatal("fixture digest")
			}
			c := promptTextFixtureConfig()
			c.Name = box
			d := promptTextFixtureDetails(c, promptTextFixtureOptions(root, c, false))
			d.Labels["yoloctl.team_text"] = version
			d.Mounts[1].Source = filepath.Join(dir, boxskills.PromptSet)
			prior := read("installed.json")
			for range 2 {
				RefreshPromptSelectors(root)
				if p, err := preparePromptLaunch(root, c, d); err != nil || p != (PromptLaunch{}) || !bytes.Equal(prior, read("installed.json")) {
					t.Fatalf("changed legacy selection: %+v, %v", p, err)
				}
				if box == "worker" {
					body := string(read("prompt/worker/AGENTS.md"))
					if !strings.HasPrefix(body, fmt.Sprintf("team-text v1 (%s)", version)) || strings.Contains(body, "You can use the temporary folders") != (version == "fba8601ef1bc") {
						t.Fatalf("changed %s", version)
					}
				}
			}
		}
	}
}

func TestPromptTextOperatorSkills(t *testing.T) {
	root := t.TempDir()
	c := promptTextFixtureConfig()
	d := installPromptTextFixture(t, root, c)
	d.Mounts[0].Source = filepath.Join(root, "sets", "box-team-operator")
	_, err := preparePromptLaunch(root, c, d)
	assertPromptTextDamage(t, c, err)
	d.Mounts = append(d.Mounts, container.DetailMount{Destination: operator.Mount, ReadOnly: true})
	if _, err := preparePromptLaunch(root, c, d); err != nil {
		t.Fatal(err)
	}
}

func TestPromptTextPromptUmask(t *testing.T) {
	const child = "YOLOCTL_TEST_TEAM_TEXT_UMASK_CHILD"
	if os.Getenv(child) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestPromptTextPromptUmask$")
		cmd.Env = append(cmd.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("umask subprocess: %v\n%s", err, out)
		}
		return
	}
	unix.Umask(0o077)

	root := t.TempDir()
	c := promptTextFixtureConfig()
	c.Agent, c.Role = "agy", "manager"
	d := installPromptTextFixture(t, root, c)
	prompt := boxskills.PromptSource(root, c.Name)
	boxPrompt := filepath.Join(prompt, c.Name)
	for _, entry := range []struct {
		path string
		mode fs.FileMode
	}{
		{prompt, fs.ModeDir | 0o755},
		{boxPrompt, fs.ModeDir | 0o755},
		{filepath.Join(boxPrompt, ".agents"), fs.ModeDir | 0o755},
		{filepath.Dir(prompt), fs.ModeDir | 0o700},
		{filepath.Join(filepath.Dir(prompt), "installed.json"), 0o600},
	} {
		info, err := os.Stat(entry.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Type() | info.Mode().Perm(); got != entry.mode {
			t.Errorf("mode of %s = %v, want %v", entry.path, got, entry.mode)
		}
	}
	installed, err := loadObservedPromptText(root, c, d)
	if err != nil || installed == nil {
		t.Fatalf("observed umask installation loaded = %t, error = %v", installed != nil, err)
	}
	choice, err := preparePromptLaunch(root, c, d)
	want := PromptLaunch{
		Version: PromptTextVersion(ModeTeam), Role: c.Role,
		File:     boxskills.PromptFile(c.Name),
		Selector: boxskills.PromptDir(c.Name) + "/facts.json",
	}
	if err != nil || choice != want {
		t.Fatalf("umask launch = %+v, %v, want %+v", choice, err, want)
	}
	if data := promptTextFixtureRead(t, root, c, filepath.Join(".agents", "hooks.json")); len(data) == 0 {
		t.Fatalf("published agy hook = %q", data)
	}
}

func TestPromptTextObservedBindsDamageAndLegacy(t *testing.T) {
	root := t.TempDir()
	c := promptTextFixtureConfig()
	legacy := promptTextFixtureDetails(c, promptTextFixtureOptions(root, c, false))
	if selected, err := preparePromptLaunch(root, c, legacy); err != nil || selected != (PromptLaunch{}) {
		t.Fatalf("legacy selection = %+v, %v", selected, err)
	}
	for _, tc := range []struct {
		caseName string
		change   func(*container.Details)
	}{
		{"other box", func(d *container.Details) { d.Mounts[1].Source = boxskills.PromptSource(root, "other") }},
		{"legacy bind carrying version", func(d *container.Details) { d.Mounts[1].Source = filepath.Join(root, boxskills.PromptSet) }},
		{"writable bind", func(d *container.Details) { d.Mounts[1].ReadOnly = false }},
		{"missing skills", func(d *container.Details) { d.Mounts[0].Source = filepath.Join(root, "none") }},
		{"duplicate prompt", func(d *container.Details) { d.Mounts = append(d.Mounts, d.Mounts[1]) }},
		{"missing stamp", func(d *container.Details) { delete(d.Labels, LabelPromptText) }},
	} {
		t.Run(tc.caseName, func(t *testing.T) {
			subroot := t.TempDir()
			d := installPromptTextFixture(t, subroot, c)
			tc.change(d)
			_, err := preparePromptLaunch(subroot, c, d)
			assertPromptTextDamage(t, c, err)
		})
	}

	d := installPromptTextFixture(t, root, c)
	other := *c
	other.ID = strings.Repeat("b", 32)
	_, err := installedCodexPromptTextAt(root, &other)
	assertPromptTextDamage(t, &other, err)
	if err := os.Remove(filepath.Join(boxskills.PromptSource(root, c.Name), c.Name, boxskills.PromptLeaf)); err != nil {
		t.Fatal(err)
	}
	_, err = installedCodexPromptTextAt(root, c)
	assertPromptTextDamage(t, c, err)
	_, err = preparePromptLaunch(root, c, d)
	assertPromptTextDamage(t, c, err)
	if err := removeBoxPromptText(root, c.Name); err != nil {
		t.Fatal(err)
	}
	_, err = loadObservedPromptText(root, c, d)
	assertPromptTextDamage(t, c, err)
}

func TestPromptTextInstallFailureAndBoxCleanup(t *testing.T) {
	root := t.TempDir()
	c := promptTextFixtureConfig()
	c.Agent = "pi"
	other := *c
	other.Name = "other"
	installPromptTextFixture(t, root, &other)
	opts := promptTextFixtureOptions(root, c, false)
	errRead := errors.New("fixture hook is missing")
	opts.Mounts[1].Source = boxskills.PromptSource(root, c.Name)
	ok, err := installPromptText(root, c, &opts, func(name string) ([]byte, error) {
		if name == "hooks/pi.mjs" {
			return nil, errRead
		}
		return readEmbeddedPrompt(name)
	})
	if ok || !errors.Is(err, errRead) || !strings.Contains(err.Error(), "Resolve the write error at that path before starting the box.") {
		t.Fatalf("failed install result = %t, %v", ok, err)
	}
	if opts.Labels[LabelPromptText] != "" || opts.Mounts[1].Source != boxskills.PromptSource(root, c.Name) {
		t.Fatalf("failed install claimed a private mount: %+v", opts)
	}
	if _, err := os.Stat(filepath.Join(root, boxskills.PromptTextSet, c.Name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed install left private files: %v", err)
	}
	installPromptTextFixture(t, root, c)
	for range 2 {
		if err := removeBoxPromptText(root, c.Name); err != nil {
			t.Fatal(err)
		}
	}
	promptTextFixtureRead(t, root, &other, boxskills.PromptLeaf)
	if _, err := os.Stat(filepath.Join(root, boxskills.PromptTextSet, c.Name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("destroy left private files: %v", err)
	}
}

func TestPromptTextMountDriftUsesLayoutAndIgnoresVersionChanges(t *testing.T) {
	c := promptTextFixtureConfig()
	a := ActualState{SkillMountsKnown: true, Labels: map[string]string{}}
	for _, m := range boxSkillMounts(c, false) {
		a.SkillMounts = append(a.SkillMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	a.SkillMounts[1].Source = filepath.Join(boxskills.Root, "prompt")
	if !skillMountsChanged(c, a) || !installedTeamPromptChanged(c, a) {
		t.Fatal("the shared mount did not require a replacement")
	}
	a.Labels[LabelPromptText] = "team:123456789abc"
	a.SkillMounts[1].Source = boxskills.PromptSource(boxskills.Root, c.Name)
	if skillMountsChanged(c, a) {
		t.Fatal("outdated private version alone requires no recreation")
	}
	c.Features = nil
	if !skillMountsChanged(c, a) {
		t.Fatal("real skill mount change was ignored")
	}
	c.Features = []string{boxskills.TeamFeature}
	a.SkillMounts[1].ReadOnly = false
	if !skillMountsChanged(c, a) {
		t.Fatal("writable prompt bind was accepted")
	}
}

func TestPromptTextFirstDeclarationIdentityKeepsFrozenCopy(t *testing.T) {
	root := t.TempDir()
	c := promptTextFixtureConfig()
	c.ID = ""
	d := installPromptTextFixture(t, root, c)
	id := strings.Repeat("b", 32)
	c.ID = id
	p, err := loadObservedPromptText(root, c, d)
	if err != nil || p == nil || *p.record.Declaration != "" {
		t.Fatalf("read-only inspection rewrote or distrusted the empty owner: %v, %v", p, err)
	}
	selected, err := preparePromptLaunch(root, c, d)
	if err != nil || ModeTeam+":"+selected.Version != d.Labels[LabelPromptText] || selected.File == "" {
		t.Fatalf("first ID assignment changed the selected installation: %+v, %v", selected, err)
	}
	p, err = loadObservedPromptText(root, c, d)
	if err != nil || p == nil || *p.record.Declaration != id {
		t.Fatalf("assigned declaration ID was not recorded: %v, %v", p, err)
	}
	c.ID = strings.Repeat("c", 32)
	_, err = preparePromptLaunch(root, c, d)
	assertPromptTextDamage(t, c, err)
}

func TestPromptTextLiveInspectorRecognizesOnlyOwnSource(t *testing.T) {
	c := privilegedConfig()
	c.Agent, c.Account = "codex", "fixture"
	for _, source := range []string{
		boxskills.PromptSource(boxskills.Root, c.Name),
		boxskills.PromptSource(boxskills.Root, "other"),
	} {
		opts, err := buildRunOptionsWithEnv(c, "fixture", &EndpointBinary{SHA256: "abc"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := promptTextFixtureDetails(c, opts)
		privileged := true
		d.Privileged = &privileged
		d.Labels[LabelPromptText] = "team:123456789abc"
		d.Mounts = append(d.Mounts,
			container.DetailMount{Source: filepath.Join(boxskills.Root, "sets", "box"), Destination: boxskills.Skills, ReadOnly: true},
			container.DetailMount{Source: source, Destination: boxskills.Prompt, ReadOnly: true},
		)
		inspector := privilegedFixtureInspector(t, c, d)
		state, err := inspector.Inspect(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		crossBox := source != boxskills.PromptSource(boxskills.Root, c.Name)
		if changed := skillMountsChanged(c, state); changed != crossBox {
			t.Fatalf("skill drift with private source %s = %t, want %t", source, changed, crossBox)
		}
		if crossBox && (len(state.Mounts) != 1 || state.Mounts[0].Source != source) {
			t.Fatalf("foreign mount disappeared from inspection: %+v", state.Mounts)
		}
	}
}
