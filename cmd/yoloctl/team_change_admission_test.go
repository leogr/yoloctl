package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestTeamMixedChangeRefusesBeforeSave(t *testing.T) {
	const child = "YOLOCTL_TEST_MIXED_TEAM_CHANGE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTeamMixedChangeRefusesBeforeSave$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, inventory := nativeTeamAdmissionFixture(t)
	oldStore, oldState, oldApply, oldDoc := nativeChatStoreFn, resolveBoxChangeState, setReconcile, controllerDocumentFn
	t.Cleanup(func() {
		nativeChatStoreFn, resolveBoxChangeState, setReconcile, controllerDocumentFn = oldStore, oldState, oldApply, oldDoc
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	// The controller's operation lock is outside the disposable disk. The
	// editor worker is invoked under an isolated test guard instead.
	oldLock, oldBoxLock := lockControllerDocument, lockSessionBoxFn
	t.Cleanup(func() { lockControllerDocument, lockSessionBoxFn = oldLock, oldBoxLock })
	lockControllerDocument = func(_ context.Context, _ string, entity func() (func(), error)) (func(), error) { return entity() }
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	for _, tc := range []struct {
		name, route                           string
		active, leaving, secret, drift, saves bool
	}{
		{name: "set-active-privilege", route: "set", active: true},
		{name: "set-prospective-secret", route: "set", secret: true},
		{name: "edit-prospective-privilege", route: "edit"},
		{name: "edit-active-secret", route: "edit", active: true, secret: true},
		{name: "set-leave-without-member", route: "set", leaving: true},
		{name: "edit-leave-active-secret", route: "edit", active: true, leaving: true, secret: true},
		{name: "edit-prospective-drift", route: "edit", drift: true},
		{name: "set-active-member-drift", route: "set", active: true, drift: true, saves: true},
		{name: "set-leave-without-member-drift", route: "set", leaving: true, drift: true, saves: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: tc.name, ID: agentbox.NewIdentity(), Space: store.Space, Agent: "claude", Account: "fixture", Image: defaultAgentboxImage, Features: []string{"yolo.chat.skill"}, Workdir: agentbox.NewEphemeralWorkdir(tc.name)}
			if tc.leaving {
				cfg.Features = append(cfg.Features, "yolo.team")
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			inventory.Declarations[cfg.Name] = cfg.ID
			room, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if tc.active {
				room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
			}
			before, err := os.ReadFile(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			oldInfo, err := os.Stat(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
				if !tc.drift {
					t.Fatal("mixed switch inspected actual runtime")
				}
				return boxstate.Box{Runtime: boxstate.RuntimeRunning, DiffPlan: &agentbox.DiffPlan{NeedsRecreate: true, RecreateReason: "image: old -> new"}}, agentbox.ActualState{Exists: true}, nil
			}
			setReconcile = func(context.Context, *agentsession.BoxLock, io.Writer, *container.Client, *agentbox.Config, string) error {
				t.Fatal("blocked switch reconciled")
				return nil
			}
			features := []string{"yolo.chat.skill", "yolo.team"}
			if tc.leaving {
				features = features[:1]
			}
			next := *cfg
			next.Features = features
			opts := setOptions{Features: &features}
			if !tc.drift {
				if tc.secret {
					next.SecretInjection = []agentprofile.SecretInjection{{Secret: "FIXTURE_KEY"}}
					opts.SecretInjection = next.SecretInjection
				} else {
					next.Privileged = true
					opts.Privileged = &next.Privileged
				}
			}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
				t.Fatal("refused edit admitted effects")
				return nil
			})
			if tc.route == "set" {
				err = runSet(ctx, io.Discard, cfg.Space, cfg.Name, opts)
			} else {
				controllerDocumentFn = func(string, string, string) (editDocument, error) {
					return editDocument{Revision: "current", Data: before}, nil
				}
				raw, marshalErr := strictyaml.Marshal(&next)
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				payload, marshalErr := json.Marshal(editDocument{Revision: "current", Data: raw})
				if marshalErr != nil {
					t.Fatal(marshalErr)
				}
				_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: cfg.Space, Args: []string{cfg.Name}, Payload: payload}, "")
			}
			var want string
			if tc.saves {
				want = "declaration is saved"
			} else if tc.drift {
				want = "needs recreation first (image: old -> new)"
			} else if tc.secret {
				want = "change secret mappings alone first"
			} else {
				want = "change privilege alone first"
			}
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "yoloctl box recreate "+cfg.Name+" --space work") || (!tc.saves && !strings.Contains(err.Error(), "then repeat")) {
				t.Fatalf("refusal %v, want %q and actionable sequence", err, want)
			}
			after, err := os.ReadFile(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			if tc.saves {
				saved, err := agentbox.Load(cfg.Space, cfg.Name)
				if err != nil || !slices.Equal(saved.Features, features) || bytes.Equal(before, after) {
					t.Fatalf("membership-preserving switch did not save: %v", err)
				}
			} else {
				if !bytes.Equal(before, after) {
					t.Fatal("blocked switch changed declaration")
				}
				info, err := os.Stat(cfg.Path())
				if err != nil || !os.SameFile(info, oldInfo) {
					t.Fatalf("blocked switch rewrote declaration: %v", err)
				}
			}
			current, err := store.Load()
			if err != nil || !reflect.DeepEqual(room, current) {
				t.Fatalf("blocked switch changed membership: %v", err)
			}
		})
	}
	// The first edit in the recovery sequence must be valid against the
	// original agentless declaration, including profile-implied team mode.
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	profile.Name = "team-claude"
	profile.RequiresFeatures = append(slices.Clone(profile.RequiresFeatures), "yolo.team")
	if err := profile.Save(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, agent          string
		features             []string
		privileged, enrolled bool
	}{
		{name: "agentless-secret", agent: "claude", features: []string{"yolo.team"}},
		{name: "agentless-implied-team-secret", agent: profile.Name},
		{name: "agentless-privilege-and-secret", agent: "claude", features: []string{"yolo.team"}, privileged: true},
		{name: "agentless-enrolled-secret", agent: "claude", features: []string{"yolo.team"}, enrolled: true},
		{name: "agentless-enrolled-implied-team-secret", agent: profile.Name, enrolled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prior := &agentbox.Config{Name: tc.name, ID: agentbox.NewIdentity(), Space: store.Space, Agent: "none", Account: "none", Image: defaultAgentboxImage, Features: []string{"yolo.team"}, Workdir: agentbox.NewEphemeralWorkdir(tc.name)}
			if err := prior.Save(); err != nil {
				t.Fatal(err)
			}
			if tc.enrolled {
				inventory.Declarations[prior.Name] = prior.ID
				room, err := store.Load()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.Enroll(managedchat.Box{Name: prior.Name, ID: prior.ID}, room.Generation, inventory); err != nil {
					t.Fatal(err)
				}
			}
			next := *prior
			next.Agent, next.Account = tc.agent, "fixture"
			next.Features, next.Privileged = tc.features, tc.privileged
			next.SecretInjection = []agentprofile.SecretInjection{{Secret: "FIXTURE_KEY"}}
			testAgentlessTeamSwitchRemedy(t, store, prior, &next, tc.enrolled)
		})
	}
}

func testAgentlessTeamSwitchRemedy(t *testing.T, store managedchat.Store, prior, next *agentbox.Config, enrolled bool) {
	t.Helper()
	before, err := os.ReadFile(prior.Path())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(prior.Path())
	if err != nil {
		t.Fatal(err)
	}
	room, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	member, active := activeChatMember(room, prior.Name)
	if active != enrolled || (active && member.BoxID != prior.ID) {
		t.Fatalf("initial enrolled box identity: %+v, active=%t", member, active)
	}
	controllerDocumentFn = func(string, string, string) (editDocument, error) {
		raw, err := os.ReadFile(prior.Path())
		return editDocument{Revision: "current", Data: raw}, err
	}
	edit := func(ctx context.Context, cfg *agentbox.Config) error {
		raw, err := strictyaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(editDocument{Revision: "current", Data: raw})
		if err != nil {
			t.Fatal(err)
		}
		_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: prior.Space, Args: []string{prior.Name}, Payload: payload}, "")
		return err
	}
	inspections, effects, syncs := 0, 0, 0
	resolveBoxChangeState = func(_ context.Context, cfg *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
		inspections++
		actual, err := agentbox.ExpectedActual(cfg)
		return boxstate.Box{Runtime: boxstate.RuntimeRunning, DiffPlan: &agentbox.DiffPlan{}}, actual, err
	}
	setReconcile = func(context.Context, *agentsession.BoxLock, io.Writer, *container.Client, *agentbox.Config, string) error {
		t.Fatal("explicit recreation requirement reached runtime apply")
		return nil
	}
	oldSync := syncNativeChatRolesFn
	t.Cleanup(func() { syncNativeChatRolesFn = oldSync })
	syncNativeChatRolesFn = func(context.Context, string) error { syncs++; return nil }
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { effects++; return nil })
	setting := "secret mappings"
	if next.Privileged {
		setting = "privilege and secret mappings"
	}
	err = edit(ctx, next)
	want := "first use yoloctl box edit " + prior.Name + " --space " + prior.Space + " to select the intended account and a real agent in solo mode"
	recreate := "yoloctl box recreate " + prior.Name + " --space " + prior.Space
	if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "remove yolo.team from features, use a profile that does not require yolo.team, and list yolo.chat.skill explicitly if already enrolled") || !strings.Contains(err.Error(), "with the requested "+setting+", then run "+recreate+", then repeat the team switch with the intended agent profile and features") {
		t.Fatalf("mixed switch refusal: %v", err)
	}
	if inspections != 0 || effects != 0 || syncs != 0 {
		t.Fatalf("refusal inspected %d times, admitted %d effects, synced %d times", inspections, effects, syncs)
	}
	after, err := os.ReadFile(prior.Path())
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("refused edit changed original bytes: %v", err)
	}
	currentInfo, err := os.Stat(prior.Path())
	if err != nil || !os.SameFile(info, currentInfo) {
		t.Fatalf("refused edit rewrote declaration: %v", err)
	}
	currentRoom, err := store.Load()
	if err != nil || !reflect.DeepEqual(room, currentRoom) {
		t.Fatalf("refused edit changed membership: %v", err)
	}

	// Follow the first advised edit. Claude is a compatible solo profile even
	// when the intended custom profile requires team. Save the selected real
	// account and mappings together, without team or a runtime replacement.
	solo := *next
	solo.Agent = "claude"
	solo.Features = nil
	if enrolled {
		solo.Features = []string{"yolo.chat.skill"}
	}
	err = edit(ctx, &solo)
	if err == nil || !strings.Contains(err.Error(), "declaration is saved and its container is unchanged") || !strings.Contains(err.Error(), recreate) {
		t.Fatalf("advised edit did not save with explicit recreation remedy: %v", err)
	}
	saved, err := agentbox.Load(prior.Space, prior.Name)
	if err != nil || saved.ID != prior.ID || saved.Agent != solo.Agent || saved.Account != solo.Account || agentbox.Mode(saved) != agentbox.ModeSolo || saved.Privileged != solo.Privileged || !slices.Equal(saved.Features, solo.Features) || !reflect.DeepEqual(saved.SecretInjection, solo.SecretInjection) {
		t.Fatalf("advised edit did not save intended solo settings: %+v, %v", saved, err)
	}
	if inspections != 1 || effects != 1 || syncs != 1 {
		t.Fatalf("advised edit inspected %d times, admitted %d effects, synced %d times", inspections, effects, syncs)
	}
	currentRoom, err = store.Load()
	if err != nil || !reflect.DeepEqual(room, currentRoom) {
		t.Fatalf("advised edit changed membership: %v", err)
	}
	requested, err := agentbox.PlanChange(saved, next, agentbox.PromptRecord{})
	if err != nil || requested.Mode != agentbox.ModeEnterTeam || requested.HasCause("secret") || requested.HasCause("privilege") {
		t.Fatalf("repeating the team switch after recreation would still require a mixed change: %+v, %v", requested, err)
	}
	if enrolled {
		// The recreated solo runtime now matches the saved declaration. Plan
		// the original team entry under that observation and require reuse of
		// the same member, with neither a revocation nor an invitation.
		plan, err := prepareTeamBoxChange(ctx, saved, next, false)
		if err != nil || plan.blocked != nil || plan.requested.Mode != agentbox.ModeEnterTeam || plan.membership.Room == nil || plan.membership.NeedsRoom || plan.membership.membershipChanged() || plan.membership.RevokedOnly {
			t.Fatalf("final entry did not plan member reuse: %+v, %v", plan, err)
		}
		reused, active := activeChatMember(plan.membership.Room, prior.Name)
		if !active || reused.ID != member.ID || reused.BoxID != prior.ID || !reflect.DeepEqual(room, plan.membership.Room) {
			t.Fatalf("final entry changed member identity or room: %+v", reused)
		}
		currentRoom, err = store.Load()
		if err != nil || !reflect.DeepEqual(room, currentRoom) || effects != 1 || syncs != 1 {
			t.Fatalf("final entry planning changed membership or admitted effects: %v", err)
		}
	}
}

func nativeTeamAdmissionFixture(t *testing.T) (managedchat.Store, managedchat.Inventory) {
	t.Helper()
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	if err := os.Mkdir(filepath.Join(store.Disk, ".controller"), 0700); err != nil {
		t.Fatal(err)
	}
	wd := canonicalTempDir(t)
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: wd, Writable: true}}}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(store.Disk)
	if err := (&spaceconfig.Config{Name: store.Space, DefaultAccount: "fixture", AccountDiskID: store.DiskID, AccountDiskUUID: "fixture", DefaultWorkdir: wd, Mounts: []spaceconfig.Mount{{Source: wd, Writable: true}}}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New(store.Space, "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendFirecracker, Human: "person"}, inventory); err != nil {
		t.Fatal(err)
	}
	return store, inventory
}

func TestTeamCopyTriggerAndTypedOperator(t *testing.T) {
	const child = "YOLOCTL_TEST_TEAM_COPY_ADMISSION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTeamCopyTriggerAndTypedOperator$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	room, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	room.Schema = managedchat.LiveAccessRoomSchema
	room.Channels = room.ChannelCatalog()
	room.Channels[0].Members = nil
	room.Channels[0].AIRCID = "9a96836b-d47f-41b6-9d35-384be18ba450"
	writeLiveAccessFixture(t, store, room)
	server := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: room.Channels[0].AIRCID, channelState: "active", features: append(slices.Clone(deleteFeatures), "invite-access", "control-invite-access")}
	server.applied, err = store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	control := server.serve(t, store)
	oldStore, oldResolver, oldOpen := nativeChatStoreFn, newBoxStateResolver, openChannelAccessControlFn
	oldApply, oldSync, oldObserve := applyManagedMembershipFn, synchronizeChatRolesFn, observeManagedChatFn
	t.Cleanup(func() {
		nativeChatStoreFn, newBoxStateResolver, openChannelAccessControlFn = oldStore, oldResolver, oldOpen
		applyManagedMembershipFn, synchronizeChatRolesFn, observeManagedChatFn = oldApply, oldSync, oldObserve
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: store.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		return control, nil
	}
	applyManagedMembershipFn = func(_ context.Context, _ managedchat.Store, _ *managedchat.Room, proof managedchat.Rendered, _ []boxstate.Box) error {
		server.mu.Lock()
		defer server.mu.Unlock()
		server.applied = proof
		return nil
	}
	synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error { return nil }
	observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
		return managedchat.Status{}, nil
	}
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	profile.Name = "team-claude"
	profile.RequiresFeatures = append(slices.Clone(profile.RequiresFeatures), "yolo.team")
	if err := profile.Save(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, agent string
		features    []string
	}{
		{"explicit", "claude", []string{"yolo.team"}},
		{"implied", profile.Name, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := &agentbox.Config{Name: tc.name + "-source", ID: agentbox.NewIdentity(), Space: store.Space, Agent: tc.agent, Account: "fixture", Image: defaultAgentboxImage, Features: tc.features, Workdir: agentbox.NewEphemeralWorkdir(tc.name + "-source")}
			if err := source.Save(); err != nil {
				t.Fatal(err)
			}
			if agentbox.Mode(source) != agentbox.ModeTeam {
				t.Fatal("source does not resolve to team mode")
			}
			dest := tc.name + "-copy"
			entry := trigger.Entry{Name: "copy-team", On: trigger.BoxStarted, Run: trigger.Action{Command: []string{"box", "copy", source.Name, dest, "--manifest-only", "--space", store.Space}}}
			operator := &agentbox.Config{Name: tc.name + "-operator", ID: agentbox.NewIdentity(), Space: store.Space, Agent: "none", Account: "none", Image: defaultAgentboxImage, Features: []string{"yolo.space.operator"}, Workdir: agentbox.NewEphemeralWorkdir(tc.name + "-operator"), Triggers: trigger.List{entry}}
			if err := validateTriggerActions(operator, triggerRecipeCatalog, nil); err != nil {
				t.Fatal(err)
			}
			if err := operator.Save(); err != nil {
				t.Fatal(err)
			}
			operator, err = agentbox.Load(store.Space, operator.Name)
			if err != nil {
				t.Fatal(err)
			}
			entry = operator.Triggers[0]
			argv, matched, err := bindTriggerAction(operator.Name, entry, &triggerValues{})
			if err != nil || !matched {
				t.Fatalf("saved trigger binding: %v", err)
			}
			copyBox := func(ctx context.Context) error {
				cmd := newAgentboxCopyCmd()
				cmd.SetArgs(argv[2:])
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				return cmd.ExecuteContext(ctx)
			}
			before, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			calls := len(server.callLog())
			digest, err := triggerDigest(entry)
			if err != nil {
				t.Fatal(err)
			}
			proof := &controller.TriggerProof{Source: operator.Name, Declaration: operator.ID, Space: store.Space, DiskID: store.DiskID, Generation: spaceenv.Current().Generation, Invocation: "copy-fixture", Entry: entry.Name, Event: entry.On, Digest: digest}
			ctx := withControllerPrincipal(controller.WithTriggerProof(t.Context(), proof), proof.Principal())
			if _, err := checkTriggerGrant(ctx, proof.Principal()); err != nil {
				t.Fatal(err)
			}
			if err := copyBox(ctx); err == nil || !strings.Contains(err.Error(), "a saved trigger cannot enroll a box in the chat") {
				t.Fatalf("trigger copy refusal: %v", err)
			}
			if _, err := agentbox.Load(store.Space, dest); !os.IsNotExist(err) {
				t.Fatalf("trigger copy wrote declaration: %v", err)
			}
			after, err := store.Load()
			if err != nil || !reflect.DeepEqual(before, after) || len(server.callLog()) != calls {
				t.Fatalf("trigger copy changed chat: %v", err)
			}
			ctx = withControllerPrincipal(t.Context(), controller.Principal{Box: proof.Source, Incarnation: "typed-operator"})
			if err := copyBox(ctx); err != nil {
				t.Fatal(err)
			}
			saved, err := agentbox.Load(store.Space, dest)
			if err != nil || saved.ID == source.ID || agentbox.Mode(saved) != agentbox.ModeTeam {
				t.Fatalf("typed copy: %+v %v", saved, err)
			}
			after, err = store.Load()
			if err != nil {
				t.Fatal(err)
			}
			member, active := activeChatMember(after, dest)
			if !active || member.BoxID != saved.ID || len(after.Members) != len(before.Members)+1 {
				t.Fatalf("typed copy membership: %+v", member)
			}
			var invitations int
			for _, call := range server.callLog()[calls:] {
				if call == "channel_access" {
					invitations++
				}
			}
			if invitations != 1 {
				t.Fatalf("typed copy sent %d invitations", invitations)
			}
		})
	}
}
