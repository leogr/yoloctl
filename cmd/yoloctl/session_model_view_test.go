package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// A view of an agy box hands the controller the run only when its current
// report names a conversation.
func TestAgyViewHandsOverTheReportedRun(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_AGY_VIEW") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestAgyViewHandsOverTheReportedRun$", "-test.v")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_AGY_VIEW=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native context fixture: %v\n%s", err, out)
		}
		return
	}
	disk, bin := t.TempDir(), t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	cid, started := strings.Repeat("a", 64), "2026-12-11T00:00:00Z"
	details := fmt.Sprintf(`[{"Id":%q,"Name":"coder","Config":{"Labels":{%q:"work",%q:"coder",%q:"owner",%q:"agy"}},"State":{"Status":"running","Running":true,"Pid":421,"StartedAt":%q}}]`,
		cid, agentbox.LabelSpace, agentbox.LabelAgentbox, agentbox.LabelAccount, agentbox.LabelAgent, started)
	script := "#!/bin/sh\ncat <<'END'\n" + details + "\nEND\n"
	for _, name := range []string{"sudo", "nerdctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	profile, err := agentprofile.Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	asked, calls := (*container.Run)(nil), 0
	ctx := context.WithValue(t.Context(), warmKey{}, &imageWarmState{call: func(_ context.Context, req controller.ImageRequest) (controller.ImageReply, error) {
		if req.Action != "agy-selection" {
			return controller.ImageReply{}, fmt.Errorf("unexpected action %q", req.Action)
		}
		calls++
		asked = req.AgyRun
		return controller.ImageReply{Agy: &modelcatalog.AgyInstall{}}, nil
	}})
	cfg := &agentbox.Config{Space: "work", Name: "coder", Agent: "agy", Account: "owner", Model: "neon"}
	readSelectionCatalog(ctx, cfg, profile)
	if calls != 1 || asked != nil {
		t.Fatalf("a view without a conversation report: %d calls, run %+v", calls, asked)
	}
	ctx = agentsession.WithConversationReport(ctx)
	// The same container after a restart is not the run that reported.
	readSelectionCatalog(agentsession.WithSelectionRun(ctx, container.Run{ID: cid, StartedAt: "2026-12-10T00:00:00Z", PID: 99}), cfg, profile)
	// `box session` knows only the container, so it can't tell.
	readSelectionCatalog(agentsession.WithSelectionRun(ctx, container.Run{ID: cid}), cfg, profile)
	if asked != nil {
		t.Fatalf("a report of another or an unknown run passed run %+v", asked)
	}
	calls = 0
	want := container.Run{ID: cid, StartedAt: started, PID: 421}
	readSelectionCatalog(agentsession.WithSelectionRun(ctx, want), cfg, profile)
	if calls != 1 || asked == nil || *asked != want {
		t.Fatalf("a view with a conversation report: %d calls, run %+v, want %+v", calls, asked, want)
	}
}
