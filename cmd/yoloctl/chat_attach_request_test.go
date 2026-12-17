package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// The controller's chat.attach-target request, decoded and served for real,
// proves the launch only when the request asks for it (archyFable's test).
func TestAttachTargetRequestProvesTheLaunchOnlyWhenAsked(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	id := agentbox.NewIdentity()
	inventory.Declarations["worker"] = id
	if _, err := store.Enroll(managedchat.Box{Name: "worker", ID: id}, room.Generation, inventory); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "worker", ID: id, Space: "work", Agent: "codex", Account: "default", Image: "img",
		Features: []string{"codex"}, Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: "/tmp/repo", Canonical: "/tmp/repo"}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	oldResolver, oldStore := newBoxStateResolver, nativeChatStoreFn
	t.Cleanup(func() { newBoxStateResolver, nativeChatStoreFn = oldResolver, oldStore })
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	probes := 0
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: "worker", Status: "Up 1 minute"}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				probes++
				return boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: "41@t"}
			},
			Conversation: func(context.Context, boxstate.Box) *agentsession.Status {
				return &agentsession.Status{Launch: &agentsession.LaunchView{State: agentsession.StateLaunched, Generation: 4, Holder: "41@t"}}
			},
		}
	}
	var member string
	for _, m := range loadRoom(t, store).Members {
		if m.Name == "worker" {
			member = m.ID
		}
	}
	for _, payload := range []string{`{"member_id":%q,"launch":true}`, `{"member_id":%q}`, `{"member_id":%q,"launch":false}`, `{"member_id":%q,"launch":null}`} {
		var out bytes.Buffer
		probes = 0
		handled, err := runControllerChatRuntime(t.Context(), controller.Request{Method: "chat.attach-target", Space: "work", Payload: []byte(fmt.Sprintf(payload, member))}, &out, &bytes.Buffer{})
		var target managedchat.AttachTarget
		if err == nil {
			err = json.Unmarshal(out.Bytes(), &target)
		}
		asked := payload == `{"member_id":%q,"launch":true}`
		switch {
		case !handled || err != nil || target.State != "running":
			t.Fatalf("%s: handled %v err %v target %+v", payload, handled, err, target)
		case asked && (target.Generation != 4 || target.Holder != "41@t" || probes == 0):
			t.Fatalf("%s: the asked-for launch is not proven: %+v probes %d", payload, target, probes)
		case !asked && (target.Generation != 0 || target.Holder != "" || probes != 0):
			t.Fatalf("%s: a launch without being asked: %+v probes %d", payload, target, probes)
		}
	}
}
