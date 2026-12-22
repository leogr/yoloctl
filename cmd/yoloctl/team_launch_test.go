package main

import (
	"bytes"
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
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/session"
)

func TestTeamCodexSelectionPrecedesRefresh(t *testing.T) {
	oldPrepare, oldRefresh, oldDamage := preparePromptLaunchFn, refreshCodexTeamFn, damagedProgramSetFn
	t.Cleanup(func() {
		preparePromptLaunchFn, refreshCodexTeamFn, damagedProgramSetFn = oldPrepare, oldRefresh, oldDamage
	})
	damage := &agentbox.PromptTextDamage{Box: "coder", Space: "work"}
	heavy := errors.New("space's copy of box programs is damaged")
	refreshErr := errors.New("pre-existing projection publication error")
	for _, tc := range []struct {
		name       string
		legacy     bool
		prepareErr error
		refreshErr error
		want       error
	}{
		{name: "stable selection"},
		{name: "no projection on legacy", legacy: true},
		{name: "projection refusal", refreshErr: refreshErr, want: refreshErr},
		{name: "private copy damage overrides box remedy", prepareErr: damage, want: heavy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "codex"}
			details := &container.Details{Name: cfg.Name, Running: true, MountsObserved: true}
			selected := agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg))}
			if tc.legacy {
				selected = agentbox.PromptLaunch{}
			} else {
				selected.File = boxskills.PromptFile(cfg.Name)
			}
			var calls []string
			preparePromptLaunchFn = func(c *agentbox.Config, d *container.Details) (agentbox.PromptLaunch, error) {
				if cfg != c || details != d {
					t.Fatal("selection did not receive the inspected declaration and run")
				}
				calls = append(calls, "select")
				return selected, tc.prepareErr
			}
			var notice bytes.Buffer
			refreshCodexTeamFn = func(c *agentbox.Config, d *container.Details, w io.Writer) error {
				if w != &notice {
					t.Fatal("refresh lost session stderr")
				}
				_, _ = io.WriteString(w, "fixture overwrite\n")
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
			got, err := prepareInspectedPromptLaunch(cfg, details, &notice)
			if !errors.Is(err, tc.want) || (err == nil && got != selected) {
				t.Fatalf("selection = %+v (%v), want %+v (%v)", got, err, selected, tc.want)
			}
			want := []string{"select", "refresh"}
			if tc.legacy {
				want = []string{"select"}
			}
			if tc.prepareErr != nil {
				want = []string{"select", "damage"}
			}
			if (slices.Contains(want, "refresh") && notice.String() != "fixture overwrite\n") || (!slices.Contains(want, "refresh") && notice.Len() != 0) {
				t.Fatalf("notice: %q", notice.String())
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("calls = %v, want %v", calls, want)
			}
		})
	}
}

func TestPromptLaunchPublicationReachesNewHolder(t *testing.T) {
	for _, manual := range []bool{false, true} {
		label := "tracked"
		if manual {
			label = "untracked"
		}
		t.Run(label, func(t *testing.T) {
			c, _ := refusalEngine(t, "")
			cfg := claudeBox("--model", "opus")
			if manual {
				cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}
			}
			sessionImageFixtureFor(t, cfg, "local/recipe:new", nil)
			oldBinary, oldPrompt, oldMode, oldStart := ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn
			t.Cleanup(func() {
				ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn = oldBinary, oldPrompt, oldMode, oldStart
			})
			ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
			selected := agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), File: boxskills.PromptFile(cfg.Name)}
			prepared := 0
			var notice bytes.Buffer
			prepareSessionPromptFn = func(_ context.Context, _ *container.Client, _ *agentbox.Config, w io.Writer) (agentbox.PromptLaunch, error) {
				prepared++
				_, _ = io.WriteString(w, "fixture overwrite\n")
				return selected, nil
			}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
				return sessionLaunchRun{mode: startExec}, nil
			}
			atHolder := errors.New("reached the holder")
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				assertTeamClaudeArgs(t, spec.Argv, selected.File)
				if notice.String() != "fixture overwrite\n" {
					t.Fatalf("notice before holder: %q", notice.String())
				}
				if slices.Contains(spec.Argv, "--session-id") == manual || !slices.Equal(spec.Argv[len(spec.Argv)-2:], cfg.AgentExtraArgs) {
					t.Fatalf("agent args lost during composition: %q", spec.Argv)
				}
				return atHolder
			}
			_, err := ensureAgentSession(held(t.Context()), c, cfg.Space, cfg.Name, &notice, true, nil, sessionStartOptions{})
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
	tracked.team = agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), File: boxskills.PromptFile(cfg.Name)}
	if err := tracked.launch(t.Context(), container.New(cfg.Space), cfg, kind, f.start(cfg.Name)); err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	assertTeamClaudeArgs(t, argv, tracked.team.File)
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != id ||
		!slices.Equal(argv[len(argv)-6:], []string{"--effort", "xhigh", "--model", "claude-fable-5-1", "--model", "opus"}) {
		t.Fatalf("resume lost the selected root, effort or model: %q", argv)
	}
}

func TestPromptLaunchAgentRoutes(t *testing.T) {
	for _, mode := range []string{agentbox.ModeSolo, agentbox.ModeTeam} {
		t.Run(mode, func(t *testing.T) {
			for _, name := range []string{"claude", "codex", "pi", "agy", "opencode"} {
				t.Run(name, func(t *testing.T) {
					cfg := &agentbox.Config{Name: "coder", Agent: name, Role: "dev"}
					if mode == agentbox.ModeTeam {
						cfg.Features = []string{boxskills.TeamFeature}
					}
					team := agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), File: boxskills.PromptFile(cfg.Name)}
					argv, _, err := resolveSessionArgvWithPiBinding(t.Context(), cfg, "", team)
					if err != nil {
						t.Fatal(err)
					}
					launch := strings.Join(argv, " ")
					if !strings.Contains(launch, "-u "+boxskills.PromptEnv) || !strings.Contains(launch, "-u "+teamSelectorEnv) {
						t.Fatalf("launch did not drop inherited prompt/selector: %q", argv)
					}
					if name != "codex" && strings.Count(launch, boxskills.PromptDir(cfg.Name)) != 1 {
						t.Fatalf("expected one route in %q", argv)
					}
					switch agentprofile.BuiltinTeamAdapter(name) {
					case agentprofile.TeamClaude:
						assertTeamClaudeArgs(t, argv, team.File)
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
					cfg.Features = []string{"yolo.chat.skill"}
					argv, _, err = resolveSessionArgvWithPiBinding(t.Context(), cfg, "", agentbox.PromptLaunch{})
					if err != nil || strings.Contains(strings.Join(argv, " "), boxskills.Prompt) ||
						!strings.Contains(strings.Join(argv, " "), "-u "+teamSelectorEnv) {
						t.Fatalf("legacy installation did not clear the prompt selection: %q (%v)", argv, err)
					}
				})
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
	profile.RequiredEnv[config] = `{"share":"disabled","plugins":[{"package":"file:///owner","options":{"mode":"keep"}}]}`
	team := agentbox.PromptLaunch{
		Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), File: boxskills.PromptFile(cfg.Name),
		Role: cfg.Role, Selector: boxskills.PromptDir(cfg.Name) + "/facts.json",
	}
	teamPlugin := "file://" + boxskills.PromptDir(cfg.Name) + "/" + agentbox.OpenCodeReminderFolder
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
				!strings.Contains(launch, `{"package":"file:///owner","options":{"mode":"keep"}}`) ||
				!strings.Contains(launch, `"share":"disabled"`) ||
				strings.Contains(launch, `"`+features.OpenCodeResumeServer+`"`) != observed ||
				strings.Contains(launch, `"`+features.OpenCodeDeliveryServer+`"`) != chat ||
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
		{name: "legacy", want: "unset\nunset\n"},
		{name: "v1 worker", version: agentbox.PromptTextVersion(agentbox.ModeTeam), file: stable, want: "unset\nunset\n"},
		{name: "v1 coordinator", version: agentbox.PromptTextVersion(agentbox.ModeTeam), file: stable, selector: selector, want: "unset\n" + selector + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			team := agentbox.PromptLaunch{Version: tc.version, File: tc.file, Selector: tc.selector}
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

func TestPendingRoleLaunchUsesInstalledWake(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Agent: "claude", Role: "dev", Features: []string{boxskills.TeamFeature}}
	p, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	selection := agentbox.PromptLaunch{Role: "manager", PendingRole: true, Version: agentbox.PromptTextVersion(agentbox.ModeTeam), File: boxskills.PromptFile(cfg.Name)}
	argv := agentLaunchArgv(p, cfg, false, "", []string{"claude"}, selection)
	if !slices.Contains(argv, aircDeliveryWakeEnv+"=messages") || cfg.Role != "dev" {
		t.Fatalf("pending role leaked into launch: %q", argv)
	}
}

func copyLaunchProfile(t *testing.T, agent string) string {
	t.Helper()
	p, err := agentprofile.Lookup(agent)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "copy-" + agent
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	return p.Name
}

type launchRolePublication func()

func (p launchRolePublication) Publish() error { p(); return nil }
func (launchRolePublication) Discard()         {}

func TestPendingRoleListenerAtHolderAndLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, installed, saved, before, after string
		copyProfile, fresh, owner, disabled   bool
		override                              string
	}{
		{name: "demote", installed: "manager", saved: "dev", before: "messages", after: "mentions"},
		{name: "promote", installed: "dev", saved: "manager", before: "mentions", after: "messages", copyProfile: true},
		{name: "clear", installed: "manager", before: "messages", after: "mentions", copyProfile: true},
		{name: "from clear", saved: "coordinator", before: "mentions", after: "messages"},
		{name: "automatic recipe", installed: "manager", saved: "dev", before: "messages", after: "mentions", fresh: true, copyProfile: true},
		{name: "override", installed: "manager", saved: "dev", before: "messages", after: "mentions", override: "all", copyProfile: true},
		{name: "manual", installed: "dev", saved: "manager", before: "mentions", after: "messages", disabled: true},
		{name: "exclusive starter", installed: "dev", saved: "manager", before: "mentions", after: "messages", owner: true, copyProfile: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const thread = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
			cfg := &agentbox.Config{ID: agentbox.NewIdentity(), Space: "work", Name: "coder", Agent: "codex", Account: "main", Role: tc.saved}
			if tc.copyProfile {
				cfg.Agent = "copy-codex"
			}
			if tc.disabled {
				cfg.Env = map[string]agentbox.EnvVar{"YOLOCTL_CODEX_AIRC_AUTOSTART": {Literal: "0"}}
			}
			if tc.override != "" {
				cfg.Env = map[string]agentbox.EnvVar{aircDeliveryWakeEnv: {Literal: tc.override}}
			}
			f := newObserveFixture(t)
			f.identityFixture = sessionImageFixtureFor(t, cfg, "local/recipe:new", nil)
			if tc.copyProfile {
				copyLaunchProfile(t, "codex")
			}
			var events []controller.LifecycleFact
			run := captureTrackedLaunchLifecycle(t, f.identityFixture, cfg, &events)
			if !tc.fresh {
				if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: thread, Source: "startup", AgentTS: sessionNow()}}
				f.exit(cfg.Name, 0)
				f.noteExit(cfg)
			}
			room, member := managedchat.NewID(), managedchat.NewID()
			account, err := managedchat.AuthAccount(member)
			if err != nil {
				t.Fatal(err)
			}
			oldIdentity, oldAccount, oldVerify, oldAvailable := listenerIdentityFn, listenerAccountFn, verifyListenerRuntimeFn, codexListenerAvailableFn
			oldBinary, oldPrompt, oldMode, oldStart := ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn
			t.Cleanup(func() {
				listenerIdentityFn, listenerAccountFn, verifyListenerRuntimeFn, codexListenerAvailableFn = oldIdentity, oldAccount, oldVerify, oldAvailable
				ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn = oldBinary, oldPrompt, oldMode, oldStart
			})
			listenerIdentityFn = func(*agentbox.Config) (string, string) { return room, member }
			listenerAccountFn = func(*agentbox.Config) (string, error) { return account, nil }
			verifyListenerRuntimeFn = func(*agentbox.Config, *container.Details) error { return nil }
			codexListenerAvailableFn = func(*container.Details) (bool, error) { return true, nil }
			ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
			details := &container.Details{ID: run.ID, Name: cfg.Name, Running: true, StartedAt: run.StartedAt, PID: run.PID, Privileged: new(bool), Command: []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"}}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
				return sessionLaunchRun{mode: startExec, run: runIdentityOf(details), details: details}, nil
			}
			installed := agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), Role: tc.installed, PendingRole: true, File: boxskills.PromptFile(cfg.Name)}
			var declaration *agentbox.Config
			prepareSessionPromptFn = func(_ context.Context, _ *container.Client, c *agentbox.Config, _ io.Writer) (agentbox.PromptLaunch, error) {
				declaration = c
				return installed, nil
			}
			var units []session.UnitSpec
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				units = append(units, spec)
				_, err := f.start(cfg.Name)(spec.Argv, spec.LaunchToken, spec.ModelSelection, "")
				return err
			}
			for i, wake := range []string{tc.before, tc.after} {
				if i == 1 {
					f.exit(cfg.Name, 0)
					f.noteExit(cfg)
					retryListenerRole(t, cfg, &installed)
				}
				events = nil
				ctx := held(f.launchCtx)
				if tc.owner {
					ctx = withNewSessionListenerOwner(ctx, cfg.Name)
				}
				if _, err := ensureAgentSession(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, testLaunchOptions(tc.fresh)); err != nil {
					t.Fatal(err)
				}
				if len(units) != i+1 || declaration.Role != tc.saved {
					t.Fatalf("holders %d, declaration role %q", len(units), declaration.Role)
				}
				unit := units[i]
				wantStarter := controller.ListenerCodex
				switch {
				case tc.owner:
					wantStarter = controller.ListenerNewSession
				case tc.fresh:
					wantStarter = controller.ListenerRecipe
				case tc.disabled:
					wantStarter = ""
				}
				if wantStarter == controller.ListenerCodex {
					want := wake
					if tc.override != "" {
						want = tc.override
					}
					if got := unit.CodexListener; got == nil || got.Thread != thread || got.Account != account || got.Wake != want || !slices.Contains(unit.Argv, thread) {
						t.Fatalf("holder %d listener %+v, want %s, argv %q", i, got, want, unit.Argv)
					}
				} else if unit.CodexListener != nil {
					t.Fatal("second listener owner")
				}
				if tc.disabled {
					if len(events) != 0 {
						t.Fatalf("manual start armed listener: %+v", events)
					}
					continue
				}
				want := controller.ListenerStart{Starter: wantStarter, Enrollment: controller.ListenerEnrollment{RoomID: room, MemberID: member, Wake: wake}}
				if len(events) != 1 || events[0].Listener == nil || *events[0].Listener != want || events[0].LaunchToken != unit.LaunchToken || events[0].Run != run {
					t.Fatalf("holder %d facts %+v, want %+v", i, events, want)
				}
			}
		})
	}
}

func retryListenerRole(t *testing.T, cfg *agentbox.Config, installed *agentbox.PromptLaunch) {
	t.Helper()
	read, stage, state := readRoleChangeRecord, stageRoleChange, resolveBoxChangeState
	defer func() { readRoleChangeRecord, stageRoleChange, resolveBoxChangeState = read, stage, state }()
	readRoleChangeRecord = func(*agentbox.Config) (agentbox.PromptRecord, error) {
		return agentbox.PromptRecord{Mode: agentbox.Mode(cfg), Version: installed.Version, Role: installed.Role}, nil
	}
	resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
		return boxstate.Box{Runtime: boxstate.RuntimeStopped, DiffPlan: &agentbox.DiffPlan{}}, agentbox.ActualState{Exists: true, Labels: map[string]string{agentbox.LabelPromptText: agentbox.Mode(cfg) + ":" + installed.Version}}, nil
	}
	stageRoleChange = func(c *agentbox.Config) (rolePublication, error) {
		return launchRolePublication(func() { installed.Role = c.Role; installed.PendingRole = false }), nil
	}
	if err := runSet(t.Context(), io.Discard, cfg.Space, cfg.Name, setOptions{Role: &cfg.Role}); err != nil {
		t.Fatal(err)
	}
	if installed.PendingRole || installed.Role != cfg.Role {
		t.Fatalf("retry failed: %+v", installed)
	}
}

func TestCodexManagedLaunchRoutesCarryNotice(t *testing.T) {
	const thread = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	const notice = "yoloctl overwrote the unverified Codex file model-resolution/requirements.toml for box coder.\n"
	for _, tc := range []struct {
		name                         string
		attached, prior, fresh, live bool
	}{
		{name: "detached"},
		{name: "attached", attached: true},
		{name: "resume", prior: true},
		{name: "new conversation", attached: true, prior: true, fresh: true},
		{name: "live reuse", prior: true, live: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := refusalEngine(t, "")
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "codex", Account: "main", Model: "terra", AgentExtraArgs: []string{"--model", "gpt-6.1-sol"}}
			f := sessionImageFixtureFor(t, cfg, "local/recipe:new", nil)
			if tc.prior {
				if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				l := f.begin(cfg)
				l.rec.Assigned = &agentsession.Assigned{ID: thread, At: time.Unix(100, 0), Source: agentsession.AssignedLearned}
				if err := l.save(); err != nil {
					l.Release()
					t.Fatal(err)
				}
				l.Release()
				if !tc.live {
					f.exit(cfg.Name, 0)
					f.noteExit(cfg)
				}
			}
			oldBinary, oldPrompt, oldMode, oldStart := ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn
			t.Cleanup(func() {
				ensureVMBinaryFn, prepareSessionPromptFn, sessionStartModeFn, startHolderUnitFn = oldBinary, oldPrompt, oldMode, oldStart
			})
			ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
			var stderr bytes.Buffer
			refreshes := 0
			prepareSessionPromptFn = func(_ context.Context, _ *container.Client, cfg *agentbox.Config, w io.Writer) (agentbox.PromptLaunch, error) {
				refreshes++
				wantModel := "terra"
				if tc.prior && !tc.fresh {
					wantModel = ""
				}
				if cfg.Agent != "codex" || cfg.Model != wantModel || w != &stderr {
					t.Fatalf("launch projection target %+v", cfg)
				}
				_, _ = io.WriteString(w, notice)
				return agentbox.PromptLaunch{Version: agentbox.PromptTextVersion(agentbox.Mode(cfg)), File: boxskills.PromptFile(cfg.Name)}, nil
			}
			sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
				return sessionLaunchRun{mode: startExec}, nil
			}
			atHolder := errors.New("fixture holder reached")
			startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
				if stderr.String() != notice {
					t.Fatalf("notice before holder: %q", stderr.String())
				}
				resuming := slices.Contains(spec.Argv, "resume") && slices.Contains(spec.Argv, thread)
				if resuming != (tc.prior && !tc.fresh) || !slices.Equal(spec.Argv[len(spec.Argv)-2:], cfg.AgentExtraArgs) {
					t.Fatalf("launch argv %q", spec.Argv)
				}
				return atHolder
			}
			ctx := held(t.Context())
			var err error
			if tc.attached {
				err = ensureAndAttachSession(ctx, c, cfg.Space, cfg.Name, &stderr, true, false, testLaunchOptions(tc.fresh))
			} else {
				err = startSessionWithoutAttach(ctx, c, cfg.Space, cfg.Name, &stderr, true, false, sessionStartOptions{})
			}
			if tc.live {
				if err != nil || refreshes != 0 || stderr.Len() != 0 {
					t.Fatalf("live reuse: %v %d %q", err, refreshes, stderr.String())
				}
			} else if !errors.Is(err, atHolder) || refreshes != 1 || stderr.String() != notice {
				t.Fatalf("launch: %v %d %q", err, refreshes, stderr.String())
			}
		})
	}
}
