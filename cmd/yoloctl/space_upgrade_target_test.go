package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestSpaceUpgradeWorkerRecreateConsent(t *testing.T) {
	// Native execution context is immutable. Configure it only in the
	// subprocess, which uses a disposable declaration and managed room store.
	const child = "YOLOCTL_TEST_UPGRADE_WORKER"
	if os.Getenv(child) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSpaceUpgradeWorkerRecreateConsent$", "-test.v")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native worker fixture: %v\n%s", err, out)
		}
		return
	}
	store, _ := roomRuntimeFixture(t)
	config := filepath.Join(store.Disk, "config")
	workdir := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture",
		Mounts: []spaceenv.Mount{{Source: workdir, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }

	base := agentbox.Config{
		SchemaVersion: agentbox.SchemaVersion, Space: "work", Name: "worker", ID: agentbox.NewIdentity(),
		Agent: "none", Account: "none", Image: defaultAgentboxImage,
		Workdir: agentbox.NewEphemeralWorkdir("worker"), SessionCommand: []string{"true"},
	}
	if err := base.Save(); err != nil {
		t.Fatal(err)
	}
	saved, err := agentbox.Load(base.Space, base.Name)
	if err != nil {
		t.Fatal(err)
	}
	base = *saved
	hash, err := upgradeManifestHash(&base)
	if err != nil {
		t.Fatal(err)
	}
	good := upgradeRecreateBinding{
		Target: upgradeTarget{ManifestHash: hash, Run: container.Run{ID: strings.Repeat("a", 64)}},
	}
	for _, tc := range []struct {
		name, want                string
		operator, noForce, attach bool
		malformed, changed        bool
	}{
		{name: "approved"},
		{name: "operator", want: "invalid host upgrade replacement binding", operator: true},
		{name: "missing-force", want: "invalid host upgrade replacement binding", noForce: true},
		{name: "missing-no-attach", want: "invalid host upgrade replacement binding", attach: true},
		{name: "malformed", want: "invalid host upgrade replacement binding", malformed: true},
		{name: "edited", want: "box declaration changed", changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding, cfg := good, base
			if tc.changed {
				cfg.Image = "other:1"
			}
			raw, err := json.Marshal(binding)
			if err != nil {
				t.Fatal(err)
			}
			if tc.malformed {
				raw = append(raw, '{', '}')
			}
			ctx := t.Context()
			if tc.operator {
				ctx = withControllerPrincipal(ctx, controller.Principal{Box: "operator", Incarnation: "fixture"})
			}
			cmd := newAgentboxRecreateCmd()
			cmd.SetContext(ctx)
			if err := cmd.Flags().Set(upgradeRecreateFlag, string(raw)); err != nil {
				t.Fatal(err)
			}
			got, guarded, err := readUpgradeRecreateBinding(cmd, &cfg, !tc.noForce, !tc.attach)
			if tc.want == "" {
				if err != nil || !guarded || got != good {
					t.Fatalf("approved target refused: guarded %v, %v", guarded, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || guarded {
				t.Fatalf("binding guard = %v, %v, want refusal %q", guarded, err, tc.want)
			}
		})
	}
	t.Run("helper selector bound to consent", func(t *testing.T) {
		cfg := agentbox.Config{
			SchemaVersion: agentbox.SchemaVersion, Space: base.Space, Name: "ordinary", Agent: "none", Account: "none",
			Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("ordinary"),
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		choices := []*agentbox.HelperFamily{nil, new(agentbox.HelperFamily("go")), new(agentbox.HelperFamily("rust"))}
		for i, approved := range choices {
			cfg.OpenShellHelper = approved
			hash, err := upgradeManifestHash(&cfg)
			if err != nil {
				t.Fatal(err)
			}
			target := good.Target
			target.ManifestHash = hash
			raw, err := json.Marshal(upgradeRecreateBinding{Target: target})
			if err != nil {
				t.Fatal(err)
			}
			cmd := newAgentboxRecreateCmd()
			cmd.SetContext(t.Context())
			if err := cmd.Flags().Set(upgradeRecreateFlag, string(raw)); err != nil {
				t.Fatal(err)
			}
			for j, saved := range choices {
				cfg.OpenShellHelper = saved
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				current, err := agentbox.Load(cfg.Space, cfg.Name)
				if err != nil {
					t.Fatal(err)
				}
				_, guarded, err := readUpgradeRecreateBinding(cmd, current, true, true)
				same := i == j
				if guarded != same || (err == nil) != same {
					t.Fatalf("approved %v, saved %v: guarded %v, error %v", approved, saved, guarded, err)
				}
			}
		}
	})
	t.Run("stopped recreate skips detached startup", func(t *testing.T) {
		space := spaceconfig.Config{
			Name: base.Space, DefaultAccount: "work", AccountDiskID: store.DiskID, AccountDiskUUID: "fixture",
			DefaultWorkdir: workdir, Mounts: []spaceconfig.Mount{{Source: workdir, Writable: true}},
		}
		if err := space.Save(); err != nil {
			t.Fatal(err)
		}
		if err := account.New(base.Space, "work").Save(); err != nil {
			t.Fatal(err)
		}
		fakeNativeAccounts(t)
		cfg := agentbox.Config{
			Space: base.Space, Name: "coder", Agent: "codex", Account: "work", Image: defaultAgentboxImage,
			Privileged: true, Workdir: agentbox.NewEphemeralWorkdir("coder"),
			AgentSession: &agentbox.AgentSession{Resume: agentbox.AgentSessionResumeManual},
		}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		saved, err := agentbox.Load(cfg.Space, cfg.Name)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := upgradeManifestHash(saved)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(upgradeRecreateBinding{Target: upgradeTarget{
			ManifestHash: hash, Run: good.Target.Run, Mode: agentbox.RuntimeModePrivileged,
		}})
		if err != nil {
			t.Fatal(err)
		}

		bin := t.TempDir()
		for _, name := range []string{"mkdir", "chown"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		oldEndpoint, oldApplier, oldStart := agentbox.InspectEndpointBinaryFn, directRecreateApplier, startSessionWithoutAttachFn
		t.Cleanup(func() {
			agentbox.InspectEndpointBinaryFn, directRecreateApplier, startSessionWithoutAttachFn = oldEndpoint, oldApplier, oldStart
		})
		agentbox.InspectEndpointBinaryFn = func(context.Context, *container.Client) (agentbox.EndpointBinary, error) {
			return agentbox.EndpointBinary{}, nil
		}
		allocate := personalCodexAllocation(t, saved)
		var creates, preparations, starts int
		directRecreateApplier = func(client *container.Client, notice io.Writer) agentbox.Applier {
			return &chatMemberEventApplier{start: func(ctx context.Context) error {
				creates++
				if !agentbox.StoppedCreation(ctx) {
					t.Fatal("stopped upgrade target reached the applier without create-only intent")
				}
				return allocate(client, notice)
			}}
		}
		swapBinarySeams(t, false, false, func(context.Context, *container.Client) error {
			preparations++
			return nil
		})
		const startupReport = "fixture agent startup report"
		startSessionWithoutAttachFn = func(ctx context.Context, _ *container.Client, _, _ string, _ io.Writer, _, _ bool) error {
			starts++
			if report := reportDetachedStartup(ctx); report != nil {
				report.message = startupReport
			}
			return nil
		}
		cmd := newAgentboxRecreateCmd()
		cmd.SetContext(t.Context())
		var stdout, notice bytes.Buffer
		t.Cleanup(bindCLITestLogger(t, &notice))
		cmd.SetOut(&stdout)
		cmd.SetErr(&notice)
		cmd.SetIn(strings.NewReader(""))
		cmd.SetArgs([]string{
			cfg.Name, "--force", "--no-attach", "--no-autoupdate", "--" + upgradeRecreateFlag + "=" + string(raw),
			"--" + reportAgentStartupFlag,
		})
		err = cmd.Execute()
		if bytes.Contains(notice.Bytes(), bytes.TrimSpace(upgradeFixtureBytes(t, "codex/personal/requirements.toml"))) {
			t.Fatal("recreation printed personal file contents")
		}
		if err != nil || creates != 1 || preparations != 0 || starts != 0 || stdout.Len() != 0 || strings.Contains(notice.String(), startupReport) || strings.Count(notice.String(), overwriteLine(cfg.Name)) != 1 {
			t.Fatalf("creates=%d, session preparations=%d, starts=%d: %v\nout=%q err=%q", creates, preparations, starts, err, &stdout, &notice)
		}
		// Recreate has no JSON flag. Read the resulting declaration on
		// the same output stream and require one clean JSON document.
		withCompletionResolver(t, nil)
		show := newAgentboxShowCmd()
		show.SetArgs([]string{cfg.Name, "--json", "--space", cfg.Space})
		show.SetOut(&stdout)
		show.SetErr(&notice)
		var state struct{ Name string }
		if err := show.ExecuteContext(t.Context()); err != nil || json.Unmarshal(stdout.Bytes(), &state) != nil || state.Name != cfg.Name || strings.Count(notice.String(), overwriteLine(cfg.Name)) != 1 {
			t.Fatalf("box show: %v out=%q err=%q", err, &stdout, &notice)
		}
	})
	t.Run("workload-flag-needs-non-room-binding", func(t *testing.T) {
		for _, bind := range []bool{false, true} {
			cmd := newAgentboxRecreateCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			args := []string{base.Name, "--force", "--no-attach", "--" + startWorkloadFlag}
			if bind {
				raw, err := json.Marshal(good)
				if err != nil {
					t.Fatal(err)
				}
				args = append(args, "--"+upgradeRecreateFlag+"="+string(raw))
			}
			cmd.SetArgs(args)
			err := cmd.ExecuteContext(t.Context())
			if err == nil || !strings.Contains(err.Error(), "restoring a recreated workload requires a host upgrade target") {
				t.Fatalf("workload guard with binding %v: %v", bind, err)
			}
		}
	})
}

func TestSpaceUpgradeChatEnsureRoomBinding(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	oldStore := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = oldStore })
	reads := 0
	nativeChatStoreFn = func() (managedchat.Store, error) {
		reads++
		return store, nil
	}
	for _, tc := range []struct {
		name, method, want string
		payload            chatRuntimeRequest
		operator, loadRoom bool
	}{
		{"another-method", "chat.status", "invalid host chat restore binding", chatRuntimeRequest{ExpectedRoom: room.ID}, false, false},
		{"extra-field", "chat.ensure", "invalid host chat restore binding", chatRuntimeRequest{ExpectedRoom: room.ID, Human: "other"}, false, false},
		{"operator", "chat.ensure", "invalid host chat restore binding", chatRuntimeRequest{ExpectedRoom: room.ID}, true, false},
		{"malformed", "chat.ensure", "invalid host chat restore binding", chatRuntimeRequest{ExpectedRoom: "not-a-room-id"}, false, false},
		{"changed", "chat.ensure", "managed chat room changed", chatRuntimeRequest{ExpectedRoom: managedchat.NewID()}, false, true},
		{"unprepared", "chat.ensure", "managed chat room changed", chatRuntimeRequest{ExpectedRoom: room.ID}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "unprepared" {
				room.Prepared, room.RuntimeEnabled = false, false
				raw, err := room.Marshal()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(store.Disk, layout.ChatManifest), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx := t.Context()
			if tc.operator {
				ctx = withControllerPrincipal(ctx, controller.Principal{Box: "operator", Incarnation: "fixture"})
			}
			payload, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			before := reads
			req := controller.Request{Method: tc.method, Space: "work", Payload: payload}
			handled, err := runControllerChatRuntime(ctx, req, io.Discard, io.Discard)
			if !handled || err == nil || !strings.Contains(err.Error(), tc.want) || (reads != before) != tc.loadRoom {
				t.Fatalf("chat ensure guard: handled %v, read room %v, %v", handled, reads != before, err)
			}
		})
	}
}
