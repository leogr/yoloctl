package followview

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestFirecrackerReadsShareOneCommand(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, []byte("hello"))
	reader := pythonReader(path, func() []string { return []string{root} })
	reader = reader.ForView()
	reader.Authority = func(context.Context) (VMAccess, error) {
		return VMAccess{Roots: []string{root}, Backend: "firecracker", Disk: "A"}, nil
	}
	t.Cleanup(reader.Close)
	command := reader.Command
	starts := 0
	reader.Command = func(ctx context.Context, args ...string) *exec.Cmd { starts++; return command(ctx, args...) }
	for range 3 {
		ctx, cancel := context.WithCancel(t.Context())
		_, err := reader.Read(ctx, Query{})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
	if starts != 1 {
		t.Fatalf("three reads started %d commands, want one", starts)
	}
}

func fixtureReader(t *testing.T, backend, path, root string) Reader {
	t.Helper()
	if backend == "host" {
		return HostReader{Path: path}
	}
	r := pythonReader(path, nil).ForView()
	r.Authority = func(context.Context) (VMAccess, error) {
		return VMAccess{Roots: []string{root}, Disk: "disk", Backend: backend}, nil
	}
	t.Cleanup(r.Close)
	return r
}

// Change the record independently of the already running guest. Both guests
// accept the same path but return different bytes.
func TestViewSelectsCurrentGuest(t *testing.T) {
	for _, change := range []string{"disk", "backend"} {
		t.Run(change, func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file")
			r := fixtureReader(t, "firecracker", path, root).(VMReader)
			access := VMAccess{Roots: []string{root}, Disk: "A", Backend: "firecracker"}
			r.Authority = func(context.Context) (VMAccess, error) { return access, nil }
			var commands []*exec.Cmd
			r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
				guest := fmt.Sprintf("%s-%s", access.Disk, access.Backend)
				writeFixture(t, path+guest, []byte(guest))
				args[2] = strings.Replace(args[2], "fd = open_selected(request)", "fd = open_selected(dict(request, path=request['path']+"+fmt.Sprintf("%q", guest)+"))", 1)
				cmd := exec.CommandContext(ctx, args[0], args[1:]...)
				commands = append(commands, cmd)
				return cmd
			}
			check := func() {
				t.Helper()
				s, err := r.Read(t.Context(), Query{})
				if err != nil || s.Disk != access.Disk || string(s.Data) != access.Disk+"-"+access.Backend {
					t.Fatalf("routed read: disk %s, data %q, err %v", s.Disk, s.Data, err)
				}
			}
			check()
			if change == "disk" {
				access.Disk = "B"
			} else {
				access.Backend = "lima"
			}
			check()
			check()
			want := 2
			if change == "backend" {
				want = 3
			}
			if len(commands) != want || commands[0].ProcessState == nil {
				t.Fatalf("started %d, want %d with first retired", len(commands), want)
			}
		})
	}
}

func TestViewReadRechecksGrantAndSymlink(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, []byte("hello"))
	r := fixtureReader(t, "firecracker", path, root).(VMReader)
	access := VMAccess{Roots: []string{root}, Backend: "firecracker"}
	r.Authority = func(context.Context) (VMAccess, error) { return access, nil }
	calls := path + ".calls"
	command := r.Command
	starts := 0
	r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
		starts++
		args[2] = strings.Replace(args[2], "result = handle(request)", fmt.Sprintf("with open(%q, 'a') as calls: calls.write('x')\n        result = handle(request)", calls), 1)
		return command(ctx, args...)
	}
	if _, err := r.Read(t.Context(), Query{}); err != nil {
		t.Fatal(err)
	}
	access.Roots = nil
	if _, err := r.Read(t.Context(), Query{}); err == nil || !strings.Contains(err.Error(), "current space grants") {
		t.Fatalf("revoked grant: %v", err)
	}
	access.Roots = []string{root}
	if err := os.Rename(path, path+".target"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".target", path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), Query{}); err == nil || !strings.Contains(err.Error(), "direct path") {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Rename(path+".target", path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(t.Context(), Query{}); err != nil {
		t.Fatal(err)
	}
	seen, err := os.ReadFile(calls)
	if err != nil || string(seen) != "xxx" || starts != 1 {
		t.Fatalf("starts %d; guest saw %q (%v)", starts, seen, err)
	}
}

func TestViewReadRetiresStaleConnection(t *testing.T) {
	for _, how := range []string{"killed", "extra-line", "paused-on-retry"} {
		t.Run(how, func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file")
			writeFixture(t, path, []byte("old"))
			r := fixtureReader(t, "firecracker", path, root).(VMReader)
			checks, starts := 0, 0
			r.Authority = func(context.Context) (VMAccess, error) {
				checks++
				if how == "paused-on-retry" && checks == 3 {
					return VMAccess{}, errors.New("VM is paused")
				}
				return VMAccess{Roots: []string{root}, Backend: "firecracker", Disk: "A"}, nil
			}
			r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
				starts++
				if how == "extra-line" && starts == 1 {
					args[2] = strings.Replace(args[2], "print(answer(line, True), flush=True)", "reply = answer(line, True)\n        print(reply, reply, sep='\\n', flush=True)", 1)
				}
				return exec.CommandContext(ctx, args[0], args[1:]...)
			}
			first, err := r.Read(t.Context(), Query{})
			if err != nil || string(first.Data) != "old" {
				t.Fatal(first, err)
			}
			old := r.session.process
			if how != "extra-line" {
				if err := old.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			}
			writeFixture(t, path, []byte("new"))
			second, err := r.Read(t.Context(), Query{Previous: first.Key})
			if how == "paused-on-retry" {
				if err == nil || err.Error() != "VM is paused" || starts != 1 {
					t.Fatalf("paused retry: starts %d err %v", starts, err)
				}
			} else if err != nil || string(second.Data) != "new" || starts != 2 {
				t.Fatalf("stale read: data %q starts %d err %v", second.Data, starts, err)
			}
			if checks != 3 || old.cmd.ProcessState == nil {
				t.Fatalf("authority checks %d, old state %v", checks, old.cmd.ProcessState)
			}
		})
	}
}

func TestViewReadDropsInvalidReplies(t *testing.T) {
	for _, test := range []struct{ name, reply, want string }{
		{"malformed", "print('{', flush=True)", "reader response"},
		{"hash", "print(json.dumps(dict(number=1,hash='bad')), flush=True)", "signature"},
		{"oversize", "print('x'*(3<<20)+ 'x', flush=True)", "too large"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file")
			writeFixture(t, path, bytes.Repeat([]byte("x"), 100<<10))
			r := fixtureReader(t, "firecracker", path, root).(VMReader)
			var commands []*exec.Cmd
			r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
				if len(commands) == 0 {
					args[2] = strings.Replace(args[2], "print(answer(line, True), flush=True)", test.reply, 1)
				}
				cmd := exec.CommandContext(ctx, args[0], args[1:]...)
				commands = append(commands, cmd)
				return cmd
			}
			if _, err := r.Read(t.Context(), Query{}); err == nil || !strings.Contains(err.Error(), test.want) || len(commands) != 1 || commands[0].ProcessState == nil {
				t.Fatalf("fresh bad reply: starts %d err %v", len(commands), err)
			}
			next, err := r.Read(t.Context(), Query{})
			if err != nil || len(next.Data) != 100<<10 || len(commands) != 2 {
				t.Fatalf("next read: bytes %d starts %d err %v", len(next.Data), len(commands), err)
			}
		})
	}
}

func TestViewReadDeadlineRetiresCommand(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, []byte("ok"))
	r := fixtureReader(t, "firecracker", path, root).(VMReader)
	var commands []*exec.Cmd
	r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
		if len(commands) == 0 {
			args[2] = strings.Replace(args[2], "result = handle(request)", "if request.get('number') == 2: signal.pause()\n        result = handle(request)", 1)
		}
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		commands = append(commands, cmd)
		return cmd
	}
	if _, err := r.Read(t.Context(), Query{}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := r.Read(ctx, Query{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unanswered read returned %v", err)
	}
	if len(commands) != 1 || commands[0].ProcessState == nil {
		t.Fatalf("expired try: %+v", commands)
	}
	if err := unix.Kill(-commands[0].Process.Pid, 0); !errors.Is(err, unix.ESRCH) {
		t.Fatalf("reader group after deadline: %v", err)
	}
	if _, err := r.Read(t.Context(), Query{}); err != nil || len(commands) != 2 {
		t.Fatal("fresh read", err)
	}
	m := New(t.Context(), Options{Reader: r, Path: path, Format: Text})
	m.Close()
	if commands[1].ProcessState == nil {
		t.Fatal("closed view left reader alive")
	}
}

func TestGuestStreamClosesDescriptorsAndEndsOnEOF(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, []byte("ok"))
	r := fixtureReader(t, "firecracker", path, root).(VMReader)
	starts := 0
	r.Command = func(ctx context.Context, args ...string) *exec.Cmd {
		starts++
		args[2] = "import resource\nresource.setrlimit(resource.RLIMIT_NOFILE,(32,32))\n" + args[2]
		return exec.CommandContext(ctx, args[0], args[1:]...)
	}
	var previous string
	for i := range 300 {
		s, err := r.Read(t.Context(), Query{Previous: previous})
		if err != nil || s.Changed != (i == 0) {
			t.Fatalf("read %d: changed %t err %v", i, s.Changed, err)
		}
		previous = s.Key
	}
	if starts != 1 {
		t.Fatalf("started %d readers", starts)
	}
	proc := r.session.process
	if err := proc.input.Close(); err != nil {
		t.Fatal(err)
	}
	// Read EOF before dropping the command: the real guest ends on pipe closure.
	ctx, cancel := context.WithTimeout(t.Context(), readerFailSafe)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = proc.cmd.Cancel() })
	defer stop()
	if _, err := proc.lines.ReadByte(); err != io.EOF {
		t.Fatalf("reader after input EOF: %v", err)
	}
}

func TestViewReturnsVMCommandDiagnostic(t *testing.T) {
	root := fixtureDir(t)
	r := fixtureReader(t, "firecracker", filepath.Join(root, "file"), root).(VMReader)
	const diagnostic = "VM: VM helper is stopped"
	r.Command = func(ctx context.Context, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "echo 'VM: VM helper is stopped' >&2; exit 1")
	}
	if _, err := r.Read(t.Context(), Query{}); err == nil || !strings.HasSuffix(err.Error(), diagnostic) {
		t.Fatalf("VM error: %v", err)
	}
}
