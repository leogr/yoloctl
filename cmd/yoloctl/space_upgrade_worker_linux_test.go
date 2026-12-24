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
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// The native declaration store is process-wide. Keep it in a child with its own disk.
func upgradeWorkerFixture(t *testing.T) bool {
	t.Helper()
	const key = "YOLOCTL_TEST_UPGRADE_WORKER"
	if os.Getenv(key) != t.Name() {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
		child.Env = append(os.Environ(), key+"="+t.Name())
		if out, err := child.CombinedOutput(); err != nil {
			t.Fatalf("upgrade worker: %v\n%s", err, out)
		}
		return false
	}
	store, _ := roomRuntimeFixture(t)
	for _, dir := range []string{"config/accounts", "config/boxes", ".controller", "catalogs"} {
		if err := os.MkdirAll(filepath.Join(store.Disk, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	native := spaceenv.Context{Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk, ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"), UID: store.UID, GID: store.GID, Bundle: "upgrade", Generation: "upgrade"}
	if err := spaceenv.Configure(native); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	held := false
	acquireUpgradeSpace = func(_ context.Context, space string, exclusive bool) (func(), error) {
		if held || space != "work" || !exclusive {
			t.Fatal("wrong upgrade lock")
		}
		held = true
		return func() { held = false }, nil
	}
	verifyUpgradeStopStorage = func(context.Context) error {
		if !held {
			t.Fatal("storage check without lock")
		}
		return nil
	}
	verifyUpgradeDeclarationStorage = verifyUpgradeStopStorage
	return true
}

// Bind the actual source capability for each invocation. Once selected,
// the installed companion has the marker even after a partial publication.
func selectedDeclarationRequest(t *testing.T, marked bool) controller.Request {
	t.Helper()
	source := spaceconfig.Bootstrap{Name: "work", DiskID: "disk", DiskUUID: "uuid", Bundle: strings.Repeat("b", 32)}
	raw := bytes.TrimSpace(upgradeFixtureBytes(t, "release/version.json"))
	if marked {
		raw = bytes.Replace(raw, []byte(source.Bundle), []byte("upgrade"), 1)
		source.Bundle = "upgrade"
		raw = append(raw[:len(raw)-1], []byte(`,"yolo_team":true}`)...)
	}
	readInstalledUpgradeVersion = func(context.Context, *spaceconfig.Bootstrap, io.Writer) ([]byte, error) { return raw, nil }
	var reader retainedChatReader
	ctx := context.WithValue(t.Context(), retainedChatInventoryKey{}, &reader)
	target := source
	target.Bundle = "upgrade"
	if marked {
		target.Bundle = "next"
	}
	if err := reader.observeSource(ctx, &source, target.Bundle, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := bindUpgradeSelection(ctx, &target); err != nil {
		t.Fatal(err)
	}
	add, err := upgradeTeamDecision(ctx, &target)
	if err != nil || add == marked {
		t.Fatalf("team decision %v: %v", add, err)
	}
	return controller.Request{Space: target.Name, Method: upgradeDeclarationsMethod, Flags: map[string][]string{addTeamUpgradeFlag: {strconv.FormatBool(add)}}}
}

// The rewrite drops the only record of another folder, so the upgrade names it.
func TestUpgradeNamesAnIgnoredWorkdirSourceOnce(t *testing.T) {
	if !upgradeWorkerFixture(t) {
		return
	}
	raw := upgradeFixtureBytes(t, "release/released.yaml")
	for _, name := range []string{"box-a", "box-b", "box-c"} {
		path, _ := layout.BoxPath("work", name)
		body := bytes.ReplaceAll(raw, []byte("released"), []byte(name))
		if name != "box-a" {
			other := bytes.Replace(body, []byte("/var/lib/yoloctl/agentboxes/"+name), []byte("/srv/elsewhere"), 1)
			if bytes.Equal(other, body) {
				t.Fatal("the fixture has no ephemeral source")
			}
			body = other
		}
		// Box c only needs the schema conversion.
		if name != "box-c" {
			body = append(body, []byte("obsolete: true\n")...)
		}
		if err := manifestio.Write(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := selectedDeclarationRequest(t, true)
	run := func() string {
		var result, notice bytes.Buffer
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		if err := runControllerDeclarationUpgrade(ctx, req, &result, &notice); err != nil {
			t.Fatal(err)
		}
		return notice.String()
	}
	want := "Removed unknown settings from box box-a.\n" + ignoredSourceNotice("box-b", "/srv/elsewhere") + "\nRemoved unknown settings from box box-b.\n" + ignoredSourceNotice("box-c", "/srv/elsewhere") + "\n"
	if got := run(); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if got := run(); got != "" {
		t.Fatalf("a second upgrade said %q", got)
	}
}

func TestUpgradeSelectedDeclarationInterruption(t *testing.T) {
	if !upgradeWorkerFixture(t) {
		return
	}
	raw := upgradeFixtureBytes(t, "release/released.yaml")
	for _, name := range []string{"box-a", "box-b"} {
		path, _ := layout.BoxPath("work", name)
		body := bytes.ReplaceAll(raw, []byte("released"), []byte(name))
		body = append(body, []byte("obsolete: true\n")...)
		if err := manifestio.Write(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := selectedDeclarationRequest(t, false)
	var result, notice bytes.Buffer
	write := writeUpgradedDeclaration
	var writes []string
	run := func() error {
		result.Reset()
		notice.Reset()
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		return runControllerDeclarationUpgrade(ctx, req, &result, &notice)
	}
	lost := errors.New("lost publication reply")
	writeUpgradedDeclaration = func(path string, data []byte, mode os.FileMode) error {
		writes = append(writes, filepath.Base(path))
		if err := write(path, data, mode); err != nil {
			return err
		}
		return &controller.EffectsUncertain{Cause: lost}
	}
	err := run()
	if !errors.Is(err, lost) || notice.Len() != 0 || result.Len() != 0 || !slices.Equal(writes, []string{"box-a.yaml"}) {
		t.Fatalf("lost reply: %v %v %q %q", err, writes, &notice, &result)
	}
	a, err := agentbox.Load("work", "box-a")
	if err != nil || !slices.Equal(a.Features, []string{"yolo.chat.skill", "yolo.team"}) {
		t.Fatalf("first box %+v %v", a, err)
	}
	if _, err := agentbox.Load("work", "box-b"); err == nil {
		t.Fatal("second box already rewritten")
	}
	writeUpgradedDeclaration = func(path string, data []byte, mode os.FileMode) error {
		writes = append(writes, filepath.Base(path))
		return write(path, data, mode)
	}
	req = selectedDeclarationRequest(t, true)
	if err := run(); err != nil || notice.String() != "Removed unknown settings from box box-b.\n" || !slices.Equal(writes, []string{"box-a.yaml", "box-b.yaml"}) {
		t.Fatalf("retry %v %v %q", err, writes, &notice)
	}
	b, err := agentbox.Load("work", "box-b")
	if err != nil || !slices.Equal(b.Features, []string{"yolo.chat.skill"}) {
		t.Fatalf("second box %+v %v", b, err)
	}
	if err := run(); err != nil || notice.Len() != 0 || len(writes) != 2 {
		t.Fatalf("repeat %v %v %q", err, writes, &notice)
	}
}

func TestUpgradeSelectedDeclarationNotices(t *testing.T) {
	if !upgradeWorkerFixture(t) {
		return
	}
	if err := account.New("work", "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"chat-only", "opted-out", "ordinary"} {
		path, _ := layout.BoxPath("work", name)
		if err := manifestio.Write(path, upgradeFixtureBytes(t, "base/declarations/"+name+".yaml"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, _ := layout.BoxPath("work", "released")
	raw := append(upgradeFixtureBytes(t, "release/released.yaml"), []byte("    - gone-feature\nobsolete: true\n")...)
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	req := selectedDeclarationRequest(t, false)
	run := func(want string) {
		t.Helper()
		var result, notice bytes.Buffer
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		err := runControllerDeclarationUpgrade(ctx, req, &result, &notice)
		var reply declarationUpgradeResult
		if err != nil || json.Unmarshal(result.Bytes(), &reply) != nil || notice.String() != want || len(reply.Boxes) != strings.Count(want, "now declares") {
			t.Fatalf("notices %q reply %s error %v", &notice, &result, err)
		}
	}
	run("Box chat-only now declares yolo.team.\n" +
		"Box opted-out now declares yolo.team.\nRemoved unknown feature yolo.team.skill from box opted-out.\n" +
		"Box ordinary now declares yolo.team.\nBox released now declares yolo.team.\nRemoved unknown feature gone-feature from box released.\n")
	req = selectedDeclarationRequest(t, true)
	run("")
	cfg, err := agentbox.Load("work", "released")
	if err != nil || !slices.Equal(cfg.Features, []string{"yolo.chat.skill", "yolo.team"}) {
		t.Fatalf("features %+v %v", cfg, err)
	}
	cfg.Features = []string{"yolo.chat.skill"}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	removed, err := manifestio.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	run("")
	got, err := manifestio.Read(path)
	if err != nil || !bytes.Equal(got, removed) {
		t.Fatalf("marked upgrade reinserted team: %v", err)
	}
}

// Exercise review through the private worker, entity lock, admission and
// result-mode stop. Stand in for the VM, engine and live drift reads.
func TestUpgradeStopWorker(t *testing.T) {
	if !upgradeWorkerFixture(t) {
		return
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const script = `#!/bin/sh
[ "$1 $2 $3" = "inspect --type container" ] || exit 98
if [ "$4" = "$EXPECTED_ID" ] && [ ! -f "$UPGRADE_DETAILS" ]; then
  echo "1 errors: [no such object $4]" >&2
  exit 1
fi
case "$4" in
  ordinary|"$EXPECTED_ID") cat "$UPGRADE_DETAILS";;
  *) exit 99;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	boot := &spaceconfig.Bootstrap{Name: "work"}
	for _, scenario := range []string{"decline", "blank", "eof", "invalid", "unattended", "privileged", "agent", "kept", "uncertain", "discovery", "recheck", "resolved", "inspect", "new run", "declaration changed", "before retirement", "after retirement", "after allocation", "failed stop", "lost stop", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			raw := upgradeFixtureBytes(t, "base/declarations/ordinary.yaml")
			if scenario == "agent" {
				raw = bytes.ReplaceAll(upgradeFixtureBytes(t, "base/declarations/participant.yaml"), []byte("participant"), []byte("ordinary"))
				raw = bytes.ReplaceAll(raw, []byte("no_default_prompt: true\n"), nil)
			}
			privileged := scenario == "privileged"
			if privileged {
				raw = append(raw, []byte("privileged: true\n")...)
			}
			raw = bytes.Replace(raw, []byte("schema_version: 1"), []byte("schema_version: 2"), 1)
			path, _ := layout.BoxPath("work", "ordinary")
			if err := manifestio.Write(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			b := upgradeTestBox("ordinary", boxstate.RuntimeRunning, "")
			b.Space = "work"
			cfg, err := agentbox.Load(b.Space, b.Name)
			if err != nil {
				t.Fatal(err)
			}
			b.Config, b.Drift = cfg, boxstate.DriftNeedsRecreate
			drift := upgradeTestDrift(t, b, b.Drift)
			run := drift.Upgrade.Run
			if scenario == "agent" {
				b.Drift = boxstate.DriftInSync
				b.Reasons = []boxstate.Reason{{Code: boxstate.ReasonLauncherRecreate, Message: agentbox.RecreateWarning(b.Space, b.Name)}}
				drift.Drift, drift.Reasons = b.Drift, b.Reasons
			}
			argv := []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"}
			labels := map[string]string{agentbox.LabelKind: agentbox.KindAgentbox, agentbox.LabelAgentbox: b.Name, agentbox.LabelSpace: b.Space, agentbox.LabelRuntimeRevision: "1"}
			var mounts []map[string]any
			if privileged {
				argv = sandbox.PrivilegedEntrypointArgs("")
				labels[agentbox.LabelRuntimeMode], labels[agentbox.LabelLauncher] = "privileged", boxendpoint.Launcher
				mounts = []map[string]any{{"Source": boxendpoint.BinaryDir, "Destination": boxendpoint.BinaryDir, "RW": false}}
				drift.Upgrade.Mode = agentbox.RuntimeModePrivileged
			}
			detailsPath := filepath.Join(t.TempDir(), "details")
			t.Setenv("UPGRADE_DETAILS", detailsPath)
			t.Setenv("EXPECTED_ID", run.ID)
			started := run.StartedAt
			if scenario == "new run" {
				started = "2026-12-18T11:00:00Z"
			}
			details, err := json.Marshal([]map[string]any{{"Id": run.ID, "Name": b.Name, "Path": argv[0], "Args": argv[1:], "Config": map[string]any{"Labels": labels}, "Mounts": mounts, "HostConfig": map[string]bool{"Privileged": privileged}, "State": map[string]any{"Status": "running", "Running": true, "Pid": run.PID, "StartedAt": started}}})
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "inspect" {
				details = []byte("unreadable")
			}
			if err := os.WriteFile(detailsPath, details, 0600); err != nil {
				t.Fatal(err)
			}
			newBoxStateResolver = func() boxstate.Resolver {
				return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) {
					return []container.Container{{Name: b.Name, ID: run.ID, Status: "Up"}}, nil
				}}
			}
			resolveStaleSessionsFn = func(context.Context, string, []string, func(context.Context, boxstate.Box)) ([]boxstate.Box, error) {
				return []boxstate.Box{b}, nil
			}
			readUpgradeTargetFn = func(context.Context, boxstate.Box) (*upgradeTarget, string, error) { return drift.Upgrade, "", nil }
			reads, admitted, stops := 0, 0, 0
			readUpgradeStopLauncher = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
				reads++
				if scenario == "uncertain" {
					return agentbox.LauncherSupport{}, &controller.OutcomeUnknown{ID: "first", Space: b.Space, Method: upgradeReviewInventoryMethod, Cause: io.EOF}
				}
				if scenario == "discovery" || scenario == "recheck" && reads == 2 {
					return agentbox.LauncherSupport{}, errors.New("launcher unreadable")
				}
				return agentbox.LauncherSupport{NeedsRecreate: scenario != "resolved" || reads == 1}, nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx = controller.WithEffectGate(ctx, func(context.Context, controller.EffectIntent) error { admitted++; return nil })
			var steps []string
			old := boxTarget{Present: true, Native: true, ID: run.ID, Running: true, Run: run}
			upgradeStopSteps = func(_ *container.Client, space, name string, _ io.Writer) boxStopSteps {
				if space != b.Space || name != b.Name || admitted != 1 {
					t.Fatal("unapproved stop")
				}
				return boxStopSteps{
					read:     func(context.Context) (boxTarget, error) { steps = append(steps, "read"); return old, nil },
					holder:   func(context.Context, bool) error { steps = append(steps, "holder"); return nil },
					forwards: func(context.Context, bool) error { steps = append(steps, "forwards"); return nil },
					stop: func(ctx context.Context, target boxTarget) error {
						if !container.RequiresStopRun(ctx) || target.Run != run {
							t.Fatal("unbound stop")
						}
						steps = append(steps, "stop")
						switch scenario {
						case "failed stop":
							return errors.New("stop refused")
						case "lost stop":
							return &agentbox.NativeEffectsUncertain{Cause: errors.New("lost stop reply")}
						}
						old.Running, old.RunStopped, old.Run.PID = false, true, 0
						return nil
					},
					endpoint:       func(context.Context) error { steps = append(steps, "endpoint"); return nil },
					sessionState:   func(context.Context) error { steps = append(steps, "session"); return nil },
					reapNamespaces: func(context.Context) error { steps = append(steps, "namespace"); return nil },
				}
			}
			callControllerView = func(ctx context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				switch req.Method {
				case upgradeReviewInventoryMethod:
					return runUpgradeReviewInventory(ctx, req, streams.Out)
				case upgradeStopMethod:
					stops++
					if scenario == "declaration changed" {
						if err := manifestio.Write(path, append(raw, []byte("role: dev\n")...), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return runControllerUpgradeStop(ctx, req, streams.Out, streams.Err)
				default:
					t.Fatalf("unexpected operation %s", req.Method)
					return nil
				}
			}
			var log bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &log))
			answer := "n\n"
			switch scenario {
			case "blank":
				answer = "\n"
			case "eof", "unattended":
				answer = ""
			case "invalid":
				answer = "invalid\n"
			case "before retirement", "after retirement", "after allocation", "cancel":
				answer = "y\n"
			}
			const remedy = "correct the kept settings"
			selected := &selectedUpgradeState{}
			kept := slices.Contains([]string{"kept", "inspect", "uncertain", "discovery", "recheck", "resolved"}, scenario)
			if kept {
				selected.kept = map[string]upgradedDeclaration{b.Name: {Name: b.Name, ID: cfg.ID, Kept: remedy}}
			}
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{interactive: scenario != "unattended", in: strings.NewReader(answer), errw: io.Discard,
					inventory: func(ctx context.Context) ([]boxstate.Box, error) {
						if kept {
							return readUpgradeReviewInventory(ctx, boot, io.Discard, selected)
						}
						return []boxstate.Box{b}, nil
					},
					drift: func(context.Context, []string) ([]boxDriftView, error) { return []boxDriftView{drift}, nil }},
				room: upgradeNoRoom, kept: selected.kept, selected: selected,
				stop: func(ctx context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
					return upgradeStopForHost(ctx, boot, target, io.Discard)
				},
				recreate: func(_ context.Context, row spaceUpgradeRow) error {
					if answer != "y\n" {
						t.Fatal("replaced without consent")
					}
					if scenario == "cancel" {
						cancel()
						return context.Canceled
					}
					if scenario == "after allocation" {
						b.Container.ID = strings.Repeat("b", 64)
					}
					if scenario != "before retirement" {
						t.Setenv("UPGRADE_DETAILS", filepath.Join(bin, "gone"))
					}
					return errors.New("replacement failed")
				},
			}
			err = runSpaceUpgrade(ctx, b.Space, ops)
			out := log.String()
			wantSuccess := slices.Contains([]string{"decline", "blank", "agent", "privileged", "new run"}, scenario)
			if (err == nil) != wantSuccess {
				t.Fatalf("status %v, output %s", err, out)
			}
			switch scenario {
			case "uncertain":
				if !haltSpaceUpgrade(err) || reads != 1 || stops != 0 || strings.Count(err.Error(), "box ordinary final upgrade stop:") != 1 {
					t.Fatalf("uncertain read %v, stops %d, reads %d", err, stops, reads)
				}
			case "discovery", "recheck", "inspect":
				wantStops := 0
				if scenario == "recheck" {
					wantStops = 1
				}
				if strings.Count(err.Error(), "box ordinary final upgrade stop:") != 1 || stops != wantStops {
					t.Fatalf("read accounting %v, stops %d, reads %d", err, stops, reads)
				}
				if scenario != "inspect" && (reads != wantStops+1 || !strings.Contains(err.Error(), "launcher unreadable")) {
					t.Fatalf("read accounting %v, stops %d, reads %d", err, stops, reads)
				}
			case "resolved":
				if reads != 2 || strings.Contains(err.Error(), "final upgrade stop") {
					t.Fatalf("resolved drift %v reads %d", err, reads)
				}
			case "after retirement", "after allocation":
				if !strings.Contains(err.Error(), "replacement failed") || strings.Contains(err.Error(), "final upgrade stop") || stops != 1 {
					t.Fatalf("retirement %v stops %d", err, stops)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) || stops != 0 {
					t.Fatal(err)
				}
			case "declaration changed":
				if !strings.Contains(err.Error(), "declaration changed") {
					t.Fatal(err)
				}
			case "failed stop", "lost stop":
				if !slices.Contains(steps, "stop") || !old.Running || strings.Contains(out, "ordinary: stopped:") {
					t.Fatalf("failed stop %v %v %s", err, steps, out)
				}
				return
			case "new run":
			case "before retirement":
				if !strings.Contains(err.Error(), "replacement failed") {
					t.Fatal(err)
				}
				fallthrough
			default:
				want := "needs recreation, run yoloctl box recreate ordinary --space " + b.Space
				if kept {
					want = remedy
				}
				if old.Running || stops != 1 || !slices.Equal(steps, []string{"read", "holder", "forwards", "stop", "endpoint", "session", "read"}) || strings.Count(out, upgradeStopWarning) != 1 || strings.Count(out, "ordinary: stopped: "+want) != 1 {
					t.Fatalf("stop %v steps %v err %v output %s", stops, steps, err, out)
				}
				return
			}
			if admitted != 0 || len(steps) != 0 || strings.Contains(out, "ordinary: stopped:") {
				t.Fatalf("unproved effect %v %v %s", err, steps, out)
			}
		})
	}
}

// A frozen Codex declaration with the old prompt field and masked managed
// mount is kept by the actual declaration worker. A successful empty native
// inventory settles its final stop without changing the invalid view or the
// corrective edit; a failed inventory retains the unresolved stop.
func TestUpgradeKeptInvalidDeclarationFinalStopAbsence(t *testing.T) {
	if !upgradeWorkerFixture(t) {
		return
	}
	if err := account.New("work", "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	const name = "masking"
	raw := upgradeFixtureBytes(t, "base/declarations/masking.yaml")
	path, err := layout.BoxPath("work", name)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifestio.Write(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var response, notices bytes.Buffer
	ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error {
		t.Fatal("the kept declaration admitted a write")
		return nil
	})
	if err := runControllerDeclarationUpgrade(ctx, selectedDeclarationRequest(t, false), &response, &notices); err != nil {
		t.Fatal(err)
	}
	var declarations declarationUpgradeResult
	if err := json.Unmarshal(response.Bytes(), &declarations); err != nil {
		t.Fatal(err)
	}
	identity, err := agentbox.ReadUpgradeIdentity(raw, "work", name)
	if err != nil {
		t.Fatal(err)
	}
	kept := declarations.kept()
	if len(kept) != 1 || kept[name].ID != identity.ID || !strings.Contains(notices.String(), "yoloctl box edit masking --space work") || !strings.Contains(notices.String(), "/etc/codex") || !strings.Contains(notices.String(), "yolo.team") {
		t.Fatalf("kept declaration %+v, notices %q", kept, notices.String())
	}
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "listed absent", true: "list failed"}[failed], func(t *testing.T) {
			lists := 0
			newBoxStateResolver = func() boxstate.Resolver {
				return boxstate.Resolver{
					ListContainers: func(context.Context, string) ([]container.Container, error) {
						lists++
						if failed {
							return nil, errors.New("inventory unreadable")
						}
						return nil, nil
					},
					ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
						t.Fatal("probed an unlisted container")
						return boxstate.SessionInfo{}
					},
					InspectActual: func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
						t.Fatal("inspected drift for the kept declaration")
						return agentbox.ActualState{}, nil
					},
				}
			}
			// A raw engine inspection would be an erroneous second probe.
			// Do not let the fixture invoke a real runtime tool.
			bin := t.TempDir()
			marker := filepath.Join(bin, "inspected")
			t.Setenv("E1_INSPECT_MARKER", marker)
			if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte("#!/bin/sh\ntouch \"$E1_INSPECT_MARKER\"\nexit 99\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			boot := &spaceconfig.Bootstrap{Name: "work"}
			selected := &selectedUpgradeState{kept: kept}
			callControllerView = func(ctx context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if req.Method != upgradeReviewInventoryMethod || !slices.Equal(req.Args, []string{name}) {
					t.Fatalf("unexpected review call %+v", req)
				}
				return runUpgradeReviewInventory(ctx, req, streams.Out)
			}
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{inventory: func(ctx context.Context) ([]boxstate.Box, error) {
					boxes, err := readUpgradeReviewInventory(ctx, boot, io.Discard, selected)
					if err != nil || len(boxes) != 1 || boxes[0].Declaration != boxstate.DeclarationInvalid || boxes[0].Runtime != boxstate.RuntimeUnknown || boxes[0].Container != nil || boxes[0].Config == nil || boxes[0].Config.ID != identity.ID {
						t.Fatalf("kept review changed its declaration or runtime view: %+v %v", boxes, err)
					}
					return boxes, nil
				}, drift: func(context.Context, []string) ([]boxDriftView, error) {
					t.Fatal("reviewed kept declaration for drift")
					return nil, nil
				}},
				room: upgradeNoRoom, kept: kept, selected: selected,
				stop: func(context.Context, upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
					t.Fatal("stopped without a proven running target")
					return upgradeFinalStopResult{}, nil
				},
				recreate: func(context.Context, spaceUpgradeRow) error {
					t.Fatal("recreated a kept declaration")
					return nil
				},
			}
			var log bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &log))
			err := runSpaceUpgrade(ctx, "work", ops)
			if err == nil || classifyError(err) == exitOK || !strings.Contains(err.Error(), "1 declaration was kept; correct the reported settings and repeat upgrade") {
				t.Fatalf("kept declaration did not fail upgrade: %v", err)
			}
			wantStopErrors := 0
			if failed {
				wantStopErrors = 1
			}
			if (selected.keptStopErr != nil) != failed || strings.Count(err.Error(), "box masking final upgrade stop:") != wantStopErrors || len(selected.keptStops) != 0 || lists != 1 || strings.Contains(log.String(), upgradeStopWarning) || strings.Contains(log.String(), "stopped at the end of upgrade") {
				t.Fatalf("list=%d failed=%t kept stops=%v stop err=%v err=%v log=%q", lists, failed, selected.keptStops, selected.keptStopErr, err, log.String())
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("second engine probe: %v", err)
			}
			got, err := manifestio.Read(path)
			if err != nil || !bytes.Equal(got, raw) {
				t.Fatalf("kept declaration bytes changed: %v", err)
			}
		})
	}
}
