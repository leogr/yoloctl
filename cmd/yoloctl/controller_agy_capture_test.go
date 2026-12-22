package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/trigger"
	"gopkg.in/yaml.v3"
)

func TestAgyUpdateCapturesOnlyItsInstalledRun(t *testing.T) {
	setupExistingStartFixture(t, "none")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Agent, cfg.Account, cfg.Model, cfg.Effort = "agy", "operator", "neon", "high"
	// This case exercises a declaration saved before first allocations received IDs.
	cfg.ID = ""
	legacy, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.Path(), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	release, err := nativerelease.Lookup(profile.NativeRelease)
	if err != nil {
		t.Fatal(err)
	}
	state, err := modelcatalog.OpenAgyState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	cid := strings.Repeat("a", 64)
	bin := os.Getenv("START_TEST_FIXTURE")
	t.Setenv("AGY_FIXTURE_METADATA", release.MetadataPath())
	const oldRun = "2026-12-11T00:00:00Z"
	const newRun = "2026-12-11T00:01:00Z"
	writeRun := func(started string) {
		t.Helper()
		raw := fmt.Sprintf(`[{"Id":%q,"Name":"coder","Config":{"Labels":{"yoloctl.account":"operator"}},"State":{"Status":"running","Running":true,"Pid":4242,"StartedAt":%q}}]`, cid, started)
		if err := os.WriteFile(filepath.Join(bin, "agy-run.json"), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeRun(oldRun)
	script := `#!/bin/sh
case "$*" in
  *'nerdctl inspect'*) cat "$START_TEST_FIXTURE/agy-run.json" ;;
  *'nerdctl exec'*' cat '*"$AGY_FIXTURE_METADATA") printf '%s\n' '{"version":"1.5.26"}' ;;
  *'nerdctl exec'*'/native-release-install'*) exit 0 ;;
  *) exit 92 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	oldInstaller, oldListing := inspectNativeInstaller, runAgyListing
	t.Cleanup(func() { inspectNativeInstaller, runAgyListing = oldInstaller, oldListing })
	inspectNativeInstaller = func(*container.Details) (bool, error) { return true, nil }

	var queue []agyCapture
	imageCall := func(_ context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
		switch req.Action {
		case "agy-selection":
			installed, models := state.Selection(*req.Agy)
			return controller.ImageReply{Agy: &installed, AgyCatalog: models}, nil
		case "agy-install":
			installed, err := state.Install(*req.Agy)
			if err == nil && req.AgyRun != nil {
				queue = append(queue, agyCapture{install: installed, run: *req.AgyRun})
			}
			return controller.ImageReply{Agy: &installed}, err
		default:
			return controller.ImageReply{}, fmt.Errorf("unexpected checkpoint %q", req.Action)
		}
	}
	ctx := context.WithValue(t.Context(), warmKey{}, &imageWarmState{call: imageCall})
	ctx = modelcatalog.WithAgyPublisher(ctx, func(ctx context.Context, target modelcatalog.AgyInstall) error {
		_, err := imageCall(ctx, controller.ImageRequest{Action: "agy-install", Agy: &target})
		return err
	})
	target := modelcatalog.AgyInstall{Box: cfg.Name, Container: cid, Account: cfg.Account}
	modelcatalog.SeedAgyInstallation(ctx, target, &modelcatalog.PreparedModels{AgyVersion: "1.5.25"})
	if selected, _ := state.Selection(target); selected.Version != "1.5.25" || selected.Declaration != "" {
		t.Fatalf("ordinary box did not get its image version: %+v", selected)
	}

	listings := 0
	runAgyListing = func(_ context.Context, box string, argv []string, _ *os.File, out, _ io.Writer) error {
		listings++
		want := []string{"env", "AGY_CLI_DISABLE_AUTO_UPDATE=true", nativerelease.AgyBinary, "--output-format", "json", "models"}
		if box != cfg.Name || !slices.Equal(argv, want) {
			t.Errorf("listing got %q %v, want %q %v", box, argv, cfg.Name, want)
		}
		_, err := io.WriteString(out, `{"command":{"data":{"models":[{"id":"gemini-5-neon-high","label":"Gemini Neon (High)"}]}}}`)
		return err
	}
	update := func(wantJobs int) {
		t.Helper()
		if err := installAgentLatest(ctx, container.New(cfg.Space), cid, cfg.Name, profile); err != nil {
			t.Fatal(err)
		}
		if len(queue) != wantJobs {
			t.Fatalf("queued %d agy captures, want %d", len(queue), wantJobs)
		}
	}
	update(1)
	writeRun(newRun)
	captureAgyModels(ctx, cfg.Space, state, queue[0])
	if installed, models := state.Selection(target); installed.Version != "1.5.26" || listings != 0 || len(models) != 0 {
		t.Fatalf("stale job listed or published after same-CID restart: %+v, %d listings, %v", installed, listings, models)
	}
	update(2)
	// Adding the first trigger assigns an ID without replacing this run.
	before := *cfg
	cfg.Triggers = trigger.List{{Name: "check", On: trigger.BoxStarted,
		Run: trigger.Action{Command: []string{"box", "show", cfg.Name}}}}
	if !onlyTriggerChanges(&before, cfg) {
		t.Fatal("fixture changed more than triggers")
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	cfg, err = agentbox.Load(before.Space, before.Name)
	if err != nil || cfg.ID == "" || queue[1].install.Declaration != "" {
		t.Fatalf("first trigger did not assign a declaration ID after queuing: %+v, %v", cfg, err)
	}
	if installed, models := readAgySelection(ctx, cfg, cid, nil); installed.Version != "1.5.26" || len(models) != 0 {
		t.Fatalf("trigger-only save lost the running installation: %+v, %v", installed, models)
	}
	captureAgyModels(ctx, cfg.Space, state, queue[1])
	installed, models := readAgySelection(ctx, cfg, cid, nil)
	if got := models.Resolve(installed.Version, "Gemini Neon (High)", "low"); got.Key != "gemini-5-neon" || got.Level != "high" || got.Effort != "" {
		t.Fatalf("capture lost fixed level: %+v", got)
	}
	if model, ok := models.ResolveAgyModel("neon"); !ok || model != "gemini-5-neon" || listings != 1 || installed.Version != "1.5.26" {
		t.Fatalf("current job did not publish: %+v, %d listings, %q", installed, listings, model)
	}

	b := boxstate.Box{
		Name: cfg.Name, Space: cfg.Space, Config: cfg, Runtime: boxstate.RuntimeRunning,
		Container: &container.Container{ID: cid[:12]},
	}
	view := inspectAgySelection(ctx, b, &inspectRuntime{containerID: cid})
	if view.Source != "account catalog" || view.Version != "1.5.26" || view.Remedy != "" {
		t.Fatalf("inspect did not use the full CID: %+v", view)
	}
	report := inspectReport{ModelResolution: &inspectModelResolution{AgyCatalog: view}}
	var human bytes.Buffer
	if err := writeInspectHuman(&human, report); err != nil {
		t.Fatal(err)
	}
	if got := human.String(); strings.Count(got, "Catalog: account catalog · Version: 1.5.26") != 1 ||
		strings.Contains(got, "agent update") {
		t.Fatalf("inspect human: %s", got)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"agy_catalog":{"version":"1.5.26","source":"account catalog"}`)) {
		t.Fatalf("inspect JSON: %s", raw)
	}
	if view := inspectAgySelection(ctx, b, nil); view != nil {
		t.Fatalf("failed runtime inspection yielded misleading advice: %+v", view)
	}
	cfg.Model = "hydrogen"
	view = inspectAgySelection(ctx, b, &inspectRuntime{containerID: cid})
	if view.Reason != "" || view.Remedy != "" {
		t.Fatalf("inspect rejected a literal family: %+v", view)
	}
}
