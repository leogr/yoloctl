package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func countTeamCalls(calls []string, name string) int {
	count := 0
	for _, call := range calls {
		if call == name {
			count++
		}
	}
	return count
}

type teamRecoveryApplier struct {
	*fakeManagedInner
	replace func(context.Context, *agentbox.Config, []byte) error
}

func (a teamRecoveryApplier) Recreate(ctx context.Context, cfg *agentbox.Config, policy []byte) error {
	return a.replace(ctx, cfg, policy)
}

// The worker's immutable native environment is initialized in a fresh process
// for each fault. Only VM operations and the service control socket are faked.
func TestTeamEntryRecovery(t *testing.T) {
	const marker = "YOLOCTL_TEST_TEAM_ENTRY_FAULT"
	if os.Getenv(marker) == "" {
		for _, fault := range []string{"success", "solo edit", "permission edit", "projection edit", "projection reuse", "projection revoked", "reuse", "revoked", "save", "uncertain save", "remove", "enroll", "publish", "roles", "refused", "lost", "lost and unreadable", "observe", "allocation", "launch", "connect", "manifest publish", "manifest lost", "manifest lost and unreadable", "manifest refused", "manifest observe", "manifest success"} {
			t.Run(fault, func(t *testing.T) {
				child := exec.Command(os.Args[0], "-test.run=^TestTeamEntryRecovery$")
				child.Env = append(os.Environ(), marker+"="+fault)
				if raw, err := child.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, raw)
				}
			})
		}
		return
	}
	fault := os.Getenv(marker)
	manifest := strings.HasPrefix(fault, "manifest ")
	fault = strings.TrimPrefix(fault, "manifest ")
	projection := strings.HasPrefix(fault, "projection ")
	editor := fault == "solo edit" || fault == "permission edit" || projection
	store, room := liveAccessRoomFixture(t, true)
	store.Space = "work"
	workdir := canonicalTempDir(t)
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: workdir, Writable: true}}}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(store.Disk)
	if err := os.Mkdir(filepath.Join(store.Disk, ".controller"), 0700); err != nil {
		t.Fatal(err)
	}
	prior := &agentbox.Config{Name: "worker", ID: agentbox.NewIdentity(), Space: store.Space, Agent: "none", Account: "none", Image: defaultAgentboxImage, Features: []string{"yolo.team"}, Workdir: agentbox.NewEphemeralWorkdir("worker")}
	if editor {
		prior.Agent, prior.Account, prior.Features = "claude", "fixture", nil
		if projection {
			prior.Agent = "codex"
		}
		if fault == "permission edit" || fault == "projection reuse" {
			prior.Features = []string{"yolo.chat.skill"}
		}
		if fault == "permission edit" {
			prior.UnconfinedNetwork = true
		}
	}
	if !manifest && strings.HasPrefix(fault, "lost") {
		prior.UnconfinedNetwork = true
	}
	space := spaceconfig.Config{Name: store.Space, DefaultAccount: "fixture", AccountDiskID: store.DiskID, AccountDiskUUID: "fixture", DefaultWorkdir: workdir, Mounts: []spaceconfig.Mount{{Source: workdir, Writable: true}}}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New(store.Space, "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	if !manifest {
		if err := prior.Save(); err != nil {
			t.Fatal(err)
		}
	}
	cfg := *prior
	if !editor {
		cfg.Agent, cfg.Account = "claude", "fixture"
	} else {
		cfg.Features = append(slices.Clone(prior.Features), "yolo.team")
	}
	cfg.UnconfinedNetwork = false
	retained := fault == "reuse" || fault == "revoked" || fault == "permission edit" || fault == "projection reuse" || fault == "projection revoked"
	revoked := fault == "revoked" || fault == "projection revoked"
	if retained {
		if !editor {
			cfg.Agent = "codex"
		}
		inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{cfg.Name: cfg.ID}, Runtime: map[string]bool{}}
		var err error
		room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory)
		if err != nil {
			t.Fatal(err)
		}
		if revoked {
			room, err = store.RevokeByID(room.Members[0].ID, room.Generation, inventory)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.ClearRevokedProjections(room); err != nil {
				t.Fatal(err)
			}
		}
	}
	var projectionReceipt string
	if projection {
		projectionReceipt = filepath.Join(store.Disk, "config", "state", "boxes", cfg.Name+".codex-model-resolution.json")
		if err := os.MkdirAll(filepath.Dir(projectionReceipt), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(projectionReceipt, []byte("malformed"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if fault == "solo edit" {
		oldChat, err := agentbox.DeclaresChat(prior)
		if err != nil || oldChat || agentbox.Mode(prior) != agentbox.ModeSolo {
			t.Fatalf("same-agent entry fixture has chat or is not solo: %t %v", oldChat, err)
		}
	}
	// The agentless transition retains its feature list. The real-agent
	// editor cases gain team mode through the actual change planner.
	requested, err := agentbox.PlanChange(prior, &cfg, agentbox.PromptRecord{})
	if err != nil || requested.Mode != agentbox.ModeEnterTeam {
		t.Fatalf("plan %+v %v", requested, err)
	}
	sentinel := errors.New("fixture " + fault)
	var events []string
	runtimeExists := !manifest && !projection
	actual, err := agentbox.ExpectedActual(prior)
	if err != nil {
		t.Fatal(err)
	}
	requested.ObserveRuntime(actual, agentbox.DiffPlan{})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: store.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				if runtimeExists {
					return []container.Container{{Name: cfg.Name, ID: strings.Repeat("a", 64), Status: "Up"}}, nil
				}
				return nil, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionNone}
			},
			InspectActual: func(context.Context, *agentbox.Config) (agentbox.ActualState, error) { return actual, nil },
			ResolvedImage: agentbox.ResolvedImage,
		}
	}
	server := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: room.Channels[0].AIRCID, channelState: "active", features: append(slices.Clone(deleteFeatures), "invite-access", "control-invite-access")}
	if fault == "refused" || strings.HasPrefix(fault, "lost") {
		server.inviteFailure = fault
	}
	if server.applied, err = store.Render(room); err != nil {
		t.Fatal(err)
	}
	control := server.serve(t, store)
	openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		return control, nil
	}
	store.Record = func([]byte) error {
		events = append(events, "member write")
		if !manifest && !projection && (!slices.Contains(events, "absence") || runtimeExists) {
			t.Fatal("member save before confirmed retirement")
		}
		if fault == "solo edit" {
			saved, err := agentbox.Load(cfg.Space, cfg.Name)
			if err != nil || agentbox.Mode(saved) != agentbox.ModeTeam || saved.ID != cfg.ID {
				t.Fatalf("member write before saved team declaration: %+v %v", saved, err)
			}
		}
		if fault == "enroll" {
			return sentinel
		}
		return nil
	}
	applyManagedMembershipFn = func(ctx context.Context, _ managedchat.Store, _ *managedchat.Room, _ managedchat.Rendered, _ []boxstate.Box) error {
		events = append(events, "publication")
		if fault == "publish" {
			return sentinel
		}
		_, err := control.Call(ctx, "reload")
		return err
	}
	synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error {
		events = append(events, "roles")
		if fault == "roles" {
			return sentinel
		}
		return nil
	}
	observeManagedChatFn = func(context.Context, managedchat.Store, []boxstate.Box) (managedchat.Status, error) {
		events = append(events, "observe")
		if fault == "observe" {
			return managedchat.Status{}, sentinel
		}
		return managedchat.Status{}, nil
	}
	inner := &teamBindingApplier{fakeManagedInner: &fakeManagedInner{}, beforeCreate: func(next *agentbox.Config) {
		events = append(events, "create")
		r, m := agentbox.ChatParticipantIdentity(next)
		if runtimeExists {
			t.Fatal("allocation before old container was removed")
		}
		current := loadRoom(t, store)
		member, active := activeChatMember(current, cfg.Name)
		if (!revoked && (!active || r != room.ID || m != member.ID || member.BoxID != cfg.ID)) || (revoked && m != "") {
			t.Fatalf("allocation projection room=%q member=%q, saved membership=%+v", r, m, member)
		}
	}}
	exit := exec.Command("sh", "-c", "exit 1").Run()
	applier := managedApplier{inner: inner, inspect: func(context.Context, string) (*container.Details, error) {
		events = append(events, "absence")
		if runtimeExists {
			return &container.Details{Name: cfg.Name}, nil
		}
		return nil, fmt.Errorf("inspect %s: %w (1 errors: [no such object %s])", cfg.Name, exit, cfg.Name)
	}}
	managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		return fixedInspector{state: &actual}, teamRecoveryApplier{fakeManagedInner: &fakeManagedInner{}, replace: func(ctx context.Context, next *agentbox.Config, policy []byte) error {
			removal := replacementRemovalFixture{calls: &events, err: sentinel}
			if fault == "remove" {
				removal.fail = "remove"
			}
			return completeNativeReplacement(ctx, removal, func(context.Context) error { return nil }, func(ctx context.Context) error {
				runtimeExists = false
				if err := applier.createReplacement(ctx, next, policy); err != nil {
					return err
				}
				if fault == "allocation" {
					return sentinel
				}
				runtimeExists = true
				actual, err = agentbox.ExpectedActual(next)
				if err != nil {
					return err
				}
				// Model the allocation's actual fixed participant projection,
				// including a revoked participant's reserved endpoint.
				projection, err := store.ParticipantProjection(managedchat.Box{Name: next.Name, ID: next.ID}, true)
				if err != nil {
					return err
				}
				for _, bind := range projection.Binds {
					actual.ChatMounts = append(actual.ChatMounts, agentbox.Mount{Source: bind.Source, Target: bind.Target, ReadOnly: bind.ReadOnly})
				}
				actual.Labels[managedchat.LayoutLabel] = managedchat.FixedLayout
				actual.Labels[managedchat.RoomLabel] = projection.RoomID
				actual.Labels[managedchat.DiskLabel] = projection.DiskID
				actual.Labels[managedchat.BoxLabel] = projection.BoxID
				actual.Labels[managedchat.IncarnationLabel] = managedchat.NewID()
				actual.PolicyContent, err = agentbox.ComposePolicyForContainer(next, actual)
				return err
			})
		}}
	}
	preflightManagedReconcile = func(_ context.Context, _ *container.Client, next *agentbox.Config) (func(bool) error, error) {
		if editor {
			saved, err := agentbox.Load(next.Space, next.Name)
			if err != nil || saved.ID != next.ID || agentbox.Mode(saved) != agentbox.ModeTeam {
				t.Fatalf("preflight before save: %+v %v", saved, err)
			}
			events = append(events, "save")
		}
		if fault == "permission edit" {
			return nil, sentinel
		}
		return nil, nil
	}
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return nil }
	connectStartedChatParticipantFn = func(ctx context.Context, next *agentbox.Config, notice io.Writer) {
		events = append(events, "connect")
		if fault == "connect" {
			// An unavailable room read is a definite connection failure before
			// a named-client write. Retain the start's own warning and result.
			storeFn := newBoxStateResolver
			newBoxStateResolver = func() boxstate.Resolver {
				r := storeFn()
				r.ListContainers = func(context.Context, string) ([]container.Container, error) { return nil, sentinel }
				return r
			}
			connectStartedChatParticipant(ctx, next, notice)
			newBoxStateResolver = storeFn
		} else {
			teamOutcome(ctx).client(nil)
		}
	}
	startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, space, name string, _ io.Writer, _, _ bool) error {
		events = append(events, "launch")
		if fault == "launch" {
			return sentinel
		}
		next, err := agentbox.Load(space, name)
		if err != nil {
			return err
		}
		if err := agentbox.ValidateChatDeclaration(next); err != nil {
			return err
		}
		var listener *controller.ListenerStart
		if retained {
			confined := &container.Details{Privileged: new(bool), Command: []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"}}
			listener = sessionListenerStart(ctx, next, confined, false, "7c9e6679-7425-40de-944b-e07fc1f90ae7")
			if fault == "reuse" && (listener == nil || listener.Starter != controller.ListenerCodex) {
				t.Fatalf("exclusive starter %+v", listener)
			}
			if fault == "revoked" && listener != nil {
				t.Fatalf("revoked starter %+v", listener)
			}
		} else {
			listener = sessionListenerStart(ctx, next, nil, false, "")
		}
		reportSessionStarted(ctx, c, next, "token", "holder", 1, "resume", "", listener)
		return nil
	}
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	if manifest {
		var receipt bytes.Buffer
		ctx, effects := withTeamBoxOutcome(t.Context(), cfg.Name, true)
		err = createAgentbox(ctx, agentboxCreateOptions{Name: cfg.Name, Space: cfg.Space, Agent: cfg.Agent, Account: cfg.Account, Image: cfg.Image, Features: cfg.Features, workdir: cfg.Workdir, ManifestOnly: true, NoAutoupdate: true, manifestReceipt: &receipt}, &out, nil)
		effects.publish()
		var result manageManifestReceipt
		if decodeErr := json.Unmarshal(receipt.Bytes(), &result); decodeErr != nil {
			t.Fatalf("manifest receipt %q, err %v, operation %v", receipt.String(), decodeErr, err)
		}
		if result.BoxID == "" || result.MemberID == "" || result.Effects == nil || result.Effects.Container != teamSkipped || result.Effects.Session != teamSkipped {
			t.Fatalf("receipt %+v", result)
		}
		cfg.ID = result.BoxID
		if result.Invitations == nil {
			t.Fatal("manifest lacks default invitation result")
		}
		switch fault {
		case "lost", "lost and unreadable":
			failed := result.Invitations.Failed
			if failed == nil || failed.State != "unresolved" || (failed.Observed != nil) != (fault == "lost") || (failed.ObservationError != "") != (fault == "lost and unreadable") {
				t.Fatalf("receipt %+v", result.Invitations)
			}
		case "refused":
			if result.Invitations.Failed == nil || result.Invitations.Failed.State != "refused" {
				t.Fatalf("receipt %+v", result.Invitations)
			}
		case "observe", "success":
			if len(result.Invitations.Completed) != 1 || result.Invitations.Failed != nil {
				t.Fatalf("receipt %+v", result.Invitations)
			}
		case "publish":
			if len(result.Invitations.Unattempted) != 1 || result.Invitations.Failed != nil {
				t.Fatalf("receipt %+v", result.Invitations)
			}
		}
	} else if editor {
		// Run the native document edit under its real entity lock and an
		// isolated operation guard. The source runtime inspector is faked.
		before, readErr := os.ReadFile(prior.Path())
		if readErr != nil {
			t.Fatal(readErr)
		}
		controllerDocumentFn = func(string, string, string) (editDocument, error) {
			return editDocument{Revision: "current", Data: before}, nil
		}
		lockControllerDocument = func(_ context.Context, _ string, entity func() (func(), error)) (func(), error) { return entity() }
		revalidateOperatorFn = func(context.Context) error { return nil }
		syncNativeChatRolesFn = func(context.Context, string) error { return nil }
		resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
			if runtimeExists {
				return boxstate.Box{Runtime: boxstate.RuntimeRunning, DiffPlan: &agentbox.DiffPlan{}}, actual, nil
			}
			return boxstate.Box{Runtime: boxstate.RuntimeMissing, DiffPlan: &agentbox.DiffPlan{NeedsCreate: true}}, agentbox.ActualState{}, nil
		}
		after, marshalErr := strictyaml.Marshal(&cfg)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		payload, marshalErr := json.Marshal(editDocument{Revision: "current", Data: after})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		var handled bool
		handled, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: cfg.Space, Args: []string{cfg.Name}, Payload: payload}, "")
		if !handled {
			t.Fatal("native edit not handled")
		}
	} else {
		lock, lockErr := agentsession.LockBox(cfg.Space, cfg.Name)
		if lockErr != nil {
			t.Fatal(lockErr)
		}
		defer lock.Release()
		membership, planErr := teamMembershipFor(t.Context(), room, &cfg, true)
		if planErr != nil {
			t.Fatal(planErr)
		}
		plan := boxChangePlan{requested: requested, runtime: boxstate.RuntimeRunning, membership: membership}
		ctx := withPreviousBoxPermissions(t.Context(), prior)
		err = applyBoxChange(ctx, lock, &out, container.New(cfg.Space), &cfg, plan, true, func() error {
			events = append(events, "save")
			if fault == "save" {
				return sentinel
			}
			if saveErr := cfg.Save(); saveErr != nil {
				return saveErr
			}
			if fault == "uncertain save" {
				return &atomicfile.CommitError{Err: sentinel}
			}
			return nil
		})
	}
	current, loadErr := store.Load()
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	saved, loadErr := agentbox.Load(cfg.Space, cfg.Name)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	member, active := activeChatMember(current, cfg.Name)
	if (fault == "success" || fault == "solo edit" || fault == "connect" || fault == "reuse" || fault == "revoked") != (err == nil) {
		t.Fatalf("err %v events %v output %s", err, events, &out)
	}
	wantMember := fault != "save" && fault != "uncertain save" && fault != "remove" && fault != "enroll" && !revoked && fault != "projection edit"
	if active != wantMember || active && member.BoxID != cfg.ID || len(current.Members) > 1 {
		t.Fatalf("membership %+v events %v", current.Members, events)
	}
	if (agentbox.Mode(saved) == agentbox.ModeTeam) != (fault != "save") {
		t.Fatalf("declaration %+v err %v output %q", saved, err, out.String())
	}
	invitations := countTeamCalls(server.callLog(), "channel_access")
	wantInvite := wantMember && fault != "publish" && fault != "roles" && !retained && !projection
	if (invitations == 1) != wantInvite || invitations > 1 {
		t.Fatalf("invites %d events %v", invitations, events)
	}
	if err != nil {
		message := err.Error()
		var want string
		switch fault {
		case "remove":
			want = "box recreate worker --space work, then yoloctl chat enroll worker --space work"
		case "allocation", "launch":
			want = "box start worker --space work"
		case "enroll":
			want = "chat enroll worker --space work"
		case "publish", "roles":
			want = "chat ensure --space work, then run yoloctl chat channel add worker '#space' --space work"
		case "refused":
			want = "chat channel add worker '#space' --space work"
		case "lost", "lost and unreadable", "observe":
			want = "inspect yoloctl box show worker --space work and yoloctl chat status --space work --json"
			if !workerEffectsUncertain(err) {
				t.Fatalf("lost uncertainty %v", err)
			}
		}
		if want != "" && !strings.Contains(message, want) {
			t.Fatalf("expected %q in %v", want, err)
		}
		if fault == "observe" && !strings.Contains(message, "member and invitation confirmed") {
			t.Fatal(message)
		}
		if fault == "refused" && !strings.Contains(message, "default invitation was refused") {
			t.Fatal(message)
		}
		if fault == "publish" && !strings.Contains(message, "default invitation was not attempted") {
			t.Fatal(message)
		}
		if strings.HasPrefix(fault, "lost") && !strings.Contains(message, "default invitation outcome is unknown") {
			t.Fatal(message)
		}
		if fault == "permission edit" {
			if !errors.Is(err, sentinel) || !strings.Contains(message, "previous container may still run with the removed permission(s)") || !strings.Contains(message, "box recreate worker --space work") || strings.Contains(message, "chat enroll") || strings.Contains(message, "box reconcile") || saved.UnconfinedNetwork || !actual.UnconfinedNetwork || !runtimeExists || !slices.Equal(events, []string{"save"}) || current.Generation != room.Generation || current.Members[0].ID != room.Members[0].ID {
				t.Fatalf("permission recovery %v events %v room %+v", err, events, current.Members)
			}
		}
		if projection {
			var savedErr *agentbox.SavedDeclarationError
			if !errors.As(err, &savedErr) || !strings.Contains(message, "box reconcile worker --space work --rebuild") || strings.Contains(message, "chat enroll worker --space work") != (fault == "projection edit") || runtimeExists || len(events) != 0 || current.Generation != room.Generation || !strings.Contains(out.String(), "declaration done, membership saved skipped, membership applied skipped, invitation skipped, container skipped, session skipped") {
				t.Fatalf("projection recovery %v events %v output %q", err, events, out.String())
			}
		}
		if fault == "uncertain save" && (strings.Contains(message, "chat enroll") || !strings.Contains(out.String(), "declaration unknown, membership saved skipped") || !workerEffectsUncertain(err)) {
			t.Fatalf("uncertain save %v out %s", err, &out)
		}
		if want != "" && strings.Contains(message, "box reconcile") {
			t.Fatal(message)
		}
		if manifest && strings.Contains(message, "box start") {
			t.Fatal(message)
		}
		if strings.HasPrefix(fault, "lost") || fault == "observe" {
			if strings.Contains(message, "previous container may still run") {
				t.Fatal(message)
			}
			for _, bad := range []string{"chat enroll", "chat channel add", "box start", "box recreate", "box reconcile"} {
				if strings.Contains(message, bad) {
					t.Fatal(message)
				}
			}
		}
	}
	if wantMember && !retained && !strings.Contains(out.String(), "membership saved done") {
		t.Fatal(out.String())
	}
	if (strings.HasPrefix(fault, "lost") && !strings.Contains(out.String(), "invitation unknown")) || (fault == "observe" && !strings.Contains(out.String(), "invitation done")) {
		t.Fatal(out.String())
	}
	if (fault == "enroll" || fault == "publish" || fault == "roles" || fault == "refused" || strings.HasPrefix(fault, "lost") || fault == "observe") && slices.Contains(events, "create") {
		t.Fatalf("allocated after failed enrollment: %v", events)
	}
	if fault == "reuse" && (!strings.Contains(out.String(), "invitation skipped") || !strings.Contains(out.String(), "listener unknown") || !strings.Contains(out.String(), "airc status space")) {
		t.Fatal(out.String())
	}
	if fault == "revoked" && (!strings.Contains(out.String(), "invitation skipped") || !strings.Contains(out.String(), "listener skipped") || strings.Contains(out.String(), "airc status space")) {
		t.Fatal(out.String())
	}
	if fault == "connect" && (!strings.Contains(out.String(), "client failed") || !strings.Contains(out.String(), "list runtime containers: fixture connect") || !strings.Contains(out.String(), "inspect yoloctl box show worker --space work and yoloctl chat status --space work --json") || strings.Contains(out.String(), "run yoloctl chat connect") || countTeamCalls(events, "connect") != 1) {
		t.Fatal(out.String(), events)
	}
	if fault == "save" || fault == "remove" {
		declaration, containerEffect := "failed", "skipped"
		wantEvents := []string{"save"}
		if fault == "remove" {
			declaration, containerEffect = "done", "failed"
			wantEvents = append(wantEvents, "remove", "close")
		}
		if !strings.Contains(out.String(), "declaration "+declaration+", membership saved skipped, membership applied skipped, invitation skipped, container "+containerEffect+", session skipped, client skipped, listener skipped") || !slices.Equal(events, wantEvents) || !runtimeExists {
			t.Fatalf("early failure output %q events %v", out.String(), events)
		}
	}
	if fault == "solo edit" {
		want := []string{"save", "remove", "close", "absence", "member write", "publication", "roles", "observe", "create", "connect", "launch"}
		if !slices.Equal(events, want) || !runtimeExists || saved.Agent != prior.Agent || !active || current.Generation != room.Generation+1 || !strings.Contains(out.String(), "declaration done, membership saved done, membership applied done, invitation done, container done, session done, client done") {
			t.Fatalf("solo edit events %v effects %q", events, out.String())
		}
	}
	if fault == "launch" && !strings.Contains(out.String(), "session failed") {
		t.Fatal(out.String())
	}

	if manifest && slices.Contains(events, "create") {
		t.Fatal(events)
	}
	if fault == "projection edit" {
		// Follow the enrollment instruction before rebuilding, with the
		// persisted team declaration and corrupt receipt still in place.
		acquireChatRuntimeLock = func(context.Context, string, bool) (func(), error) { return func() {}, nil }
		request := chatEnrollmentRequest{chatRuntimeRequest: chatRuntimeRequest{Box: saved.Name, Generation: current.Generation}, Review: &chatEnrollmentReview{DiskID: store.DiskID, RoomID: current.ID, BoxID: saved.ID}}
		payload, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		var reply bytes.Buffer
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		handled, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.enroll", Space: cfg.Space, Payload: payload}, &reply, io.Discard)
		if !handled || err != nil {
			t.Fatalf("explicit recovery: %v", err)
		}
		var enrolled chatEnrollmentReply
		if err := json.Unmarshal(reply.Bytes(), &enrolled); err != nil {
			t.Fatal(err)
		}
		room := loadRoom(t, store)
		member, active := activeChatMember(room, cfg.Name)
		if !active || len(room.Members) != 1 || member.ID != enrolled.Target.MemberID || member.BoxID != cfg.ID || enrolled.Invitations == nil || len(enrolled.Invitations.Completed) != 1 || countTeamCalls(server.callLog(), "channel_access") != 1 || runtimeExists || slices.Contains(events, "launch") {
			t.Fatalf("registration recovery %+v events %v", room.Members, events)
		}
	}

	if fault == "publish" || fault == "roles" {
		if strings.Count(err.Error(), "yoloctl chat ensure") != 1 || !strings.Contains(out.String(), "invitation skipped") {
			t.Fatalf("err %v output %s", err, &out)
		}
		// Follow the reported steps after fixing publication. The actual
		// channel mutation addresses the same durable member, one time.
		fault = "recovered"
		if err := publishChatMembership(t.Context(), store, current, nil); err != nil {
			t.Fatal(err)
		}
		if err := synchronizeChatRolesFn(t.Context(), store.Space, store, nil, io.Discard); err != nil {
			t.Fatal(err)
		}
		ch := current.ChannelCatalog()[0]
		inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{cfg.Name: cfg.ID}, Runtime: map[string]bool{}}
		outcome, err := applyLiveChannelAccess(t.Context(), store, current, "chat.channel.add", chatChannelRequest{RoomID: current.ID, DiskID: current.DiskID, Generation: current.Generation, ChannelID: ch.ID, AIRCID: ch.AIRCID, MemberID: member.ID, BoxID: cfg.ID}, inventory, nil)
		if err != nil || outcome == nil || outcome.State != "applied" {
			t.Fatalf("recovery %+v %v", outcome, err)
		}
		after := loadRoom(t, store)
		if len(after.Members) != 1 || after.Members[0].ID != member.ID || after.Generation != current.Generation {
			t.Fatalf("recovery altered membership %+v", after.Members)
		}
		if got := countTeamCalls(server.callLog(), "channel_access"); got != 1 {
			t.Fatalf("recovery issued %d invitation writes", got)
		}
	}

}

func TestTeamLeaveRecoveryAndReentry(t *testing.T) {
	const marker = "YOLOCTL_TEST_TEAM_LEAVE_FAULT"
	fault := os.Getenv(marker)
	if fault == "" {
		for _, name := range []string{"success", "revoke publication", "save", "projection"} {
			t.Run(name, func(t *testing.T) {
				child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTeamLeaveRecoveryAndReentry$")
				child.Env = append(os.Environ(), marker+"="+name)
				if raw, err := child.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, raw)
				}
			})
		}
		return
	}
	store, room := liveAccessRoomFixture(t, true)
	store.Space = "work"
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(store.Disk)
	prior := &agentbox.Config{Name: "worker", ID: agentbox.NewIdentity(), Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Features: []string{"yolo.team"}, Workdir: agentbox.NewEphemeralWorkdir("worker")}
	if err := prior.Save(); err != nil {
		t.Fatal(err)
	}
	inventory := managedchat.Inventory{Complete: true, Declarations: map[string]string{prior.Name: prior.ID}, Runtime: map[string]bool{}}
	room, err := store.Enroll(managedchat.Box{Name: prior.Name, ID: prior.ID}, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Render(room); err != nil {
		t.Fatal(err)
	}
	member, ok := activeChatMember(room, prior.Name)
	if !ok {
		t.Fatal("fixture member missing")
	}
	cfg := *prior
	if fault == "projection" {
		// Removing team while keeping explicit chat tools writes the declaration
		// before refreshing the corrupt Codex projection receipt.
		cfg.Features = []string{"yolo.chat.skill"}
		path := filepath.Join(store.Disk, "config", "state", "boxes", cfg.Name+".codex-model-resolution.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("malformed"), 0600); err != nil {
			t.Fatal(err)
		}
	} else {
		cfg.Agent, cfg.Account = "none", "none"
	}
	requested, err := agentbox.PlanChange(prior, &cfg, agentbox.PromptRecord{})
	if err != nil || requested.Mode != agentbox.ModeLeaveTeam {
		t.Fatalf("plan %+v %v", requested, err)
	}
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: store.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
		}
	}
	sentinel := errors.New("fixture " + fault)
	var events []string
	applyManagedMembershipFn = func(_ context.Context, _ managedchat.Store, current *managedchat.Room, _ managedchat.Rendered, _ []boxstate.Box) error {
		events = append(events, "revoke publication")
		revoked, err := current.RevokeTarget(member.ID)
		if err != nil || !revoked.Revoked {
			t.Fatal("publication did not follow revocation", err)
		}
		old, err := agentbox.Load(cfg.Space, cfg.Name)
		if err != nil || agentbox.Mode(old) != agentbox.ModeTeam {
			t.Fatal("declaration changed before revocation", err)
		}
		if fault == "revoke publication" {
			return sentinel
		}
		return nil
	}
	setReconcile = func(ctx context.Context, _ *agentsession.BoxLock, _ io.Writer, _ *container.Client, next *agentbox.Config, _ string) error {
		events = append(events, "replacement")
		if _, m := agentbox.ChatParticipantIdentity(next); m != "" {
			t.Fatal("revoked member in replacement")
		}
		if next.HasAgent() {
			t.Fatal("agentless destination acquired agent launch")
		}
		teamOutcome(ctx).container(nil)
		return nil
	}
	membership, err := teamMembershipFor(t.Context(), room, &cfg, false)
	if err != nil || membership.Revoke != member.ID {
		t.Fatalf("membership %+v %v", membership, err)
	}
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	plan := boxChangePlan{requested: requested, runtime: boxstate.RuntimeRunning, membership: membership}
	err = applyBoxChange(t.Context(), nil, &out, container.New(cfg.Space), &cfg, plan, true, func() error {
		events = append(events, "save")
		if fault == "save" {
			return sentinel
		}
		return cfg.Save()
	})
	current := loadRoom(t, store)
	revoked, readErr := current.RevokeTarget(member.ID)
	if readErr != nil || !revoked.Revoked {
		t.Fatalf("member was not revoked: %+v %v", revoked, readErr)
	}
	saved, readErr := agentbox.Load(cfg.Space, cfg.Name)
	if readErr != nil {
		t.Fatal(readErr)
	}
	switch fault {
	case "success":
		if err != nil || agentbox.Mode(saved) != "" || !slices.Equal(events, []string{"revoke publication", "save", "replacement"}) {
			t.Fatalf("events %v err %v mode %s", events, err, agentbox.Mode(saved))
		}
	case "save":
		if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "saving the solo declaration failed") || !strings.Contains(err.Error(), "repeat this command") || agentbox.Mode(saved) != agentbox.ModeTeam || !strings.Contains(out.String(), "declaration failed") {
			t.Fatalf("err %v, output %s", err, &out)
		}
	case "revoke publication":
		if !errors.Is(err, sentinel) || !workerEffectsUncertain(err) || agentbox.Mode(saved) != agentbox.ModeTeam || !slices.Equal(events, []string{"revoke publication"}) || !strings.Contains(out.String(), "declaration skipped, membership saved done, membership applied unknown") {
			t.Fatalf("events %v err %v, output %s", events, err, &out)
		}
	case "projection":
		var committed *agentbox.SavedDeclarationError
		if !errors.As(err, &committed) || agentbox.Mode(saved) != agentbox.ModeSolo || !strings.Contains(err.Error(), "Could not verify the Codex requirements") || strings.Contains(err.Error(), "saving the solo declaration failed") || !strings.Contains(out.String(), "declaration done, membership saved done, membership applied done") {
			t.Fatalf("err %v, output %s", err, &out)
		}
	}
	if fault != "success" && slices.Contains(events, "replacement") {
		t.Fatalf("replacement after failure: %v", events)
	}
	if fault == "success" {
		// Switching back through the same apply path keeps the revoked identity.
		again, err := teamMembershipFor(t.Context(), current, prior, true)
		if err != nil || !again.RevokedOnly || again.Enroll {
			t.Fatalf("reentry %+v %v", again, err)
		}
		change, err := agentbox.PlanChange(&cfg, prior, agentbox.PromptRecord{})
		if err != nil {
			t.Fatal(err)
		}
		out.Reset()
		plan = boxChangePlan{requested: change, runtime: boxstate.RuntimeMissing, membership: again}
		if err := applyBoxChange(t.Context(), nil, &out, container.New(cfg.Space), prior, plan, true, prior.Save); err != nil {
			t.Fatal(err)
		}
		after := loadRoom(t, store)
		if after.Generation != current.Generation || len(after.Members) != 1 || !after.Members[0].Revoked || !strings.Contains(out.String(), "stays unenrolled") {
			t.Fatalf("regrant: %+v %s", after.Members, &out)
		}
	}
}
