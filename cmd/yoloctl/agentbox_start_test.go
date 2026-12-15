package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/resources"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/session"
)

// Drive both Cobra commands through their real preflight, inspector and
// reconciliation paths. Only the VM transport and shared stop operations are
// substituted; forbidden container replacement fails the test even after start.
func TestBoxStartAndRestartPreserveExistingContainer(t *testing.T) {
	for _, operation := range []string{"start", "restart"} {
		for _, drift := range []string{"before start", "after start", "none"} {
			t.Run(operation+"/"+drift, func(t *testing.T) {
				callsPath := setupExistingStartFixture(t, drift)
				stops := recordStartFixtureStops(t)
				cmd := newAgentboxStartCmd()
				if operation == "restart" {
					cmd = newAgentboxRestartCmd()
				}
				var output bytes.Buffer
				cmd.SetOut(&output)
				cmd.SetErr(&output)
				cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach", "--no-autoupdate"})
				err := cmd.Execute()
				if drift == "none" {
					if err != nil {
						t.Fatal(err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "requires recreation (image:") || !strings.Contains(err.Error(), "box recreate coder --space default") {
					t.Fatalf("did not return actionable replacement refusal: %v; output=%s", err, &output)
				}
				if drift == "after start" && !strings.Contains(err.Error(), "post-start reconcile") {
					t.Fatalf("late refusal was not propagated: %v", err)
				}
				raw, readErr := os.ReadFile(callsPath)
				if readErr != nil {
					t.Fatal(readErr)
				}
				calls := string(raw)
				// box start rolls a late refusal back with box stop's
				// policy (stop-box slice 2): one engine stop is expected.
				rollback := operation == "start" && drift == "after start"
				if rollback && !strings.HasPrefix(err.Error(), "start failed: ") {
					t.Fatalf("late refusal was not decided by a read: %v", err)
				}
				if operation == "restart" && err != nil && strings.HasPrefix(err.Error(), "start failed: ") {
					t.Fatalf("restart acquired box start's result policy: %v", err)
				}
				for _, forbidden := range []string{"nerdctl rm", "nerdctl run", "nerdctl build", "nerdctl stop", "npm install"} {
					if strings.Contains(calls, forbidden) && (!rollback || forbidden != "nerdctl stop") {
						t.Fatalf("start replaced or updated container: %s", calls)
					}
				}
				if rollback && strings.Count(calls, "nerdctl stop") != 1 {
					t.Fatalf("rollback did not stop exactly once: %s", calls)
				}
				_, statErr := os.Stat(filepath.Join(filepath.Dir(callsPath), "started"))
				if got, want := statErr == nil, drift != "before start"; got != want {
					t.Fatalf("started=%v want=%v; calls=%s", got, want, calls)
				}
				if strings.Contains(calls, "nerdctl start") || strings.Contains(calls, "binary=/opt/openshell/bin/openshell-sandbox") {
					t.Fatalf("a legacy start path ran: %s", calls)
				}
				if operation == "restart" && drift != "before start" {
					if !slices.Equal(*stops, []string{"holder", "ports", "container", "session", "netns"}) {
						t.Fatalf("lost session-aware stop ordering: %v", *stops)
					}
				} else if rollback {
					if !slices.Equal(*stops, []string{"session", "netns"}) {
						t.Fatalf("rollback cleanup: %v", *stops)
					}
				} else if len(*stops) != 0 {
					t.Fatalf("refusal/start tore down live session: %v", *stops)
				}
			})
		}
	}
}

func setupExistingStartFixture(t *testing.T, drift string) string {
	t.Helper()
	return setupExistingStartFixtureFor(t, drift, "none", "none")
}

// setupExistingStartFixtureFor is setupExistingStartFixture for a box of the
// given agent and account.
func setupExistingStartFixtureFor(t *testing.T, drift, agent, accountName string) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	workdir := t.TempDir()
	saveSpaceForTest(t, "default", workdir)
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: agent, Account: accountName, Image: "img:desired",
		Workdir:      agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: workdir, Canonical: workdir},
		Capabilities: []string{capabilities.WorkdirWriteCapability},
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Exited (0)"}})
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("START_TEST_FIXTURE", bin)
	t.Setenv("START_TEST_DRIFT", drift)
	command := sandbox.EntrypointArgs(cfg.Workdir.ContainerPath(), false, "sleep", "infinity")
	// Each container reads as stopped before the fixture's start and as
	// running after it (box start decides from that final read).
	// The container runs the image the declaration resolves to: the base
	// image, or the feature-composed one of an agent box.
	desired, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// An agent box's container also binds its account's native agent leaf.
	mounts := []any{map[string]any{"Source": workdir, "Destination": cfg.Workdir.ContainerPath(), "RW": true}}
	probe := *cfg
	state, _, err := applyAgentStateMount(&probe)
	if err != nil {
		t.Fatal(err)
	}
	if state.Enabled {
		mounts = append(mounts, map[string]any{"Source": state.Source, "Destination": state.Destination, "RW": true})
	}
	labels := map[string]string{agentbox.LabelAgent: agent, agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: "default", resources.WorkloadLabel: resources.WorkloadVersion}
	if cfg.HasAgent() {
		// and the controller-owned team skills and prompt, read-only. Creation
		// gives a box with team text its own prompt and records its version;
		// the shared prompt bind belongs to containers that need recreation.
		prompt := filepath.Join(boxskills.Root, boxskills.PromptSet)
		if !cfg.NoTeamSkill && agentprofile.BuiltinTeamAdapter(cfg.Agent) != agentprofile.TeamNone {
			prompt = boxskills.TeamPromptSource(boxskills.Root, cfg.Name)
			labels[agentbox.LabelTeamText] = agentbox.TeamTextVersion()
		}
		mounts = append(mounts,
			map[string]any{"Source": filepath.Join(boxskills.Root, boxskills.Set(true, false)), "Destination": boxskills.Skills, "RW": false},
			map[string]any{"Source": prompt, "Destination": boxskills.Prompt, "RW": false})
	}
	for name, image := range map[string]string{"same": desired, "drift": "img:old"} {
		for suffix, running := range map[string]bool{".json": false, "-running.json": true} {
			state := map[string]any{"Status": "exited", "Running": false}
			if running {
				state = map[string]any{"Status": "running", "Running": true, "Pid": 4242, "StartedAt": "2026-12-10T00:00:00Z"}
			}
			inspect := map[string]any{
				"Id": strings.Repeat("f", 64), "Name": cfg.Name, "Path": command[0], "Args": command[1:], "State": state,
				"Config": map[string]any{"Image": image, "Labels": labels},
				"Mounts": mounts,
			}
			if cfg.HasAgent() {
				inspect["HostConfig"] = map[string]any{"Privileged": false}
			}
			raw, err := json.Marshal([]any{inspect})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, name+suffix), raw, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	policy := preMountFixturePolicy(t, cfg)
	if err := os.WriteFile(filepath.Join(bin, "policy.yaml"), policy, 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$START_TEST_FIXTURE/calls"
case "$*" in
  *'nerdctl ps'*) printf '{"Names":"coder","Status":"Exited (0)"}\n' ;;
  *'nerdctl inspect'*)
    state=''
    if [ -f "$START_TEST_FIXTURE/started" ]; then state='-running'; fi
    if [ "$START_TEST_DRIFT" = 'before start' ] || { [ "$START_TEST_DRIFT" = 'after start' ] && [ -f "$START_TEST_FIXTURE/started" ]; }; then
      cat "$START_TEST_FIXTURE/drift$state.json"
    else
      cat "$START_TEST_FIXTURE/same$state.json"
    fi ;;
  *'sudo test -S '*) test -f "$START_TEST_FIXTURE/holder" ;;
  *'sudo cat '*/active) cat "$START_TEST_FIXTURE/active" ;;
  *'sudo cat '*/last-exit) cat "$START_TEST_FIXTURE/last-exit" ;;
  *'sudo cat '*/refused) cat "$START_TEST_FIXTURE/refused" ;;
  *'sudo cat'*) cat "$START_TEST_FIXTURE/policy.yaml" ;;
  *'binary=/opt/openshell/bin/openshell-sandbox'*'sha256sum --check --status'*) exit 0 ;;
  *'nerdctl start ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'*) touch "$START_TEST_FIXTURE/started" ;;
  *' test -w '*|*'sudo mkdir -p '*|*'sudo rm -rf '*|*'sudo rm -f '*|*'systemctl list-units'*) exit 0 ;;
  *) exit 42 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// A new run of an existing box is a native start (a pre-native box is never
	// started). Only the native prepared start is substituted: it marks the
	// container started as the engine start would, and records the launch.
	restore := prepareNativeExistingStart
	prepareNativeExistingStart = func(context.Context, *container.Client, *agentbox.Config, bool) (nativePreparedStart, bool, error) {
		return &preparedStartFixture{startCtx: func(ctx context.Context) error {
			if record := container.EngineCallsFrom(ctx); record != nil {
				record.MarkStart() // as the native launch's engine start marks it
			}
			return os.WriteFile(filepath.Join(bin, "started"), nil, 0o600)
		}}, true, nil
	}
	restoreFirst := legacyRuntimeFirst
	legacyRuntimeFirst = func(context.Context, *container.Client, string, string) error { return nil }
	// The readiness wait runs only in the space controller; it reports ready
	// and records the wait.
	restoreReady := agentbox.WaitForSandboxSocketFn
	agentbox.WaitForSandboxSocketFn = func(ctx context.Context, _, name string, _ time.Duration) error {
		calls, err := os.OpenFile(filepath.Join(bin, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(calls, "sandbox readiness %s\n", name)
		return errors.Join(err, calls.Close(), ctx.Err())
	}
	t.Cleanup(func() {
		prepareNativeExistingStart, legacyRuntimeFirst, agentbox.WaitForSandboxSocketFn = restore, restoreFirst, restoreReady
	})
	return filepath.Join(bin, "calls")
}

func TestAttachConnectsChatBeforeFreshHolder(t *testing.T) {
	for _, step := range []struct {
		name   string
		status string
		active bool
		want   []string
	}{
		{"stopped container", "Exited (0)", false, []string{"connect", "holder"}},
		{"holder only", "Up", false, []string{"holder"}},
		{"second attachment", "Up", true, nil},
	} {
		t.Run(step.name, func(t *testing.T) {
			commands := setupExistingStartFixture(t, "none")
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			if step.status == "Up" {
				withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: step.status}})
				if err := os.WriteFile(filepath.Join(filepath.Dir(commands), "started"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			swapBinarySeams(t, true, step.active, func(context.Context, *container.Client) error { return nil })
			oldConnect, oldHolder := connectStartedChatParticipantFn, startHolderUnitFn
			t.Cleanup(func() {
				connectStartedChatParticipantFn, startHolderUnitFn = oldConnect, oldHolder
			})
			var events []string
			connectStartedChatParticipantFn = func(_ context.Context, box *agentbox.Config, _ io.Writer) {
				if box.Name != cfg.Name || box.Space != cfg.Space {
					t.Fatalf("connect addressed %s/%s, want %s/%s", box.Space, box.Name, cfg.Space, cfg.Name)
				}
				if _, err := os.Stat(filepath.Join(filepath.Dir(commands), "started")); err != nil {
					t.Fatalf("chat connected before container start: %v", err)
				}
				events = append(events, "connect")
			}
			reachedHolder := errors.New("holder reached")
			startHolderUnitFn = func(context.Context, *container.Client, session.UnitSpec) error {
				events = append(events, "holder")
				return reachedHolder
			}
			_, err = ensureAgentSession(held(t.Context()), container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{})
			if step.active && err != nil || !step.active && !errors.Is(err, reachedHolder) {
				t.Fatalf("unexpected attach result: %v", err)
			}
			if !slices.Equal(events, step.want) {
				t.Fatalf("attach order %v, want %v", events, step.want)
			}
		})
	}
}

func recordStartFixtureStops(t *testing.T) *[]string {
	t.Helper()
	var calls []string
	oldHolder, oldPorts, oldContainer := lifecycleStopHolderUnit, lifecycleUnforwardAgentbox, lifecycleStopAgentboxContainer
	oldSession, oldNetns := lifecycleCleanupStoppedSessionState, lifecycleReapOrphanedNetns
	record := func(name string) func(context.Context, *container.Client, string) error {
		return func(context.Context, *container.Client, string) error {
			calls = append(calls, name)
			return nil
		}
	}
	lifecycleStopHolderUnit = record("holder")
	lifecycleUnforwardAgentbox = record("ports")
	lifecycleStopAgentboxContainer = record("container")
	lifecycleCleanupStoppedSessionState = record("session")
	lifecycleReapOrphanedNetns = func(context.Context, string, io.Writer) error {
		calls = append(calls, "netns")
		return nil
	}
	t.Cleanup(func() {
		lifecycleStopHolderUnit, lifecycleUnforwardAgentbox, lifecycleStopAgentboxContainer = oldHolder, oldPorts, oldContainer
		lifecycleCleanupStoppedSessionState, lifecycleReapOrphanedNetns = oldSession, oldNetns
	})
	return &calls
}

func preMountFixturePolicy(t *testing.T, cfg *agentbox.Config) []byte {
	t.Helper()
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	programGrant := []byte("        - " + browserbridge.Mount + "\n")
	if bytes.Count(policy, programGrant) != 1 {
		t.Fatal("expected one managed program grant in the creation policy")
	}
	return bytes.Replace(policy, programGrant, nil, 1)
}

func TestBoxDryRunRetainsPreMountPolicy(t *testing.T) {
	cfg := &agentbox.Config{
		Name: "coder", Space: "default", Agent: "none", Account: "none", Image: "img:desired",
		Workdir: agentbox.NewEphemeralWorkdir("coder"),
	}
	image, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	actual := agentbox.ActualState{
		Exists: true, Image: image, ReadOnlyWD: !cfg.WorkdirWritable(),
		PolicyContent: preMountFixturePolicy(t, cfg),
	}
	var out bytes.Buffer
	if err := printDryRun(&out, cfg, actual); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "PLAN: no changes\n" {
		t.Fatalf("unchanged pre-mount box: %s", got)
	}
}
