package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/controller"
)

const (
	standaloneSetupEnv   = "YOLOCTL_TEST_STANDALONE_SETUP"
	standaloneReleaseEnv = "YOLOCTL_TEST_STANDALONE_RELEASE"
)

// standaloneSetup is `yoloctl box attach coder` in a shell: the window, and
// the client that the window starts. The controller is a stand-in that answers
// a signal during an attach like the real one.
func standaloneSetup(scenario string, client bool) int {
	loadOperatorClient = func() (*controller.OperatorClient, error) { return nil, nil }
	ctx, stop := commandSignalContext()
	defer stop()
	ctx, closeRequests, err := claimTabRequests(ctx)
	if err != nil {
		return exitRuntime
	}
	defer closeRequests()
	cmd := newAgentboxAttachCmd()
	cmd.SetContext(ctx)
	recreates := 0
	target := controllerTarget{Space: "fixture", Call: func(ctx context.Context, req controller.Request, s controller.ClientIO) error {
		switch req.Method {
		case "box.inspect":
			if scenario == "early-enter" || scenario == "early-offer" {
				fmt.Print("INSPECT-READY\r\n")
				for {
					if _, err := os.Stat(os.Getenv(standaloneReleaseEnv)); err == nil {
						break
					}
					select {
					case <-ctx.Done():
						fmt.Print("INSPECT-CANCELED\r\n")
						return ctx.Err()
					case <-time.After(5 * time.Millisecond):
					}
				}
			}
			if scenario == "offer" || scenario == "early-offer" || scenario == "retry-interrupt" {
				_, _ = io.WriteString(s.Out, `{"identity":{"runtime":"stopped"},"drift":{"strategy":"recreate","reason":"image"}}`)
			}
		case "box.recreate":
			if scenario == "retry-interrupt" {
				recreates++
				if recreates > 1 {
					fmt.Print("UNEXPECTED-RETRY\r\n")
					return errors.New("fixture received an unintended retry")
				}
				fmt.Print("RECREATING\r\n")
				<-s.Signals
				return &controller.ImageInterrupted{Retryable: true, Cause: errors.New("fixture interruption")}
			}
			release := os.Getenv(standaloneReleaseEnv)
			if scenario == "early-offer" {
				release += "-recreate"
			}
			fmt.Print("RECREATING\r\n")
			for {
				select {
				case <-s.Signals:
					return errors.New("the recreation was interrupted")
				case <-time.After(5 * time.Millisecond):
					if _, err := os.Stat(release); err == nil {
						return nil
					}
				}
			}
		case "box.attach":
			if scenario == "early-enter" || scenario == "early-offer" {
				input := make([]byte, 2)
				if _, err := io.ReadFull(s.In, input); err != nil {
					return err
				}
				fmt.Printf("EARLY-BYTES-%x\r\n", input)
				return errors.New("fixture finished")
			}
			fmt.Print("ATTACHING\r\n")
			sig := <-s.Signals
			if scenario == "stuck" {
				fmt.Printf("IGNORED-%d\r\n", sig)
				select {}
			}
			return &controller.ClientDetached{ID: "op-7", Signal: sig, Owned: true}
		}
		return nil
	}}
	if !client {
		target.Call = func(context.Context, controller.Request, controller.ClientIO) error {
			return errors.New("the window sent a request itself")
		}
	}
	err = callControllerTerminal(cmd, target, controller.Request{ID: rand.Text(), Method: "box.attach", Space: "fixture", Args: []string{"coder"}, Flags: map[string][]string{}, Dash: -1})
	if err != nil && !client {
		// The PTY reader can still be partway through the result after Wait.
		fmt.Fprintf(os.Stderr, "COMMAND-RESULT: %v\nCOMMAND-ENDED:\n", err)
	}
	return classifyError(err)
}

// terminalCommand is this test binary as a command on a terminal of its own.
type terminalCommand struct {
	t      *testing.T
	child  *exec.Cmd
	master *os.File
	mu     sync.Mutex
	output bytes.Buffer
}

// standaloneWindow drives the window that way.
type standaloneWindow struct {
	*terminalCommand
	release string
}

func startStandaloneWindow(t *testing.T, scenario string) *standaloneWindow {
	t.Helper()
	release := filepath.Join(t.TempDir(), "release")
	return &standaloneWindow{release: release, terminalCommand: startOnTerminal(t, "window", standaloneSetupEnv+"="+scenario, standaloneReleaseEnv+"="+release, "XDG_CONFIG_HOME="+t.TempDir())}
}

func startOnTerminal(t *testing.T, arg string, env ...string) *terminalCommand {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := pty.Setsize(master, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	w := &terminalCommand{t: t, master: master, child: exec.Command(os.Args[0], arg)}
	w.child.Env = append(append(os.Environ(), "TERM=xterm-256color", "YOLOCTL_TUI=", "GOMAXPROCS=2"), env...)
	w.child.Stdin, w.child.Stdout, w.child.Stderr = slave, slave, slave
	w.child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := w.child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.child.Process.Kill(); _ = slave.Close(); _ = master.Close() })
	go func() {
		buf := make([]byte, 32768)
		for {
			n, err := master.Read(buf)
			w.mu.Lock()
			w.output.Write(buf[:n])
			w.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return w
}

func (w *terminalCommand) shown() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.output.String()
}

func (w *terminalCommand) await(text string) {
	w.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !strings.Contains(w.shown(), text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) || strings.Contains(w.shown(), "COMMAND-ENDED:") && !strings.Contains(w.shown(), text) {
			w.t.Fatalf("%s never shown: %q", text, w.shown())
		}
	}
}

func (w *terminalCommand) press(keys string) {
	w.t.Helper()
	if _, err := io.WriteString(w.master, keys); err != nil {
		w.t.Fatal(err)
	}
}

func (w *terminalCommand) signal(sig syscall.Signal) {
	w.t.Helper()
	if err := signalOnce(w.child.Process, sig); err != nil {
		w.t.Fatal(err)
	}
}

// ends expects the shell to get this status, and never a reattach hint.
func (w *terminalCommand) ends(status int, text string) {
	w.t.Helper()
	done := make(chan struct{})
	go func() { _ = w.child.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		w.t.Fatalf("the window stays: %q", w.shown())
	}
	w.await("COMMAND-ENDED:")
	shown := w.shown()
	_, result, found := strings.Cut(shown, "COMMAND-RESULT: ")
	if got := w.child.ProcessState.ExitCode(); got != status || !found || !strings.Contains(result, text) || strings.Contains(shown, "the session keeps running") {
		w.t.Fatalf("status %d, want %d with %q; result %q", got, status, text, result)
	}
}

const detachChord = "\x19d" // Ctrl+Y, d

// A signal to the window of an attach, or the detach keys, end its client
// before there is a session: the shell gets the client's answer with the
// request ID, as the help says.
func TestStandaloneAttachSetupAnswersASignalAndTheDetachKeys(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			w := startStandaloneWindow(t, "attach")
			w.await("ATTACHING")
			w.signal(sig)
			w.ends(exitDetached, "op-7")
		})
	}
	t.Run("keys", func(t *testing.T) {
		w := startStandaloneWindow(t, "attach")
		w.await("ATTACHING")
		w.press(detachChord)
		w.ends(exitDetached, "op-7")
	})
	t.Run("second signal", func(t *testing.T) {
		w := startStandaloneWindow(t, "stuck")
		w.await("ATTACHING")
		w.signal(syscall.SIGTERM)
		w.await("IGNORED-15")
		w.signal(syscall.SIGTERM)
		w.ends(exitRuntime, "canceled")
	})
}

// An attach may first offer to recreate its box. The detach keys do nothing
// to the question or to the recreation, which would end half done; Ctrl+C and
// a signal still end the question.
func TestStandaloneDetachKeysLeaveAnOfferedRecreationAlone(t *testing.T) {
	t.Run("keys", func(t *testing.T) {
		w := startStandaloneWindow(t, "offer")
		w.await("requires")
		w.press(detachChord)
		w.press("y\r")
		w.await("RECREATING")
		w.press(detachChord)
		time.Sleep(200 * time.Millisecond) // an interrupt would arrive now
		if err := os.WriteFile(w.release, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		w.await("ATTACHING")
		w.press(detachChord)
		w.ends(exitDetached, "op-7")
	})
	t.Run("Ctrl+C at the question", func(t *testing.T) {
		w := startStandaloneWindow(t, "offer")
		w.await("requires")
		w.press("\x03")
		w.ends(exitRuntime, "")
	})
	t.Run("signal at the question", func(t *testing.T) {
		w := startStandaloneWindow(t, "offer")
		w.await("requires")
		w.signal(syscall.SIGTERM)
		w.ends(exitRuntime, "")
	})
}

// The standalone frontend has its own CLI-child PTY before the controller
// worker PTY. Exercise the normal key decoder and ordered input queue while
// the child is in its read-only preflight, before its attach request.
func TestStandaloneAttachPreservesEnterDuringInspect(t *testing.T) {
	w := startStandaloneWindow(t, "early-enter")
	w.await("INSPECT-READY")
	w.press("x\r")
	time.Sleep(100 * time.Millisecond) // let the frontend queue input before releasing inspect
	if err := os.WriteFile(w.release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.ends(exitRuntime, "EARLY-BYTES-780d")
}

// The same hold must cover the whole recreation, not just the first inspect:
// the cook-mode question receives the early answer, while the subsequent
// input is kept for the actual attach.
func TestStandaloneAttachPreservesInputAroundRecreation(t *testing.T) {
	w := startStandaloneWindow(t, "early-offer")
	w.await("INSPECT-READY")
	w.press("y\r")
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(w.release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.await("RECREATING")
	w.press("x\r")
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(w.release+"-recreate", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.ends(exitRuntime, "EARLY-BYTES-780d")
}

func TestStandaloneAttachInterruptWhileInputHeld(t *testing.T) {
	w := startStandaloneWindow(t, "early-enter")
	w.await("INSPECT-READY")
	w.press("\x03")
	w.ends(exitRuntime, "INSPECT-CANCELED")
}

// A cooked terminal discards input at Ctrl+C. When the held client's interrupt
// leaves a retry question, an earlier queued answer must not confirm it.
func TestStandaloneHeldInterruptDiscardsPriorAnswerBeforeRetry(t *testing.T) {
	w := startStandaloneWindow(t, "retry-interrupt")
	w.await("requires")
	w.press("y\r")
	w.await("RECREATING")
	w.press("y\r\x03")
	w.await("retry?")
	w.press("n\r")
	w.ends(exitRuntime, "")
	if strings.Contains(w.shown(), "UNEXPECTED-RETRY") {
		t.Fatal("input typed before Ctrl+C answered the later retry question")
	}
}
