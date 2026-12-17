package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
)

func TestChatAccessUpgradeProofAdvancesOnlyItsApprovedRoomGeneration(t *testing.T) {
	room, disk := managedchat.NewID(), managedchat.NewID()
	approved := chatDataUpgradePlan{Disk: disk, Room: room, RoomGeneration: 7}
	for _, tc := range []struct {
		name  string
		proof chatAccessUpgradeProof
		want  uint64
	}{
		{"own switch", chatAccessUpgradeProof{Room: room, Disk: disk, From: 7, To: 8}, 8},
		{"different disk", chatAccessUpgradeProof{Room: room, Disk: managedchat.NewID(), From: 7, To: 8}, 7},
		{"different room", chatAccessUpgradeProof{Room: managedchat.NewID(), Disk: disk, From: 7, To: 8}, 7},
		{"later generation", chatAccessUpgradeProof{Room: room, Disk: disk, From: 7, To: 9}, 7},
		{"different source", chatAccessUpgradeProof{Room: room, Disk: disk, From: 8, To: 9}, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.proof.advanceApproval(approved)
			if got.RoomGeneration != tc.want || got.Room != approved.Room || got.Disk != approved.Disk {
				t.Fatalf("wrong approved transition: %+v", got)
			}
		})
	}
}

func TestChatAccessUpgradeBlocksVMOffersWhileArchiveStatusIsLost(t *testing.T) {
	for _, route := range []struct {
		name          string
		compatibility bool
		backend       managedchat.ServerBackend
	}{
		{name: "VM comparison", backend: managedchat.ServerBackendVM},
		{name: "compatibility repair", compatibility: true, backend: managedchat.ServerBackendVM},
	} {
		for _, atRecheck := range []bool{false, true} {
			phase := "initial preview"
			if atRecheck {
				phase = "locked recheck"
			}
			t.Run(route.name+"/"+phase, func(t *testing.T) {
				boot := retainedUpgradeFixture(t, "firecracker", false)
				controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
					return vmhost.Instance{Status: "Running"}, true, nil
				}
				store, inventory := roomRuntimeFixture(t)
				store.DiskID = boot.DiskID
				room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: route.backend}, inventory)
				if err != nil {
					t.Fatal(err)
				}
				room, err = store.CreateChannel(room.ID, "#build", room.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
				channel := room.ChannelCatalog()[1]
				fake := &fakeChatControl{features: append(slices.Clone(deleteFeatures), "channel-archive-reload"),
					channelID: "5828f45c-8d70-4ecd-83e4-73a24efd1c23", channelState: "active", loseArchiveStatus: true}
				fake.applied, err = store.Render(room)
				if err != nil {
					t.Fatal(err)
				}
				control := fake.serve(t, store)
				archive := func() {
					t.Helper()
					input := chatChannelRequest{RoomID: room.ID, ChannelID: channel.ID, Generation: room.Generation}
					changed, err := mutateChatChannels(t.Context(), "chat.channel.archive", input, store, inventory, room, control)
					var pending *publicationPending
					if !changed || !errors.As(err, &pending) {
						t.Fatalf("committed archive did not remain pending: %v, %v", changed, err)
					}
				}
				previousProbe := probeRetainedChatWriter
				t.Cleanup(func() { probeRetainedChatWriter = previousProbe })
				probeRetainedChatWriter = func(_ context.Context, _ *managedchat.Room, fact *retainedChatRoom) error {
					fact.Writer = "retained-fixture-writer"
					return nil
				}
				readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, _ *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
					return collectRetainedChatInventory(ctx, store, chatUpgradeInventoryRequest{Participants: participants})
				}
				removals := 0
				archiveAtRecheck := atRecheck
				recreateCompatibleSpace = func(cmd *cobra.Command, current *spaceconfig.Bootstrap) error {
					unlock, err := spacelock.Acquire(cmd.Context(), current.Name, true)
					if err != nil {
						return err
					}
					defer unlock()
					if archiveAtRecheck {
						archive()
						archiveAtRecheck = false
					}
					if err := verifyChatDataBeforeVMRemoval(cmd.Context(), current, io.Discard); err != nil {
						return err
					}
					removals++
					return nil
				}
				offer := func() error {
					t.Helper()
					ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, &retainedChatReader{})
					cmd := &cobra.Command{Use: "upgrade"}
					cmd.SetContext(ctx)
					if !route.compatibility {
						cmd.SetIn(strings.NewReader("y\n"))
						cmd.SetErr(io.Discard)
						_, _, err := askSpaceUpgradeVM(cmd, boot, spaceVMReplacementFor(boot, "fixture replacement"), spaceUpgradeVMResult{})
						return err
					}
					master, terminal, err := pty.Open()
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = master.Close(); _ = terminal.Close() }()
					if _, err := io.WriteString(master, "y\n"); err != nil {
						t.Fatal(err)
					}
					cmd.SetIn(terminal)
					cmd.SetErr(terminal)
					return offerSpaceVMRecreate(cmd, boot, &spaceVMCompatibilityError{})
				}
				if !atRecheck {
					archive()
				}
				if err := offer(); err == nil || !strings.Contains(err.Error(), "chat ensure --space "+boot.Name) || removals != 0 {
					t.Fatalf("unresolved archive reached removal: %v, removals=%d", err, removals)
				}
				saved, err := store.Load()
				if err != nil || !saved.ChannelLifecyclePending || saved.ChannelLifecycle == nil || saved.ChannelLifecycle.AIRCID != fake.channelID {
					t.Fatalf("archive identity lost: %v, %v", saved, err)
				}
				applied, err := control.Call(t.Context(), "status")
				if err != nil {
					t.Fatal(err)
				}
				want, err := store.Expected(saved)
				if err != nil {
					t.Fatal(err)
				}
				if err := reconcileChatChannelLifecycle(t.Context(), store, saved, control, applied, want, true); err != nil {
					t.Fatal(err)
				}
				if err := offer(); err != nil || removals != 1 {
					t.Fatalf("the verified archive blocked the next upgrade: %v, removals=%d", err, removals)
				}
				if calls := fake.callLog(); !slices.Equal(calls, []string{"status", "channel_status", "reload", "status", "status", "channel_status"}) {
					t.Fatalf("archive was not observed on the original writer exactly once: %v", calls)
				}
			})
		}
	}
}

func TestContinuingChatServiceNeedsUpgradeBeforeEnsureOrRestart(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Render(room); err != nil {
		t.Fatal(err)
	}
	before := serverConfigBytes(t, store, room)
	base, _ := layout.ChatRoomRelative(room.ID)
	database := filepath.Join(store.Disk, base, "server/data", managedchat.ServerDatabaseFile)
	const oldDatabase = "fixture predecessor database"
	if err := os.WriteFile(database, []byte(oldDatabase), 0600); err != nil {
		t.Fatal(err)
	}
	previousObserve, previousRestart := observeEnsureChatService, chatRestartFn
	t.Cleanup(func() { observeEnsureChatService, chatRestartFn = previousObserve, previousRestart })
	observeEnsureChatService = func(context.Context, *container.Client, *managedchat.Room) (vmwire.UnitProcess, error) {
		return vmwire.UnitProcess{State: "inactive"}, nil
	}
	chatRestartFn.resolve = func(context.Context, string) ([]boxstate.Box, error) {
		return nil, nil
	}
	chatRestartFn.support = func(context.Context, string, managedchat.Store, *managedchat.Room) (managedchat.ServerBackend, error) {
		t.Fatal("restart reached service preflight without the upgrade")
		return "", nil
	}
	check := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "yoloctl space upgrade work") {
			t.Fatalf("missing upgrade remedy: %v", err)
		}
	}
	check(ensureManagedChatService(t.Context(), "work", store, room, nil))
	check(restartManagedChatService(t.Context(), "work", store, io.Discard, io.Discard, nil))
	if now := serverConfigBytes(t, store, room); !bytes.Equal(before, now) {
		t.Fatal("a refused start changed the predecessor configuration")
	}
	if current, err := os.ReadFile(database); err != nil || string(current) != oldDatabase {
		t.Fatalf("a refused start changed the predecessor database: %v", err)
	}

	same := withBackedUpChatAccess(t.Context(), room)
	if err := requireChatBackupBeforeStart(same, "work", room); err != nil {
		t.Fatal(err)
	}
	different := *room
	different.Generation++
	check(requireChatBackupBeforeStart(same, "work", &different))
	independent := *room
	independent.Generation = 1
	if err := requireChatBackupBeforeStart(t.Context(), "work", &independent); err != nil {
		t.Fatalf("independent import was sent to space upgrade: %v", err)
	}
	fresh := *room
	fresh.Schema = managedchat.LiveAccessRoomSchema
	if err := requireChatBackupBeforeStart(t.Context(), "work", &fresh); err != nil {
		t.Fatalf("fresh room was sent to space upgrade: %v", err)
	}
}

func TestColdLegacyChatEnsureRefusesBeforePublishingConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limit     int
		savedRole bool
	}{
		{name: "missing channel operator", savedRole: true},
		{name: "changed upload limit", limit: vmwire.ChatArtifactLimit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shortYoloctlHome(t)
			const space = "work"
			store, inventory := roomRuntimeFixture(t)
			room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			var operator *agentbox.Config
			if tc.savedRole {
				operator = &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "worker", ID: managedchat.NewID(),
					Space: space, Agent: "none", Account: "none", Image: defaultAgentboxImage,
					Workdir: agentbox.NewEphemeralWorkdir("worker"), Features: []string{"yolo.chat.skill"}}
				decl, err := layout.BoxPath(space, operator.Name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(decl), 0700); err != nil {
					t.Fatal(err)
				}
				if err := operator.Save(); err != nil {
					t.Fatal(err)
				}
				inventory.Declarations[operator.Name] = operator.ID
				room, err = store.Enroll(managedchat.Box{Name: operator.Name, ID: operator.ID}, room.Generation, inventory)
				if err != nil {
					t.Fatal(err)
				}
				room, err = store.SetOperators(map[string]bool{room.Members[0].ID: true}, room.Generation, inventory)
				if err != nil || !room.Members[0].ChannelOperator {
					t.Fatalf("fixture lacked the saved role: %v", err)
				}
			}
			if _, err := store.Render(room); err != nil {
				t.Fatal(err)
			}
			manifest, err := store.VerifiedManifest()
			if err != nil {
				t.Fatal(err)
			}
			config := serverConfigBytes(t, store, room)
			base, _ := layout.ChatRoomRelative(room.ID)
			database := filepath.Join(store.Disk, base, "server/data", managedchat.ServerDatabaseFile)
			const oldDatabase = "fixture predecessor database"
			if err := os.WriteFile(database, []byte(oldDatabase), 0600); err != nil {
				t.Fatal(err)
			}
			oldStore, oldResolver, oldObserve, oldSync := nativeChatStoreFn, newBoxStateResolver, observeEnsureChatService, synchronizeChatRolesFn
			t.Cleanup(func() {
				nativeChatStoreFn, newBoxStateResolver, observeEnsureChatService, synchronizeChatRolesFn = oldStore, oldResolver, oldObserve, oldSync
			})
			nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
			var missingOperator bool
			newBoxStateResolver = func() boxstate.Resolver {
				return boxstate.Resolver{
					ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
						return []vmhost.Instance{{Name: space, Status: "Running"}}, nil
					},
					ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
					Each: func(_ context.Context, box boxstate.Box) {
						if operator != nil && box.Name == operator.Name && box.Config != nil && box.Config.ID == operator.ID {
							missingOperator = box.Runtime == boxstate.RuntimeMissing && box.Container == nil
						}
					},
				}
			}
			var probes, effects, roleWrites int
			observeEnsureChatService = func(ctx context.Context, _ *container.Client, before *managedchat.Room) (vmwire.UnitProcess, error) {
				probes++
				if before.ID != room.ID || before.Generation != room.Generation {
					t.Fatalf("the writer check followed a save: %+v", before)
				}
				if release, err := spacelock.TryAcquire(ctx, space, true); !errors.Is(err, spacelock.ErrBusy) {
					if release != nil {
						release()
					}
					t.Fatalf("the writer check lacked the space lock: %v", err)
				}
				return vmwire.UnitProcess{State: "inactive"}, nil
			}
			synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error {
				roleWrites++
				return nil
			}
			ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
				effects++
				return nil
			})
			payload, err := json.Marshal(chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{ArtifactMaxBytes: tc.limit}})
			if err != nil {
				t.Fatal(err)
			}
			handled, err := runControllerChatRuntime(ctx, controller.Request{Space: space, Method: "chat.ensure", Payload: payload}, io.Discard, io.Discard)
			if !handled || err == nil || !strings.Contains(err.Error(), "yoloctl space upgrade "+space) {
				t.Fatalf("unexpected ensure result: %v, %v", handled, err)
			}
			wantProbes := 1
			if tc.limit != 0 {
				wantProbes = 0
			}
			if probes != wantProbes || effects != 0 || roleWrites != 0 || tc.savedRole && !missingOperator {
				t.Fatalf("ensure reached a write or missed the fixture: probes=%d effects=%d role writes=%d missing=%v",
					probes, effects, roleWrites, missingOperator)
			}
			if current, err := store.VerifiedManifest(); err != nil || !bytes.Equal(current, manifest) {
				t.Fatalf("ensure changed the ledger: %v", err)
			}
			if !bytes.Equal(serverConfigBytes(t, store, room), config) {
				t.Fatal("ensure changed the server configuration")
			}
			if current, err := os.ReadFile(database); err != nil || string(current) != oldDatabase {
				t.Fatalf("ensure changed the database: %v", err)
			}
		})
	}
}
