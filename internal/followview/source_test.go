package followview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func fixtureDir(t *testing.T) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// readerFailSafe replaces the per-try read budget in tests: each read is one
// local Python process, which a loaded machine can start slowly.
const readerFailSafe = 2 * time.Minute

func pythonReader(path string, roots func() []string) VMReader {
	return VMReader{Path: path, ReadBudget: readerFailSafe, Authority: func(context.Context) ([]string, error) { return roots(), nil }, Command: func(ctx context.Context, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, args[0], args[1:]...)
	}}
}
func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHostAndVMFollowTheNameAndHashEveryRead(t *testing.T) {
	for _, vm := range []bool{false, true} {
		t.Run(map[bool]string{false: "host", true: "vm"}[vm], func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "file.md")
			writeFixture(t, path, []byte("middle\n"))
			var reader Reader = HostReader{Path: path}
			if vm {
				reader = pythonReader(path, func() []string { return []string{root} })
			}
			read := func(q Query) Snapshot {
				t.Helper()
				s, err := reader.Read(context.Background(), q)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := read(Query{})
			if !s.Changed || string(s.Data) != "middle\n" {
				t.Fatal(s)
			}
			next := read(Query{Previous: s.Key})
			if next.Changed || next.Data != nil {
				t.Fatal("unchanged read transferred payload", next)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			writeFixture(t, path, []byte("edited\n"))
			if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			next = read(Query{Previous: s.Key})
			if !next.Changed || string(next.Data) != "edited\n" {
				t.Fatal("same-size restored-mtime edit missed", next)
			}
			replacement := filepath.Join(root, "save")
			writeFixture(t, replacement, []byte("replacement\n"))
			if err := os.Rename(replacement, path); err != nil {
				t.Fatal(err)
			}
			next = read(Query{Previous: next.Key})
			if string(next.Data) != "replacement\n" || next.Inode == s.Inode {
				t.Fatal("replacement name not followed", next)
			}
			writeFixture(t, path, nil)
			next = read(Query{Previous: next.Key})
			if !next.Changed || next.Size != 0 || len(next.Data) != 0 {
				t.Fatal("empty shrink was not a change", next)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if _, err := reader.Read(context.Background(), Query{Previous: next.Key}); err == nil {
				t.Fatal("deletion became unchanged success")
			}
			writeFixture(t, path, []byte("back"))
			if s := read(Query{Previous: next.Key}); string(s.Data) != "back" {
				t.Fatal(s)
			}
		})
	}
}

func TestVMReadAndCompletionStayInsideCurrentGrants(t *testing.T) {
	root := fixtureDir(t)
	outside := fixtureDir(t)
	path := filepath.Join(root, "inside")
	writeFixture(t, path, []byte("ok"))
	writeFixture(t, filepath.Join(outside, "secret"), []byte("outside"))
	roots := []string{root}
	r := pythonReader(path, func() []string { return roots })
	if _, err := r.Read(context.Background(), Query{}); err != nil {
		t.Fatal(err)
	}
	roots = nil
	if _, err := r.Read(context.Background(), Query{}); err == nil {
		t.Fatal("removed grant kept authority")
	}
	roots = []string{root}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	r.Path = filepath.Join(root, "link", "secret")
	if _, err := r.Read(context.Background(), Query{}); err == nil || !strings.Contains(err.Error(), "direct path") {
		t.Fatal("symlink traversal", err)
	}
	r.Path = outside + "/secret"
	if _, err := r.Read(context.Background(), Query{}); err == nil {
		t.Fatal("ungranted file read")
	}
	r.Path = root
	if _, err := r.Read(context.Background(), Query{}); err == nil {
		t.Fatal("directory read as regular file")
	}
	pipe := filepath.Join(root, "fifo")
	if err := unix.Mkfifo(pipe, 0600); err != nil {
		t.Fatal(err)
	}
	r.Path = pipe
	if _, err := r.Read(context.Background(), Query{}); err == nil {
		t.Fatal("FIFO read")
	}
	entries, err := r.List(context.Background(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(entries, ",") != "inside" {
		t.Fatal("completion exposed symlink or nonregular file", entries)
	}
	if _, err := r.List(context.Background(), outside, ""); err == nil {
		t.Fatal("completion escaped grant")
	}
}

func TestHostRefusesNonregularWithoutWaitingForAWriter(t *testing.T) {
	path := filepath.Join(fixtureDir(t), "fifo")
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (HostReader{Path: path}).Read(context.Background(), Query{}); err == nil {
		t.Fatal("FIFO read")
	}
}

func TestLargeWindowsRefreshTheOlderRegionAndRespectUTF8(t *testing.T) {
	for _, vm := range []bool{false, true} {
		t.Run(map[bool]string{false: "host", true: "vm"}[vm], func(t *testing.T) {
			root := fixtureDir(t)
			path := filepath.Join(root, "large.log")
			data := bytes.Repeat([]byte("界"), WholeBytes/3+100)
			writeFixture(t, path, data)
			var r Reader = HostReader{Path: path}
			if vm {
				r = pythonReader(path, func() []string { return []string{root} })
			}
			s, err := r.Read(context.Background(), Query{Tail: true})
			if err != nil {
				t.Fatal(err)
			}
			if !s.Large || len(s.Data) > WindowBytes || !utf8.Valid(s.Data) || s.End != int64(len(data)) {
				t.Fatal("invalid tail window", s.Start, s.End, len(s.Data), err)
			}
			older, err := r.Read(context.Background(), Query{Offset: 1, Previous: s.Key})
			if err != nil {
				t.Fatal(err)
			}
			if older.Start > 4 || !utf8.Valid(older.Data) || len(older.Data) > WindowBytes {
				t.Fatal("invalid older window", older.Start, len(older.Data))
			}
			data[300] = 'X'
			writeFixture(t, path, data)
			updated, err := r.Read(context.Background(), Query{Offset: 1, Previous: older.Key})
			if err != nil || !updated.Changed || updated.Start != older.Start {
				t.Fatal("older-region edit missed", err)
			}
			unchanged, err := r.Read(context.Background(), Query{Offset: 1, Previous: updated.Key})
			if err != nil || unchanged.Changed || len(unchanged.Data) > 0 {
				t.Fatal("older unchanged payload", err)
			}
			writeFixture(t, path, []byte("small again"))
			small, err := r.Read(context.Background(), Query{Offset: older.Start, Previous: older.Key})
			if err != nil || small.Large || string(small.Data) != "small again" {
				t.Fatal("whole mode did not restore", err)
			}
		})
	}
}

func TestVMUnchangedResponseHasNoPayloadOnTheWire(t *testing.T) {
	root := fixtureDir(t)
	path := filepath.Join(root, "file")
	writeFixture(t, path, bytes.Repeat([]byte("z"), WholeBytes))
	r := pythonReader(path, func() []string { return []string{root} })
	first, err := r.Read(context.Background(), Query{})
	if err != nil {
		t.Fatal(err)
	}
	response, err := r.call(context.Background(), guestRequest{Op: "read", Path: path, Query: Query{Previous: first.Key}})
	if err != nil {
		t.Fatal(err)
	}
	if response.Changed || response.Data != nil || response.ReceivedBytes > 1024 || first.ReceivedBytes < WholeBytes {
		t.Fatal("unchanged response included content")
	}
}

func fixturePipe(t *testing.T) (reader, writer *os.File) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})
	return reader, writer
}

// The child writes a readiness byte and closes the descriptor at the event
// the test needs. For the inherited-pipe test, the leader closes it on exit.
func readerSignal(t *testing.T) (*os.File, <-chan error) {
	t.Helper()
	reader, writer := fixturePipe(t)
	ready := make(chan error, 1)
	go func() {
		var marker [1]byte
		_, err := io.ReadFull(reader, marker[:])
		_ = writer.Close()
		if err == nil {
			_, err = io.Copy(io.Discard, reader)
		}
		ready <- err
	}()
	return writer, ready
}

func waitForReaderSignal(t *testing.T, ready, done <-chan error) {
	t.Helper()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatalf("reader readiness: %v", err)
		}
	case err := <-done:
		t.Fatalf("reader ended before cancellation: %v", err)
	}
}

func TestVMReaderReadPropagatesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := VMReader{Authority: func(readCtx context.Context) ([]string, error) {
		cancel()
		return nil, readCtx.Err()
	}}
	// Cancel after Read has established its poll context, before any child
	// starts. The operation must observe the caller's cancellation.
	if _, err := reader.Read(ctx, Query{}); !errors.Is(err, context.Canceled) || ctx.Err() == nil {
		t.Fatalf("public Read returned %v, caller context returned %v", err, ctx.Err())
	}
}

func TestCancellationReapsTheOwnedReader(t *testing.T) {
	root := fixtureDir(t)
	notify, ready := readerSignal(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cmd *exec.Cmd
	r := VMReader{Path: filepath.Join(root, "file"), Authority: func(context.Context) ([]string, error) { return []string{root}, nil }, Command: func(ctx context.Context, args ...string) *exec.Cmd {
		cmd = exec.CommandContext(ctx, "python3", "-c", "import os, signal; os.write(3, b'r'); os.close(3); signal.pause()")
		cmd.ExtraFiles = []*os.File{notify}
		return cmd
	}}
	done := make(chan error, 1)
	// Exercise the owned process without the public Read polling budget.
	go func() { _, err := r.call(ctx, guestRequest{Op: "read", Path: r.Path}); done <- err }()
	waitForReaderSignal(t, ready, done)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || cmd.ProcessState == nil {
		t.Fatal("reader not cancelled and reaped", err)
	}
}

func TestVMReaderInheritedPipesAfterLeaderExit(t *testing.T) {
	for _, pipe := range []string{"stdin", "stdout"} {
		for _, how := range []string{"cancel", "expire"} {
			t.Run(pipe+"/"+how, func(t *testing.T) {
				notify, ready := readerSignal(t)
				releaseReader, releaseWriter := fixturePipe(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				script := `
import os, sys
pipe = sys.argv[1]
if os.fork():
    os.write(1, b"reply")
    os.write(3, b"r")
    os._exit(0)
os.close(3)
os.close(2)
os.close(1 if pipe == "stdin" else 0)
os.read(4, 1)
`
				cmd := exec.CommandContext(ctx, "python3", "-c", script, pipe)
				cmd.ExtraFiles = []*os.File{notify, releaseReader}
				var out, stderr bytes.Buffer
				input := bytes.Repeat([]byte("x"), 1<<20)
				budget := 45 * time.Millisecond
				if how == "cancel" {
					budget = time.Minute
				}
				done := make(chan error, 1)
				go func() { done <- runVMReaderCommand(ctx, cmd, input, &out, &stderr, budget) }()
				if how == "cancel" {
					waitForReaderSignal(t, ready, done)
					cancel()
				}
				want := exec.ErrWaitDelay
				if how == "cancel" {
					want = context.Canceled
				}
				err := <-done
				_ = releaseWriter.Close()
				if !errors.Is(err, want) || cmd.ProcessState == nil {
					t.Fatalf("read = %v, want %v, reaped=%t", err, want, cmd.ProcessState != nil)
				}
			})
		}
	}
}
