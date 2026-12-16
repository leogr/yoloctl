package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestChatEnsureColdBoxBackedRoom(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_CHAT_ENSURE_COLD") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatEnsureColdBoxBackedRoom$", "-test.v")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_ENSURE_COLD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native cold ensure fixture: %v\n%s", err, out)
		}
		return
	}
	const space = "work"
	const server = "room"
	store, _ := roomRuntimeFixture(t)
	store.Space = space
	for _, dir := range []string{"config/accounts", "config/boxes", ".controller"} {
		if err := os.Mkdir(filepath.Join(store.Disk, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if store.UID == 0 {
		store.UID = 1000
	}
	if store.GID == 0 {
		store.GID = 1000
	}
	workdir := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID,
		Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: workdir, Writable: true}},
	}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := (&spaceconfig.Config{Name: space, DefaultAccount: "personal", AccountDiskID: store.DiskID,
		AccountDiskUUID: "fixture", DefaultWorkdir: workdir, Mounts: []spaceconfig.Mount{{Source: workdir, Writable: true}}}).Save(); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	nerdctl := []byte("#!/bin/sh\nif [ \"$1 $2\" = 'image inspect' ]; then echo 'no such image' >&2; exit 1; fi\nexit 97\n")
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), nerdctl, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	acquireChatRuntimeLock = func(_ context.Context, target string, exclusive bool) (func(), error) {
		if target != space || !exclusive {
			t.Fatalf("ensure did not request the exclusive space lock: %q, %v", target, exclusive)
		}
		return func() {}, nil
	}

	resolver := boxstate.Resolver{
		ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
			return []vmhost.Instance{{Name: space, Status: "Running"}}, nil
		},
		ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil },
	}
	newBoxStateResolver = func() boxstate.Resolver { return resolver }
	footprintForwards = func(context.Context, string, string) ([]port.Spec, error) { return nil, nil }
	preparedBasePresent = func(context.Context, string) (bool, error) { return false, nil }
	newChatArtifactLimitFn = func(context.Context, string, managedchat.Store, managedchat.ServerBackend) (int, error) {
		return 0, nil
	}
	synchronizeChatRolesFn = func(context.Context, string, managedchat.Store, []boxstate.Box, io.Writer) error {
		return nil
	}

	f := newNativeWorkerImageFixture(t)
	f.state.enabled, f.state.imagesEnabled = true, true
	f.missing, f.allowBuild = true, true
	var warmRef string
	f.state.call = func(ctx context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
		if req.Action == "check-desired" {
			warmRef = req.Reference
			return controller.ImageReply{}, nil
		}
		return f.call(ctx, req)
	}

	effects, starts := 0, 0
	var intent controller.EffectIntent
	ctx := controller.WithEffectGate(t.Context(), func(_ context.Context, before controller.EffectIntent) error {
		effects++
		intent = before
		if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("room was persisted before the apply gate: %v", err)
		}
		if len(f.recipes) != 2 {
			t.Fatalf("wanted one base and one server build before apply, got %d", len(f.recipes))
		}
		return nil
	})
	ctx = controller.WithEffectRecorder(ctx, &imagePublicationRecorder{})

	// Stub VM allocation after the real persisted-reservation preflight. The
	// fixture still consumes and publishes the image through the native adapter.
	applyManagedServerBoxFn = func(ctx context.Context, _ *container.Client, _ managedchat.Store, room *managedchat.Room,
		cfg *agentbox.Config, _ managedchat.Rendered, _ runtimePreparation, _ io.Writer) error {
		starts++
		if room.Backend.IsService() || !room.RuntimeEnabled || cfg.ID != room.Server.ID || cfg.Name != server {
			t.Fatalf("apply did not use the saved box reservation: %+v", room.Server)
		}
		ref, _, err := agentbox.ResolvedImage(cfg)
		if err != nil || ref != warmRef {
			t.Fatalf("apply image %q differs from prepared image %q: %v", ref, warmRef, err)
		}
		if intent.Scope == nil || !slices.Contains(intent.Scope.Reads, controller.Resource{Kind: controller.ResourceImages, Name: ref}) {
			t.Fatalf("missing server image in the admitted scope: %+v", intent.Scope)
		}
		candidates, err := agentbox.RuntimeFeatures(cfg)
		if err != nil {
			return err
		}
		plan, err := cfg.FeaturePlan()
		if err != nil {
			return err
		}
		image, err := agentboximage.RequirePreparedRuntimeImage(defaultCreationContext(ctx, cfg), cfg.Image, candidates, agentboximage.Options{FeaturePlan: plan})
		if err != nil || image.Reference != f.target.Digest {
			t.Fatalf("allocation did not consume the prepared image: %v, %v", image, err)
		}
		return nil
	}
	observeManagedChatFn = func(_ context.Context, store managedchat.Store, _ []boxstate.Box) (managedchat.Status, error) {
		room, err := store.Load()
		return managedchat.Status{Room: room, RuntimeApplied: starts == 1, ServerReady: starts == 1}, err
	}

	input := chatEnsurePayload{chatRuntimeRequest: chatRuntimeRequest{Human: "person", ServerBox: server}}
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request := controller.Request{Method: "chat.ensure", Space: space, Payload: payload}
	var out bytes.Buffer
	passes := 0
	err = runPreparedControllerWorker(ctx, controller.WorkerInput{Request: request}, f.state, func(ctx context.Context, work controller.WorkerInput) error {
		passes++
		f.executing = true
		defer func() { f.executing = false }()
		handled, err := runControllerChatRuntime(ctx, work.Request, &out, io.Discard)
		if !handled {
			t.Fatal("chat.ensure was not dispatched")
		}
		return err
	})
	if err != nil || passes != 2 || effects != 1 || starts != 1 {
		t.Fatalf("one ensure failed: %v, passes=%d, effects=%d, starts=%d", err, passes, effects, starts)
	}
	var status managedchat.Status
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || !status.ServerReady || status.Room == nil || status.Room.Server.Name != server {
		t.Fatalf("missing ready room in the ensure response: %s (%v)", out.Bytes(), err)
	}
	if !slices.Equal(f.publications, []string{agentboximage.RefAgentbox, warmRef}) {
		t.Fatalf("published unexpected image references: %v", f.publications)
	}
}
