package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

func TestSpaceUpgradeChatDataPlanDistinguishesAbsenceFromUnverifiedRuntime(t *testing.T) {
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
	member := managedchat.Member{ID: managedchat.NewID(), Name: "worker", BoxID: managedchat.NewID()}
	room := &managedchat.Room{ID: managedchat.NewID(), DiskID: boot.DiskID, Generation: 7, Prepared: true, RuntimeEnabled: true, Members: []managedchat.Member{member}}
	containerID := strings.Repeat("a", 64)
	legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: member.Name, ID: member.BoxID, SessionCommand: []string{"my-service"}}
	row := controllerBoxView{
		State:  boxstate.Box{Name: member.Name, Runtime: boxstate.RuntimeRunning, Session: boxstate.SessionInfo{State: boxstate.SessionExited}},
		Config: cfg, Container: &container.Container{ID: containerID[:12], Name: member.Name},
	}
	report := inspectReport{Runtime: &inspectRuntime{
		Running: true, Labels: map[string]string{
			managedchat.RoomLabel: room.ID, managedchat.BoxLabel: member.BoxID, managedchat.MemberLabel: member.ID,
		},
		Mounts: []inspectMount{{Source: filepath.Join(layout.AccountDiskMount(boot.DiskID), legacy), Destination: managedchat.IdentityMount, ReadOnly: true}},
	}}
	var inspectErr error
	var inspected bool
	var members []managedchat.MemberStatus
	previous := callControllerView
	t.Cleanup(func() { callControllerView = previous })
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, request controller.Request, streams controller.ClientIO) error {
		out := json.NewEncoder(streams.Out)
		switch request.Method {
		case "chat.status":
			return out.Encode(managedchat.Status{Room: room, Members: members})
		case "box.inventory":
			return out.Encode([]controllerBoxView{row})
		case boxDriftMethod:
			return out.Encode([]boxDriftView{{Name: member.Name, Upgrade: &upgradeTarget{Run: container.Run{ID: containerID, StartedAt: "original run"}, Running: report.Runtime.Running}}})
		case "box.inspect":
			inspected = true
			if inspectErr != nil {
				return inspectErr
			}
			return out.Encode(report)
		default:
			t.Fatalf("unexpected migration planning request %s", request.Method)
			return nil
		}
	}
	plan, err := readChatDataUpgradePlan(t.Context(), boot, io.Discard, chatDataUpgradePlan{})
	if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Run.ID != containerID || !plan.Targets[0].Running || !inspected {
		t.Fatalf("legacy runtime plan: %+v, %v", plan, err)
	}
	if plan.Targets[0].Workload {
		t.Fatal("an ended session_command was planned to run again")
	}
	row.State.Session.State = boxstate.SessionRunning
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, chatDataUpgradePlan{})
	if err != nil || len(plan.Targets) != 1 || !plan.Targets[0].Workload {
		t.Fatalf("running session_command plan: %+v, %v", plan, err)
	}
	approved := plan
	bound := &container.Details{ID: containerID, Running: true, StartedAt: "original run"}
	if err := checkChatDataUpgradeRuntime(approved.Targets[0], bound); err != nil {
		t.Fatalf("worker rejected the unchanged released runtime: %v", err)
	}
	bound.ID = strings.Repeat("b", 64)
	if err := checkChatDataUpgradeRuntime(approved.Targets[0], bound); err == nil {
		t.Fatal("worker accepted a replacement container")
	}
	inspectErr = errors.New("unavailable inspection")
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, chatDataUpgradePlan{})
	if !errors.Is(err, inspectErr) || len(plan.Targets) != 0 {
		t.Fatalf("failed inspection authorized a move: %+v, %v", plan, err)
	}
	inspectErr, inspected = nil, false
	row.State.Runtime, row.Container = boxstate.RuntimeMissing, nil
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, chatDataUpgradePlan{})
	if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Run.ID != "" || plan.Targets[0].Running || inspected {
		t.Fatalf("authoritatively absent member plan: %+v, %v", plan, err)
	}
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || approved.covers(plan) || len(plan.Targets) != 1 || plan.Targets[0].Retired || plan.Targets[0].Running || plan.Targets[0].Run.ID != "" {
		t.Fatalf("unexplained disappearance reused running consent: %+v, %v", plan, err)
	}
	retired := approved.Targets[0]
	proof := approved.retirement(retired)
	members = []managedchat.MemberStatus{{ID: member.ID, UpgradeRetirement: &proof}}
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	retired.Retired = true
	if err != nil || !approved.covers(plan) || len(plan.Targets) != 1 || plan.Targets[0] != retired {
		t.Fatalf("verified retirement lost the approved running intent: %+v, %v", plan, err)
	}
	proof.Run.StartedAt = "another run"
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || approved.covers(plan) || len(plan.Targets) != 1 || plan.Targets[0].Running {
		t.Fatalf("retry reused proof for another run: %+v, %v", plan, err)
	}
	room.Members[0].ID = managedchat.NewID()
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || approved.covers(plan) || len(plan.Targets) != 1 || plan.Targets[0].Member != room.Members[0].ID || plan.Targets[0].Running {
		t.Fatalf("retry used the superseded member or its consent: %+v, %v", plan, err)
	}
}

func TestSpaceUpgradeChatDataRejectsAStopDuringConsent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	member := managedchat.Member{ID: managedchat.NewID(), Name: "worker", BoxID: managedchat.NewID()}
	room := &managedchat.Room{ID: managedchat.NewID(), DiskID: boot.DiskID, Generation: 7, Prepared: true, RuntimeEnabled: true, Members: []managedchat.Member{member}}
	legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	previousView, previousInteractive := callControllerView, spaceUpgradeVMInteractive
	t.Cleanup(func() { callControllerView, spaceUpgradeVMInteractive = previousView, previousInteractive })
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	reads := 0
	fullID := strings.Repeat("a", 64)
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, request controller.Request, streams controller.ClientIO) error {
		out := json.NewEncoder(streams.Out)
		status := boxstate.RuntimeRunning
		if reads > 1 {
			status = boxstate.RuntimeStopped
		}
		switch request.Method {
		case "chat.status":
			reads++
			return out.Encode(managedchat.Status{Room: room})
		case "box.inventory":
			return out.Encode([]controllerBoxView{{State: boxstate.Box{Name: member.Name, Runtime: status}, Config: &agentbox.Config{ID: member.BoxID}, Container: &container.Container{ID: fullID}}})
		case "box.inspect":
			return out.Encode(inspectReport{Runtime: &inspectRuntime{Running: status == boxstate.RuntimeRunning,
				Labels: map[string]string{managedchat.RoomLabel: room.ID, managedchat.BoxLabel: member.BoxID, managedchat.MemberLabel: member.ID},
				Mounts: []inspectMount{{Source: filepath.Join(layout.AccountDiskMount(boot.DiskID), legacy), Destination: managedchat.IdentityMount, ReadOnly: true}}}})
		case boxDriftMethod:
			return out.Encode([]boxDriftView{{Name: member.Name, Upgrade: &upgradeTarget{Run: container.Run{ID: fullID, StartedAt: "original run"}, Running: status == boxstate.RuntimeRunning}}})
		default:
			t.Fatalf("unexpected planning request %s", request.Method)
			return nil
		}
	}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader("y\n"))
	cmd.SetErr(io.Discard)
	if _, err := prepareChatDataUpgrade(cmd, boot); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("approval ignored a participant stopped during consent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, chatDataUpgradeCheckpoint)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a stale consent checkpoint was saved: %v", err)
	}
}

func TestSpaceUpgradeChatDataRechecksAfterImagePreparation(t *testing.T) {
	boot := imageUpdateFixture(t)
	approved := chatDataUpgradePlan{Disk: boot.DiskID, Room: managedchat.NewID(), Targets: []chatDataUpgradeTarget{{Box: "worker", Running: true}}}
	ctx := context.WithValue(t.Context(), chatDataUpgradeApproval{}, approved)
	previousView := callControllerView
	t.Cleanup(func() { callControllerView = previousView })
	imageReady := false
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, request controller.Request, streams controller.ClientIO) error {
		if !imageReady || request.Method != "chat.status" {
			t.Fatalf("unexpected old deployment check: prepared=%v method=%s", imageReady, request.Method)
		}
		return json.NewEncoder(streams.Out).Encode(managedchat.Status{})
	}
	err := replaceSpaceImage(ctx, boot, "", false, "candidate", io.Discard, imageUpdateOps{
		resolve: func(context.Context, string, string) (string, error) {
			imageReady = true
			return filepath.Join(t.TempDir(), "image"), nil
		},
		save: func(*spaceconfig.Bootstrap) error {
			t.Fatal("replacement checkpoint was saved after the approved room changed")
			return nil
		},
		remove: func(context.Context, string, io.Writer) error {
			t.Fatal("VM was removed with stale participant consent")
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "changed") || boot.ImageUpdate != nil {
		t.Fatalf("changed plan did not leave the old VM available: %v", err)
	}
}

func TestChatDataUpgradeWorkerRequiresRetirementProofForMissingRuntime(t *testing.T) {
	plan := chatDataUpgradePlan{Room: managedchat.NewID(), Disk: managedchat.NewID()}
	target := chatDataUpgradeTarget{
		Box: "worker", BoxID: managedchat.NewID(), Member: managedchat.NewID(), Running: true,
		Run: container.Run{ID: strings.Repeat("a", 64), StartedAt: "original run", PID: 123},
	}
	retirements := managedchat.UpgradeRetirements{Dir: t.TempDir()}
	if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err == nil {
		t.Fatal("worker accepted a runtime that disappeared after planning")
	}
	target.Retired = true
	if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err == nil {
		t.Fatal("worker treated the host's retired bit as proof")
	}
	if err := retirements.Record(plan.retirement(target)); err != nil {
		t.Fatal(err)
	}
	if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err != nil {
		t.Fatalf("worker rejected the verified retirement: %v", err)
	}
	unrelatedVM := managedchat.UpgradeRetirements{Dir: t.TempDir()}
	if err := checkMissingChatDataUpgradeRuntime(plan, target, unrelatedVM); err == nil {
		t.Fatal("worker reused the retirement on an independent same-disk VM")
	}
	if err := retirements.Forget(target.BoxID); err != nil {
		t.Fatal(err)
	}
	if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err == nil {
		t.Fatal("worker reused a consumed retirement")
	}
	target.Run, target.Running, target.Retired = container.Run{}, false, false
	if err := checkMissingChatDataUpgradeRuntime(plan, target, retirements); err != nil {
		t.Fatalf("worker refused a participant approved as already absent: %v", err)
	}
}

func TestSpaceUpgradeChatDataRetrySkipsCompletedStoppedMember(t *testing.T) {
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
	completed := managedchat.Member{ID: managedchat.NewID(), Name: "completed", BoxID: managedchat.NewID()}
	pending := managedchat.Member{ID: managedchat.NewID(), Name: "pending", BoxID: managedchat.NewID()}
	room := &managedchat.Room{
		ID: managedchat.NewID(), DiskID: boot.DiskID, Generation: 7, Prepared: true, RuntimeEnabled: true,
		Members: []managedchat.Member{completed, pending},
	}
	completedTarget := chatDataUpgradeTarget{
		Box: completed.Name, BoxID: completed.BoxID, Member: completed.ID,
		Run: container.Run{ID: strings.Repeat("a", 64)},
	}
	pendingTarget := chatDataUpgradeTarget{Box: pending.Name, BoxID: pending.BoxID, Member: pending.ID}
	approved := chatDataUpgradePlan{
		Room: room.ID, Disk: room.DiskID, RoomGeneration: room.Generation, Targets: []chatDataUpgradeTarget{completedTarget, pendingTarget},
	}
	status := managedchat.Status{
		Room: room, Members: []managedchat.MemberStatus{{ID: completed.ID, BoxDataProjection: true}},
	}
	var inventory []controllerBoxView
	for _, member := range room.Members {
		inventory = append(inventory, controllerBoxView{
			State:  boxstate.Box{Name: member.Name, Runtime: boxstate.RuntimeMissing},
			Config: &agentbox.Config{Name: member.Name, ID: member.BoxID},
		})
	}
	previous := callControllerView
	t.Cleanup(func() { callControllerView = previous })
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		out := json.NewEncoder(streams.Out)
		switch req.Method {
		case "chat.status":
			return out.Encode(status)
		case "box.inventory":
			return out.Encode(inventory)
		case boxDriftMethod:
			return out.Encode([]boxDriftView{{Name: req.Args[0], Upgrade: &upgradeTarget{}}})
		default:
			t.Fatalf("unexpected migration planning request %s", req.Method)
			return nil
		}
	}

	plan, err := readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || len(plan.Targets) != 1 || plan.Targets[0] != pendingTarget || !approved.covers(plan) {
		t.Fatalf("completed stopped member forced a new consent batch: %+v, %v", plan, err)
	}

	retirement := approved.retirement(completedTarget)
	status.Members[0].UpgradeRetirement = &retirement
	retiredStopped := completedTarget
	retiredStopped.Retired = true
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || len(plan.Targets) != 2 || plan.Targets[0] != retiredStopped || !approved.covers(plan) {
		t.Fatalf("moved projection did not retain the approved stopped replacement: %+v, %v", plan, err)
	}
	status.Members[0].UpgradeRetirement = nil

	// A mounted projection cannot prove safe completion for a box that was
	// approved to be running and then disappeared without retirement proof.
	approved.Targets[0].Running = true
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard, approved)
	if err != nil || len(plan.Targets) != 2 || plan.Targets[0].Box != completed.Name ||
		plan.Targets[0].Running || plan.Targets[0].Run.ID != "" || approved.covers(plan) {
		t.Fatalf("missing running member did not get fresh review: %+v, %v", plan, err)
	}
}

// Both adapters start the chat service before a participant approved to
// run is replaced; a stopped participant stays stopped.
func TestSpaceUpgradeStartsTheChatServiceBeforeMigratingRunningParticipant(t *testing.T) {
	for _, tc := range []struct {
		name, backend string
		running       bool
		ensureError   bool
		inviteError   bool
		want          []string
	}{
		{name: "Lima resumes running participant", backend: "lima", running: true, want: []string{"ensure", "migrate", "ensure"}},
		{name: "unready Lima room preserves approval", backend: "lima", running: true, ensureError: true, want: []string{"ensure"}},
		{name: "Lima leaves stopped participant stopped", backend: "lima", want: []string{"migrate", "ensure"}},
		{name: "Firecracker resumes running participant", backend: "firecracker", running: true, want: []string{"ensure", "migrate", "ensure"}},
		{name: "Firecracker leaves stopped participant stopped", backend: "firecracker", want: []string{"migrate", "ensure"}},
		{name: "a failed invitation ends no upgrade", backend: "lima", inviteError: true, want: []string{"migrate", "ensure"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID(), VM: spaceconfig.VMSettings{Backend: tc.backend}}
			member := managedchat.Member{ID: managedchat.NewID(), Name: "worker", BoxID: managedchat.NewID()}
			room := &managedchat.Room{ID: managedchat.NewID(), DiskID: boot.DiskID, Generation: 7, Prepared: true, RuntimeEnabled: true, Members: []managedchat.Member{member}, Backend: managedchat.ServerBackendVM}
			approved := chatDataUpgradePlan{Room: room.ID, Disk: room.DiskID, RoomGeneration: room.Generation, Targets: []chatDataUpgradeTarget{{
				Box: member.Name, BoxID: member.BoxID, Member: member.ID, Running: tc.running,
				Run: container.Run{ID: strings.Repeat("a", 64)},
			}}}
			dir, err := layout.SpaceBundleDir(boot.Name)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			checkpoint := filepath.Join(dir, chatDataUpgradeCheckpoint)
			raw, err := json.Marshal(approved)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(checkpoint, raw, 0600); err != nil {
				t.Fatal(err)
			}

			previousView, previousEnsure, previousSend := callControllerView, ensureChatDataUpgradeRoom, sendChatDataUpgrade
			t.Cleanup(func() {
				callControllerView, ensureChatDataUpgradeRoom, sendChatDataUpgrade = previousView, previousEnsure, previousSend
			})
			proof := approved.retirement(approved.Targets[0])
			callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				out := json.NewEncoder(streams.Out)
				switch req.Method {
				case "chat.status":
					return out.Encode(managedchat.Status{Room: room, Members: []managedchat.MemberStatus{{ID: member.ID, UpgradeRetirement: &proof}}})
				case "box.inventory":
					return out.Encode([]controllerBoxView{{
						State:  boxstate.Box{Name: member.Name, Runtime: boxstate.RuntimeMissing},
						Config: &agentbox.Config{Name: member.Name, ID: member.BoxID},
					}})
				default:
					t.Fatalf("unexpected view %s", req.Method)
					return nil
				}
			}
			notStarted := []chatAgentNotStarted{{Box: member.Name, Reason: "provider credentials expired"}}
			var calls []string
			unready := errors.New("room unavailable")
			ensureChatDataUpgradeRoom = func(_ context.Context, selected *spaceconfig.Bootstrap, _ io.Writer, roomID string) error {
				calls = append(calls, "ensure")
				if selected != boot || roomID != room.ID {
					t.Fatalf("ensure was not bound to the approved room: %q", roomID)
				}
				if tc.ensureError || tc.inviteError {
					return unready
				}
				return nil
			}
			out := captureNotices(t)
			sendChatDataUpgrade = func(_ context.Context, _ *spaceconfig.Bootstrap, request chatDataUpgradeRequest, out, _ io.Writer) error {
				calls = append(calls, "migrate")
				if request.RecordVMRetirement || len(request.Targets) != 1 || !request.Targets[0].Retired || request.Targets[0].Running != tc.running {
					t.Fatalf("unexpected migration request: %+v", request)
				}
				return json.NewEncoder(out).Encode(notStarted)
			}
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			handled, got, err := applySpaceChatDataUpgrade(cmd, boot)
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("got %v, want %v (upgrade error: %v)", calls, tc.want, err)
			}
			_, checkpointErr := os.Stat(checkpoint)
			if tc.ensureError {
				if !errors.Is(err, unready) || checkpointErr != nil {
					t.Fatalf("room failure did not preserve the retry: %v, checkpoint %v", err, checkpointErr)
				}
			} else if err != nil || !errors.Is(checkpointErr, os.ErrNotExist) {
				t.Fatalf("successful upgrade did not consume the checkpoint: %v, checkpoint %v", err, checkpointErr)
			} else if handled[member.Name] != member.BoxID || !slices.Equal(got, notStarted) {
				t.Fatalf("migrated %v, not started %+v", handled, got)
			}
			warning := "The boxes are not invited back to their channels yet: room unavailable. Run yoloctl chat ensure --space work."
			if strings.Contains(out.String(), warning) != tc.inviteError {
				t.Fatalf("invite error %t: %s", tc.inviteError, out)
			}
		})
	}
}

func TestChatDataUpgradeCheckpointRequiresCurrentRoomGeneration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
	current := chatDataUpgradePlan{
		Disk: boot.DiskID, Room: managedchat.NewID(), RoomGeneration: 7,
		Targets: []chatDataUpgradeTarget{{Box: "worker", BoxID: managedchat.NewID(), Member: managedchat.NewID()}},
	}
	dir, err := layout.SpaceBundleDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	previousRead, previousInteractive := readRetainedChatInventory, spaceUpgradeVMInteractive
	t.Cleanup(func() { readRetainedChatInventory, spaceUpgradeVMInteractive = previousRead, previousInteractive })
	readRetainedChatInventory = func(context.Context, *retainedChatReader, *spaceconfig.Bootstrap, bool, chatDataUpgradePlan, io.Writer) (chatUpgradeInventory, error) {
		return chatUpgradeInventory{Plan: current}, nil
	}
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	for _, approvedGeneration := range []uint64{0, 6, 7} {
		saved := current
		saved.RoomGeneration = approvedGeneration
		raw, err := json.Marshal(saved)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, chatDataUpgradeCheckpoint), raw, 0600); err != nil {
			t.Fatal(err)
		}
		var prompt strings.Builder
		cmd := &cobra.Command{}
		cmd.SetContext(context.WithValue(t.Context(), retainedChatInventoryKey{}, &retainedChatReader{}))
		cmd.SetIn(strings.NewReader("n\n"))
		cmd.SetErr(&prompt)
		plan, err := prepareChatDataUpgrade(cmd, boot)
		if approvedGeneration == current.RoomGeneration {
			if err != nil || plan == nil || prompt.Len() != 0 {
				t.Fatalf("same-generation approval was lost: %+v, %v, %q", plan, err, &prompt)
			}
		} else if plan != nil || !errors.Is(err, errChatDataUpgradeDeclined) || !strings.Contains(prompt.String(), "once?") {
			t.Fatalf("generation %d reused consent: %+v, %v, %q", approvedGeneration, plan, err, &prompt)
		}
	}
}
