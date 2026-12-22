package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func TestStopWorkloadsRetainsAgyListEffortWithoutWorker(t *testing.T) {
	const child = "YOLOCTL_TEST_STOP_AGY_NATIVE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStopWorkloadsRetainsAgyListEffortWithoutWorker$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native stop fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	config, meta := filepath.Join(disk, "config"), filepath.Join(disk, ".controller")
	for _, dir := range []string{config, meta} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: agentbox.NewIdentity(), DiskUUID: "fixture", DiskMount: disk, ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	newObserveFixture(t)
	installStopAgentboxRuntimeHooks(t, nil)
	previous := lifecycleTryNativeStop
	t.Cleanup(func() { lifecycleTryNativeStop = previous })
	lifecycleTryNativeStop = func(context.Context, *container.Client, string, bool) (bool, *agentbox.NativeRetirement, error) {
		return false, nil, nil
	}
	cfg := &agentbox.Config{Space: "work", Name: "coder", ID: agentbox.NewIdentity(), Agent: "agy", Account: "main", Image: "local/agy:fixture", Workdir: agentbox.NewEphemeralWorkdir()}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	state, err := modelcatalog.OpenAgyState(meta)
	if err != nil {
		t.Fatal(err)
	}
	cid := strings.Repeat("a", 64)
	target := modelcatalog.AgyInstall{Box: cfg.Name, Declaration: cfg.ID, Account: cfg.Account, Container: cid, Version: "1.5.25"}
	target, err = state.Install(target)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := state.Publish(target, "account", modelcatalog.AgyCatalog{{ID: "gemini-4-neon-xhigh", Label: "Gemini 4 Neon (XHigh)"}}); err != nil || !ok {
		t.Fatalf("publish: %v %v", ok, err)
	}
	engine := t.TempDir()
	t.Setenv("PATH", engine+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("YOLOCTL_TEST_STOP_AGY_ENGINE", engine)
	if err := os.WriteFile(filepath.Join(engine, "nerdctl"), []byte(`#!/bin/sh
case "$1" in
  inspect) cat "$YOLOCTL_TEST_STOP_AGY_ENGINE/runtime.json" ;;
  *) exit 97 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	selection := observe.Observation{Event: observe.StatusLine, AgentTS: at, ReadAt: at.Add(time.Second), SelectionRead: true, Model: "Gemini 4 Neon (XHigh)", EffortKind: observe.EffortDefault, Version: "1.5.25"}
	oldReports := agentsession.ReadLaunchReports
	t.Cleanup(func() { agentsession.ReadLaunchReports = oldReports })
	agentsession.ReadLaunchReports = func(context.Context, string, string) (observe.LaunchSnapshot, error) {
		return observe.LaunchSnapshot{Selection: &selection, Version: &selection}, nil
	}
	for _, tc := range []struct{ name, installed, expected, want string }{
		{"different container", strings.Repeat("c", 64), strings.Repeat("c", 64), "default"},
		{"matching container", cid, cid, "xhigh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viewReads.Lock()
			viewReads.start = time.Time{}
			viewReads.Unlock()
			raw := fmt.Sprintf(`[{"Id":%q,"Name":"coder","Config":{"Labels":{"yoloctl.space":"work","yoloctl.agentbox":"coder","yoloctl.account":"main","yoloctl.agent":"agy"}},"State":{"Status":"exited","Running":false,"StartedAt":"2026-12-21T12:00:00Z"}}]`, tc.installed)
			if err := os.WriteFile(filepath.Join(engine, "runtime.json"), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			run := session.RunIdentity{ContainerID: tc.expected, PID: 50, StartedAt: at.Format(time.RFC3339)}
			err = agentsession.PublishLastLaunch(lock, cfg, tc.expected[:32], "unmanaged", 0, at, run)
			lock.Release()
			if err != nil {
				t.Fatal(err)
			}
			boxes := []boxstate.Box{{Name: cfg.Name, Config: cfg, Container: &container.Container{Name: cfg.Name, Status: "Exited (0)"}}}
			// The real shutdown helper runs without a worker image channel.
			if err := (stopWorkloadsRequest{}).stop(held(t.Context()), cfg.Space, boxes, io.Discard, nil); err != nil {
				t.Fatal(err)
			}
			last, err := agentsession.LoadLastLaunch(cfg.Space, cfg.Name)
			if err != nil || last == nil || !last.Frozen || last.Sample == nil || last.Sample.Effort == nil {
				t.Fatalf("frozen sample: %+v, %v", last, err)
			}
			value := last.Sample.Effort
			if tc.want == "default" {
				if value.Kind != observe.EffortDefault || value.ListVersion != "" || value.ListSource != "" {
					t.Fatalf("unmatched installation gave list evidence: %+v", value)
				}
			} else if value.Value != tc.want || value.ListVersion != "1.5.25" || value.ListSource != "agy account catalog" {
				t.Fatalf("frozen effort: %+v, want %s from the account list", value, tc.want)
			}
			if !value.At.Equal(at) || !value.ReadAt.Equal(selection.ReadAt) {
				t.Fatalf("frozen report changed its dates: %+v", value)
			}
			if tc.want == "xhigh" {
				if err := os.Remove(filepath.Join(meta, "agy-model-resolution.json")); err != nil {
					t.Fatal(err)
				}
			}
			// A later stopped read has no worker channel or shutdown catalog.
			st := agentsession.DescribeLaunchContext(t.Context(), cfg, profile, false, "", "", false)
			if st.Observed == nil || st.Observed.Effort == nil || st.Observed.Effort.Value != tc.want || !st.Observed.Effort.At.Equal(at) {
				t.Fatalf("stopped sample: %+v", st.Observed)
			}
		})
	}
}
