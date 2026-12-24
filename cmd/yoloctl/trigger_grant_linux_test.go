package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func TestTriggerGrantRechecksDeclarationEntryRunAndHolder(t *testing.T) {
	const env = "YOLOCTL_TEST_TRIGGER_GRANT_NATIVE"
	if os.Getenv(env) != "1" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTriggerGrantRechecksDeclarationEntryRunAndHolder$")
		child.Env = append(os.Environ(), env+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("native grant fixture: %v\n%s", err, out)
		}
		return
	}

	dir := t.TempDir()
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	native := spaceenv.Context{Schema: 1, Space: "work", DiskID: agentbox.NewIdentity(), DiskUUID: "fixture",
		DiskMount: dir, ConfigDir: filepath.Join(dir, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(dir, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "source", ID: agentbox.NewIdentity(), Space: native.Space, Agent: "none", Account: "none",
		Triggers: trigger.List{{Name: "action", On: trigger.SessionStarted, Run: trigger.Action{Command: []string{"box", "stop", "source"}}}}}
	path, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func() {
		t.Helper()
		raw, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()

	nerdctl := filepath.Join(dir, "nerdctl")
	if err := os.WriteFile(nerdctl, []byte("#!/bin/sh\n[ \"$*\" = 'inspect --type container source' ] || exit 29\nif [ -n \"$TRIGGER_INSPECT_ERROR\" ]; then printf '%s\\n' \"$TRIGGER_INSPECT_ERROR\" >&2; exit 1; fi\nprintf '%s' \"$TRIGGER_INSPECT_FIXTURE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := container.Run{ID: strings.Repeat("a", 64), StartedAt: "2026-01-02T03:04:05Z", PID: 50}
	setRun := func(started string) {
		t.Helper()
		t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source","State":{"Status":"running","Running":true,"Pid":%d,"StartedAt":%q}}]`, run.ID, run.PID, started))
	}
	setRun(run.StartedAt)
	active := true
	var probeErr error
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return active, probeErr }
	marker := session.Marker{StartedAt: time.Unix(1, 0), HolderPID: 20, LaunchToken: agentbox.NewIdentity()}
	readVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool) { return marker, true }
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return marker, true, nil
	}
	digest, err := triggerDigest(cfg.Triggers[0])
	if err != nil {
		t.Fatal(err)
	}
	proof := controller.TriggerProof{Invocation: agentbox.NewIdentity(), DiskID: native.DiskID, Space: native.Space,
		Generation: native.Generation, Source: cfg.Name, Declaration: cfg.ID, Entry: "action", Event: trigger.SessionStarted,
		Digest: digest, Run: run, Holder: marker.Identity(), LaunchToken: marker.LaunchToken, State: "running"}
	ctx := controller.WithTriggerProof(container.WithExpectedRuns(t.Context()), &proof)
	principal := proof.Principal()
	source := controller.Request{Method: "box.stop", Args: []string{cfg.Name}}
	peer := controller.Request{Method: "box.stop", Args: []string{"peer"}}
	if err := checkOperatorPrincipal(ctx, principal); err != nil {
		t.Fatal(err)
	}
	if err := checkTriggerEffect(ctx, principal, source); err != nil {
		t.Fatalf("unchanged source was refused: %v", err)
	}
	if err := checkOperatorPrincipal(t.Context(), principal); err == nil {
		t.Fatal("principal without the private proof was accepted")
	}
	t.Run("default listener binds the launch and enrollment", func(t *testing.T) {
		fixtureDefaultListenerGrant(t, native, cfg, proof, write)
	})

	active = false
	if err := checkTriggerEffect(ctx, principal, source); err == nil {
		t.Error("inactive holder with the original marker received source authority")
	}
	if err := checkTriggerEffect(ctx, principal, peer); err != nil {
		t.Errorf("inactive source holder blocked a peer effect: %v", err)
	}
	active = true
	probeErr = fmt.Errorf("holder state unavailable")
	if err := checkTriggerEffect(ctx, principal, source); err == nil {
		t.Error("unknown holder state received source authority")
	}
	probeErr = nil

	t.Run("ambiguous running state", func(t *testing.T) {
		t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source","state":{},"State":{"Status":"running","Running":true,"Pid":%d,"StartedAt":%q}}]`, run.ID, run.PID, run.StartedAt))
		if err := checkTriggerEffect(ctx, principal, source); err == nil {
			t.Error("ambiguous running source received authority")
		}
	})

	replacement := run
	replacement.StartedAt = "2026-01-02T03:05:06Z"
	for _, target := range []string{cfg.Name, "peer"} {
		var reads, stops int
		steps := besideSteps{
			read: func(context.Context) (boxTarget, error) {
				reads++
				if reads == 1 {
					return boxTarget{ID: replacement.ID, Present: true, Running: true, Run: replacement}, nil
				}
				return boxTarget{Absent: true}, nil
			},
			stop: func(_ context.Context, id string) error {
				stops++
				if id != replacement.ID {
					t.Errorf("busy stop targeted %q", id)
				}
				return nil
			},
		}
		gateAccepted := false
		busy := context.WithValue(withControllerPrincipal(ctx, principal), controllerRequestKey{}, "runtime-effect")
		busy = controller.WithEffectGate(busy, func(ctx context.Context, _ controller.EffectIntent) error {
			err := checkTriggerEffect(ctx, principal, controller.Request{Method: "box.stop", Args: []string{target}})
			gateAccepted = err == nil
			return err
		})
		cmd := &cobra.Command{}
		cmd.SetContext(busy)
		_, err := stopBoxBeside(cmd, target, steps)
		if !gateAccepted {
			t.Fatalf("the gate did not see the original run: %v", err)
		}
		if target == cfg.Name && (err == nil || stops != 0) {
			t.Errorf("busy source stop acted on a replacement selected after the gate: stops=%d err=%v", stops, err)
		}
		if target == "peer" && (err != nil || stops != 1) {
			t.Errorf("busy peer stop lost ordinary operator behavior: stops=%d err=%v", stops, err)
		}
	}

	marker.HolderPID++
	if err := checkTriggerEffect(ctx, principal, source); err == nil || !strings.Contains(err.Error(), "source session has changed") {
		t.Fatalf("replacement holder result: %v", err)
	}
	marker.HolderPID--
	setRun("2026-01-02T03:05:06Z")
	if err := checkTriggerEffect(ctx, principal, source); err == nil || !strings.Contains(err.Error(), "source run has changed") {
		t.Fatalf("replacement run result: %v", err)
	}
	if err := checkTriggerEffect(ctx, principal, peer); err != nil {
		t.Fatalf("a peer effect should not depend on the source run still being current: %v", err)
	}

	cfg.Triggers[0].On, proof.Event, proof.State = trigger.BoxStopped, trigger.BoxStopped, "stopped"
	proof.Holder, proof.LaunchToken = "", ""
	proof.Digest, err = triggerDigest(cfg.Triggers[0])
	if err != nil {
		t.Fatal(err)
	}
	write()
	for _, tc := range []struct {
		name, state, inspectError string
		want                      bool
	}{
		{name: "verified absent", inspectError: "1 errors: [no such object source]", want: true},
		{name: "unverified absent", inspectError: "container not found"},
		{name: "inactive task", state: fmt.Sprintf(`"State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":%q}`, run.StartedAt), want: true},
		{name: "paused", state: fmt.Sprintf(`"State":{"Status":"paused","Running":false,"Paused":true,"Pid":0,"StartedAt":%q}`, run.StartedAt)},
		{name: "ambiguous", state: fmt.Sprintf(`"state":{},"State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":%q}`, run.StartedAt)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRIGGER_INSPECT_ERROR", tc.inspectError)
			t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source",%s}]`, run.ID, tc.state))
			if err := checkTriggerEffect(ctx, principal, source); (err == nil) != tc.want {
				t.Errorf("stopped source authorization: got %v, want allowed=%t", err, tc.want)
			}
		})
	}

	savedEntry := cfg.Triggers[0]
	cfg.Triggers[0].Run.Command = []string{"box", "show", cfg.Name}
	write()
	if err := checkTriggerEffect(ctx, principal, peer); err == nil || !strings.Contains(err.Error(), "entry was changed") {
		t.Fatalf("changed entry result: %v", err)
	}
	server := &controller.Server{
		Hello: controller.Hello{Space: native.Space, Generation: native.Generation}, DiskID: native.DiskID,
		Receipts: controller.Receipts{Dir: t.TempDir()},
	}
	dispatchTriggerObservation(t.Context(), server, triggerObservation{
		proof:   proof,
		entries: trigger.List{savedEntry},
	})
	receipts, err := server.Receipts.List()
	if err != nil || len(receipts) != 1 {
		t.Fatalf("prelaunch refusal receipts: %+v, %v", receipts, err)
	}
	details := receipts[0].Trigger
	if details == nil || len(details.ChildIDs) != 0 ||
		details.Outcome.Refusal != controller.TriggerEntryChanged {
		t.Fatalf("prelaunch grant refusal = %+v", details)
	}
	cfg.Triggers[0] = savedEntry
	cfg.ID = agentbox.NewIdentity()
	write()
	if err := checkOperatorPrincipal(ctx, principal); err == nil || !strings.Contains(err.Error(), "source declaration has changed") {
		t.Fatalf("replacement declaration result: %v", err)
	}
}

func fixtureDefaultListenerGrant(t *testing.T, native spaceenv.Context, cfg *agentbox.Config, recorded controller.TriggerProof, write func()) {
	t.Helper()
	for _, rel := range []string{"config/accounts", ".controller"} {
		if err := os.Mkdir(filepath.Join(native.DiskMount, rel), 0700); err != nil {
			t.Fatal(err)
		}
	}
	store := managedchat.Store{Space: native.Space, Disk: native.DiskMount, DiskID: native.DiskID, UID: native.UID, GID: native.GID}
	box := managedchat.Box{Name: cfg.Name, ID: cfg.ID}
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{box.Name: box.ID}, Runtime: map[string]bool{}}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room, err = store.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	enrollment := controller.ListenerEnrollment{RoomID: room.ID, MemberID: room.Members[0].ID, Wake: "messages"}
	saved := cfg.Triggers
	t.Cleanup(func() { cfg.Triggers = saved; write() })
	manifestPath, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range []struct {
		agent, triggerYAML, mode string
		generation               uint64
	}{
		{agent: "agy", mode: "new", generation: 9},
		{agent: "claude", triggerYAML: "triggers: null\n", mode: "resume", generation: 9},
		{agent: "codex", triggerYAML: "triggers: []\n", mode: "new", generation: 9},
		{agent: "opencode", mode: "resume", generation: 9},
		{agent: "pi", triggerYAML: "triggers: []\n", mode: "manual"},
		{agent: "none", mode: "shell"},
	} {
		t.Run(spec.agent, func(t *testing.T) {
			base := *cfg
			base.Agent, base.Account, base.Role = spec.agent, "test-account", "coordinator"
			base.Features, base.Triggers = []string{"yolo.chat.skill"}, nil
			raw, err := yaml.Marshal(&base)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(manifestPath, append(raw, spec.triggerYAML...), 0600); err != nil {
				t.Fatal(err)
			}
			bound, err := agentbox.Load(base.Space, base.Name)
			if err != nil {
				t.Fatal(err)
			}
			if err := agentbox.ValidateChatDeclaration(bound); err != nil {
				t.Fatal(err)
			}
			launch := sessionListenerStart(t.Context(), bound, nil, spec.mode == "new", "")
			if spec.agent == "none" {
				if launch != nil {
					t.Fatalf("agentless launch armed chat: %+v", launch)
				}
				return
			}
			if launch == nil || launch.Starter != controller.ListenerRecipe || launch.Enrollment != enrollment {
				t.Fatalf("listener launch = %+v", launch)
			}
			var facts []controller.LifecycleFact
			ctx := container.WithExpectedRuns(captureLifecycleForTest(t, &facts))
			container.ExpectedRunsFrom(ctx).Expect(bound.Name, recorded.Run)
			reportSessionStarted(ctx, container.New(bound.Space), bound, recorded.LaunchToken, recorded.Holder, spec.generation, spec.mode, "", launch)
			if len(facts) != 1 || facts[0].Listener != launch || len(facts[0].Entries) != 0 || facts[0].Run != recorded.Run {
				t.Fatalf("session fact = %+v", facts)
			}
			fixtureReleaseDefaultListener(t, native, facts[0], enrollment)
		})
	}
	bound := *cfg
	bound.Role, bound.Features = "coordinator", []string{"yolo.chat.skill"}
	bound.Account = "test-account"
	bound.Agent = "codex"
	if err := agentbox.ValidateChatDeclaration(&bound); err != nil {
		t.Fatal(err)
	}
	confined := &container.Details{Privileged: new(bool), Command: []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"}}
	const thread = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	if got := sessionListenerStart(t.Context(), &bound, confined, false, thread); got == nil || got.Starter != controller.ListenerCodex {
		t.Fatalf("native resume needs an exclusive starter before subscription: %+v", got)
	}
	if got := sessionListenerStart(t.Context(), &bound, nil, false, thread); got == nil || got.Starter != controller.ListenerRecipe {
		t.Fatalf("resume outside the native route: %+v", got)
	}
	bound.Env = map[string]agentbox.EnvVar{"YOLOCTL_CODEX_AIRC_AUTOSTART": {Literal: "0"}}
	if got := sessionListenerStart(t.Context(), &bound, confined, false, thread); got != nil {
		t.Fatalf("manual opt-out scheduled listener arming: %+v", got)
	}
	bound.Name, bound.ID = "unenrolled", managedchat.NewID()
	if err := agentbox.ValidateChatDeclaration(&bound); err != nil {
		t.Fatal(err)
	}
	if got := sessionListenerStart(t.Context(), &bound, confined, true, ""); got != nil {
		t.Fatalf("unenrolled box scheduled listener arming: %+v", got)
	}

	collision := saved[0]
	collision.Name = armListenerRecipe
	cfg.Triggers = trigger.List{collision}
	write()
	defaultProof := recorded
	defaultProof.Entry = armListenerRecipe
	defaultProof.Listener = &controller.TriggerListenerProof{ListenerEnrollment: enrollment, Generation: 9, Default: true}
	defaultProof.Digest, err = triggerDigest(defaultListenerEntry(enrollment.Wake))
	if err != nil {
		t.Fatal(err)
	}
	grant := func(p *controller.TriggerProof) error {
		_, err := checkTriggerGrant(controller.WithTriggerProof(t.Context(), p), p.Principal())
		return err
	}
	if err := grant(&defaultProof); err != nil {
		t.Fatalf("colliding saved name disabled the fixed action: %v", err)
	}
	savedProof := defaultProof
	savedProof.Listener = &controller.TriggerListenerProof{ListenerEnrollment: enrollment, Generation: 9}
	savedProof.Digest, err = triggerDigest(collision)
	if err != nil || grant(&savedProof) != nil {
		t.Fatalf("saved grant: %v", err)
	}
	forged := defaultProof
	forged.Digest = savedProof.Digest
	if err := grant(&forged); !errors.Is(err, controller.TriggerContextChanged) {
		t.Fatalf("altered default received authority: %v", err)
	}
	cfg.Triggers = nil
	write()
	if err := grant(&savedProof); !errors.Is(err, controller.TriggerEntryChanged) {
		t.Fatalf("withdrawn saved grant: %v", err)
	}
	if err := grant(&defaultProof); err != nil {
		t.Fatalf("clearing saved triggers removed the default: %v", err)
	}
	t.Run("unreadable listener evidence", func(t *testing.T) {
		previous := nativeChatStoreFn
		t.Cleanup(func() { nativeChatStoreFn = previous })
		nativeChatStoreFn = func() (managedchat.Store, error) {
			return managedchat.Store{}, errors.New("room read failure")
		}
		if err := grant(&defaultProof); !errors.Is(err, controller.TriggerSessionUnverified) {
			t.Fatalf("unreadable room reported as a changed target: %v", err)
		}
	})
	source := controller.Request{Method: "box.exec", Args: []string{cfg.Name, "airc", "status", "space"}, Dash: 1}
	peer := source
	peer.Args = []string{"peer", "airc", "status", "space"}
	otherClient := source
	otherClient.Args = []string{cfg.Name, "airc", "status", "review"}
	destructive := controller.Request{Method: "box.destroy", Args: []string{cfg.Name}}
	if !defaultListenerRequestAllowed(&defaultProof, source) || defaultListenerRequestAllowed(&defaultProof, peer) ||
		defaultListenerRequestAllowed(&defaultProof, otherClient) || defaultListenerRequestAllowed(&defaultProof, destructive) {
		t.Fatal("the default client exceeded its source listener authority")
	}
	room, err = store.Revoke(enrollment.MemberID, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearRevokedProjections(room); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Enroll(box, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	if err := grant(&defaultProof); !errors.Is(err, controller.TriggerSessionChanged) {
		t.Fatalf("old launch adopted the replacement member: %v", err)
	}
}

func fixtureReleaseDefaultListener(t *testing.T, native spaceenv.Context, fact controller.LifecycleFact, enrollment controller.ListenerEnrollment) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	fact.DiskID = native.DiskID
	seen := make(chan controller.TriggerProof, 1)
	fixtureErrors := make(chan error, 1)
	server := &controller.Server{
		Hello:  controller.Hello{Protocol: controller.ProtocolVersion, Bundle: native.Bundle, Space: native.Space, Generation: native.Generation},
		DiskID: native.DiskID, Receipts: controller.Receipts{Dir: t.TempDir()},
		Operations: map[string]controller.Operation{"box.start": {Mutates: true}},
		Execute: func(ctx context.Context, _ controller.Principal, _ controller.Request, streams controller.Streams) (int, error) {
			return 0, streams.RecordLifecycle(ctx, fact)
		},
	}
	scheduler := controller.NewLifecycleScheduler(ctx, func(ctx context.Context, fact controller.LifecycleFact) {
		dispatchTriggerActions(ctx, server, triggerObservationForLifecycle(native.Generation, fact),
			func(ctx context.Context, _ *controller.Server, proof controller.TriggerProof, entry trigger.Entry, argv []string) (triggerClientResult, error) {
				admission := controller.WithTriggerProof(ctx, &proof)
				req := controller.Request{Method: "box.exec", Args: []string{proof.Source, "airc", "status", "space"}, Dash: 1}
				if err := checkTriggerWorkerAdmission(admission, proof.Principal(), req); err != nil {
					fixtureErrors <- err
					return triggerClientResult{}, err
				}
				if err := checkTriggerEffect(admission, proof.Principal(), req); err != nil {
					fixtureErrors <- err
					return triggerClientResult{}, err
				}
				snapshot, err := planTriggerAction(&agentbox.Config{Name: proof.Source, Space: native.Space}, entry,
					func(_, name string) (recipe.Snapshot, error) {
						return recipe.NamedSnapshot(native.DiskMount, name, controller.MaxDocument)
					}, nil)
				if err != nil || snapshot.recipe.Recipe.Source != recipe.SourceBuiltin || !strings.Contains(strings.Join(argv, " "), "--input=client=space") {
					err := fmt.Errorf("default dispatch did not select the built-in: %v, %v", argv, err)
					fixtureErrors <- err
					return triggerClientResult{}, err
				}
				seen <- proof
				return triggerClientResult{Outcome: recipe.OutcomeOK}, nil
			})
	}, nil)
	defer scheduler.Close()
	server.Lifecycle = scheduler
	peer, client := net.Pipe()
	go server.ServeConn(ctx, peer, controller.Principal{})
	req := controller.Request{ID: "arm-after-launch", Method: "box.start", Args: []string{fact.Box}, Dash: -1, Space: native.Space}
	if err := controller.Call(ctx, client, server.Hello, req, controller.ClientIO{}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-fixtureErrors:
		t.Fatal(err)
	case proof := <-seen:
		if proof.Listener == nil || !proof.Listener.Default || proof.Listener.ListenerEnrollment != enrollment ||
			proof.Run != fact.Run || proof.Holder != fact.Holder || proof.LaunchToken != fact.LaunchToken {
			t.Fatalf("release passed wrong proof: %+v", proof)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	scheduler.Close()
	receipts, err := server.Receipts.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, receipt := range receipts {
		if receipt.Trigger != nil && receipt.Trigger.Origin == req.ID && receipt.Trigger.Outcome.Recipe == recipe.OutcomeOK {
			return
		}
	}
	t.Fatalf("default arming receipt is missing: %+v", receipts)
}
