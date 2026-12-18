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
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

func TestTeamMembershipModeSwitchIdentity(t *testing.T) {
	cfg := &agentbox.Config{Name: "worker", ID: "box-id", Space: "work", Agent: "codex"}
	room := &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: cfg.ID, ID: "new-member", Revoked: true}}}
	for _, c := range []struct {
		name                       string
		room                       *managedchat.Room
		entering                   bool
		enroll, revoked, needsRoom bool
		revoke                     string
		fail                       bool
	}{
		{name: "new room", entering: true, needsRoom: true},
		{name: "absent membership", room: &managedchat.Room{}, entering: true, enroll: true},
		{name: "previously revoked", room: room, entering: true, revoked: true},
		{name: "other old identity", room: &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: "old", Revoked: true}}}, entering: true, enroll: true},
		{name: "active", room: &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: cfg.ID, ID: "active"}}}, entering: true},
		{name: "leaving", room: &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: cfg.ID, ID: "active"}}}, revoke: "active"},
		{name: "stale name", room: &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: "other", ID: "old"}}}, entering: true, fail: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := teamMembershipFor(t.Context(), c.room, cfg, c.entering)
			if (err != nil) != c.fail || got.Enroll != c.enroll || got.RevokedOnly != c.revoked || got.NeedsRoom != c.needsRoom || got.Revoke != c.revoke {
				t.Fatalf("plan %+v, %v", got, err)
			}
		})
	}
}

func TestSavedTriggerCannotAutomaticallyEnroll(t *testing.T) {
	cfg := &agentbox.Config{Name: "worker", ID: "box-id", Space: "work", Agent: "codex"}
	ctx := controller.WithTriggerProof(t.Context(), &controller.TriggerProof{})
	for _, room := range []*managedchat.Room{nil, {}} {
		if _, err := teamMembershipFor(ctx, room, cfg, true); err == nil || err.Error() != "a saved trigger cannot enroll a box in the chat; run this command yourself" {
			t.Fatalf("trigger got %v", err)
		}
	}
	room := &managedchat.Room{Members: []managedchat.Member{{Name: cfg.Name, BoxID: cfg.ID, ID: "revoked", Revoked: true}}}
	if p, err := teamMembershipFor(ctx, room, cfg, true); err != nil || p.Enroll || !p.RevokedOnly {
		t.Fatalf("revocation must win: %+v %v", p, err)
	}
	room.Members[0].Revoked = false
	if p, err := teamMembershipFor(ctx, room, cfg, false); err != nil || p.Revoke != "revoked" {
		t.Fatalf("trigger can revoke its own member: %+v %v", p, err)
	}
}

func TestChatEnsureExpectAbsentRefusesRoomThatAppeared(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	old := nativeChatStoreFn
	t.Cleanup(func() { nativeChatStoreFn = old })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
		t.Fatal("setup began effects on the intervening room")
		return nil
	})
	raw, err := json.Marshal(chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{DefaultHuman: "person"}, ExpectAbsent: true})
	if err != nil {
		t.Fatal(err)
	}
	handled, err := runControllerChatRuntime(ctx, controller.Request{Method: "chat.ensure", Space: "work", Payload: raw}, io.Discard, io.Discard)
	if !handled || err == nil || !strings.Contains(err.Error(), "appeared while you were asked") {
		t.Fatalf("handled %v: %v", handled, err)
	}
	after, err := store.Load()
	if err != nil || !reflect.DeepEqual(before, after) || after.ID != room.ID {
		t.Fatalf("intervening room changed: %v", err)
	}
}

func TestTeamRoomBindingRejectsDifferentRoomAndDeclaration(t *testing.T) {
	cfg := &agentbox.Config{Name: "worker", ID: "box-id", Space: "work", Agent: "codex", Features: []string{"yolo.team"}}
	hash, err := enrollmentDeclarationHash(cfg)
	if err != nil {
		t.Fatal(err)
	}
	binding := &teamRoomBinding{Disk: "disk", Room: "room", Generation: 3, Declaration: hash}
	ctx := context.WithValue(t.Context(), teamBoxBindingKey{}, binding)
	room := &managedchat.Room{DiskID: "disk", ID: "room", Generation: 3}
	plan := teamMembershipPlan{Room: room, Enroll: true}
	if err := checkTeamBoxBinding(ctx, cfg, plan); err != nil {
		t.Fatal(err)
	}
	room.Generation++
	if err := checkTeamBoxBinding(ctx, cfg, plan); err == nil {
		t.Fatal("changed room generation accepted")
	}
	room.Generation--
	cfg.Role = "dev"
	if err := checkTeamBoxBinding(ctx, cfg, plan); err == nil {
		t.Fatal("changed declaration accepted")
	}
}

// The native replacement must not enroll until the retired container is
// absent. Its first allocation sees the freshly published member projection.
func TestTeamReplacementHookBindsFirstAllocation(t *testing.T) {
	const marker = "YOLOCTL_TEST_TEAM_REPLACEMENT"
	if os.Getenv(marker) != "1" {
		child := exec.Command(os.Args[0], "-test.run=^TestTeamReplacementHookBindsFirstAllocation$")
		child.Env = append(os.Environ(), marker+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(store.Disk)
	cfg := &agentbox.Config{Name: "worker", ID: agentbox.NewIdentity(), Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Features: []string{"yolo.team"}, Workdir: agentbox.NewEphemeralWorkdir("worker")}
	inventory.Declarations[cfg.Name] = cfg.ID
	agentless := *cfg
	agentless.Agent, agentless.Account = "none", "none"
	enter, err := agentbox.PlanChange(&agentless, cfg, agentbox.PromptRecord{})
	if err != nil || enter.Mode != agentbox.ModeEnterTeam {
		t.Fatalf("agentless entry plan %+v: %v", enter, err)
	}
	leave, err := agentbox.PlanChange(cfg, &agentless, agentbox.PromptRecord{})
	if err != nil || leave.Mode != agentbox.ModeLeaveTeam {
		t.Fatalf("agentless exit plan %+v: %v", leave, err)
	}
	planned, err := teamMembershipFor(t.Context(), room, cfg, true)
	if err != nil || !planned.Enroll {
		t.Fatalf("agentless entry membership %+v: %v", planned, err)
	}
	var events []string
	memberID := ""
	inner := &teamBindingApplier{fakeManagedInner: &fakeManagedInner{}, beforeCreate: func(next *agentbox.Config) {
		r, m := agentbox.ChatParticipantIdentity(next)
		if r != room.ID || m == "" || m != memberID {
			t.Fatalf("replacement projection room=%s member=%s want=%s", r, m, memberID)
		}
		events = append(events, "create")
	}}
	failedInspect := exec.Command("sh", "-c", "exit 1").Run()
	if failedInspect == nil {
		t.Fatal("fixture exit succeeded")
	}
	gone := false
	ambiguous := false
	applier := managedApplier{inner: inner, inspect: func(context.Context, string) (*container.Details, error) {
		events = append(events, "inspect")
		if ambiguous {
			return nil, errors.New("nerdctl not found")
		}
		if gone {
			return nil, fmt.Errorf("inspect %s: %w (1 errors: [no such object %s])", cfg.Name, failedInspect, cfg.Name)
		}
		return &container.Details{Name: cfg.Name}, nil
	}}
	ctx := withReplacementHook(t.Context(), func(_ context.Context, next *agentbox.Config) error {
		events = append(events, "enroll")
		saved, err := store.Enroll(managedchat.Box{Name: next.Name, ID: next.ID}, room.Generation, inventory)
		if err == nil {
			memberID = saved.Members[0].ID
		}
		return err
	})
	if err := applier.createReplacement(ctx, cfg, nil); err == nil || !slices.Equal(events, []string{"inspect"}) {
		t.Fatalf("unretired replacement events %v err %v", events, err)
	}
	events = nil
	ambiguous = true
	if err := applier.createReplacement(ctx, cfg, nil); err == nil || !slices.Equal(events, []string{"inspect"}) {
		t.Fatalf("ambiguous absence events %v err %v", events, err)
	}
	events = nil
	ambiguous = false
	gone = true
	if err := applier.createReplacement(ctx, cfg, nil); err != nil || !slices.Equal(events, []string{"inspect", "enroll", "create"}) {
		t.Fatalf("replacement events %v err %v", events, err)
	}
	current, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	exit, err := teamMembershipFor(t.Context(), current, &agentless, false)
	if err != nil || exit.Revoke != memberID {
		t.Fatalf("agentless exit membership %+v: %v", exit, err)
	}
	current, err = store.RevokeByID(memberID, current.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	again, err := teamMembershipFor(t.Context(), current, cfg, true)
	if err != nil || !again.RevokedOnly || again.Enroll {
		t.Fatalf("reentry restored revoked member: %+v %v", again, err)
	}
}

type teamBindingApplier struct {
	*fakeManagedInner
	beforeCreate func(*agentbox.Config)
}

func (a *teamBindingApplier) Create(_ context.Context, cfg *agentbox.Config, _ []byte) error {
	a.beforeCreate(cfg)
	return nil
}

func TestHostTeamSetupQuestionFollowsReview(t *testing.T) {
	for _, tc := range []struct {
		name, answer     string
		changed, invalid bool
		wantCalls        int
	}{
		{name: "approve", answer: "y\n", wantCalls: 2},
		{name: "decline", answer: "n\n", wantCalls: 1},
		{name: "invalid box", answer: "y\n", invalid: true, wantCalls: 1},
		{name: "room appeared", answer: "y\n", changed: true, wantCalls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			master, slave, err := pty.Open()
			if err != nil {
				t.Skip(err)
			}
			defer func() { _ = master.Close() }()
			defer func() { _ = slave.Close() }()
			if _, err := io.WriteString(master, tc.answer); err != nil {
				t.Fatal(err)
			}
			var notice bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetIn(slave)
			cmd.SetOut(slave)
			cmd.SetErr(&notice)
			disk, room := managedchat.NewID(), managedchat.NewID()
			calls := 0
			target := controllerTarget{Space: "work", DiskID: disk, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
				calls++
				switch req.Method {
				case "box.create-team-preview":
					if tc.invalid {
						return errors.New("invalid box settings")
					}
					return json.NewEncoder(streams.Out).Encode(teamBoxReview{NeedsRoom: true, Declaration: "reviewed-hash", Box: "worker"})
				case "chat.ensure":
					var input chatEnsurePayload
					if json.Unmarshal(req.Payload, &input) != nil || !input.ExpectAbsent {
						t.Fatalf("room setup lacked absent expectation: %s", req.Payload)
					}
					if tc.changed {
						return errors.New("a chat room for this space appeared while you were asked")
					}
					return json.NewEncoder(streams.Out).Encode(managedchat.Status{Room: &managedchat.Room{ID: room, DiskID: disk, Generation: 3}, RuntimeApplied: true, ServerReady: true})
				default:
					t.Fatalf("unexpected method %s", req.Method)
					return nil
				}
			}}
			req := controller.Request{ID: "fixture-request-1234", Method: "box.create", Space: "work", Args: []string{"worker"}, Dash: -1}
			err = reviewTeamBoxSetup(cmd, target, &req)
			success := tc.answer == "y\n" && !tc.changed && !tc.invalid
			if (err == nil) != success || calls != tc.wantCalls {
				t.Fatalf("calls %d, err %v, notice %q", calls, err, notice.String())
			}
			if tc.invalid && strings.Contains(notice.String(), "Start managed chat") {
				t.Fatal("asked about an invalid box")
			}
			if success {
				var binding teamRoomBinding
				if len(req.Flags[teamRoomBindingFlag]) != 1 || json.Unmarshal([]byte(req.Flags[teamRoomBindingFlag][0]), &binding) != nil || binding.Disk != disk || binding.Room != room || binding.Generation != 3 || binding.Declaration != "reviewed-hash" {
					t.Fatalf("binding %+v", binding)
				}
			} else if len(req.Flags[teamRoomBindingFlag]) != 0 {
				t.Fatal("refused setup authorized the box request")
			}
		})
	}
}
