package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestSpaceUpgradeChatDataPlanDistinguishesAbsenceFromUnverifiedRuntime(t *testing.T) {
	boot := &spaceconfig.Bootstrap{Name: "work", DiskID: managedchat.NewID()}
	member := managedchat.Member{ID: managedchat.NewID(), Name: "worker", BoxID: managedchat.NewID()}
	room := &managedchat.Room{ID: managedchat.NewID(), DiskID: boot.DiskID, Prepared: true, RuntimeEnabled: true, Members: []managedchat.Member{member}}
	containerID := strings.Repeat("a", 64)
	legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{Name: member.Name, ID: member.BoxID}
	row := controllerBoxView{
		State:  boxstate.Box{Name: member.Name, Runtime: boxstate.RuntimeRunning},
		Config: cfg, Container: &container.Container{ID: containerID, Name: member.Name},
	}
	report := inspectReport{Runtime: &inspectRuntime{
		Running: true, Labels: map[string]string{
			managedchat.RoomLabel: room.ID, managedchat.BoxLabel: member.BoxID, managedchat.MemberLabel: member.ID,
		},
		Mounts: []inspectMount{{Source: filepath.Join(layout.AccountDiskMount(boot.DiskID), legacy), Destination: managedchat.IdentityMount, ReadOnly: true}},
	}}
	var inspectErr error
	var inspected bool
	previous := callControllerView
	t.Cleanup(func() { callControllerView = previous })
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, request controller.Request, streams controller.ClientIO) error {
		out := json.NewEncoder(streams.Out)
		switch request.Method {
		case "chat.status":
			return out.Encode(managedchat.Status{Room: room})
		case "box.inventory":
			return out.Encode([]controllerBoxView{row})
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
	plan, err := readChatDataUpgradePlan(t.Context(), boot, io.Discard)
	if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Container != containerID || !plan.Targets[0].Running || !inspected {
		t.Fatalf("legacy runtime plan: %+v, %v", plan, err)
	}
	inspectErr = errors.New("unavailable inspection")
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard)
	if !errors.Is(err, inspectErr) || len(plan.Targets) != 0 {
		t.Fatalf("failed inspection authorized a move: %+v, %v", plan, err)
	}
	inspectErr, inspected = nil, false
	row.State.Runtime, row.Container = boxstate.RuntimeMissing, nil
	plan, err = readChatDataUpgradePlan(t.Context(), boot, io.Discard)
	if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Container != "" || plan.Targets[0].Running || inspected {
		t.Fatalf("authoritatively absent member plan: %+v, %v", plan, err)
	}
}
