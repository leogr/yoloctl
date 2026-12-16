package main

import (
	"context"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// chat.status says yes or no only from a verified live server and unknown
// for a room whose server it did not observe; an older controller omits it.
func TestChatStatusReportsUploadIDsOnlyFromAVerifiedServer(t *testing.T) {
	store, _, room, _ := attachObserveFixture(t)
	proof, err := store.Render(room)
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"unix-listeners", "control-reload", "acl-revoke", "server-presence"}
	oldServer, oldActive, oldInspect := statusServerControlFn, holderUnitActiveFn, statusInspectFn
	t.Cleanup(func() { statusServerControlFn, holderUnitActiveFn, statusInspectFn = oldServer, oldActive, oldInspect })
	holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return true }
	statusInspectFn = func(_ *container.Client, ctx context.Context, _ string) (*container.Details, error) {
		return nil, context.Canceled
	}
	server := &agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, Space: "work"}
	boxes := []boxstate.Box{{Name: server.Name, Config: server, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning, Container: &container.Container{Name: server.Name}}}
	for _, tc := range []struct {
		name     string
		features []string
		stale    bool
		want     string
	}{
		{name: "with upload IDs", features: append(append([]string{}, base...), managedchat.UploadIDFeature), want: managedchat.UploadIDsYes},
		{name: "without upload IDs", features: base, want: managedchat.UploadIDsNo},
		{name: "unverified applied state", features: append(append([]string{}, base...), managedchat.UploadIDFeature), stale: true, want: managedchat.UploadIDsUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			applied := proof
			if tc.stale {
				applied.Generation++
			}
			control := (&fakeChatControl{applied: applied, features: tc.features}).serve(t, store)
			statusServerControlFn = func(context.Context, *managedchat.Room, *agentbox.Config) (managedchat.Control, *container.Details, error) {
				return control, &container.Details{Running: true}, nil
			}
			got, err := observeManagedChatRoom(t.Context(), "work", store, room, boxes)
			if err != nil {
				t.Fatal(err)
			}
			if got = withUploadIDs(got); got.UploadIDs != tc.want {
				t.Fatalf("upload_ids %q, want %q (pending %v)", got.UploadIDs, tc.want, got.Pending)
			}
		})
	}
	if got := withUploadIDs(managedchat.Status{}); got.UploadIDs != "" {
		t.Fatalf("a space without a room reported %q", got.UploadIDs)
	}
}
