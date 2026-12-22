package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/audit"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

// The collector drops a metadata snapshot older than 15 seconds: events then
// lose their box name for good. A long command that holds the space lock must
// not delay the snapshot, while a running audit command must.
func TestAuditMetadataStaysFreshInABusySpace(t *testing.T) {
	scenario := os.Getenv("YOLOCTL_TEST_AUDIT_METADATA_BUSY")
	if scenario == "" {
		for _, scenario := range []string{"agent.update", "audit.enable"} {
			t.Run(scenario, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAuditMetadataStaysFreshInABusySpace$")
				cmd.Env = append(os.Environ(), "YOLOCTL_TEST_AUDIT_METADATA_BUSY="+scenario)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s", err, out)
				}
			})
		}
		return
	}
	disk := t.TempDir()
	c := spaceenv.Context{Schema: 1, Space: "test", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: "/projects", Writable: true}}}
	if err := spaceenv.Configure(c); err != nil {
		t.Fatal(err)
	}
	raw, err := yaml.Marshal(spaceconfig.Settings{SchemaVersion: 1, Name: "test", DefaultAccount: "personal", DefaultWorkdir: "/projects", Audit: &spaceconfig.AuditSettings{Enabled: true, Version: audit.Version, RulesSHA256: audit.RulesDigest()}})
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(c.ConfigDir, "space.yaml", raw, 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(disk, "run", "metadata.tsv")
	auditMetadataPath = func() string { return target }
	space := make(chan struct{}, 1) // the space lock
	auditAcquire = func(ctx context.Context, _ string, _ bool) (func(), error) {
		select {
		case space <- struct{}{}:
			return func() { <-space }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	auditBackendSupport = func(context.Context, *container.Client) error { return nil }
	auditObserveLabels = func(context.Context, string) ([]container.AuditLabelObservation, error) {
		return []container.AuditLabelObservation{{ID: strings.Repeat("a", 64), Schema: "1", Kind: "agentbox", Box: "worker", Space: "test", Agent: "none", Account: "none", RuntimeMode: "confined", Network: "false"}}, nil
	}
	auditServiceState = func(context.Context, *container.Client, string) (string, error) { return "active", nil }

	synctest.Test(t, func(t *testing.T) {
		var logged bytes.Buffer
		restore := bindCLITestLogger(t, &logged)
		defer restore()
		hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "test", Generation: "generation"}
		server := &controller.Server{
			Hello: hello, DiskID: c.DiskID, Receipts: controller.Receipts{Dir: t.TempDir()},
			Operations: map[string]controller.Operation{scenario: {Mutates: true, EffectGated: true}},
			Execute: func(ctx context.Context, _ controller.Principal, _ controller.Request, streams controller.Streams) (int, error) {
				release, err := auditAcquire(ctx, "test", true)
				if err != nil {
					return 1, err
				}
				defer release()
				writes := controller.Resource{Kind: controller.ResourceBox, Name: "worker"}
				if scenario == "audit.enable" {
					writes = controller.Resource{Kind: controller.ResourceAudit}
				}
				if err := streams.BeginEffects(ctx, controller.EffectIntent{Scope: &controller.Scope{Writes: []controller.Resource{writes}}}); err != nil {
					return 1, err
				}
				time.Sleep(3 * time.Minute)
				return 0, nil
			},
		}
		stop := startAuditRetention(t.Context(), server)
		defer stop()
		time.Sleep(10 * time.Second)
		done := make(chan struct{})
		go func() {
			defer close(done)
			local, remote := net.Pipe()
			served := make(chan struct{})
			go func() { defer close(served); server.ServeConn(t.Context(), remote, controller.Principal{}) }()
			err := controller.Call(t.Context(), local, hello, controller.Request{Method: scenario, ID: "three-minutes-of-work", Space: "test"}, controller.ClientIO{Out: io.Discard, Err: io.Discard})
			<-served
			if err != nil {
				t.Error(err)
			}
		}()
		var last string
		var changed time.Time
		var oldest time.Duration
		for range 170 {
			raw, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != last {
				last, changed = string(raw), time.Now()
			}
			oldest = max(oldest, time.Since(changed))
			time.Sleep(time.Second)
		}
		<-done
		stop()
		if strings.Contains(logged.String(), "deferred") {
			t.Fatalf("beside %s the audit loop logged %q", scenario, &logged)
		}
		if stale := oldest > 15*time.Second; stale != (scenario == "audit.enable") {
			t.Fatalf("beside %s the snapshot got %s old", scenario, oldest)
		}
	})
}
