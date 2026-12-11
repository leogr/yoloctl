package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

func TestTriggerGrantRechecksDeclarationEntryRunAndHolder(t *testing.T) {
	const env = "YOLOCTL_TEST_TRIGGER_GRANT_NATIVE"
	if os.Getenv(env) != "1" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTriggerGrantRechecksDeclarationEntryRunAndHolder$")
		child.Env = append(os.Environ(), env+"=1")
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("native grant fixture: %v\n%s", err, out)
		}
		return
	}

	dir := t.TempDir()
	native := spaceenv.Context{Schema: 1, Space: "work", DiskID: agentbox.NewIdentity(), DiskUUID: "fixture",
		DiskMount: dir, ConfigDir: filepath.Join(dir, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(dir, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	cfg := &agentbox.Config{SchemaVersion: 1, Name: "source", ID: agentbox.NewIdentity(), Space: native.Space, Agent: "none", Account: "none",
		Triggers: trigger.List{{Name: "action", On: trigger.SessionStarted, Run: trigger.Action{Command: []string{"box", "stop", "source"}}}}}
	path, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func() {
		t.Helper()
		raw, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()

	nerdctl := filepath.Join(dir, "nerdctl")
	if err := os.WriteFile(nerdctl, []byte("#!/bin/sh\n[ \"$*\" = 'inspect source' ] || exit 29\nif [ -n \"$TRIGGER_INSPECT_ERROR\" ]; then printf '%s\\n' \"$TRIGGER_INSPECT_ERROR\" >&2; exit 1; fi\nprintf '%s' \"$TRIGGER_INSPECT_FIXTURE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	run := container.Run{ID: strings.Repeat("a", 64), StartedAt: "2026-01-02T03:04:05Z", PID: 50}
	setRun := func(started string) {
		t.Helper()
		t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source","State":{"Status":"running","Running":true,"Pid":%d,"StartedAt":%q}}]`, run.ID, run.PID, started))
	}
	setRun(run.StartedAt)
	active := true
	var probeErr error
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return active, probeErr }
	marker := session.Marker{StartedAt: time.Unix(1, 0), HolderPID: 20, LaunchToken: agentbox.NewIdentity()}
	readVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool) { return marker, true }
	probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
		return marker, true, nil
	}
	digest, err := triggerDigest(cfg.Triggers[0])
	if err != nil {
		t.Fatal(err)
	}
	proof := controller.TriggerProof{Invocation: agentbox.NewIdentity(), DiskID: native.DiskID, Space: native.Space,
		Generation: native.Generation, Source: cfg.Name, Declaration: cfg.ID, Entry: "action", Event: trigger.SessionStarted,
		Digest: digest, Run: run, Holder: marker.Identity(), LaunchToken: marker.LaunchToken, State: "running"}
	ctx := controller.WithTriggerProof(container.WithExpectedRuns(t.Context()), &proof)
	principal := proof.Principal()
	source := controller.Request{Method: "box.stop", Args: []string{cfg.Name}}
	peer := controller.Request{Method: "box.stop", Args: []string{"peer"}}
	if err := checkOperatorPrincipal(ctx, principal); err != nil {
		t.Fatal(err)
	}
	if err := checkTriggerEffect(ctx, principal, source); err != nil {
		t.Fatalf("unchanged source was refused: %v", err)
	}
	if err := checkOperatorPrincipal(t.Context(), principal); err == nil {
		t.Fatal("principal without the private proof was accepted")
	}

	active = false
	if err := checkTriggerEffect(ctx, principal, source); err == nil {
		t.Error("inactive holder with the original marker received source authority")
	}
	if err := checkTriggerEffect(ctx, principal, peer); err != nil {
		t.Errorf("inactive source holder blocked a peer effect: %v", err)
	}
	active = true
	probeErr = fmt.Errorf("holder state unavailable")
	if err := checkTriggerEffect(ctx, principal, source); err == nil {
		t.Error("unknown holder state received source authority")
	}
	probeErr = nil

	t.Run("ambiguous running state", func(t *testing.T) {
		t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source","state":{},"State":{"Status":"running","Running":true,"Pid":%d,"StartedAt":%q}}]`, run.ID, run.PID, run.StartedAt))
		if err := checkTriggerEffect(ctx, principal, source); err == nil {
			t.Error("ambiguous running source received authority")
		}
	})

	replacement := run
	replacement.StartedAt = "2026-01-02T03:05:06Z"
	for _, target := range []string{cfg.Name, "peer"} {
		var reads, stops int
		steps := besideSteps{
			read: func(context.Context) (boxTarget, error) {
				reads++
				if reads == 1 {
					return boxTarget{ID: replacement.ID, Present: true, Running: true, Run: replacement}, nil
				}
				return boxTarget{Absent: true}, nil
			},
			stop: func(_ context.Context, id string) error {
				stops++
				if id != replacement.ID {
					t.Errorf("busy stop targeted %q", id)
				}
				return nil
			},
		}
		gateAccepted := false
		busy := context.WithValue(withControllerPrincipal(ctx, principal), controllerRequestKey{}, "runtime-effect")
		busy = controller.WithEffectGate(busy, func(ctx context.Context, _ controller.EffectIntent) error {
			err := checkTriggerEffect(ctx, principal, controller.Request{Method: "box.stop", Args: []string{target}})
			gateAccepted = err == nil
			return err
		})
		cmd := &cobra.Command{}
		cmd.SetContext(busy)
		_, err := stopBoxBeside(cmd, target, steps)
		if !gateAccepted {
			t.Fatalf("the gate did not see the original run: %v", err)
		}
		if target == cfg.Name && (err == nil || stops != 0) {
			t.Errorf("busy source stop acted on a replacement selected after the gate: stops=%d err=%v", stops, err)
		}
		if target == "peer" && (err != nil || stops != 1) {
			t.Errorf("busy peer stop lost ordinary operator behavior: stops=%d err=%v", stops, err)
		}
	}

	marker.HolderPID++
	if err := checkTriggerEffect(ctx, principal, source); err == nil || !strings.Contains(err.Error(), "source session has changed") {
		t.Fatalf("replacement holder result: %v", err)
	}
	marker.HolderPID--
	setRun("2026-01-02T03:05:06Z")
	if err := checkTriggerEffect(ctx, principal, source); err == nil || !strings.Contains(err.Error(), "source run has changed") {
		t.Fatalf("replacement run result: %v", err)
	}
	if err := checkTriggerEffect(ctx, principal, peer); err != nil {
		t.Fatalf("a peer effect should not depend on the source run still being current: %v", err)
	}

	cfg.Triggers[0].On, proof.Event, proof.State = trigger.BoxStopped, trigger.BoxStopped, "stopped"
	proof.Holder, proof.LaunchToken = "", ""
	proof.Digest, err = triggerDigest(cfg.Triggers[0])
	if err != nil {
		t.Fatal(err)
	}
	write()
	for _, tc := range []struct {
		name, state, inspectError string
		want                      bool
	}{
		{name: "verified absent", inspectError: "1 errors: [no such object source]", want: true},
		{name: "unverified absent", inspectError: "container not found"},
		{name: "inactive task", state: fmt.Sprintf(`"State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":%q}`, run.StartedAt), want: true},
		{name: "paused", state: fmt.Sprintf(`"State":{"Status":"paused","Running":false,"Paused":true,"Pid":0,"StartedAt":%q}`, run.StartedAt)},
		{name: "ambiguous", state: fmt.Sprintf(`"state":{},"State":{"Status":"exited","Running":false,"Pid":0,"StartedAt":%q}`, run.StartedAt)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TRIGGER_INSPECT_ERROR", tc.inspectError)
			t.Setenv("TRIGGER_INSPECT_FIXTURE", fmt.Sprintf(`[{"Id":%q,"Name":"source",%s}]`, run.ID, tc.state))
			if err := checkTriggerEffect(ctx, principal, source); (err == nil) != tc.want {
				t.Errorf("stopped source authorization: got %v, want allowed=%t", err, tc.want)
			}
		})
	}

	savedEntry := cfg.Triggers[0]
	cfg.Triggers[0].Run.Command = []string{"box", "show", cfg.Name}
	write()
	if err := checkTriggerEffect(ctx, principal, peer); err == nil || !strings.Contains(err.Error(), "entry was changed") {
		t.Fatalf("changed entry result: %v", err)
	}
	server := &controller.Server{
		Hello: controller.Hello{Space: native.Space, Generation: native.Generation}, DiskID: native.DiskID,
		Receipts: controller.Receipts{Dir: t.TempDir()},
	}
	dispatchTriggerObservation(t.Context(), server, triggerObservation{
		proof:   proof,
		entries: trigger.List{savedEntry},
	})
	receipts, err := server.Receipts.List()
	if err != nil || len(receipts) != 1 {
		t.Fatalf("prelaunch refusal receipts: %+v, %v", receipts, err)
	}
	details := receipts[0].Trigger
	if details == nil || len(details.ChildIDs) != 0 ||
		details.Outcome.Refusal != controller.TriggerEntryChanged {
		t.Fatalf("prelaunch grant refusal = %+v", details)
	}
	cfg.Triggers[0] = savedEntry
	cfg.ID = agentbox.NewIdentity()
	write()
	if err := checkOperatorPrincipal(ctx, principal); err == nil || !strings.Contains(err.Error(), "source declaration has changed") {
		t.Fatalf("replacement declaration result: %v", err)
	}
}
