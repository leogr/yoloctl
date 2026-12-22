package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestOpenCodeCatalogForceRefusesOldImage(t *testing.T) {
	id := strings.Repeat("a", 64)
	_, calls := maintenanceTargetFixture(t, `[{"Id":"`+id+`","Name":"coder"}]`)
	cfg := &agentbox.Config{Space: "work", Name: "coder", Agent: "opencode", Account: "main"}
	sessionImageFixtureFor(t, cfg, "local/recipe:old", nil)
	raw, err := json.Marshal(container.Container{ID: id, Name: cfg.Name, Status: "Up", Labels: "yoloctl.agent=opencode"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_TEST_MAINTENANCE_LIST", string(raw))
	cmd := newAgentUpdateCmd()
	cmd.SetArgs([]string{"opencode", "--space", "work", "--force"})
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err = cmd.ExecuteContext(t.Context())
	if err == nil || !strings.Contains(err.Error(), "yoloctl box recreate coder --space work --no-attach") {
		t.Errorf("want the recreation remedy, got %v", err)
	}
	for _, args := range calls() {
		if args[2] == "exec" {
			t.Fatal("ran maintenance against stale image")
		}
	}
}

func TestOpenCodeCatalogUpdate(t *testing.T) {
	old := &modelcatalog.OpenCodeCatalog{Version: "2.6.6"}
	newer := &modelcatalog.OpenCodeCatalog{Version: "2.6.7"}
	failed := errors.New("install failed")
	replaced := errors.New("different run")
	storage := errors.New("storage failed")
	for _, tt := range []struct {
		name                     string
		changed, cancel, stopped bool
		installErr, storageErr   error
		captured, want           *modelcatalog.OpenCodeCatalog
		err                      error
	}{
		{name: "success", changed: true, captured: newer, want: newer},
		{name: "unavailable after replacement", changed: true},
		{name: "unavailable unchanged", want: old},
		{name: "unchanged failure", installErr: failed, want: old, err: failed},
		{name: "partial installation", changed: true, installErr: failed, err: failed},
		{name: "cancelled", cancel: true, captured: newer, err: context.Canceled},
		{name: "other run", stopped: true, captured: newer, err: replaced},
		{name: "unsafe storage", storageErr: storage, want: old, err: storage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			selected, installed := old, false
			steps := openCodeUpdateSteps{
				verify: func() error {
					if installed && tt.stopped {
						return replaced
					}
					return nil
				},
				fingerprint: func() (string, error) {
					if installed && tt.changed {
						return "after", nil
					}
					return "before", nil
				},
				publish: func(c *modelcatalog.OpenCodeCatalog) error {
					if tt.storageErr != nil {
						return tt.storageErr
					}
					selected = c
					return nil
				},
				install: func() error {
					if selected != nil {
						t.Fatal("old table still selected at install")
					}
					installed = true
					return tt.installErr
				},
				capture: func() *modelcatalog.OpenCodeCatalog {
					if !installed || tt.installErr != nil {
						t.Fatal("captured without successful install")
					}
					if tt.cancel {
						cancel()
					}
					return tt.captured
				},
			}
			if err := steps.run(ctx, old); !errors.Is(err, tt.err) || selected != tt.want || installed != (tt.storageErr == nil) {
				t.Fatalf("selected %v, installed %t, error %v", selected, installed, err)
			}
		})
	}
}
