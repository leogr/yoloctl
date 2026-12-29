package controller

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/term"

	"github.com/leogr/yoloctl/internal/termio"
)

// The subprocess exercises the real private-descriptor and PTY transport,
// without loading VM state or contacting a real container.
func TestMain(m *testing.M) {
	if socket := os.Getenv(ownedClientEnv); socket != "" {
		ownedSetupClient(socket)
	}
	if len(os.Args) == 3 && os.Args[1] == "controller-internal" && os.Args[2] == "verify-closeinput" {
		// Never reads its input and waits "for the lock" until it is killed.
		_ = os.NewFile(3, "verifier-request").Close()
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "controller-internal" && os.Args[2] == "verify-exitearly" {
		os.Exit(95) // fails by itself before reading its input or taking the lock
	}
	if len(os.Args) >= 3 && len(os.Args) <= 5 && os.Args[1] == "controller-internal" && os.Args[2] == "verify" {
		var in VerifierInput
		if err := json.NewDecoder(os.NewFile(3, "verifier-request")).Decode(&in); err != nil {
			os.Exit(91)
		}
		out := os.NewFile(4, "verifier-result")
		// The stand-in "acquires the space lock" here, as the real verifier
		// does before its marker; the lock* cases model the wait and its end.
		switch testVerifierCase(in) {
		case "lockwait", "observehang":
			// Hold the marker so the parent can observe both sides of it.
			waitForTestVerifierGate()
			if testVerifierCase(in) == "observehang" {
				f := holdTestVerifierLock(os.Args[4:])
				defer func() { _ = f.Close() }()
			}
		case "lockfail":
			os.Exit(93)
		case "oversize":
			f := holdTestVerifierLock(os.Args[3:])
			defer func() { _ = f.Close() }()
		}
		if err := MarkVerifierObservation(out); err != nil {
			os.Exit(94)
		}
		if len(in.Boxes) != 0 {
			if err := in.Validate(in.Space); err != nil {
				os.Exit(92)
			}
			var boxes []BoxObservation
			for _, name := range in.Boxes {
				boxes = append(boxes, BoxObservation{Name: name, State: "absent"})
			}
			_ = json.NewEncoder(out).Encode(boxes)
			os.Exit(0)
		}
		switch in.Documents[0].Name {
		case "hang", "observehang":
			time.Sleep(time.Minute)
		case "oversize":
			chunk := bytes.Repeat([]byte("x"), 64<<10)
			for {
				if _, err := out.Write(chunk); err != nil {
					os.Exit(97)
				}
			}
		case "garbage":
			_, _ = out.Write([]byte("[{\"unknown\":1}]"))
			os.Exit(0)
		}
		observed := []DocumentIntent{{Kind: in.Documents[0].Kind, Name: in.Documents[0].Name, Present: true, Data: []byte("observed"), Mode: 0o600}}
		_ = json.NewEncoder(out).Encode(observed)
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "controller-internal" && os.Args[2] == "worker" {
		input := os.NewFile(3, "request")
		var work WorkerInput
		if err := json.NewDecoder(input).Decode(&work); err != nil {
			os.Exit(91)
		}
		pidNamespace, namespaceErr := ClaimWorkerPIDNamespace(work)
		if namespaceErr != nil {
			os.Exit(91)
		}
		released := os.NewFile(4, "release")
		finishExit := func(code int) { _, _ = released.Write([]byte{checkpointFinish}); os.Exit(code) }
		killSelf := func() {
			killTestWorker(finishExit, func() error { return syscall.Kill(os.Getpid(), syscall.SIGKILL) })
		}
		if len(work.Request.Args) > 0 && work.Request.Args[0] == "recording-matrix" {
			checkpoints := NewWorkerCheckpoints(released)
			checkpoints.Gate()
			if err := checkpoints.BeginEffects(context.Background(), EffectIntent{Scope: writes(acct("personal")), Verifier: VerifierAccountDocument}); err != nil {
				finishExit(91)
			}
			if err := checkpoints.ExpandEffects(context.Background(), []Resource{{Kind: ResourceImages}}); err != nil {
				finishExit(92)
			}
			if err := checkpoints.RecordDocument(context.Background(), DocumentIntent{Kind: DocumentAccount, Name: "personal", Present: true, Data: []byte("fixture"), Mode: 0600}); err != nil {
				finishExit(93)
			}
			if setupThenAttach(work.Request.Method) {
				if err := checkpoints.Release(); err != nil {
					finishExit(94)
				}
			}
			f, err := os.OpenFile(work.Request.Args[1], os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				finishExit(95)
			}
			_, writeErr := f.WriteString("one\n")
			closeErr := f.Close()
			if writeErr != nil || closeErr != nil {
				finishExit(96)
			}
			if err := checkpoints.CompleteEffects(context.Background(), 0); err != nil {
				finishExit(97)
			}
			finishExit(0)
		}
		if len(work.Request.Args) == 2 && work.Request.Args[0] == "setup-input-fixture" {
			setupInputFixture(work.Request.Args[1], finishExit)
		}
		switch work.Request.Method {
		case "test.pid-namespace":
			workerPIDNamespaceTestWorker(released, work, pidNamespace)
		case "test.native-nonce":
			nativeNonceTestWorker(released, work.Request)
		case "test.image-job":
			checkpoints := NewWorkerCheckpoints(released)
			checkpoints.Gate()
			reply, err := checkpoints.Image(context.Background(), ImageRequest{Action: "acquire", Recipe: recipe(work.Request.Args[0])})
			if err != nil {
				finishExit(2)
			}
			intent := EffectIntent{Scope: &Scope{Writes: []Resource{{Kind: ResourceImages, Name: work.Request.Args[1]}}}}
			if err := checkpoints.BeginEffects(context.Background(), intent); err != nil {
				finishExit(2)
			}
			if _, err := checkpoints.Image(context.Background(), ImageRequest{Action: "publish", JobID: reply.Pin.JobID, Reference: work.Request.Args[1]}); err != nil {
				finishExit(2)
			}
			_, _ = fmt.Fprintln(os.Stdout, reply.Pin.JobID)
			if err := checkpoints.CompleteEffects(context.Background(), 0); err != nil {
				finishExit(2)
			}
			finishExit(0)
		case "box.attach":
			if len(work.Request.Args) == 2 && strings.HasPrefix(work.Request.Args[0], "owned") {
				ownedSetupWorker(released, work.Request)
			}
			if work.Request.Terminal {
				if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
					finishExit(103)
				}
			}
			view, err := termio.ViewFile(5)
			if err != nil {
				finishExit(97)
			}
			_, _ = released.Write([]byte{1})
			_, _ = os.Stdout.Write([]byte("stdout-only\x00tail"))
			_, _ = os.Stderr.Write([]byte("stderr-only"))
			_, _ = view.Write([]byte("PRIVATE_READY"))
			if len(work.Request.Args) > 0 && work.Request.Args[0] == "wait" {
				time.Sleep(time.Minute)
				finishExit(98)
			}
			var header [4]byte
			if _, err := io.ReadFull(view, header[:]); err != nil {
				finishExit(99)
			}
			n := binary.BigEndian.Uint32(header[:])
			if n > 2<<20 {
				finishExit(100)
			}
			raw := make([]byte, int(n))
			if _, err := io.ReadFull(view, raw); err != nil {
				finishExit(101)
			}
			if err := writeAll(view, raw); err != nil {
				finishExit(102)
			}
			if len(work.Request.Args) > 0 && work.Request.Args[0] == "with-stdin" {
				want := "stdin\x00\r\n\xfforder"
				got := make([]byte, len(want))
				if _, err := io.ReadFull(os.Stdin, got); err != nil || string(got) != want {
					finishExit(104)
				}
			}
			_ = view.Close()
			finishExit(17)
		case "test.gated", "chat.stream", "box.exec":
			checkpoints := NewWorkerCheckpoints(released)
			action := work.Request.Args[0]
			if action == "waiting" {
				fd, err := syscall.Open(work.Request.Args[1], syscall.O_RDWR, 0)
				if err != nil {
					finishExit(91)
				}
				_, _ = os.Stdout.Write([]byte("waiting"))
				_ = syscall.Flock(fd, syscall.LOCK_EX)
				os.Exit(95)
			}
			if action == "malformed" {
				_, _ = released.Write([]byte{255})
				os.Exit(2)
			}
			if action == "malformed-wait" {
				signal.Ignore(syscall.SIGTERM)
				_, _ = released.Write([]byte{255})
				time.Sleep(time.Minute)
				os.Exit(2)
			}
			if action == "child-fd" {
				if err := exec.Command("/bin/sh", "-c", "test ! -e /dev/fd/4").Run(); err != nil {
					os.Exit(2)
				}
			}
			if action == "stdout" {
				_, _ = os.Stdout.Write([]byte{checkpointBegin, checkpointFinish})
				os.Exit(2)
			}
			if err := checkpoints.BeginEffects(context.Background(), EffectIntent{}); err != nil {
				finishExit(2)
			}
			// Appending makes every executed effect countable.
			effect, err := os.OpenFile(work.Request.Args[1], os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
			if err != nil {
				finishExit(2)
			}
			if _, err := effect.Write([]byte("effect\n")); err != nil {
				finishExit(2)
			}
			_ = effect.Close()
			switch action {
			case "hold":
				// A released, visibly running command whose client goes away.
				_ = checkpoints.Release()
				_, _ = os.Stdout.Write([]byte("running"))
				time.Sleep(time.Minute)
			case "kill":
				killSelf()
			case "panic":
				panic("synthetic worker panic after effect")
			case "setup-kill":
				_ = checkpoints.Release()
				killSelf()
			case "uncertain":
				_ = checkpoints.FinishUncertain()
				os.Exit(2)
			case "malformed-started":
				_, _ = released.Write([]byte{255})
				os.Exit(2)
			}
			finishExit(7)
		case "test.evidence":
			// Recovery evidence: a scoped gate, then each action's checkpoints.
			checkpoints := NewWorkerCheckpoints(released)
			checkpoints.Gate()
			action := work.Request.Args[0]
			scope := &Scope{Writes: []Resource{{Kind: ResourceAccount, Name: "personal"}}}
			verifier := ""
			if action == "proof-kill" {
				verifier = VerifierAccountDocument
			}
			if action == "complete-ungated" || action == "complete-ungated-delayed-kill" {
				checkpoints = NewWorkerCheckpoints(released)
			} else if err := checkpoints.BeginEffects(context.Background(), EffectIntent{Scope: scope, Verifier: verifier}); err != nil {
				finishExit(2)
			}
			switch action {
			case "complete-kill", "complete-ungated", "complete-ungated-delayed-kill":
				if err := checkpoints.CompleteEffects(context.Background(), 3); err != nil {
					finishExit(2)
				}
				if action == "complete-ungated-delayed-kill" {
					// Model a platform accepting the signal before process death.
					killTestWorker(finishExit, func() error {
						go func() {
							time.Sleep(100 * time.Millisecond)
							if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
								fmt.Fprintln(os.Stderr, "delayed fixture self-kill:", err)
								finishExit(96)
							}
						}()
						return nil
					})
				} else {
					killSelf()
				}
			case "complete-uncertain", "complete-uncertain-hold":
				if err := checkpoints.CompleteEffects(context.Background(), 0); err != nil {
					finishExit(2)
				}
				_ = checkpoints.FinishUncertain()
				if action == "complete-uncertain-hold" {
					// Stays alive until the controller's checkpoint reader
					// terminates it with a signal (bounded by the sleep).
					time.Sleep(30 * time.Second)
				}
				os.Exit(2)
			case "proof-kill":
				d := DocumentIntent{Kind: DocumentAccount, Name: "personal", Present: true, Data: []byte(work.Request.Args[1]), Mode: 0o600}
				if err := checkpoints.RecordDocument(context.Background(), d); err != nil {
					finishExit(2)
				}
				killSelf()
			case "expand-kill":
				if err := checkpoints.ExpandEffects(context.Background(), []Resource{{Kind: ResourceImages}}); err != nil {
					finishExit(2)
				}
				killSelf()
			case "proof-refused":
				// Without a verifier the controller refuses the proof; the
				// worker reports it and completes normally.
				d := DocumentIntent{Kind: DocumentAccount, Name: "personal", Present: true, Mode: 0o600}
				if checkpoints.RecordDocument(context.Background(), d) == nil {
					finishExit(2)
				}
				finishExit(0)
			}
			finishExit(95)
		case "test.signal":
			killSelf()
			finishExit(96)
		case "test.echo":
			_, _ = io.Copy(os.Stdout, os.Stdin)
			_, _ = os.Stderr.Write([]byte("stderr\x00tail"))
			finishExit(17)
		case "test.unread-ack":
			// A worker that announces setup with the raw byte, never reads the
			// acknowledgment, then completes normally.
			_, _ = released.Write([]byte{checkpointSetup})
			time.Sleep(100 * time.Millisecond) // the acknowledgment is queued unread
			finishExit(0)
		case "test.exit":
			_, _ = os.Stdout.Write([]byte("final bytes"))
			finishExit(0)
		case "test.pty":
			c, r, err := term.GetSize(int(os.Stdin.Fd()))
			if err != nil {
				finishExit(92)
			}
			fmt.Printf("%dx%d\n", c, r)
			_, _ = released.Write([]byte{1})
			var line [1]byte
			_, _ = os.Stdin.Read(line[:])
			c, r, err = term.GetSize(int(os.Stdin.Fd()))
			if err != nil {
				finishExit(93)
			}
			fmt.Printf("%dx%d\n%s", c, r, strings.Repeat("tail", 16384))
			finishExit(0)
		case "test.cancel":
			_, _ = released.Write([]byte{1})
			time.Sleep(time.Minute)
			finishExit(94)
		case "test.log":
			logWorker(work, finishExit)
		case "test.bulk-exit":
			// Two output frames that fit the pipe: the worker exits while the
			// second frame still waits for its client.
			_, _ = os.Stdout.Write(bytes.Repeat([]byte("b"), 40<<10))
			code, _ := strconv.Atoi(work.Request.Args[0])
			finishExit(code)
		case "test.small":
			// Fits the pipe and PTY buffers: the worker exits at once and only
			// its output remains to be delivered.
			_, _ = os.Stdout.Write(bytes.Repeat([]byte("small-"), 170))
			finishExit(9)
		case "test.inherit-stdout", "test.escape-stdout", "test.escape-writer", "test.escape-checkpoint":
			// A transient child outlives its worker, holding stdout (or the
			// checkpoint descriptor), in the worker's group or outside it.
			// Only the descriptor under test reaches the child: the worker's
			// inherited private descriptors are not close-on-exec.
			for fd := 3; fd < 64; fd++ {
				syscall.CloseOnExec(fd)
			}
			holdFor := "3"
			if work.Request.Method == "test.escape-stdout" || work.Request.Method == "test.escape-writer" {
				holdFor = "30" // kept alive until the test has seen the worker return
			}
			child := exec.Command("/bin/sleep", holdFor)
			var gate *os.File
			if work.Request.Method == "test.escape-writer" {
				// A holder that keeps producing output,
				// starting only once the worker printed its PID marker.
				// Its own 10-second lifetime ends it even if the join under test hangs.
				child = exec.Command("/bin/sh", "-c", `read gate; end=$(($(date +%s)+10)); while [ "$(date +%s)" -lt "$end" ]; do echo writer-line; done`)
				var err error
				if child.Stdin, gate, err = os.Pipe(); err != nil {
					finishExit(92)
				}
			}
			if work.Request.Method != "test.escape-checkpoint" {
				child.Stdout = os.Stdout
			} else {
				child.ExtraFiles = []*os.File{released}
			}
			if work.Request.Method != "test.inherit-stdout" {
				child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			}
			if err := child.Start(); err != nil {
				finishExit(91)
			}
			_, _ = fmt.Fprintf(os.Stdout, "holder=%d parent done", child.Process.Pid)
			if gate != nil {
				_ = gate.Close() // the marker is out: let the writer start
			}
			if work.Request.Method == "test.escape-stdout" || work.Request.Method == "test.escape-writer" {
				finishExit(0) // only a successful worker is reported interrupted
			}
			finishExit(7)
		default:
			finishExit(95)
		}
	}
	os.Exit(m.Run())
}

// Closing a Unix socket with unread data resets its peer: a completed worker
// that left the setup acknowledgment unread must not read as interrupted.
func TestCompletedWorkerWithUnreadSetupAcknowledgment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	released := false
	code, err := RunWorker(ctx, Principal{}, Request{Method: "test.unread-ack"}, Streams{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard,
		Release: func() error { released = true; return nil }})
	if code != 0 || err != nil || !released {
		t.Fatal(code, err, released)
	}
}

func TestWorkerSignalExitStatus(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	code, err := RunWorker(ctx, Principal{}, Request{Method: "test.signal"}, Streams{
		In: bytes.NewReader(nil), Out: io.Discard, Err: io.Discard, Release: func() error { return nil },
	})
	var interrupted *WorkerInterrupted
	if !errors.As(err, &interrupted) || code != 128+int(syscall.SIGKILL) {
		t.Fatalf("signal exit: %d, %v", code, err)
	}
}

func TestWorkerByteStreamsAndExitWithOpenStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw := bytes.Repeat([]byte("a\x00\r\n\xff"), 100000)
	var out, stderr bytes.Buffer
	code, err := RunWorker(ctx, Principal{}, Request{Method: "test.echo"}, Streams{In: bytes.NewReader(raw), Out: &out, Err: &stderr, Release: func() error { return nil }})
	if err != nil || code != 17 || !bytes.Equal(out.Bytes(), raw) || withoutCoverageWarning(stderr.String()) != "stderr\x00tail" {
		t.Fatalf("code=%d err=%v out=%d stderr=%q", code, err, out.Len(), stderr.String())
	}
	read, write := io.Pipe()
	defer func() { _ = read.Close(); _ = write.Close() }()
	out.Reset()
	started := time.Now()
	code, err = RunWorker(ctx, Principal{}, Request{Method: "test.exit"}, Streams{In: read, Out: &out, Err: &stderr, Release: func() error { return nil }})
	if err != nil || code != 0 || out.String() != "final bytes" || time.Since(started) > 3*time.Second {
		t.Fatalf("exit waited for unused stdin: code=%d err=%v time=%s out=%q", code, err, time.Since(started), out.String())
	}
}

func TestWorkerPTYResizeAndFinalOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	input, write := io.Pipe()
	defer func() { _ = input.Close(); _ = write.Close() }()
	sizes := make(chan Size)
	signals := make(chan int)
	var out bytes.Buffer
	ready := make(chan struct{})
	var once sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ready:
		case <-ctx.Done():
			return
		}
		select {
		case sizes <- Size{120, 40}:
		case <-ctx.Done():
			return
		}
		// The same control loop can receive signal zero only after Setsize
		// returns. Signal zero delivers no signal to the child.
		select {
		case signals <- 0:
		case <-ctx.Done():
			return
		}
		_, _ = io.WriteString(write, "\n")
	}()
	code, err := RunWorker(ctx, Principal{}, Request{Method: "test.pty", Terminal: true, Cols: 80, Rows: 24, Term: "xterm-256color"},
		Streams{In: input, Out: &out, Err: io.Discard, Resize: sizes, Signals: signals, Release: func() error { once.Do(func() { close(ready) }); return nil }})
	cancel()
	<-done
	if err != nil || code != 0 {
		t.Fatalf("PTY worker: %d %v", code, err)
	}
	_, afterInitial, ok := strings.Cut(out.String(), "80x24\r\n")
	if !ok || !strings.Contains(afterInitial, "120x40\r\n") || !strings.HasSuffix(withoutCoverageWarning(out.String()), strings.Repeat("tail", 16384)) {
		t.Fatalf("lost PTY geometry or trailing output (%d bytes)", out.Len())
	}
}

func TestWorkerCancellationStopsProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	code, err := RunWorker(ctx, Principal{}, Request{Method: "test.cancel"}, Streams{In: strings.NewReader(""), Out: io.Discard, Err: io.Discard, Release: func() error { cancel(); return nil }})
	if code == 0 && err == nil {
		t.Fatal("cancelled worker succeeded")
	}
}

// A successful signal send is not a wait for process death. Never fall through
// to checkpointFinish while a posted SIGKILL is being delivered on another
// thread (notably Darwin); the real-worker tests own process settlement.
func killTestWorker(finishExit func(int), send func() error) {
	if err := send(); err != nil {
		fmt.Fprintln(os.Stderr, "fixture self-kill:", err)
		finishExit(96) // Ordinary failure must not masquerade as a recovered crash.
		return
	}
	for {
		time.Sleep(time.Hour)
	}
}

// testVerifierCase picks the stand-in verifier's behaviour: the first
// document's name, or for a container observation its first box name.
func testVerifierCase(in VerifierInput) string {
	if len(in.Documents) != 0 {
		return in.Documents[0].Name
	}
	if len(in.Boxes) != 0 {
		return in.Boxes[0]
	}
	return ""
}

// The stand-in verifier receives the parent fixture's absolute lock path.
func holdTestVerifierLock(args []string) *os.File {
	if len(args) != 1 || !filepath.IsAbs(args[0]) {
		os.Exit(96)
	}
	f, err := os.OpenFile(args[0], os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil || syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		os.Exit(96)
	}
	return f
}

// A real worker PTY should produce ordinary CRLF setup output and preserve
// signal delivery until full raw mode takes over at attachment.
func setupInputFixture(mode string, finishExit func(int)) {
	switch mode {
	case "signal":
		signals := make(chan os.Signal, 1)
		signal.Notify(signals, syscall.SIGINT)
		_, _ = fmt.Fprintln(os.Stdout, "setup")
		<-signals
		_, _ = fmt.Fprintln(os.Stdout, "interrupt")
		if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
			finishExit(91)
		}
		_, _ = fmt.Fprintln(os.Stdout, "attached")
		var input [1]byte
		if _, err := io.ReadFull(os.Stdin, input[:]); err != nil || input[0] != 3 {
			finishExit(92)
		}
	case "prompt":
		_, _ = fmt.Fprintln(os.Stdout, "question")
		var line [4]byte
		if _, err := io.ReadFull(os.Stdin, line[:]); err != nil || string(line[:]) != "yes\n" {
			finishExit(93)
		}
	case "pipe":
		var input [3]byte
		if _, err := io.ReadFull(os.Stdin, input[:]); err != nil || string(input[:]) != "a\x7f\r" {
			finishExit(94)
		}
	default:
		finishExit(95)
	}
	finishExit(0)
}

func TestStartWorkerSetupSignalsAndOutput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	in, input := io.Pipe()
	defer func() { _ = in.Close(); _ = input.Close() }()
	out, writer := io.Pipe()
	defer func() { _ = out.Close(); _ = writer.Close() }()
	finished := make(chan error, 1)
	go func() {
		code, err := RunWorker(ctx, Principal{}, Request{Method: "box.start", Terminal: true, Cols: 80, Rows: 24,
			Args: []string{"setup-input-fixture", "signal"}, Flags: map[string][]string{"no-attach": {"false"}}}, Streams{In: in, Out: writer, Err: writer})
		_ = writer.Close()
		if code != 0 || err != nil {
			err = fmt.Errorf("worker exit %d: %v", code, err)
		}
		finished <- err
	}()
	reader := bufio.NewReader(out)
	line := func(want string) {
		t.Helper()
		got, err := reader.ReadString('\n')
		if err != nil || got != want {
			t.Fatalf("output %q (%v), want %q", got, err, want)
		}
	}
	line("setup\r\n")
	if _, err := input.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	line("interrupt\r\n")
	line("attached\n")
	if _, err := input.Write([]byte{3}); err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	_, _ = io.Copy(io.Discard, reader)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestStartWorkerInputControls(t *testing.T) {
	for _, tc := range []struct {
		name, method, mode, input string
		terminal                  bool
		flags                     map[string][]string
	}{
		{"no-attach", "box.start", "prompt", "yes\r", true, map[string][]string{"no-attach": {"true"}}},
		{"restart-no-attach", "box.restart", "prompt", "yes\r", true, map[string][]string{"no-attach": {"true"}}},
		{"create-no-attach", "box.create", "prompt", "yes\r", true, map[string][]string{"no-attach": {"true"}}},
		{"create-manifest-only", "box.create", "prompt", "yes\r", true, map[string][]string{"manifest-only": {"true"}}},
		{"copy-no-attach", "box.copy", "prompt", "yes\r", true, map[string][]string{"no-attach": {"true"}}},
		{"copy-manifest-only", "box.copy", "prompt", "yes\r", true, map[string][]string{"manifest-only": {"true"}}},
		{"recreate-question", "box.recreate", "prompt", "yes\r", true, nil},
		{"recreate-force-off", "box.recreate", "prompt", "yes\r", true, map[string][]string{"force": {"false"}}},
		{"recreate-force-no-attach", "box.recreate", "prompt", "yes\r", true, map[string][]string{"force": {"true"}, "no-attach": {"true"}}},
		{"pipe", "box.start", "pipe", "a\x7f\r", false, nil},
		{"restart-pipe", "box.restart", "pipe", "a\x7f\r", false, nil},
		{"create-pipe", "box.create", "pipe", "a\x7f\r", false, nil},
		{"copy-pipe", "box.copy", "pipe", "a\x7f\r", false, nil},
		{"recreate-pipe", "box.recreate", "pipe", "a\x7f\r", false, map[string][]string{"force": {"true"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			var out bytes.Buffer
			code, err := RunWorker(ctx, Principal{}, Request{Method: tc.method, Terminal: tc.terminal, Flags: tc.flags, Args: []string{"setup-input-fixture", tc.mode}, Cols: 80, Rows: 24}, Streams{In: strings.NewReader(tc.input), Out: &out, Err: io.Discard})
			if code != 0 || err != nil || (tc.terminal && !strings.Contains(out.String(), "question\r\n")) {
				t.Fatalf("worker exit %d: %v, output %q", code, err, out.String())
			}
		})
	}
}
