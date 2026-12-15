package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

// A server box the inventory lists as running but whose inspection already
// sees it stopped gets the plain ensure line, through ensure's real checks:
// only the inspected running state earns the advice to stop it.
func TestChatRestartTrustsTheInspectedServerBoxState(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_CHAT_RESTART_BOX_NATIVE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatRestartTrustsTheInspectedServerBoxState$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_RESTART_BOX_NATIVE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native chat server fixture: %v\n%s", err, out)
		}
		return
	}
	f := newChatConnectionFixture(t)
	s := f.store
	for _, rel := range []string{"config/boxes", "config/accounts", ".controller"} {
		if err := os.MkdirAll(filepath.Join(s.Disk, rel), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Render(f.room); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: s.DiskID, DiskUUID: "fixture", DiskMount: s.Disk, ConfigDir: filepath.Join(s.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(s.Disk, "host"), UID: s.UID, GID: s.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	projection, err := s.Projection(managedchat.Box{Name: f.room.Server.Name, ID: f.room.Server.ID})
	if err != nil || projection == nil || !projection.Server {
		t.Fatal("server fixture has no private projection", projection, err)
	}
	f.cfg.SchemaVersion = agentbox.SchemaVersion
	manifest, err := layout.BoxPath(f.cfg.Space, f.cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := yaml.Marshal(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg
	mounts := make([]map[string]any, 0, len(projection.Binds))
	for _, b := range projection.Binds {
		mounts = append(mounts, map[string]any{"Source": b.Source, "Destination": b.Target, "RW": !b.ReadOnly})
	}
	labels := map[string]string{agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: cfg.Space,
		managedchat.RoomLabel: projection.RoomID, managedchat.BoxLabel: projection.BoxID, managedchat.MemberLabel: projection.MemberID,
		managedchat.RoleLabel: "server", managedchat.IncarnationLabel: managedchat.NewID()}
	bin := t.TempDir()
	inspectFile := filepath.Join(t.TempDir(), "inspect.json")
	t.Setenv("YOLOCTL_TEST_CHAT_SERVER_INSPECT", inspectFile)
	spy := "#!/bin/sh\nif [ \"$#\" = 2 ] && [ \"$1\" = inspect ] && [ \"$2\" = " + cfg.Name + " ]; then exec /bin/cat \"$YOLOCTL_TEST_CHAT_SERVER_INSPECT\"; fi\nexit 91\n"
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(spy), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	inspected := func(running bool) {
		t.Helper()
		status := "exited"
		if running {
			status = "running"
		}
		raw, err := json.Marshal([]any{map[string]any{"Id": f.id, "Name": cfg.Name,
			"State":  map[string]any{"Status": status, "Running": running},
			"Config": map[string]any{"Labels": labels, "Env": []string{"PATH=/usr/bin"}}, "Mounts": mounts}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(inspectFile, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}

	previous := chatRestartFn
	t.Cleanup(func() { chatRestartFn = previous })
	// The inventory lists the server as up; ensure's real checks inspect it.
	listed := []boxstate.Box{{Name: cfg.Name, Declaration: boxstate.DeclarationDeclared, Config: &cfg,
		Container: &container.Container{Name: cfg.Name}, Runtime: boxstate.RuntimeRunning}}
	chatRestartFn.resolve = func(_ context.Context, _ string) ([]boxstate.Box, error) { return listed, nil }
	restart := func() error {
		return restartManagedChatService(t.Context(), "work", s, io.Discard, io.Discard, func([]boxstate.Box, io.Writer) error {
			t.Fatal("a box room reached role publication")
			return nil
		})
	}

	inspected(false)
	if err := restart(); err == nil || err.Error() != "Run yoloctl chat ensure --space work to set up chat first." {
		t.Fatalf("listed up, inspected stopped: %v", err)
	}
	inspected(true)
	if err := restart(); err == nil || err.Error() != "This room uses a server box. Run yoloctl box stop "+cfg.Name+" --space work and then yoloctl chat ensure --space work." {
		t.Fatalf("listed up, inspected running: %v", err)
	}
}
