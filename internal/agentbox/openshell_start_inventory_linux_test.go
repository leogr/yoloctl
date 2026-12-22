package agentbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/vmservice"
)

func startInventoryFixture(t *testing.T) (*container.Client, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	t.Setenv("LIMA_HOME", t.TempDir())
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("START_INVENTORY_FIXTURE", dir)
	const script = `#!/bin/sh
set -eu
case "$*" in
 *'systemctl list-units'*'yoloctl-port-'*'yoloctl-openshell-port-'*) ;;
 *) exit 42;;
esac
printf '%s\n' "$*" >> "$START_INVENTORY_FIXTURE/argv"
: > "$START_INVENTORY_FIXTURE/started"
case "$START_INVENTORY_MODE" in
 silent) exec sleep 3;;
 held-pipe)
  (
   exec 2>/dev/null
   : > "$START_INVENTORY_FIXTURE/holder-started"
   attempts=0
   until [ -e "$START_INVENTORY_FIXTURE/release-holder" ] || [ "$attempts" -ge 240 ]; do
    attempts=$((attempts + 1))
    sleep 0.05
   done
   : > "$START_INVENTORY_FIXTURE/holder-released"
  ) &
  cat "$START_INVENTORY_FIXTURE/rows";;
 rows) cat "$START_INVENTORY_FIXTURE/rows";;
 slow-foreground) sleep 1; cat "$START_INVENTORY_FIXTURE/rows";;
 empty) ;;
 *) exit 43;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	// This box retains a legacy forward, and another box owns a conflicting
	// OpenShell port. Qualification must receive both before filtering.
	local := port.Spec{Agentbox: "fixture", HostPort: 9000, ContainerPort: 7000}
	foreign := port.Spec{Agentbox: "other", HostPort: 9200, ContainerPort: 7200}
	foreignUnit, err := port.OpenShellUnitName(foreign)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Join([]string{
		port.UnitName(local) + " loaded inactive dead",
		foreignUnit + " loaded failed failed",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "rows"), []byte(rows), 0600); err != nil {
		t.Fatal(err)
	}
	return container.New("fixture"), dir
}

func setStartInventoryFailSafe(t *testing.T, duration time.Duration) {
	t.Helper()
	previous := vmservice.InventoryFailSafe
	vmservice.InventoryFailSafe = duration
	t.Cleanup(func() { vmservice.InventoryFailSafe = previous })
}

func TestNativeStartForwardInventoryDiscardsIncompleteOwnedReply(t *testing.T) {
	const failSafe = 750 * time.Millisecond
	setStartInventoryFailSafe(t, failSafe)
	for _, mode := range []string{"silent", "held-pipe"} {
		t.Run(mode, func(t *testing.T) {
			client, dir := startInventoryFixture(t)
			t.Setenv("START_INVENTORY_MODE", mode)
			if mode == "held-pipe" {
				t.Cleanup(func() { releaseStartInventoryHolder(t, dir) })
			}
			caller, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			start := time.Now()
			services, err := nativeStartForwardInventory(WithOwnedStartInventory(caller), client)
			if !errors.Is(err, context.DeadlineExceeded) || services != nil || caller.Err() != nil {
				t.Fatalf("incomplete inventory: services=%v error=%v caller=%v", services, err, caller.Err())
			}
			if time.Since(start) < failSafe {
				t.Fatal("inventory did not wait for its deadline")
			}
			if mode == "held-pipe" {
				if _, err := os.Stat(filepath.Join(dir, "holder-started")); err != nil {
					t.Fatal("the stdout holder did not start", err)
				}
				if _, err := os.Stat(filepath.Join(dir, "holder-released")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("inventory waited until the holder released stdout", err)
				}
			}
			argv, err := os.ReadFile(filepath.Join(dir, "argv"))
			if err != nil || strings.Count(string(argv), "--no-pager --full") != 1 {
				t.Fatalf("wanted one bounded complete inventory command, got %q (%v)", argv, err)
			}
		})
	}
}

// The holder keeps stdout open beyond the caller's five-second watchdog.
// A fixture file releases it early after the checked read returns.
func releaseStartInventoryHolder(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "release-holder"), nil, 0600); err != nil {
		t.Error(err)
		return
	}
	wait := time.Now().Add(2 * time.Second)
	for time.Now().Before(wait) {
		if _, err := os.Stat(filepath.Join(dir, "holder-released")); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the stdout holder did not acknowledge release")
}

func TestNativeStartForwardInventoryFollowsCallerCancellation(t *testing.T) {
	setStartInventoryFailSafe(t, 5*time.Second)
	t.Run("owned", func(t *testing.T) { testStartInventoryCallerCancellation(t, true) })
	t.Run("foreground", func(t *testing.T) { testStartInventoryCallerCancellation(t, false) })
}

func testStartInventoryCallerCancellation(t *testing.T, owned bool) {
	t.Helper()
	client, dir := startInventoryFixture(t)
	t.Setenv("START_INVENTORY_MODE", "silent")
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	waitForRead, stopWaiting := context.WithTimeout(t.Context(), 2*time.Second)
	defer stopWaiting()
	commandStarted := make(chan bool, 1)
	go func() {
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				commandStarted <- true
				cancel()
				return
			}
			select {
			case <-waitForRead.Done():
				commandStarted <- false
				cancel()
				return
			case <-ticker.C:
			}
		}
	}()

	ctx := caller
	if owned {
		ctx = WithOwnedStartInventory(ctx)
	}
	services, err := nativeStartForwardInventory(ctx, client)
	if !<-commandStarted || caller.Err() != context.Canceled || err == nil || services != nil {
		t.Fatalf("inventory ignored caller cancellation: services=%v error=%v", services, err)
	}
	if owned && !errors.Is(err, context.Canceled) {
		t.Fatalf("owned inventory lost the caller's cancellation cause: %v", err)
	}
}

func TestNativeStartForwardInventoryRenewsOwnedWaitAndKeepsAllBoxes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, dir := startInventoryFixture(t)
		caller := &startInventoryDeadlineReads{Context: t.Context(), delay: 75 * time.Second}
		conflicting := port.Spec{Agentbox: "fixture", HostPort: 9200, ContainerPort: 8200}

		assertComplete := func(ctx context.Context) {
			t.Helper()
			services, err := nativeStartForwardInventory(ctx, client)
			if err != nil || len(services) != 2 || services[0].Spec.Agentbox != conflicting.Agentbox || services[0].OpenShell ||
				services[1].Spec.Agentbox != "other" || !services[1].OpenShell {
				t.Fatalf("incomplete forward roster: %v (%v)", services, err)
			}
			if err := noNativeForwardConflict(services, conflicting); !errors.Is(err, port.ErrPortInUse) {
				t.Fatalf("qualification did not report another box's conflicting port: %v", err)
			}
		}

		owned := WithOwnedStartInventory(caller)
		t.Setenv("START_INVENTORY_MODE", "rows")
		start := time.Now()
		assertComplete(owned)
		argv, err := os.ReadFile(filepath.Join(dir, "argv"))
		if err != nil || strings.Count(string(argv), "--no-pager --full") != 1 {
			t.Fatalf("wanted one completed owned inventory command, got %q (%v)", argv, err)
		}
		assertComplete(owned)
		if elapsed := time.Since(start); caller.reads != 2 || elapsed <= vmservice.InventoryFailSafe {
			t.Fatalf("two owned reads took %v and consulted the caller deadline %d times", elapsed, caller.reads)
		}
		assertComplete(caller)
		if caller.reads != 2 {
			t.Fatalf("foreground inventory created an owned allowance: deadline reads=%d", caller.reads)
		}
		t.Setenv("START_INVENTORY_MODE", "empty")
		if services, err := nativeStartForwardInventory(owned, client); err != nil || len(services) != 0 {
			t.Fatalf("successful empty inventory: services=%v error=%v", services, err)
		}
	})
}

// Each new owned allowance consults the caller's deadline. The renewal test
// advances its virtual clock here so two reads outlast one allowance while
// the shell fixture can start without a short real deadline.
type startInventoryDeadlineReads struct {
	context.Context
	delay time.Duration
	reads int
}

func (c *startInventoryDeadlineReads) Deadline() (time.Time, bool) {
	c.reads++
	time.Sleep(c.delay)
	return c.Context.Deadline()
}

func TestNativeStartForwardInventoryForegroundHasNoOwnedFailSafe(t *testing.T) {
	// This allowance applies to owned reads only. A foreground read follows
	// the caller even when a command takes longer than the owned allowance.
	setStartInventoryFailSafe(t, 750*time.Millisecond)
	client, _ := startInventoryFixture(t)
	t.Setenv("START_INVENTORY_MODE", "slow-foreground")
	services, err := nativeStartForwardInventory(t.Context(), client)
	if err != nil || len(services) != 2 {
		t.Fatalf("foreground inventory lost its complete roster: %v (%v)", services, err)
	}
}

func TestRecreateChecksPeerForwardsButCreateStillRequiresWithdrawal(t *testing.T) {
	client, _ := startInventoryFixture(t)
	t.Setenv("START_INVENTORY_MODE", "rows")
	a := LiveApplier{Client: client}
	cfg := &Config{Name: "fixture", Ports: []Port{{Published: 9000, Target: 8080}}}
	if err := a.PreflightRecreate(t.Context(), cfg, nil); err != nil {
		t.Fatal("own retained port blocked replacement", err)
	}
	if err := a.preflightNativeCreateForwards(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "retained forwarding services") {
		t.Fatal("creation did not require prior withdrawal", err)
	}
	cfg.Ports[0].Published = 9200
	// With a native selection, the port conflict must still be found
	// without reaching the VM-root image and helper checks.
	a.nativeCreation = &nativeCreationRelease{}
	for _, tc := range []struct {
		privileged bool
		want       string
	}{
		{false, "host port in use by another forward: published port 9200 retained by service yoloctl-openshell-port-other-9200-7200.service"},
		{true, "host port in use by another forward: host port 9200 already mapped by agentbox other (container port 7200)"},
	} {
		cfg.Privileged = tc.privileged
		err := a.PreflightRecreate(t.Context(), cfg, nil)
		if !errors.Is(err, port.ErrPortInUse) || err.Error() != tc.want {
			t.Fatalf("privileged=%v: got %v, want %q", cfg.Privileged, err, tc.want)
		}
	}
}

// The create transaction runs the same forwarding preflight used by the
// native adapter. Root-only image, storage and helper checks are separate.
func TestNativeCreateOwnedInventoryTimeoutPrecedesReservation(t *testing.T) {
	setStartInventoryFailSafe(t, 0)
	client, _ := startInventoryFixture(t)
	t.Setenv("START_INVENTORY_MODE", "empty")
	caller := &startInventoryDeadlineReads{Context: t.Context()}
	cfg := &Config{Name: "fixture"}
	a := LiveApplier{Client: client}
	var events []string
	var preflights int
	actions := nativeTransactionFixture(&events, "", nil)
	actions.preflight = func(ctx context.Context) error {
		preflights++
		return a.preflightNativeCreateForwards(ctx, cfg)
	}

	err := completeNativeContainerCreation(WithOwnedStartInventory(caller), actions)
	var uncertain *NativeEffectsUncertain
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &uncertain) || caller.Err() != nil || len(events) != 0 {
		t.Fatalf("create preflight did not return its own deadline before reservation: err=%v events=%v", err, events)
	}
	if preflights != 1 || caller.reads != 1 {
		t.Fatalf("wanted one preflight and one owned deadline read, got %d preflights and %d deadline reads", preflights, caller.reads)
	}
}

// Retaining this box's own forwarding service is valid until removal. A
// broken worker executable is already a refusal and must be checked first.
func TestReplacementChecksNativeForwardProgramBeforeImageWork(t *testing.T) {
	client, _ := startInventoryFixture(t)
	t.Setenv("START_INVENTORY_MODE", "rows")
	a := LiveApplier{Client: client, nativeCreation: &nativeCreationRelease{}}
	cfg := &Config{Name: "fixture", Ports: []Port{{Published: 9000, Target: 8080}}}
	old := preflightReplacementForwardCLI
	t.Cleanup(func() { preflightReplacementForwardCLI = old })
	want := errors.New("forward worker CLI is not the selected native controller executable")
	checks := 0
	preflightReplacementForwardCLI = func(context.Context) error {
		checks++
		return want
	}
	if err := a.PreflightRecreate(t.Context(), cfg, nil); !errors.Is(err, want) || checks != 1 {
		t.Errorf("native replacement: %v, checks=%d", err, checks)
	}
	checks = 0
	cfg.Ports[0].Published = 9200
	if err := a.PreflightRecreate(t.Context(), cfg, nil); !errors.Is(err, port.ErrPortInUse) || checks != 0 {
		t.Errorf("existing peer-port refusal: %v, checks=%d", err, checks)
	}
	cfg.Ports[0].Published = 9000
	cfg.Privileged = true
	if err := a.PreflightRecreate(t.Context(), cfg, nil); err != nil || checks != 0 {
		t.Errorf("privileged replacement: %v, checks=%d", err, checks)
	}
	cfg.Privileged = false
	cfg.Ports = nil
	if err := a.PreflightRecreate(t.Context(), cfg, nil); err == nil || errors.Is(err, want) || checks != 0 {
		t.Errorf("no-forward replacement reached CLI qualification: %v, checks=%d", err, checks)
	}
}
