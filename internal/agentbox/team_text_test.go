package agentbox

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestTeamTextApprovedInputs(t *testing.T) {
	if got := TeamTextVersion(); got != "fba8601ef1bc" {
		t.Fatalf("approved input version = %q", got)
	}
	skill, err := fs.ReadFile(assets.BoxTeamSkill, "team/yolo-team/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "2. **Keep work in the project folder.** It is under `/workdir`. Much of what\n" +
		"   you write elsewhere in the box is lost when the box is recreated. You can use the temporary folders the project's TEAM.md allows.\n"; !strings.Contains(string(skill), want) {
		t.Errorf("skill rule 2 is not the approved paragraph %q", want)
	}
	for _, tc := range []struct {
		role, heading, body string
		facts               bool
	}{
		{role: "dev", heading: "dev", body: "You build what your ticket's plan says"},
		{role: "/usr/local/share/yoloctl/skills/yolo-team/roles/dev", heading: "dev", body: "You build what your ticket's plan says"},
		{role: "coordinator", heading: "coordinator", body: "You coordinate the tickets and channels assigned to you", facts: true},
		{role: "manager", heading: "manager", body: "You run the team for the person", facts: true},
		{role: "devops", heading: "devops", body: "Your role: read `/usr/local/share/yoloctl/skills/yolo-team/roles/devops/ROLE.md` completely and follow it when a conversation starts, when it resumes, and after a compaction."},
		{role: "researcher", heading: "researcher", body: "Your role: read `/usr/local/share/yoloctl/skills/yolo-team/roles/researcher/ROLE.md` completely and follow it when a conversation starts, when it resumes, and after a compaction."},
		{role: "architect", heading: "architect", body: "Your role: read `/usr/local/share/yoloctl/skills/yolo-team/roles/architect/ROLE.md` completely and follow it when a conversation starts, when it resumes, and after a compaction."},
		{role: "/outside/{sha12}`/manager", heading: "`` /outside/{sha12}`/manager ``", body: "Your role: read `` /outside/{sha12}`/manager/ROLE.md `` completely"},
		{},
	} {
		for _, chat := range []bool{false, true} {
			t.Run(tc.role, func(t *testing.T) {
				raw, err := renderTeamText(embeddedTeamText, tc.role, chat)
				if err != nil {
					t.Fatal(err)
				}
				body := string(raw)
				for _, required := range []string{
					"team-text v1 (fba8601ef1bc)\n",
					"\n2. **Keep work in the project folder** under `/workdir`. Most other places in the box are lost when it is recreated. You can use the temporary folders the project's TEAM.md allows.\n",
					"- The team process (roles, stages, tickets, review, merge, board) is described in the pages below. It changes only when the person says so.\n",
					"`/usr/local/share/yoloctl/skills/yolo-team/references/team.md`",
				} {
					if !strings.Contains(body, required) {
						t.Errorf("render is missing %q", required)
					}
				}
				if got := strings.Contains(body, "## Your role: "); got != (tc.role != "") {
					t.Errorf("role heading present = %t", got)
				}
				if tc.role != "" && (!strings.Contains(body, "## Your role: "+tc.heading+"\n") || !strings.Contains(body, tc.body)) {
					t.Errorf("role did not render verbatim: %s", body)
				}
				for _, check := range []struct {
					text string
					want bool
				}{
					{teamAIRCSkill, chat},
					{"/yolo-team/references/chat.md", chat},
					{"Your listener wakes on every message.", tc.facts && chat},
					{strings.TrimSpace(teamRoleRow), tc.facts},
					{"(role_rows adds:", false},
					{"{role_block}", false},
					{"{team_note}", false},
				} {
					if got := strings.Contains(body, check.text); got != check.want {
						t.Errorf("presence of %q = %t, want %t", check.text, got, check.want)
					}
				}
				if len(raw) >= 24000 {
					t.Fatalf("render exceeds the agy rule limit: %d bytes", len(raw))
				}
			})
		}
	}
}

func teamTextFixtureConfig() *Config {
	return &Config{
		Name: "worker", Space: "dev", ID: strings.Repeat("a", 32), Agent: "codex", Role: "dev",
		Workdir: Workdir{Mode: WorkdirModeHost, Canonical: "/home/project"},
	}
}

func teamTextFixtureOptions(root string, c *Config, chat bool) container.RunOptions {
	labels := map[string]string{LabelAgentbox: c.Name, LabelSpace: c.Space, LabelAgent: c.Agent}
	if chat {
		labels[managedchat.RoleLabel] = "member"
	}
	return container.RunOptions{
		Labels:  labels,
		Command: sandbox.EntrypointArgs(c.Workdir.ContainerPath(), false, "sleep", "infinity"),
		Mounts: []container.Mount{
			{Source: filepath.Join(root, "team"), Destination: boxskills.Skills, ReadOnly: true},
			{Source: filepath.Join(root, boxskills.PromptSet), Destination: boxskills.Prompt, ReadOnly: true},
			{Source: c.Workdir.MountSource(), Destination: c.Workdir.ContainerPath(), ReadOnly: true},
		},
	}
}

func teamTextFixtureDetails(c *Config, opts container.RunOptions) *container.Details {
	d := &container.Details{Name: c.Name, Labels: opts.Labels, Command: opts.Command, MountsObserved: true}
	for _, m := range opts.Mounts {
		d.Mounts = append(d.Mounts, container.DetailMount{Source: m.Source, Destination: m.Destination, ReadOnly: m.ReadOnly})
	}
	return d
}

func installTeamTextFixture(t *testing.T, root string, c *Config, chat bool, inputs teamTextInputs) *container.Details {
	t.Helper()
	opts := teamTextFixtureOptions(root, c, chat)
	hook := []byte("fixture hook\n")
	ok, err := installTeamText(root, c, &opts, chat, inputs, nil, func(string) ([]byte, error) { return hook, nil })
	if err != nil || !ok {
		t.Fatalf("install = %t, %v", ok, err)
	}
	return teamTextFixtureDetails(c, opts)
}

func teamTextFixtureRead(t *testing.T, root string, c *Config, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(boxskills.TeamPromptSource(root, c.Name), c.Name, file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertTeamTextDamage(t *testing.T, c *Config, err error) {
	t.Helper()
	want := "The team instructions in " + c.Name + " are damaged. Save files kept only in the container before running yoloctl box recreate " + c.Name + " --space " + c.Space + "."
	var damage *TeamTextDamage
	if !errors.As(err, &damage) || damage.Error() != want {
		t.Fatalf("damage = %v, want %s", err, want)
	}
}

func TestTeamTextRetainedVersionAndSelection(t *testing.T) {
	root := t.TempDir()
	c := teamTextFixtureConfig()
	old := embeddedTeamText
	old[0] = []byte(strings.Replace(string(old[0]), "Other agents may work", "Other workers may work", 1))
	d := installTeamTextFixture(t, root, c, false, old)
	if got := d.Labels[LabelTeamText]; got != old.version() || got == TeamTextVersion() {
		t.Fatalf("installed label = %q", got)
	}
	if at := d.Mounts[1]; at.Source != boxskills.TeamPromptSource(root, c.Name) || !at.ReadOnly {
		t.Fatalf("private bind = %+v", at)
	}
	prompt, err := installedCodexTeamTextAt(root, c)
	if err != nil || !strings.Contains(prompt, "Other workers may work") || !strings.Contains(prompt, "## Your role: dev") {
		t.Fatalf("initial selected prompt = %q, %v", prompt, err)
	}
	c.Role = "/usr/local/share/yoloctl/skills/yolo-team/roles/coordinator"
	c.Workdir.Canonical = "/home/edited"
	if retained, err := installedCodexTeamTextAt(root, c); err != nil || retained != prompt {
		t.Fatalf("pending role/workdir edit changed selected text: %q, %v", retained, err)
	}
	choice, err := prepareTeamLaunch(root, c, d)
	if want := (TeamLaunch{Version: old.version(), File: boxskills.PromptFile(c.Name), Selector: boxskills.PromptDir(c.Name) + "/facts.json"}); err != nil || choice != want {
		t.Fatalf("retained choice = %+v, %v, want %+v", choice, err, want)
	}
	var selector teamTextSelector
	if err := json.Unmarshal(teamTextFixtureRead(t, root, c, teamTextFactsFile), &selector); err != nil {
		t.Fatal(err)
	}
	if want := (teamTextSelector{Box: c.Name, Root: "/workdir/home/project", Role: "coordinator", Adapter: "codex"}); selector != want {
		t.Fatalf("selector = %+v, want %+v", selector, want)
	}
	got, err := installedCodexTeamTextAt(root, c)
	if err != nil || !strings.Contains(got, "Other workers may work") || !strings.Contains(got, "## Your role: coordinator") {
		t.Fatalf("updated selection = %q, %v", got, err)
	}
	c.NoDefaultPrompt = true
	if retained, err := installedCodexTeamTextAt(root, c); err != nil || retained != got {
		t.Fatalf("pending opt-out changed selected text: %q, %v", retained, err)
	}
	choice, err = prepareTeamLaunch(root, c, d)
	if want := (TeamLaunch{Version: old.version()}); err != nil || choice != want {
		t.Fatalf("opt-out = %+v, %v, want %+v", choice, err, want)
	}
	promptDir := filepath.Join(boxskills.TeamPromptSource(root, c.Name), c.Name)
	for _, name := range []string{boxskills.PromptLeaf, teamTextFactsFile} {
		if _, err := os.Stat(filepath.Join(promptDir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("opt-out retained %s: %v", name, err)
		}
	}
	if text, err := installedCodexTeamTextAt(root, c); err != nil || text != "" {
		t.Fatalf("opted-out publication = %q, %v", text, err)
	}
	c.NoDefaultPrompt, c.Role = false, "/private/manager"
	choice, err = prepareTeamLaunch(root, c, d)
	if choice.Version != old.version() || choice.File == "" || choice.Selector != "" || err != nil {
		t.Fatalf("custom manager path received a selector or lost stable text: %+v, %v", choice, err)
	}
}

func TestTeamTextPreviousVersionKeepsItsFrozenRule(t *testing.T) {
	const added = " You can use the temporary folders the project's TEAM.md allows."
	root := t.TempDir()
	c := teamTextFixtureConfig()
	old := embeddedTeamText
	old[0] = []byte(strings.Replace(string(old[0]), added, "", 1))
	if got := old.version(); got != "c2a24db43ec1" || got == TeamTextVersion() {
		t.Fatalf("previous inputs version = %q, current %q", got, TeamTextVersion())
	}
	d := installTeamTextFixture(t, root, c, false, old)
	if got := d.Labels[LabelTeamText]; got != "c2a24db43ec1" {
		t.Fatalf("installed label = %q", got)
	}
	choice, err := prepareTeamLaunch(root, c, d)
	if err != nil || choice.Version != "c2a24db43ec1" || choice.File == "" {
		t.Fatalf("previous installation selection = %+v, %v", choice, err)
	}
	prompt, err := installedCodexTeamTextAt(root, c)
	if err != nil || !strings.HasPrefix(prompt, "team-text v1 (c2a24db43ec1)\n") ||
		!strings.Contains(prompt, "Most other places in the box are lost when it is recreated.\n") || strings.Contains(prompt, added) {
		t.Fatalf("previous installation did not keep its frozen rule 2: %q, %v", prompt, err)
	}
}

func TestTeamTextOperatorSkills(t *testing.T) {
	root := t.TempDir()
	c := teamTextFixtureConfig()
	c.Capabilities = []string{operator.Capability}
	d := installTeamTextFixture(t, root, c, false, embeddedTeamText)
	skillMount := &d.Mounts[0]
	skillMount.Source = filepath.Join(root, boxskills.Set(true, true))
	if skillMount.Source != filepath.Join(root, "both") || skillMount.Destination != boxskills.Skills || !skillMount.ReadOnly {
		t.Fatalf("combined skill mount = %+v", skillMount)
	}
	installed, err := loadObservedTeamText(root, c, d)
	if err != nil || installed == nil || installed.record.Version != TeamTextVersion() {
		t.Fatalf("observed combined-skill installation loaded = %t, error = %v", installed != nil, err)
	}
	choice, err := prepareTeamLaunch(root, c, d)
	want := TeamLaunch{Version: TeamTextVersion(), File: boxskills.PromptFile(c.Name)}
	if err != nil || choice != want {
		t.Fatalf("combined-skill launch = %+v, %v, want %+v", choice, err, want)
	}

	for _, tc := range []struct {
		name, set string
		readOnly  bool
	}{
		{name: "operator alone", set: "operator", readOnly: true},
		{name: "writable combined mount", set: "both", readOnly: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			skillMount.Source = filepath.Join(root, tc.set)
			skillMount.ReadOnly = tc.readOnly
			_, err := prepareTeamLaunch(root, c, d)
			assertTeamTextDamage(t, c, err)
		})
	}
}

func TestTeamTextPromptUmask(t *testing.T) {
	const child = "YOLOCTL_TEST_TEAM_TEXT_UMASK_CHILD"
	if os.Getenv(child) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestTeamTextPromptUmask$")
		cmd.Env = append(cmd.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("umask subprocess: %v\n%s", err, out)
		}
		return
	}
	unix.Umask(0o077)

	root := t.TempDir()
	c := teamTextFixtureConfig()
	c.Agent, c.Role = "agy", "manager"
	d := installTeamTextFixture(t, root, c, false, embeddedTeamText)
	prompt := boxskills.TeamPromptSource(root, c.Name)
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
	installed, err := loadObservedTeamText(root, c, d)
	if err != nil || installed == nil {
		t.Fatalf("observed umask installation loaded = %t, error = %v", installed != nil, err)
	}
	choice, err := prepareTeamLaunch(root, c, d)
	want := TeamLaunch{
		Version:  TeamTextVersion(),
		File:     boxskills.PromptFile(c.Name),
		Selector: boxskills.PromptDir(c.Name) + "/facts.json",
	}
	if err != nil || choice != want {
		t.Fatalf("umask launch = %+v, %v, want %+v", choice, err, want)
	}
	if data := teamTextFixtureRead(t, root, c, filepath.Join(".agents", "hooks.json")); string(data) != "fixture hook\n" {
		t.Fatalf("published agy hook = %q", data)
	}
}

func TestTeamTextHooksFollowStableAndFactsSelection(t *testing.T) {
	for _, tc := range []struct {
		agent, file string
		worker      bool
	}{
		{"opencode", "opencode.mjs", false},
		{"agy", ".agents/hooks.json", false},
		{"pi", "pi.mjs", true},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			root := t.TempDir()
			c := teamTextFixtureConfig()
			c.Agent, c.NoDefaultPrompt = tc.agent, true
			d := installTeamTextFixture(t, root, c, true, embeddedTeamText)
			choice, err := prepareTeamLaunch(root, c, d)
			if err != nil || choice.File != "" || choice.Selector != "" || choice.Version == "" {
				t.Fatalf("initial opt-out: %+v, %v", choice, err)
			}
			hook := filepath.Join(boxskills.TeamPromptSource(root, c.Name), c.Name, tc.file)
			checkHook := func(want bool) {
				t.Helper()
				data, err := os.ReadFile(hook)
				if want && (err != nil || string(data) != "fixture hook\n") || !want && !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("hook %s = %q, %v, want present=%t", tc.file, data, err, want)
				}
			}
			checkHook(false)
			c.NoDefaultPrompt = false
			choice, err = prepareTeamLaunch(root, c, d)
			if err != nil || choice.File == "" || choice.Selector != "" {
				t.Fatalf("worker selection: %+v, %v", choice, err)
			}
			checkHook(tc.worker)
			c.Role = "manager"
			choice, err = prepareTeamLaunch(root, c, d)
			if err != nil || choice.File == "" || choice.Selector == "" {
				t.Fatalf("manager selection: %+v, %v", choice, err)
			}
			checkHook(true)
			if body := string(teamTextFixtureRead(t, root, c, boxskills.PromptLeaf)); !strings.Contains(body, teamAIRCSkill) || !strings.Contains(body, "Your listener wakes on every message.") {
				t.Fatal("applied chat did not select the approved rows")
			}
			c.NoDefaultPrompt = true
			if _, err := prepareTeamLaunch(root, c, d); err != nil {
				t.Fatal(err)
			}
			checkHook(false)
		})
	}
}

func TestTeamTextObservedBindsDamageAndLegacy(t *testing.T) {
	root := t.TempDir()
	c := teamTextFixtureConfig()
	legacy := teamTextFixtureDetails(c, teamTextFixtureOptions(root, c, false))
	if selected, err := prepareTeamLaunch(root, c, legacy); err != nil || selected != (TeamLaunch{}) {
		t.Fatalf("legacy selection = %+v, %v", selected, err)
	}
	for _, tc := range []struct {
		caseName string
		change   func(*container.Details)
	}{
		{"other box", func(d *container.Details) { d.Mounts[1].Source = boxskills.TeamPromptSource(root, "other") }},
		{"legacy bind carrying version", func(d *container.Details) { d.Mounts[1].Source = filepath.Join(root, boxskills.PromptSet) }},
		{"writable bind", func(d *container.Details) { d.Mounts[1].ReadOnly = false }},
		{"missing skills", func(d *container.Details) { d.Mounts[0].Source = filepath.Join(root, "none") }},
		{"duplicate prompt", func(d *container.Details) { d.Mounts = append(d.Mounts, d.Mounts[1]) }},
		{"missing stamp", func(d *container.Details) { delete(d.Labels, LabelTeamText) }},
	} {
		t.Run(tc.caseName, func(t *testing.T) {
			subroot := t.TempDir()
			d := installTeamTextFixture(t, subroot, c, false, embeddedTeamText)
			tc.change(d)
			_, err := prepareTeamLaunch(subroot, c, d)
			assertTeamTextDamage(t, c, err)
		})
	}

	d := installTeamTextFixture(t, root, c, false, embeddedTeamText)
	other := *c
	other.ID = strings.Repeat("b", 32)
	_, err := installedCodexTeamTextAt(root, &other)
	assertTeamTextDamage(t, &other, err)
	if err := os.Remove(filepath.Join(boxskills.TeamPromptSource(root, c.Name), c.Name, boxskills.PromptLeaf)); err != nil {
		t.Fatal(err)
	}
	_, err = installedCodexTeamTextAt(root, c)
	assertTeamTextDamage(t, c, err)
	_, err = prepareTeamLaunch(root, c, d)
	assertTeamTextDamage(t, c, err)
	if err := removeBoxTeamText(root, c.Name); err != nil {
		t.Fatal(err)
	}
	_, err = loadObservedTeamText(root, c, d)
	assertTeamTextDamage(t, c, err)
}

func TestTeamTextInstallFailureAndBoxCleanup(t *testing.T) {
	root := t.TempDir()
	c := teamTextFixtureConfig()
	c.Agent = "pi"
	other := *c
	other.Name = "other"
	installTeamTextFixture(t, root, &other, false, embeddedTeamText)
	opts := teamTextFixtureOptions(root, c, false)
	errRead := errors.New("fixture hook is missing")
	ok, err := installTeamText(root, c, &opts, false, embeddedTeamText, nil, func(string) ([]byte, error) { return nil, errRead })
	if ok || !errors.Is(err, errRead) || !strings.Contains(err.Error(), "Resolve the write error at that path before starting the box.") {
		t.Fatalf("failed install result = %t, %v", ok, err)
	}
	if opts.Labels[LabelTeamText] != "" || opts.Mounts[1].Source != filepath.Join(root, boxskills.PromptSet) {
		t.Fatalf("failed install claimed a private mount: %+v", opts)
	}
	if _, err := os.Stat(filepath.Join(root, boxskills.TeamTextSet, c.Name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("failed install left private files: %v", err)
	}
	installTeamTextFixture(t, root, c, true, embeddedTeamText)
	for range 2 {
		if err := removeBoxTeamText(root, c.Name); err != nil {
			t.Fatal(err)
		}
	}
	teamTextFixtureRead(t, root, &other, boxskills.PromptLeaf)
	if _, err := os.Stat(filepath.Join(root, boxskills.TeamTextSet, c.Name)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("destroy left private files: %v", err)
	}
}

func TestTeamTextMountDriftUsesLayoutAndIgnoresVersionChanges(t *testing.T) {
	c := teamTextFixtureConfig()
	a := ActualState{SkillMountsKnown: true, Labels: map[string]string{}}
	for _, m := range boxSkillMounts(c, false) {
		a.SkillMounts = append(a.SkillMounts, Mount{Source: m.Source, Target: m.Destination, ReadOnly: m.ReadOnly})
	}
	if !skillMountsChanged(c, a) || !installedTeamPromptChanged(c, a) {
		t.Fatal("the shared mount did not require a replacement")
	}
	a.Labels[LabelTeamText] = "123456789abc"
	a.SkillMounts[1].Source = boxskills.TeamPromptSource(boxskills.Root, c.Name)
	if skillMountsChanged(c, a) {
		t.Fatal("outdated private version alone requires no recreation")
	}
	c.NoDefaultPrompt = true
	if skillMountsChanged(c, a) {
		t.Fatal("prompt opt-out requires no recreation")
	}
	c.NoTeamSkill = true
	if !skillMountsChanged(c, a) {
		t.Fatal("real skill mount change was ignored")
	}
	c.NoTeamSkill = false
	a.SkillMounts[1].ReadOnly = false
	if !skillMountsChanged(c, a) {
		t.Fatal("writable prompt bind was accepted")
	}
}

func TestTeamTextFirstDeclarationIdentityKeepsFrozenCopy(t *testing.T) {
	root := t.TempDir()
	c := teamTextFixtureConfig()
	c.ID = ""
	d := installTeamTextFixture(t, root, c, false, embeddedTeamText)
	id := strings.Repeat("b", 32)
	c.ID = id
	p, err := loadObservedTeamText(root, c, d)
	if err != nil || p == nil || *p.record.Declaration != "" {
		t.Fatalf("read-only inspection rewrote or distrusted the empty owner: %v, %v", p, err)
	}
	selected, err := prepareTeamLaunch(root, c, d)
	if err != nil || selected.Version != d.Labels[LabelTeamText] || selected.File == "" {
		t.Fatalf("first ID assignment changed the selected installation: %+v, %v", selected, err)
	}
	p, err = loadObservedTeamText(root, c, d)
	if err != nil || p == nil || *p.record.Declaration != id {
		t.Fatalf("assigned declaration ID was not recorded: %v, %v", p, err)
	}
	c.ID = strings.Repeat("c", 32)
	_, err = prepareTeamLaunch(root, c, d)
	assertTeamTextDamage(t, c, err)
}

func TestTeamTextLiveInspectorRecognizesOnlyOwnSource(t *testing.T) {
	c := privilegedConfig()
	c.Agent, c.Account = "codex", "fixture"
	for _, source := range []string{
		boxskills.TeamPromptSource(boxskills.Root, c.Name),
		boxskills.TeamPromptSource(boxskills.Root, "other"),
	} {
		opts, err := buildRunOptionsWithEnv(c, "fixture", &EndpointBinary{SHA256: "abc"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		d := teamTextFixtureDetails(c, opts)
		privileged := true
		d.Privileged = &privileged
		d.Labels[LabelTeamText] = "123456789abc"
		d.Mounts = append(d.Mounts,
			container.DetailMount{Source: filepath.Join(boxskills.Root, "team"), Destination: boxskills.Skills, ReadOnly: true},
			container.DetailMount{Source: source, Destination: boxskills.Prompt, ReadOnly: true},
		)
		inspector := privilegedFixtureInspector(t, c, d)
		state, err := inspector.Inspect(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		crossBox := source != boxskills.TeamPromptSource(boxskills.Root, c.Name)
		if changed := skillMountsChanged(c, state); changed != crossBox {
			t.Fatalf("skill drift with private source %s = %t, want %t", source, changed, crossBox)
		}
		if crossBox && (len(state.Mounts) != 1 || state.Mounts[0].Source != source) {
			t.Fatalf("foreign mount disappeared from inspection: %+v", state.Mounts)
		}
	}
}
