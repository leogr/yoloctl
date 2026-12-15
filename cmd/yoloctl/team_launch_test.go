package main

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/session"
)

func TestTeamCodexSelectionPrecedesRefresh(t *testing.T) {
	oldPrepare, oldRefresh, oldDamage := prepareTeamLaunchFn, refreshCodexTeamFn, damagedProgramSetFn
	t.Cleanup(func() {
		prepareTeamLaunchFn, refreshCodexTeamFn, damagedProgramSetFn = oldPrepare, oldRefresh, oldDamage
	})
	damage := &agentbox.TeamTextDamage{Box: "coder", Space: "work"}
	heavy := errors.New("space's copy of box programs is damaged")
	refreshErr := errors.New("pre-existing projection publication error")
	for _, tc := range []struct {
		name       string
		optOut     bool
		prepareErr error
		refreshErr error
		want       error
	}{
		{name: "stable selection"},
		{name: "remove on opt out", optOut: true},
		{name: "projection refusal", refreshErr: refreshErr, want: refreshErr},
		{name: "private copy damage overrides box remedy", prepareErr: damage, want: heavy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "codex", NoDefaultPrompt: tc.optOut}
			details := &container.Details{Name: cfg.Name, Running: true, MountsObserved: true}
			selected := agentbox.TeamLaunch{Version: "a38ce884842e"}
			if !tc.optOut {
				selected.File = boxskills.PromptFile(cfg.Name)
			}
			var calls []string
			prepareTeamLaunchFn = func(c *agentbox.Config, d *container.Details) (agentbox.TeamLaunch, error) {
				if cfg != c || details != d {
					t.Fatal("selection did not receive the inspected declaration and run")
				}
				calls = append(calls, "select")
				return selected, tc.prepareErr
			}
			refreshCodexTeamFn = func(c *agentbox.Config, d *container.Details) error {
				if cfg != c || details != d {
					t.Fatal("refresh did not receive the inspected declaration and run")
				}
				calls = append(calls, "refresh")
				return tc.refreshErr
			}
			damagedProgramSetFn = func(space string) error {
				if space != cfg.Space {
					t.Fatalf("checked program set for space %q", space)
				}
				calls = append(calls, "damage")
				return heavy
			}
			got, err := prepareInspectedTeamLaunch(t.Context(), nil, cfg, details)
			if !errors.Is(err, tc.want) || (err == nil && got != selected) {
				t.Fatalf("selection = %+v (%v), want %+v (%v)", got, err, selected, tc.want)
			}
			want := []string{"select", "refresh"}
			if tc.prepareErr != nil {
				want = []string{"select", "damage"}
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("calls = %v, want %v", calls, want)
			}
		})
	}
}

func TestTeamLaunchPublicationReachesNewHolder(t *testing.T) {
	for _, manual := range []bool{false, true} {
		label := "tracked"
		if manual {
			label = "untracked"
		}
		t.Run(label, func(t *testing.T) {
			c, _ := refusalEngine(t, "")
			cfg := claudeBox("--model", "opus")
			if manual {
				cfg.AgentSession = &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual}
			}
			sessionImageFixtureFor(t, cfg, "local/recipe:new", nil)
			oldBinary, oldPrompt, oldMode, oldStart := ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn
			t.Cleanup(func() {
				ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn = oldBinary, oldPrompt, oldMode, oldStart
			})
			ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
			selected := agentbox.TeamLaunch{Version: "a38ce884842e", File: boxskills.PromptFile(cfg.Name)}
			prepared := 0
			prepareSessionPromptFn = func(context.Context, *container.Client, *agentbox.Config) (agentbox.TeamLaunch, error) {
				prepared++
				return selected, nil
			}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionStartMode, session.RunIdentity, agentbox.HostPrograms, error) {
				return startExec, session.RunIdentity{}, agentbox.HostPrograms{}, nil
			}
			atHolder := errors.New("reached the holder")
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				assertTeamClaudeArgs(t, spec.Argv, selected.File)
				if slices.Contains(spec.Argv, "--session-id") == manual || !slices.Equal(spec.Argv[len(spec.Argv)-2:], cfg.AgentExtraArgs) {
					t.Fatalf("agent args lost during composition: %q", spec.Argv)
				}
				return atHolder
			}
			_, err := ensureAgentSession(held(t.Context()), c, cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
			if !errors.Is(err, atHolder) || prepared != 1 {
				t.Fatalf("prompt prepared %d times, start returned %v", prepared, err)
			}
		})
	}
}

func assertTeamClaudeArgs(t *testing.T, argv []string, file string) {
	t.Helper()
	args := []string{"--append-system-prompt-file", file, "--system-prompt-snapshot", "off"}
	start := slices.Index(argv, args[0])
	if start < 0 || start+len(args) > len(argv) || !slices.Equal(argv[start:start+len(args)], args) || slices.Contains(argv[start+1:], args[0]) ||
		slices.Contains(argv, boxskills.PromptEnv+"="+file) {
		t.Fatalf("expected one v1 Claude append route, got %q", argv)
	}
}

func TestTeamClaudeResumePreservesCarriedModel(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox("--model", "opus")
	first, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := first.Assigned.ID
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	at := time.Unix(150, 0)
	f.observeLast(cfg, id, at, at.Add(time.Second), "xhigh", "claude-fable-5-1")
	tracked := f.begin(cfg)
	defer tracked.Release()
	kind, err := tracked.plan(sessionStartOptions{}, &f.notices)
	if err != nil || kind != agentsession.KindResume {
		t.Fatalf("launch plan = %q, %v", kind, err)
	}
	tracked.team = agentbox.TeamLaunch{Version: "a38ce884842e", File: boxskills.PromptFile(cfg.Name)}
	if err := tracked.launch(t.Context(), container.New(cfg.Space), cfg, kind, f.start(cfg.Name)); err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	assertTeamClaudeArgs(t, argv, tracked.team.File)
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != id ||
		!slices.Equal(argv[len(argv)-4:], []string{"--effort", "xhigh", "--model", "claude-fable-5-1"}) {
		t.Fatalf("resume lost the selected root, effort or model: %q", argv)
	}
}

func TestTeamLaunchAgentRoutes(t *testing.T) {
	for _, name := range []string{"codex", "pi", "agy", "opencode"} {
		t.Run(name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "coder", Agent: name, Role: "dev"}
			team := agentbox.TeamLaunch{Version: "a38ce884842e", File: boxskills.PromptFile(cfg.Name)}
			argv, _, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, "", team)
			if err != nil {
				t.Fatal(err)
			}
			launch := strings.Join(argv, " ")
			if !strings.Contains(launch, "-u "+boxskills.PromptEnv) || !strings.Contains(launch, "-u "+teamSelectorEnv) {
				t.Fatalf("launch did not drop inherited prompt/selector: %q", argv)
			}
			switch agentprofile.BuiltinTeamAdapter(name) {
			case agentprofile.TeamCodex:
				if strings.Contains(launch, boxskills.Prompt) {
					t.Fatalf("Codex got a second loader: %q", argv)
				}
			case agentprofile.TeamPi:
				if !strings.Contains(launch, "-e "+boxskills.PromptDir(cfg.Name)+"/pi.mjs") {
					t.Fatalf("Pi worker has no stable-text extension: %q", argv)
				}
				wrapped, _, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, "fixture-binding", team)
				if err != nil || !slices.Contains(wrapped, features.PiRecipeExtension) ||
					!strings.Contains(strings.Join(wrapped, " "), "-e "+boxskills.PromptDir(cfg.Name)+"/pi.mjs") {
					t.Fatalf("Pi recipe wrapper swallowed a route: %q (%v)", wrapped, err)
				}
			case agentprofile.TeamAgy:
				if !strings.Contains(launch, "--add-dir "+boxskills.PromptDir(cfg.Name)) {
					t.Fatalf("agy lost the stable directory without a selector: %q", argv)
				}
			case agentprofile.TeamOpenCode:
				if !strings.Contains(launch, `"instructions":["`+team.File+`"]`) {
					t.Fatalf("OpenCode has no stable route: %q", argv)
				}
				if strings.Contains(launch, "opencode.mjs") {
					t.Fatalf("OpenCode worker registered the reminder plugin: %q", argv)
				}
			}
			cfg.NoDefaultPrompt, cfg.Features = true, []string{"yolo.chat.skill"}
			argv, _, err = resolveSessionArgvWithPiBinding(t.Context(), cfg, "", agentbox.TeamLaunch{Version: team.Version})
			if err != nil || strings.Contains(strings.Join(argv, " "), boxskills.Prompt) ||
				!strings.Contains(strings.Join(argv, " "), "-u "+teamSelectorEnv) {
				t.Fatalf("opt out did not clear the prompt selection: %q (%v)", argv, err)
			}
		})
	}
}

func TestTeamOpenCodeMergesReminderWithOtherPlugins(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Agent: "opencode", Role: "coordinator"}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	const config = "OPENCODE_CONFIG_CONTENT"
	profile.RequiredEnv[config] = `{"share":"disabled","plugin":[["file:///owner.mjs",{"mode":"keep"}]]}`
	team := agentbox.TeamLaunch{
		Version: "a38ce884842e", File: boxskills.PromptFile(cfg.Name),
		Selector: boxskills.PromptDir(cfg.Name) + "/facts.json",
	}
	teamPlugin := "file://" + boxskills.PromptDir(cfg.Name) + "/opencode.mjs"
	const root = "ses_0123456789abCdEf0123456789"
	for _, observed := range []bool{false, true} {
		for _, chat := range []bool{false, true} {
			cfg.Features = nil
			if chat {
				cfg.Features = []string{"yolo.chat.skill"}
			}
			p, unset, err := sessionPromptProfile(cfg, profile, team)
			if err != nil {
				t.Fatal(err)
			}
			argv := agentLaunchArgv(p, cfg, observed, root, []string{"opencode"}, team, unset...)
			launch := strings.Join(argv, " ")
			if strings.Count(launch, teamPlugin) != 1 || !slices.Contains(argv, teamSelectorEnv+"="+team.Selector) ||
				!strings.Contains(launch, `"instructions":["`+team.File+`"]`) ||
				!strings.Contains(launch, `["file:///owner.mjs",{"mode":"keep"}]`) ||
				!strings.Contains(launch, `"share":"disabled"`) ||
				strings.Contains(launch, features.OpenCodeResumeServer) != observed ||
				strings.Contains(launch, features.OpenCodeDeliveryServer) != chat ||
				strings.Contains(launch, openCodeResumeEnv+"="+root) != chat ||
				slices.Contains(argv, aircDeliveryWakeEnv+"=messages") != chat {
				t.Fatalf("observation=%v chat=%v: %q", observed, chat, argv)
			}
		}
	}
	if _, mutated := profile.RequiredEnv[teamSelectorEnv]; mutated || strings.Contains(profile.RequiredEnv[config], teamPlugin) {
		t.Fatal("launch selection modified the base profile")
	}
}

func TestTeamInstructionsHookAdapters(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the team instruction hook fixtures")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "../../internal/features/testdata/team-instructions-hooks.test.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("team instruction hooks: %v\n%s", err, output)
	}
}

func TestTeamSelectorReplacesOrClearsInheritedValues(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Agent: "claude"}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	stable := boxskills.PromptFile(cfg.Name)
	selector := boxskills.PromptDir(cfg.Name) + "/facts.json"
	t.Setenv(boxskills.PromptEnv, "/inherited/prompt")
	t.Setenv(teamSelectorEnv, "/inherited/selector")
	profile.RequiredEnv[teamSelectorEnv] = "/profile/selector"
	for _, tc := range []struct {
		name, file, selector, want string
		version                    string
	}{
		{name: "legacy", want: stable + "\nunset\n"},
		{name: "v1 worker", version: "a38ce884842e", file: stable, want: "unset\nunset\n"},
		{name: "v1 coordinator", version: "a38ce884842e", file: stable, selector: selector, want: "unset\n" + selector + "\n"},
		{name: "v1 opted out", version: "a38ce884842e", want: "unset\nunset\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			team := agentbox.TeamLaunch{Version: tc.version, File: tc.file, Selector: tc.selector}
			p, unset, err := sessionPromptProfile(cfg, profile, team)
			if err != nil {
				t.Fatal(err)
			}
			argv := agentLaunchArgv(p, cfg, false, "", []string{"sh", "-c",
				`printf '%s\n' "${YOLOCTL_PROMPT_FILE-unset}" "${YOLOCTL_TEAM_SELECTOR-unset}"`,
			}, team, unset...)
			got, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
			if err != nil || string(got) != tc.want {
				t.Fatalf("child got %q (%v), want %q", got, err, tc.want)
			}
		})
	}
}
