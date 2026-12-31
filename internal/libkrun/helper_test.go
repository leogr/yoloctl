//go:build libkrun && (linux || darwin)

package libkrun

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/guestbinary"
	"github.com/leogr/yoloctl/internal/vmapi"
	"golang.org/x/sys/unix"
)

func TestBootStaleController(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "host")
	if err := os.WriteFile(self, nil, 0600); err != nil {
		t.Fatal(err)
	}
	h := elf.Header64{Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_AARCH64), Version: 1, Ehsize: 64, Phentsize: 56, Shentsize: 64}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	raw, err := binary.Append(nil, binary.LittleEndian, h)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "yoloctl-linux-arm64"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	pin := guestbinary.ARM64SHA256
	t.Cleanup(func() { guestbinary.ARM64SHA256 = pin })
	guestbinary.ARM64SHA256 = strings.Repeat("0", 64)
	read := 0
	_, err = bootController(self, "arm64", func(n int) { read += n })
	if read != len(raw) || err == nil || err.Error() != "missing matching Linux/arm64 controller, run make build-libkrun" {
		t.Fatalf("read %d bytes, stale controller: %v", read, err)
	}
	guestbinary.ARM64SHA256 = fmt.Sprintf("%x", sha256.Sum256(raw))
	if _, err := bootController(self, "arm64", nil); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateDirRoundTrip(t *testing.T) {
	dir, parent := t.TempDir(), t.TempDir()
	t.Chdir(parent)
	want, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, tmp := range []string{".", parent + "/."} {
		t.Setenv("TMPDIR", tmp)
		private, err := makePrivateDir()
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.Stat(filepath.Dir(private)); err != nil || !os.SameFile(got, want) {
			t.Fatalf("TMPDIR=%q: private directory %q, %v", tmp, private, err)
		}
		state := runtimeState{Helper: process{PID: 42, Start: "1"}, Dir: private, LaunchPending: true}
		if err := writeState(dir, state); err != nil {
			t.Fatal(err)
		}
		if got, err := readState(dir); err != nil || got != state {
			t.Errorf("TMPDIR=%q: got %+v, %v, want %+v", tmp, got, err, state)
		}
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ykr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestSnapshotDuringPause(t *testing.T) {
	var reader sync.WaitGroup
	var got hostStorageState
	g := hostStorageGuard{log: slog.Default(), check: func(uint64) error { return errors.New("low space") }}
	g.signal = func(sig unix.Signal) error {
		if sig != unix.SIGSTOP {
			t.Fatalf("unexpected signal %v", sig)
		}
		checked := make(chan struct{})
		reader.Go(func() {
			// If status is readable, take the snapshot before the fake
			// signal returns. Otherwise let the pause finish to unblock it.
			if g.mu.TryLock() {
				g.mu.Unlock()
				defer close(checked)
			} else {
				close(checked)
			}
			got = g.snapshot()
		})
		<-checked
		return nil
	}
	err := g.step()
	reader.Wait()
	if err != nil || !got.Paused || got.Reason != "low space" {
		t.Fatalf("snapshot during pause: %+v, %v", got, err)
	}
}

func TestPressureGuardKeepsPausedOwner(t *testing.T) {
	dir, data, c := trialInstance(t)
	files, err := openBackingStorage(data, filepath.Join(dir, "system.ext4"))
	if err != nil {
		t.Fatal(err)
	}
	defer files.close()
	free := map[*os.File]uint64{files.files[0]: hostStorageStartFree, files.files[1]: hostStoragePauseFree}
	var measureErr, signalErr error
	files.sample = func(f *os.File) (uint64, error) { return free[f], measureErr }
	var signals []unix.Signal
	g := hostStorageGuard{check: files.require, log: slog.Default(), signal: func(sig unix.Signal) error { signals = append(signals, sig); return signalErr }}
	step := func(paused, failed bool) {
		t.Helper()
		err := g.step()
		if (err != nil) != failed || g.snapshot().Paused != paused {
			t.Fatalf("pause %+v, error %v", g.snapshot(), err)
		}
	}
	step(false, false)
	free[files.files[1]]--
	signalErr = errors.New("failed signal")
	step(false, true)
	signalErr = nil
	step(true, false)
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	private := privateDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err = g.serve(ctx, private); err != nil {
		t.Fatal(err)
	}
	state := runtimeState{Helper: me, VM: me, Dir: private}
	if err = writeState(dir, state); err != nil {
		t.Fatal(err)
	}
	row, ok, err := (Driver{}).Lookup(ctx, c.Name)
	if err != nil || !ok || row.Status != "Paused" || !strings.Contains(row.StatusDetail, "system.ext4") {
		t.Fatalf("paused lookup %+v %v", row, err)
	}
	called := false
	err = settleBootFailure(ctx, dir, me, true, func() error { called = true; return nil }, func(context.Context) error { called = true; return nil })
	if !errors.Is(err, vmapi.ErrHostStoragePaused) || called {
		t.Fatalf("settled a paused boot: %v", err)
	}
	free[files.files[1]] = hostStorageStartFree
	free[files.files[0]]--
	step(true, false)
	free[files.files[0]]++
	signalErr = errors.New("failed resume")
	step(true, true)
	signalErr = nil
	step(false, false)
	measureErr = errors.New("cannot sample")
	step(true, false)
	want := []unix.Signal{unix.SIGSTOP, unix.SIGSTOP, unix.SIGCONT, unix.SIGCONT, unix.SIGSTOP}
	if !slices.Equal(signals, want) {
		t.Fatalf("signals %v", signals)
	}
}

func TestPoweroffLosesReplyOnce(t *testing.T) {
	dir, _, c := trialInstance(t)
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	state := runtimeState{Helper: me, VM: me, Dir: privateDir(t)}
	if err = writeState(dir, state); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	guard := hostStorageGuard{}
	if err = guard.serve(ctx, state.Dir); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err = (Driver{}).stop(ctx, c.Name, false, func(context.Context, string) ([]byte, error) {
		calls++
		state.Helper.Start = "0"
		state.VM.Start = "0"
		if err := writeState(dir, state); err != nil {
			t.Fatal(err)
		}
		return nil, errors.New("connection ended before reply")
	})
	if err != nil || calls != 1 {
		t.Fatalf("poweroff calls=%d err=%v", calls, err)
	}
}

func TestLostReplyAndUncertainExit(t *testing.T) {
	lost := errors.New("guest closed SSH")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		live         bool
		status, want error
	}{
		{false, nil, nil},
		{true, nil, context.Canceled},
		{true, vmapi.ErrHostStoragePaused, vmapi.ErrHostStoragePaused},
	} {
		err := waitForStop(canceled, func() (bool, error) { return tc.live, nil }, func() error { return tc.status }, lost)
		if !errors.Is(err, tc.want) || tc.want == context.Canceled && !errors.Is(err, lost) {
			t.Fatalf("wait with live=%v: %v", tc.live, err)
		}
	}
	// A successful poweroff request is not proof of death.
	if err := waitForStop(canceled, func() (bool, error) { return true, nil }, func() error { return nil }, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("live after success: %v", err)
	}

	dir := t.TempDir()
	me, err := identity(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	old := me
	old.Start = "0"
	if err = writeState(dir, runtimeState{Helper: old, Dir: privateDir(t)}); err != nil {
		t.Fatal(err)
	}
	terminated, stopped := false, false
	settle := func(published bool) error {
		return settleBootFailure(t.Context(), dir, me, published, func() error { terminated = true; return nil }, func(context.Context) error { stopped = true; return nil })
	}
	if err = settle(true); err == nil || terminated || stopped {
		t.Fatalf("settled another owner: %v", err)
	}
	if err = settle(false); err != nil || !terminated || stopped {
		t.Fatalf("stopped the previous VM: %v", err)
	}
}

func TestLaunchDiskUUIDs(t *testing.T) {
	disk := func(id string) []byte {
		b := make([]byte, 2048)
		sb := b[1024:]
		sb[0x38], sb[0x39] = 0x53, 0xef // ext4 magic
		raw, err := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
		if err != nil || len(raw) != 16 {
			t.Fatalf("invalid fixture UUID %q", id)
		}
		copy(sb[0x68:], raw)
		return b
	}
	data, system := disk(fixtureDataUUID), disk(fixtureSystemUUID)
	zero := disk("00000000-0000-0000-0000-000000000000")
	for _, saved := range []string{"", fixtureDataUUID} {
		d, s, err := launchDiskUUIDs(bytes.NewReader(data), bytes.NewReader(system), saved)
		if err != nil || d != fixtureDataUUID || s != fixtureSystemUUID {
			t.Fatalf("saved %q: data %q system %q: %v", saved, d, s, err)
		}
	}
	for _, tc := range []struct {
		name         string
		data, system []byte
		saved        string
	}{
		{"short data", nil, system, ""},
		{"short system", data, nil, ""},
		{"zero data", zero, system, ""},
		{"zero system", data, zero, ""},
		{"same UUID", data, data, ""},
		{"swapped after initialization", system, data, fixtureDataUUID},
	} {
		if _, _, err := launchDiskUUIDs(bytes.NewReader(tc.data), bytes.NewReader(tc.system), tc.saved); err == nil {
			t.Errorf("accepted %s", tc.name)
		}
	}
}

// Stand-in only. Read one line and check the inherited descriptors, without
// a hypervisor, a server or guest code. The parent still holds its own copies.
func TestLauncherStandIn(t *testing.T) {
	mode := os.Getenv("YOLO_TEST_LIBKRUN_CHILD")
	if mode == "" {
		return
	}
	raw, err := bufio.NewReader(os.Stdin).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var l Launch
	if err = json.Unmarshal(raw, &l); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.Cmdline, " yoloctl.data_uuid="+fixtureDataUUID+" yoloctl.system_uuid="+fixtureSystemUUID+" ") {
		t.Fatal("missing or reordered disk UUIDs")
	}
	if l.KernelFD != 3 || len(l.Shares) != 2 {
		t.Fatal("missing files")
	}
	for i, d := range l.Disks {
		f := os.NewFile(uintptr(d.FD), d.Role)
		if f == nil || d.FD != 4+i {
			t.Fatal("bad disk slot")
		}
		defer func() { _ = f.Close() }()
		var b [1]byte
		if _, err = f.ReadAt(b[:], 0); err != nil || b[0] != byte(i+1) {
			t.Fatalf("%s: %v", d.Role, err)
		}
		_, err = f.WriteAt(b[:], 0)
		if (err == nil) != d.Writable {
			t.Fatalf("disk access %s: %v", d.Role, err)
		}
	}
	for i, s := range l.Shares {
		fd := os.NewFile(uintptr(s.FD), s.Tag)
		if fd == nil || s.FD != 8+i || s.ReadOnly != (i == 1) {
			t.Fatal("bad folder slot or rights")
		}
		defer func() { _ = fd.Close() }()
		names, err := fd.Readdirnames(-1)
		if err != nil || len(names) != 1 || names[0] != s.Tag {
			t.Fatalf("folder %d: %v %v", i, names, err)
		}
	}
	if mode == "reset" {
		os.Exit(30)
	}
}

func TestSupervisePublishesBeforeLaunch(t *testing.T) {
	for _, mode := range []string{"clean", "reset", "missing", "no-headroom", "lost-starter", "network-eof"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			private := privateDir(t)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if mode == "missing" {
				exe = filepath.Join(dir, "absent")
			}
			child := exec.Command(exe, "-test.run=^TestLauncherStandIn$")
			child.Env = append(os.Environ(), "YOLO_TEST_LIBKRUN_CHILD="+mode)
			child.Stdout, child.Stderr = os.Stderr, os.Stderr
			for i, role := range []string{"kernel", "root", "data", "system", "boot"} {
				path := filepath.Join(dir, role)
				if err = os.WriteFile(path, []byte{byte(i)}, 0600); err != nil {
					t.Fatal(err)
				}
				flags := unix.O_RDONLY
				if role == "data" || role == "system" {
					flags = unix.O_RDWR
				}
				f, err := openLocked(path, flags)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = f.Close() }()
				child.ExtraFiles = append(child.ExtraFiles, f)
			}
			spec := vmapi.Spec{CPUs: 2, Memory: "4GiB"}
			for i := range 2 {
				folder := t.TempDir()
				if err = os.WriteFile(filepath.Join(folder, fmt.Sprintf("share%d", i)), nil, 0600); err != nil {
					t.Fatal(err)
				}
				spec.Mounts = append(spec.Mounts, vmapi.Mount{Location: folder, Writable: i == 0})
			}
			shares, err := openFolders(spec.Mounts)
			if err != nil {
				t.Fatal(err)
			}
			defer closeFiles(shares)
			child.ExtraFiles = append(child.ExtraFiles, shares...)
			lineCalled := false
			storage := &backingStorage{files: child.ExtraFiles[2:4], sample: func(*os.File) (uint64, error) {
				if mode == "no-headroom" && lineCalled {
					return 0, nil
				}
				return hostStorageStartFree, nil
			}}
			sockets := Sockets{Network: filepath.Join(private, "net"), SSH: filepath.Join(private, "ssh"), Forward: filepath.Join(private, "forward")}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			starter, err := identity(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			if mode == "lost-starter" {
				starter.Start = "0"
			}
			network, disconnect := context.WithCancel(ctx)
			defer disconnect()
			err = supervise(network, dir, private, starter, child, storage, slog.Default(), func() ([]byte, error) {
				s, err := readState(dir)
				if err != nil || s.Helper.PID != os.Getpid() || s.VM.PID != child.Process.Pid || s.LaunchPending {
					return nil, fmt.Errorf("before launch: %+v %v", s, err)
				}
				if mode == "network-eof" {
					// Hold the published child at stdin. Join all cancellation
					// callbacks before the independent stop-side observation.
					synctest.Test(t, func(*testing.T) { disconnect() })
					if live, err := s.VM.alive(); err != nil || !live {
						return nil, fmt.Errorf("launcher before status read: live=%v err=%v", live, err)
					}
				}
				if err := checkHostStoragePause(ctx, s); err != nil {
					return nil, err
				}
				lineCalled = true
				return LaunchLine(spec, 1000, 1000, sockets, time.Now(), fixtureDataUUID, fixtureSystemUUID, false)
			})
			switch mode {
			case "missing":
				if !errors.Is(err, os.ErrNotExist) || lineCalled {
					t.Fatalf("missing launcher: %v", err)
				}
			case "reset":
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != 30 || !strings.Contains(err.Error(), "guest reset") {
					t.Fatalf("reset: %v", err)
				}
			case "network-eof":
				if !lineCalled || !errors.Is(err, context.Canceled) {
					t.Fatalf("storage status during network shutdown: %v", err)
				}
			case "lost-starter":
				if !lineCalled || err == nil || !strings.Contains(err.Error(), "starting command exited") || child.ProcessState == nil || child.ProcessState.Success() {
					t.Fatalf("orphaned launch: %v", err)
				}
			case "no-headroom":
				if !lineCalled || err == nil || !strings.Contains(err.Error(), "free host storage") {
					t.Fatalf("admission: %v", err)
				}
			default:
				if err != nil || !lineCalled {
					t.Fatalf("launch: %v", err)
				}
			}
			state, err := readState(dir)
			if err != nil || state.LaunchPending {
				t.Fatalf("after wait: %+v %v", state, err)
			}
			if alive, err := state.VM.alive(); err != nil || alive {
				t.Fatalf("child after wait %v %v", alive, err)
			}
		})
	}
}

func TestSharedFolderMustStillBeDirectory(t *testing.T) {
	dir := t.TempDir()
	symlink := filepath.Join(dir, "symlink")
	if err := os.Symlink(dir, symlink); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "regular")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{file, symlink, filepath.Join(dir, "missing")} {
		handles, err := openFolders([]vmapi.Mount{{Location: dir}, {Location: bad}})
		closeFiles(handles)
		if err == nil || handles != nil {
			t.Fatalf("opened invalid folder %q", bad)
		}
	}
}
