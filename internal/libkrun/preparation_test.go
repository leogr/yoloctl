//go:build libkrun && (linux || darwin)

package libkrun

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStoppedListsShareProbe(t *testing.T) {
	dir, _, c := trialInstance(t)
	d := Driver{}
	lock, err := lockFile(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()

	// Hold the first reader's lock across a second display and a strict
	// inventory, without relying on goroutine timing.
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_SH|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	rows, err := d.ListForDisplay(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Status != "Stopped" {
		t.Errorf("display during another read: %+v, %v", rows, err)
	}
	if _, err := d.List(t.Context()); err != nil {
		t.Errorf("strict inventory during another read: %v", err)
	}
	if err := d.SetMounts(c.Name, nil); err == nil {
		t.Fatal("reader allowed an exclusive edit")
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	rows, err = d.ListForDisplay(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Status != "Unavailable" || !strings.Contains(rows[0].StatusDetail, "busy") {
		t.Errorf("display during preparation: %+v, %v", rows, err)
	}
}

func TestStopDuringPreparation(t *testing.T) {
	dir, _, c := trialInstance(t)
	d, ctx := Driver{}, t.Context()
	starter := process{PID: os.Getpid(), Start: "0"}
	path := filepath.Join(dir, "lock")

	// A stop can succeed before a delayed helper first gets the lock.
	// The starter that lost its lifecycle lock cannot authorize a launch.
	if err := d.Stop(ctx, c.Name, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stop created the lock: %v", err)
	}
	owner, err := lockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	if starter.requireStarter() == nil {
		t.Fatal("accepted a different starter with the same PID")
	}
	for _, stale := range []bool{false, true} {
		if stale {
			if err := writeState(dir, runtimeState{Helper: starter, VM: starter, Dir: privateDir(t)}); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := d.Lookup(ctx, c.Name); err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("lookup during preparation (stale %v): %v", stale, err)
		}
		if err := d.Stop(ctx, c.Name, false); err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("stop during preparation (stale %v): %v", stale, err)
		}
	}
}

func TestInterruptedDataFormat(t *testing.T) {
	_, data, c := trialInstance(t)
	d := Driver{}
	original, _, err := d.openDataDisk(c.Spec.DiskID, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = original.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// A real first metadata write, without depending on an ext4 builder.
	write := func(ctx context.Context, f *os.File) error {
		if _, err := (&contextDisk{File: f, ctx: ctx}).WriteAt([]byte{77}, 1024); err != nil {
			return err
		}
		return f.Sync()
	}
	_, err = formatData(ctx, original, func(ctx context.Context, f *os.File) error {
		if err := write(ctx, f); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted format: %v", err)
	}
	if blank, err := blankDisk(t.Context(), original); err != nil || !blank {
		t.Fatalf("original blank=%v: %v", blank, err)
	}
	if err = original.Close(); err != nil {
		t.Fatal(err)
	}
	original, _, err = d.openDataDisk(c.Spec.DiskID, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	next, err := formatData(t.Context(), original, write)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Close() }()
	if err := checkDiskHandle(next); err != nil || next.Name() != data {
		t.Fatalf("published handle %q: %v", next.Name(), err)
	}
	if other, err := openLocked(data, unix.O_RDWR); !errors.Is(err, unix.EWOULDBLOCK) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("replacement lost lock: %v", err)
	}
	if _, err := formatData(t.Context(), next, write); err == nil || !strings.Contains(err.Error(), "nonblank") {
		t.Fatalf("reformatted published disk: %v", err)
	}
}

func TestDataFormatRechecksOriginal(t *testing.T) {
	_, data, _ := trialInstance(t)
	f, err := openLocked(data, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	_, err = formatData(t.Context(), f, func(_ context.Context, stage *os.File) error {
		if err := f.Truncate(1 << 20); err != nil {
			return err
		}
		return stage.Sync()
	})
	if err == nil || !strings.Contains(err.Error(), "disk changed") {
		t.Fatalf("accepted modified original: %v", err)
	}
	if err = checkDiskHandle(f); err != nil {
		t.Fatal(err)
	}
}

func TestPreparationCountsOnlyCompletedIO(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "vm.log")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	now := time.Unix(1, 0)
	activity, err := newBootActivity(context.WithoutCancel(t.Context()), log.Name(), now)
	if err != nil {
		t.Fatal(err)
	}
	p := &prepProgress{out: log, now: func() time.Time { return now }, last: now}
	// Reading 4 GiB at 32 MiB/s takes longer than the silence limit.
	for range 128 {
		now = now.Add(time.Second)
		p.add(32 << 20)
		if err := activity.observe(log.Name(), now); err != nil {
			t.Fatal(err)
		}
	}
	if p.done != 4<<30 {
		t.Fatalf("reported %d bytes", p.done)
	}
	_, data, _ := trialInstance(t)
	f, err := openLocked(data, unix.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	disk := &contextDisk{File: f, ctx: context.WithValue(t.Context(), prepProgressKey{}, p)}
	now = now.Add(bootIdleTimeout / 4)
	if _, err = disk.WriteAt([]byte{1}, 0); err != nil {
		t.Fatal(err)
	}
	if err = activity.observe(log.Name(), now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(bootIdleTimeout)
	p.add(0)
	// An untouched sparse hole does not complete a write.
	if _, err = disk.WriteAt([]byte{0}, 4096); err != nil {
		t.Fatal(err)
	}
	if p.done != (4<<30)+1 || activity.observe(log.Name(), now) == nil {
		t.Fatal("no completed I/O but the idle clock restarted")
	}
}

func TestBootWaitFollowsCaller(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vm.log")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	var info strings.Builder
	start := time.Unix(1, 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a, err := newBootActivity(ctx, path, start)
	if err != nil {
		t.Fatal(err)
	}
	a.log = slog.New(slog.NewTextHandler(&info, nil))
	alive := func() error { return nil }
	const notice = "Still waiting for the VM. Loading box images on first start can take several minutes. Ctrl+C cancels."
	for _, seconds := range []int{29, 30, 121} {
		now := start.Add(time.Duration(seconds) * time.Second)
		if err := a.observe(path, now); err != nil {
			t.Fatal(err)
		}
		if ok, err := a.afterProbe(ctx, now, false, alive); ok || err != nil {
			t.Fatalf("quiet at %d s: ready=%v, err=%v", seconds, ok, err)
		}
		want := 1
		if seconds < 30 {
			want = 0
		}
		if strings.Count(info.String(), notice) != want {
			t.Fatalf("at %d s: %q", seconds, info.String())
		}
	}
	now := start.Add(3 * time.Minute)
	if err := a.observe(path, now); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.afterProbe(ctx, now, true, alive); !ok || err != nil {
		t.Fatalf("late readiness: ready=%v, err=%v", ok, err)
	}
	dead := errors.New("VM exited")
	if ok, err := a.afterProbe(ctx, now, true, func() error { return dead }); ok || !errors.Is(err, dead) {
		t.Fatalf("dead VM: ready=%v, err=%v", ok, err)
	}
	cancelOnCheck := func() error { cancel(); return nil }
	if ok, err := a.afterProbe(ctx, now, true, cancelOnCheck); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: ready=%v, err=%v", ok, err)
	}
	detached, err := newBootActivity(context.WithoutCancel(ctx), path, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := detached.observe(path, start.Add(2*time.Minute)); err == nil || !strings.Contains(err.Error(), "no new output") {
		t.Fatalf("detached wait: %v", err)
	}
}
