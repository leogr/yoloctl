package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
)

const bughuntLBWorker = "bughunt-lb-typeahead"

// terminalIsRaw checks only the settings that term.MakeRaw changes. The kernel
// may keep flags of its own beside them, such as PENDIN on macOS.
func terminalIsRaw(fd int) (bool, error) {
	t, err := unix.IoctlGetTermios(fd, ioctlGetTermios)
	if err != nil {
		return false, err
	}
	return t.Iflag&(unix.IGNBRK|unix.BRKINT|unix.PARMRK|unix.ISTRIP|unix.INLCR|unix.IGNCR|unix.ICRNL|unix.IXON) == 0 &&
		t.Oflag&unix.OPOST == 0 &&
		t.Lflag&(unix.ECHO|unix.ECHONL|unix.ICANON|unix.ISIG|unix.IEXTEN) == 0 &&
		t.Cflag&(unix.CSIZE|unix.PARENB) == unix.CS8 &&
		t.Cc[unix.VMIN] == 1 && t.Cc[unix.VTIME] == 0, nil
}

// The controller's worker for the test below: the real attachToSession (its
// checkpoint, raw mode and relay), with a stand-in for the holder's
// marker and socket. It runs when RunWorker starts this test binary as its worker.
func runBughuntLB1Worker() {
	var work controller.WorkerInput
	if err := json.NewDecoder(os.NewFile(3, "request")).Decode(&work); err != nil {
		os.Exit(91)
	}
	if len(work.Request.Args) != 3 || work.Request.Args[0] != bughuntLBWorker {
		os.Exit(92)
	}
	dir := work.Request.Args[1]
	active := work.Request.Args[2] == "active"
	checkpoints := controller.NewWorkerCheckpoints(os.NewFile(4, "release"))
	exit := func(code int) { _ = checkpoints.Finish(); os.Exit(code) }
	var view *os.File
	if work.Request.View {
		var err error
		view, err = termio.ViewFile(5)
		if err != nil {
			exit(93)
		}
	}
	fd := int(os.Stdin.Fd())
	waitTyped := func(ctx context.Context) {
		for {
			if _, err := os.Stat(filepath.Join(dir, "typed")); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				exit(95)
			case <-time.After(5 * time.Millisecond):
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !active {
		if err := checkpoints.BeginEffects(context.Background(), controller.EffectIntent{}); err != nil {
			exit(94)
		}
		_, _ = os.Stdout.Write([]byte("starting box\r\n"))
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		waitTyped(ctx)
		cancel()
	}

	operatorManagedServerTargetFn = func(context.Context, string, string) (bool, error) { return false, nil }
	nativeSessionTransportFn = func() bool { return false }
	writeFrame := func(w io.Writer, kind byte, p []byte) error {
		buf := append([]byte{kind, 0, 0}, p...)
		binary.BigEndian.PutUint16(buf[1:3], uint16(len(p)))
		_, err := w.Write(buf)
		return err
	}
	readFrame := func(r io.Reader) (byte, []byte, error) {
		var hdr [3]byte
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return 0, nil, err
		}
		p := make([]byte, binary.BigEndian.Uint16(hdr[1:3]))
		_, err := io.ReadFull(r, p)
		return hdr[0], p, err
	}
	selected := false
	dialSessionVMFn = func(context.Context, string, string) (io.ReadWriteCloser, error) {
		selected = true
		client, holder := net.Pipe()
		go func() {
			defer func() { _ = holder.Close() }()
			_ = writeFrame(holder, 'h', []byte{6})
			if kind, _, err := readFrame(holder); err != nil || kind != 'v' {
				return
			}
			bundle, _ := controller.ExecutableIdentity()
			state, _ := json.Marshal(map[string]any{"Bundle": bundle, "Core": terminal.CoreIdentity(), "Session": "s", "Client": "c", "SnapshotBytes": 0})
			_ = writeFrame(holder, 'b', state)
			var got []byte
			for !bytes.Contains(got, []byte("!")) {
				kind, p, err := readFrame(holder)
				if err != nil {
					return
				}
				if kind == 'd' {
					got = append(got, p...)
				}
			}
			_ = os.WriteFile(filepath.Join(dir, "agent-input.tmp"), got, 0o600)
			_ = os.Rename(filepath.Join(dir, "agent-input.tmp"), filepath.Join(dir, "agent-input"))
			_ = writeFrame(holder, 'e', []byte{0, 0, 0, 0})
		}()
		return client, nil
	}
	released := false
	ctx := context.WithValue(context.Background(), controllerReleaseKey{}, func() error {
		if !released {
			released = true
			raw, err := terminalIsRaw(fd)
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "raw-at-release"), []byte(strconv.FormatBool(raw)), 0o600); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "selected-at-release"), []byte(strconv.FormatBool(selected)), 0o600); err != nil {
				return err
			}
		}
		return checkpoints.Release()
	})
	if view != nil {
		ctx = context.WithValue(ctx, controllerViewKey{}, view)
	}
	var attachErr error
	if active {
		// Run the actual wrapper's native-admin active-holder branch, not
		// the ordinary ensure handler or a direct call to attachToSession.
		if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture", DiskMount: dir, ConfigDir: filepath.Join(dir, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(dir, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
			_ = os.WriteFile(filepath.Join(dir, "attach-error"), []byte(err.Error()), 0o600)
			exit(97)
		}
		holderUnitActiveFn = func(probe context.Context, _ *container.Client, _ string) bool {
			waitTyped(probe)
			return true
		}
		probeVMMarkerFn = func(context.Context, *container.Client, string) (session.Marker, bool, error) {
			return session.Marker{HolderPID: 7, StartedAt: time.Unix(100, 0)}, true, nil
		}
		root := &cobra.Command{Use: "yoloctl", SilenceErrors: true, SilenceUsage: true}
		box := &cobra.Command{Use: "box"}
		attach := &cobra.Command{Use: "attach", RunE: func(*cobra.Command, []string) error { return errors.New("fixture entered ordinary attach setup") }}
		attach.Flags().String("space", "work", "")
		box.AddCommand(attach)
		root.AddCommand(box)
		registerSpaceOperations(root)
		root.SetArgs([]string{"box", "attach", "coder", "--space", "work"})
		ctx = context.WithValue(ctx, controllerRequestKey{}, work.Request.ID)
		ctx = controller.WithEffectGate(ctx, checkpoints.BeginEffects)
		attachErr = root.ExecuteContext(ctx)
	} else {
		attachErr = attachToSession(ctx, "work", "coder")
	}
	if attachErr != nil {
		_ = os.WriteFile(filepath.Join(dir, "attach-error"), []byte(attachErr.Error()), 0o600)
		exit(96)
	}
	exit(0)
}

// A person runs `yoloctl box attach coder` on a stopped box and, while the
// box starts, types a first line and Enter. The controller keeps that input
// and delivers it after the setup, in order. The agent must receive the keys
// as typed: Enter is CR. (Real controller server, client call, worker PTY and
// attachToSession; the holder's marker and socket are stand-ins.)
func TestBughuntLB1EnterTypedDuringAttachSetupReachesTheAgentAsTyped(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, branch := range []string{"setup", "active"} {
		for _, managed := range []bool{true, false} {
			name := "passthrough"
			if managed {
				name = "managed"
			}
			t.Run(branch+"/"+name, func(t *testing.T) { bughuntLBTypeDuringSetup(t, managed, branch) })
		}
	}
}

// Automatic attachment after box.start has a different operation policy from
// box.attach. Exercise the same real worker, PTY and held-input witness with
// that registered policy and compare the actual bytes at the holder.
func TestBughuntLEnterTypedDuringBoxStartReachesTheAgentAsTyped(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, branch := range []string{"start", "start-edit"} {
		for _, managed := range []bool{true, false} {
			name := "passthrough"
			if managed {
				name = "managed"
			}
			t.Run(branch+"/"+name, func(t *testing.T) { bughuntLBTypeDuringSetup(t, managed, branch) })
		}
	}
}

// Restart and create may also attach automatically after setup. Exercise
// their actual registered controller operation with the row 68 PTY fixture.
func TestBughuntLEnterTypedDuringBoxRestartAndCreateReachesTheAgentAsTyped(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, branch := range []string{"restart", "restart-edit", "create", "create-edit"} {
		for _, managed := range []bool{true, false} {
			name := "passthrough"
			if managed {
				name = "managed"
			}
			t.Run(branch+"/"+name, func(t *testing.T) { bughuntLBTypeDuringSetup(t, managed, branch) })
		}
	}
}

// Copy attaches like create. A forced recreate asks nothing, so its keys are
// all meant for the session.
func TestBughuntLEnterTypedDuringBoxCopyAndForcedRecreateReachesTheAgentAsTyped(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, branch := range []string{"copy", "copy-edit", "recreate", "recreate-edit"} {
		for _, managed := range []bool{true, false} {
			name := "passthrough"
			if managed {
				name = "managed"
			}
			t.Run(branch+"/"+name, func(t *testing.T) { bughuntLBTypeDuringSetup(t, managed, branch) })
		}
	}
}

func bughuntLBTypeDuringSetup(t *testing.T, managed bool, branch string) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	dir := t.TempDir()
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "work", Generation: "generation"}
	method := "box.attach"
	var flags map[string][]string
	switch action := strings.TrimSuffix(branch, "-edit"); action {
	case "start", "restart", "create", "copy":
		method = "box." + action
	case "recreate":
		method, flags = "box.recreate", map[string][]string{"force": {"true"}}
	}
	server := &controller.Server{Hello: hello, Receipts: controller.Receipts{Dir: t.TempDir()}, Execute: controller.RunWorker,
		Operations: map[string]controller.Operation{method: controllerOperations[method]}}
	client, peer := net.Pipe()
	served := make(chan struct{})
	go func() { server.ServeConn(ctx, peer, controller.Principal{}); close(served) }()

	var remote io.ReadWriteCloser
	if managed {
		local, peer, err := termio.ViewPair()
		if err != nil {
			t.Fatal(err)
		}
		remote = peer
		defer func() { _ = local.Close() }()
		go func() { _, _ = io.Copy(io.Discard, local) }()
		// The frontend's subscription, as the managed view sends it.
		if _, err := local.Write([]byte{'v', 0, 2, '{', '}'}); err != nil {
			t.Fatal(err)
		}
	}
	keys, typing := io.Pipe()
	defer func() { _ = typing.Close() }()
	var out bytes.Buffer
	req := controller.Request{ID: "test-request-0123456789", Method: method, Space: "work", Dash: -1, Flags: flags,
		Args: []string{bughuntLBWorker, dir, branch}, View: managed, Terminal: true, Cols: 80, Rows: 24, Term: "xterm-256color"}
	called := make(chan error, 1)
	go func() {
		called <- controller.Call(ctx, client, hello, req, controller.ClientIO{In: keys, Out: &out, Err: io.Discard, View: remote})
	}()
	// The host terminal is raw: the keys arrive as typed, Enter as CR.
	typed := "continue\r!"
	if strings.HasSuffix(branch, "-edit") {
		typed = "a\x7fb\r\n!"
	}
	if _, err := typing.Write([]byte(typed)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "typed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []byte
	var err error
	completed := false
	var callErr error
	for {
		if got, err = os.ReadFile(filepath.Join(dir, "agent-input")); err == nil {
			break
		}
		select {
		case callErr = <-called:
			completed = true
			// The holder publishes the file before sending exit; the
			// previous read may have happened just before publication.
			got, err = os.ReadFile(filepath.Join(dir, "agent-input"))
			if err != nil {
				failure, _ := os.ReadFile(filepath.Join(dir, "attach-error"))
				t.Fatalf("attach ended before the agent received the input: %v %q out=%q", callErr, failure, out.String())
			}
		case <-ctx.Done():
			t.Fatal("the agent never received the input")
		case <-time.After(10 * time.Millisecond):
		}
		if completed {
			break
		}
	}
	_ = typing.Close()
	if !completed {
		select {
		case callErr = <-called:
		case <-ctx.Done():
			t.Fatal("attach did not complete")
		}
	}
	if callErr != nil {
		t.Fatalf("attach: %v, out=%q", callErr, out.String())
	}
	if string(got) != typed {
		t.Errorf("typed %q during the setup, the agent received %q", typed, got)
	}
	mode, err := os.ReadFile(filepath.Join(dir, "raw-at-release"))
	if err != nil || string(mode) != "true" {
		t.Errorf("worker PTY was not raw at first release: %q, %v", mode, err)
	}
	selection, err := os.ReadFile(filepath.Join(dir, "selected-at-release"))
	if err != nil || string(selection) != "true" {
		t.Errorf("holder socket was not selected at first release: %q, %v", selection, err)
	}
}
