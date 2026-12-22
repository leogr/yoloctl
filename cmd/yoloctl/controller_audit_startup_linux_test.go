package main

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/audit"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmservice"
	"gopkg.in/yaml.v3"
)

// The enabled collector must start after a boot, whatever arrives meanwhile. Each
// case needs its own process, because the space context is set once.
func TestAuditStartupReconciliationSurvivesAChange(t *testing.T) {
	scenario := os.Getenv("YOLOCTL_TEST_AUDIT_STARTUP")
	if scenario == "" {
		for _, scenario := range []string{"undisturbed", "canceled by a change", "refused beside a change", "failed", "disabled meanwhile", "failure before unlock"} {
			t.Run(scenario, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAuditStartupReconciliationSurvivesAChange$")
				cmd.Env = append(os.Environ(), "YOLOCTL_TEST_AUDIT_STARTUP="+scenario)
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
	save := func(enabled bool) {
		raw, err := yaml.Marshal(spaceconfig.Settings{SchemaVersion: 1, Name: "test", DefaultAccount: "personal", DefaultWorkdir: "/projects", Audit: &spaceconfig.AuditSettings{Enabled: enabled, Version: audit.Version, RulesSHA256: audit.RulesDigest()}})
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(c.ConfigDir, "space.yaml", raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	save(true)
	target := filepath.Join(disk, "run", "metadata.tsv")
	auditMetadataPath = func() string { return target }
	auditAcquire = func(context.Context, string, bool) (func(), error) { return func() {}, nil }
	auditBackendSupport = func(context.Context, *container.Client) error { return nil }
	auditObserveLabels = func(context.Context, string) ([]container.AuditLabelObservation, error) {
		return []container.AuditLabelObservation{{ID: strings.Repeat("a", 64), Schema: "1", Kind: "agentbox", Box: "worker", Space: "test", Agent: "none", Account: "none", RuntimeMode: "confined", Network: "false"}}, nil
	}
	var running atomic.Bool
	var starts atomic.Int32
	auditServiceState = func(ctx context.Context, _ *container.Client, _ string) (string, error) {
		select { // a guest command
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
		if running.Load() {
			return "active", nil
		}
		return "failed", nil
	}
	auditServiceStart = func(context.Context, *container.Client, vmservice.Unit) error {
		starts.Add(1)
		if scenario == "failed" || scenario == "failure before unlock" {
			return errors.New("the service did not start")
		}
		running.Store(true)
		return nil
	}

	synctest.Test(t, func(t *testing.T) {
		defer bindCLITestLogger(t, io.Discard)()
		hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "test", Generation: "generation"}
		server := &controller.Server{
			Hello: hello, Receipts: controller.Receipts{Dir: t.TempDir()},
			Operations: map[string]controller.Operation{"box.start": {Mutates: true}},
			Execute: func(context.Context, controller.Principal, controller.Request, controller.Streams) (int, error) {
				if scenario == "disabled meanwhile" {
					save(false)
				}
				time.Sleep(7 * time.Second)
				return 0, nil
			},
		}
		change := func() {
			local, remote := net.Pipe()
			done := make(chan struct{})
			go func() { defer close(done); server.ServeConn(t.Context(), remote, controller.Principal{}) }()
			err := controller.Call(t.Context(), local, hello, controller.Request{Method: "box.start", ID: "start-right-after-boot", Space: "test"}, controller.ClientIO{Out: io.Discard, Err: io.Discard})
			<-done
			if err != nil {
				t.Error(err)
			}
		}
		changed := make(chan struct{})
		if scenario == "refused beside a change" {
			go func() { defer close(changed); change() }()
			time.Sleep(time.Second)
		}
		if scenario == "failure before unlock" {
			var fired atomic.Bool
			auditAcquire = func(context.Context, string, bool) (func(), error) {
				return func() {
					// The start has already failed. A change is admitted
					// while the lock is released.
					if starts.Load() == 1 && fired.CompareAndSwap(false, true) {
						change()
					}
				}, nil
			}
		}
		stop := startAuditRetention(t.Context(), server)
		defer stop()
		if scenario == "canceled by a change" || scenario == "disabled meanwhile" {
			time.Sleep(100 * time.Millisecond)
			go func() { defer close(changed); change() }()
			time.Sleep(time.Second)
			if starts.Load() != 0 {
				t.Fatal("fixture: the change did not cancel the reconciliation")
			}
		} else if scenario != "refused beside a change" {
			close(changed)
		}
		time.Sleep(time.Minute)
		<-changed
		want := int32(1)
		if scenario == "disabled meanwhile" {
			want = 0
		}
		if starts.Load() != want {
			t.Fatalf("%d starts within a minute, want %d", starts.Load(), want)
		}
	})
}
