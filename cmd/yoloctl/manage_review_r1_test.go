package main

// archyAstra's review fixtures for S5 r1 (b233f955), kept as regression
// tests: they fail on r1.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// Drive the Manage snapshot read through the real request handler.
// Only CLI inventory and live container observations are fixture data.
func TestReviewManageDeclaredBoxCount(t *testing.T) {
	for _, count := range []int{64, 65} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			oldRead, oldTarget, oldObserve := runManageOutputFn, manageRunTargetsFn, observeRunTargetsFn
			t.Cleanup(func() { runManageOutputFn, manageRunTargetsFn, observeRunTargetsFn = oldRead, oldTarget, oldObserve })
			runManageOutputFn = func(_ context.Context, args []string) ([]byte, error) {
				if args[0] == "chat" {
					return []byte("{}"), nil
				}
				boxes := make([]boxStateRowJSON, count)
				for i := range boxes {
					boxes[i].Name = fmt.Sprintf("box-%d", i)
					boxes[i].Dimensions.Declaration = "declared"
				}
				return json.Marshal(boxes)
			}
			observeRunTargetsFn = func(_ context.Context, _ string, names []string) ([]runTarget, error) {
				var out []runTarget
				for _, name := range names {
					out = append(out, runTarget{Name: name, ID: testBoxID})
				}
				return out, nil
			}
			manageRunTargetsFn = func(ctx context.Context, space string, names []string) (runTargetReply, error) {
				var buf bytes.Buffer
				var reply runTargetReply
				_, err := runControllerRunTarget(ctx, controller.Request{Method: "box.run-target", Space: space, Args: names, Dash: -1}, testDisk, &buf)
				if err != nil {
					return reply, err
				}
				return reply, json.Unmarshal(buf.Bytes(), &reply)
			}
			s, err := readManageSnapshot(t.Context(), "dev")
			if err != nil {
				t.Fatalf("Manage with %d declared boxes: %v", count, err)
			}
			if s == nil || len(s.Boxes) != count || s.Boxes[count-1].ID != testBoxID {
				t.Fatal("incomplete box list", s)
			}
		})
	}
}

// The backing box.run-target read already distinguishes a privileged first
// start. The model needs this fact to explain that launch to the person.
func TestReviewManageStartCarriesPrivilege(t *testing.T) {
	list := manageChannelList{RoomID: "room", Generation: 7, AppliedGeneration: 7}
	boxes := make([]boxStateRowJSON, 1)
	boxes[0].Name = "stage"
	boxes[0].Dimensions.Declaration = "declared"
	boxes[0].Dimensions.Runtime = "missing"
	snapshot := func(privileged bool) *chatui.ManageSnapshot {
		return manageSnapshotOf(list, managedchat.Status{}, boxes, []runTarget{{Name: "stage", ID: testBoxID, Privileged: privileged}})
	}
	if reflect.DeepEqual(snapshot(true), snapshot(false)) {
		t.Fatal("Manage discards the known privileged-first-start fact and presents the same snapshot for both boxes")
	}
}
