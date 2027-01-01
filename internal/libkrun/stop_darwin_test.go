//go:build libkrun

package libkrun

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

func TestMacPrivateSocketParent(t *testing.T) {
	dir := privateDir(t)
	t.Setenv("TMPDIR", dir+"/")
	if err := hostReady(); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{".", file, filepath.Join(dir, "missing")} {
		t.Setenv("TMPDIR", invalid)
		if err := hostReady(); err == nil || !strings.Contains(err.Error(), "set TMPDIR") {
			t.Errorf("TMPDIR=%q: %v", invalid, err)
		}
	}

	dir = privateDir(t)
	t.Setenv("TMPDIR", dir)
	for _, mode := range []os.FileMode{0750, 0701, 0500} {
		if err := os.Chmod(dir, mode); err != nil {
			t.Fatal(err)
		}
		if err := hostReady(); err == nil || !strings.Contains(err.Error(), "set TMPDIR") {
			t.Errorf("mode %o: %v", mode, err)
		}
	}
}

func TestOldestMacVersion(t *testing.T) {
	for version, ok := range map[string]bool{
		"14.7.1": false, "15.0": false, "15.2": false, "": false,
		"15.3": true, "15.3.1": true, "15.10": true, "26": true, "26.0": true, "26.7.3": true,
	} {
		if err := checkMacVersion(version); (err == nil) != ok {
			t.Errorf("macOS %q: %v", version, err)
		}
	}
}

func TestMacPrivateSocketNames(t *testing.T) {
	// At 95 bytes the longest launch socket fits, but storage.sock does not.
	dir := "/" + strings.Repeat("x", 94)
	if len(dir+"/forward") != 103 || checkSocketPaths(dir) == nil {
		t.Fatal("missed storage.sock")
	}
	if err := checkSocketPaths(dir[:90]); err != nil {
		t.Fatal(err)
	}
	if checkSocketPaths(dir[:91]) == nil {
		t.Fatal("no room for NUL")
	}
}

func TestMacForceOwnerAndPressure(t *testing.T) {
	owner := runtimeState{Helper: process{21, "300"}, VM: process{22, "400"}}
	var signals []unix.Signal
	var low bool
	g := &hostStorageGuard{
		check: func(minFree uint64) error {
			if minFree != hostStoragePauseFree {
				t.Errorf("threshold %d", minFree)
			}
			if low {
				return errors.New("low")
			}
			return nil
		},
		signal: func(sig unix.Signal) error { signals = append(signals, sig); return nil },
	}
	var transition sync.Mutex
	send := func(request runtimeState) error {
		t.Helper()
		client, server := net.Pipe()
		done := make(chan bool, 1)
		go func() { done <- owner.handleStop(t.Context(), server, g, &transition) }()
		err := request.exchangeStop(t.Context(), client)
		if ok := <-done; ok != (err == nil) {
			t.Fatalf("accepted %t, got %v", ok, err)
		}
		return err
	}
	stale := owner
	stale.Helper.Start = "30"
	if send(stale) == nil {
		t.Fatal("accepted a different helper")
	}
	stale = owner
	stale.VM.Start = "4000"
	if send(stale) == nil {
		t.Fatal("accepted a different child")
	}
	g.state.Paused = true
	if err := send(owner); !errors.Is(err, vmapi.ErrHostStoragePaused) {
		t.Fatalf("paused: %v", err)
	}
	g.state.Paused = false
	low = true
	if send(owner) == nil {
		t.Fatal("ignored new storage pressure")
	}
	low = false
	if len(signals) != 0 {
		t.Fatal(signals)
	}
	if err := send(owner); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(signals, []unix.Signal{unix.SIGKILL}) {
		t.Fatal(signals)
	}
}

func TestMacForceCanceledBeforeSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g := &hostStorageGuard{check: func(uint64) error { cancel(); return nil }}
	if g.tryForce(ctx) != 'N' {
		t.Fatal("accepted after cancellation")
	}
}

func TestMacExitDuringSignal(t *testing.T) {
	entered, release, delivered := make(chan struct{}), make(chan struct{}), make(chan struct{})
	child := &directChild{deliver: func(sig os.Signal) error {
		if sig != unix.SIGSTOP {
			return errors.New("unexpected delivery after retirement")
		}
		close(entered)
		<-release
		close(delivered)
		return nil
	}}
	sent := make(chan error, 1)
	go func() { sent <- signalChild(child, process{}, unix.SIGSTOP) }()
	<-entered
	if child.mu.TryLock() {
		child.mu.Unlock()
		t.Error("signal released the child before delivery")
	}

	// Simulate observing exit while the storage pause is in flight.
	reaped := make(chan error, 1)
	go func() {
		reaped <- child.reap(func() error {
			select {
			case <-delivered:
			default:
				return errors.New("reaped during delivery")
			}
			if !child.mu.TryLock() {
				return errors.New("waiting with the child locked")
			}
			defer child.mu.Unlock()
			if !child.retired {
				return errors.New("waiting before retirement")
			}
			return nil
		})
	}()
	close(release)
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err := <-reaped; err != nil {
		t.Fatal(err)
	}
	if err := child.Kill(); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("cleanup after retirement: %v", err)
	}
}
