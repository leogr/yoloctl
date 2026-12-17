package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/vmwire"
)

func roomRuntimeFixture(t *testing.T) (managedchat.Store, managedchat.Inventory) {
	t.Helper()
	disk := t.TempDir()
	if err := os.Mkdir(filepath.Join(disk, "config"), 0700); err != nil {
		t.Fatal(err)
	}
	return managedchat.Store{Disk: disk, DiskID: managedchat.NewID(), UID: os.Geteuid(), GID: os.Getegid()}, managedchat.Inventory{Complete: true, Declarations: map[string]string{}, Runtime: map[string]bool{}}
}

func TestChatEnsureOwnsReservedServerAndNeverAdoptsNames(t *testing.T) {
	s, i := roomRuntimeFixture(t)
	if _, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, managedchat.Inventory{}); err == nil {
		t.Fatal("partial inventory accepted")
	}
	i.Declarations["chat"] = ""
	if _, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, i); err == nil {
		t.Fatal("unrelated default server adopted")
	}
	delete(i.Declarations, "chat")
	r, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, ServerBox: "room", DefaultHuman: "person"}, i)
	if err != nil {
		t.Fatal(err)
	}
	if !r.RuntimeEnabled || r.Server.Name != "room" || r.Human.Name != "person" {
		t.Fatal(r)
	}
	// A later caller's OS username is only a new-room default, never an
	// implicit human identity replacement on a previously owned room.
	again, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "different"}, i)
	if err != nil || again.ID != r.ID || again.Generation != r.Generation || again.Human.ID != r.Human.ID {
		t.Fatal(again, err)
	}
	i.Declarations["room"] = agentbox.NewIdentity()
	if _, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM}, i); err == nil {
		t.Fatal("reused server declaration adopted")
	}
}

func TestChatEnableRefusesExistingRuntimeEvenReservedDeclaration(t *testing.T) {
	s, i := roomRuntimeFixture(t)
	r, err := s.EnsureBackend("", "person", i, managedchat.ServerBackendVM)
	if err != nil {
		t.Fatal(err)
	}
	i.Declarations[r.Server.Name] = r.Server.ID
	i.Runtime[r.Server.Name] = true
	if _, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM}, i); err == nil {
		t.Fatal("preexisting container adopted")
	}
	got, err := s.Load()
	if err != nil || got.RuntimeEnabled {
		t.Fatal("failed activation changed desired runtime", err)
	}
}

func TestChatEnrollmentRequiresDeclaredFeatureWithoutChangingDeclaration(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "missing feature"
		if enabled {
			name = "agentless box with the feature"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "none", Account: "none", Image: "img:1"}
			if enabled {
				cfg.Features = []string{"yolo.chat.skill"}
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			s, inventory := roomRuntimeFixture(t)
			s.Space = cfg.Space
			inventory.Declarations[cfg.Name] = cfg.ID
			room, err := ensureManagedRoom(s, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			boxes := []boxstate.Box{{Name: cfg.Name, Config: cfg, Runtime: boxstate.RuntimeMissing}}
			if _, err := admitChatEnrollment(t.Context(), s, room, room.Generation+1, cfg.Name, boxes, inventory, io.Discard); err == nil {
				t.Fatal("stale generation was admitted")
			}
			before, err := os.ReadFile(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}
			target, err := admitChatEnrollment(t.Context(), s, room, room.Generation, cfg.Name, boxes, inventory, io.Discard)
			if enabled {
				if err != nil || target.BoxID != cfg.ID || target.State != boxstate.RuntimeMissing {
					t.Fatal(target, err)
				}
			} else if err == nil || err.Error() != missingChatFeature(cfg.Space, cfg.Name).Error() {
				t.Fatalf("admission without the feature = %v", err)
			}
			after, err := os.ReadFile(cfg.Path())
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("enrollment changed the declaration", err)
			}
		})
	}
}

func TestChatRuntimeRegistrySeparatesOperatorsFromHumanIdentity(t *testing.T) {
	for _, method := range []string{"chat.ensure", "chat.status", "chat.enroll", "chat.revoke", "chat.connect", "chat.disconnect", "chat.stream", "chat.nickname", "chat.attach-target"} {
		op, ok := controllerOperations[method]
		allowed := operatorChatMethod(method)
		if !ok || op.BoxAllowed != allowed || op.Mutates != (method != "chat.status" && method != "chat.attach-target") {
			t.Fatal(method, op)
		}
		if (method == "chat.enroll" || method == "chat.revoke") && op.Footprint != controller.FootprintChat|controller.FootprintBox {
			t.Fatalf("in-place %s advertises unexpected effects: %v", method, op.Footprint)
		}
		req := controller.Request{ID: "0123456789abcdef", Method: method, Space: "work"}
		if err := controller.Authorize(controller.Principal{Box: "operator", Incarnation: "live"}, req, "work", controllerOperations); (err == nil) != allowed {
			t.Fatal("unexpected operator authority", method, err)
		}
	}
	root := newClientRootCmd()
	for _, args := range [][]string{{"chat"}, {"chat", "ensure"}, {"chat", "status"}, {"chat", "enroll"}, {"chat", "revoke"}, {"chat", "connect"}, {"chat", "disconnect"}, {"chat", "nickname"}} {
		cmd, remaining, err := root.Find(args)
		if err != nil || len(remaining) != 0 || cmd.RunE == nil {
			t.Fatal(args, err)
		}
	}
}

func TestManagedServerDeclarationRequiresExactConfinedWorkload(t *testing.T) {
	r := &managedchat.Room{Server: managedchat.Box{Name: "chat", ID: agentbox.NewIdentity()}}
	cfg := agentbox.Config{Name: "chat", ID: r.Server.ID, Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("chat"), Features: []string{"yolo.chat.skill"}, SessionCommand: agentbox.ChatServerCommand()}
	if err := validateManagedServer(&cfg, r); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*agentbox.Config){func(c *agentbox.Config) { c.ID = agentbox.NewIdentity() }, func(c *agentbox.Config) { c.UnconfinedNetwork = true }, func(c *agentbox.Config) { c.Privileged = true }, func(c *agentbox.Config) { c.SessionCommand = []string{"sh"} }, func(c *agentbox.Config) { c.Capabilities = []string{"yolo.space.operator"} }} {
		copy := cfg
		change(&copy)
		if validateManagedServer(&copy, r) == nil {
			t.Fatal("nonreserved workload accepted")
		}
	}
}

func TestChatFileLimitRequiresAnExplicitHostEnsure(t *testing.T) {
	valid := chatRuntimeRequest{ArtifactMaxBytes: vmwire.ChatArtifactLimit}
	for _, tc := range []struct {
		name      string
		method    string
		principal controller.Principal
		input     chatRuntimeRequest
	}{
		{"operator", "chat.ensure", controller.Principal{Box: "operator", Incarnation: "live"}, valid},
		{"unrelated operation", "chat.enroll", controller.Principal{}, valid},
		{"unsupported limit", "chat.ensure", controller.Principal{}, chatRuntimeRequest{ArtifactMaxBytes: 16 << 20}},
		{"combined fields", "chat.ensure", controller.Principal{}, chatRuntimeRequest{ArtifactMaxBytes: vmwire.ChatArtifactLimit, Human: "sam"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, err := json.Marshal(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			req := controller.Request{Space: "work", Method: tc.method, Payload: payload}
			handled, err := runControllerChatRuntime(withControllerPrincipal(t.Context(), tc.principal), req, io.Discard, io.Discard)
			if !handled || err == nil || !strings.Contains(err.Error(), "--file-limit") {
				t.Fatalf("invalid request reached the runtime: %t, %v", handled, err)
			}
		})
	}
}
