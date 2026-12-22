package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

func TestAgyHolderUsesCatalogForItsPreparedRun(t *testing.T) {
	calls := setupExistingStartFixture(t, "none")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ID == "" {
		t.Fatal("ordinary declaration has no identity")
	}
	cfg.Agent, cfg.Account = "agy", "main"
	cfg.Model, cfg.Effort = "neon", "xhigh"
	cfg.AgentExtraArgs = []string{"--", "literal prompt"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	withCompletionResolver(t, []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Up"}})
	dir := filepath.Dir(calls)
	if err := os.WriteFile(filepath.Join(dir, "started"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	swapBinarySeams(t, true, false, func(context.Context, *container.Client) error { return nil })
	oldStart, oldMarker := startHolderUnitFn, readVMMarkerFn
	oldActive, oldMode := holderUnitActiveFn, sessionStartModeFn
	oldState, oldProbe := holderUnitStateFn, probeVMMarkerFn
	t.Cleanup(func() {
		startHolderUnitFn, readVMMarkerFn = oldStart, oldMarker
		holderUnitActiveFn, sessionStartModeFn = oldActive, oldMode
		holderUnitStateFn, probeVMMarkerFn = oldState, oldProbe
	})
	var marker session.Marker
	holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return marker.LaunchToken != "" }
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) {
		return marker.LaunchToken != "", nil
	}
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return marker, marker.LaunchToken != "", nil
	}
	readVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool) {
		return marker, marker.LaunchToken != ""
	}
	var inspections, lookups, launches int
	const cid = "prepared-v1"
	sessionStartModeFn = func(context.Context, *container.Client, string) (sessionLaunchRun, error) {
		inspections++
		return sessionLaunchRun{mode: startExec, run: session.RunIdentity{ContainerID: cid}}, nil
	}
	target := modelcatalog.AgyInstall{Box: cfg.Name, Declaration: cfg.ID, Container: cid, Account: cfg.Account}
	ctx := context.WithValue(held(t.Context()), warmKey{}, &imageWarmState{call: func(_ context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
		lookups++
		if req.Action != "agy-selection" || req.Agy == nil || *req.Agy != target {
			t.Fatalf("unexpected operation lookup: %+v", req)
		}
		installed := target
		installed.Version = "1.5.25"
		return controller.ImageReply{Agy: &installed, AgyCatalog: modelcatalog.AgyCatalog{{ID: "gemini-5-neon"}}}, nil
	}})
	startHolderUnitFn = func(_ context.Context, _ *container.Client, spec session.UnitSpec) error {
		launches++
		want := []string{"--model", "gemini-5-neon", "--effort", "xhigh"}
		start := slices.Index(spec.Argv, "--model")
		if spec.Run.ContainerID != cid || start < 0 || len(spec.Argv)-start < len(want) ||
			!slices.Equal(spec.Argv[start:start+len(want)], want) ||
			!slices.Equal(spec.Argv[len(spec.Argv)-2:], []string{"--", "literal prompt"}) {
			t.Fatalf("launch did not use the prepared run and pinned arguments: %+v", spec)
		}
		marker = session.Marker{LaunchToken: spec.LaunchToken, HolderPID: 41, StartedAt: time.Unix(1, 0)}
		return os.WriteFile(filepath.Join(dir, "holder"), nil, 0o600)
	}
	for range 2 {
		if _, err := ensureAgentSession(ctx, container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if inspections != 1 || lookups != 1 || launches != 1 {
		t.Fatalf("fresh start and reattach: %d inspections, %d catalog lookups, %d launches", inspections, lookups, launches)
	}
}

func TestAgyInspectShowsCatalogRemedyForRetainedContainer(t *testing.T) {
	b := boxstate.Box{
		Name: "coder", Space: "work", Runtime: boxstate.RuntimeStopped,
		Config:    &agentbox.Config{ID: "declaration", Agent: "agy", Account: "owner"},
		Container: &container.Container{ID: "retained"},
	}
	got := inspectAgySelection(t.Context(), b, &inspectRuntime{containerID: "full-retained"})
	if got.Source != "shipped catalog" || got.Remedy != "Run yoloctl box start coder --space work, then yoloctl agent update agy --agentbox coder --space work to refresh the installed selection and catalog" {
		t.Fatalf("retained selection = %+v", got)
	}
	b.Runtime = boxstate.RuntimeRunning
	if got := inspectAgySelection(t.Context(), b, &inspectRuntime{containerID: "full-retained"}); got.Remedy != "On the host, run yoloctl agent update agy --agentbox coder --space work to refresh the installed selection and catalog" {
		t.Fatalf("running selection = %+v", got)
	}
	b.Runtime, b.Container = boxstate.RuntimeMissing, nil
	if got := inspectAgySelection(t.Context(), b, nil); got.Source != "shipped catalog" || got.Remedy != "" {
		t.Fatalf("absent selection = %+v", got)
	}
}
