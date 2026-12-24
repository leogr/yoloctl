package term

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"golang.org/x/term"
)

// This fixture speaks the public wire shape through the REAL inherited socket.
// PTY output containing plausible controls must not become authoritative state.
func TestManagedViewChild(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_VIEW_CHILD") != "1" {
		return
	}
	f, err := termio.InheritedView()
	if err != nil || f == nil {
		os.Exit(80)
	}
	defer func() { _ = f.Close() }()
	if _, err := term.MakeRaw(int(os.Stdin.Fd())); err != nil {
		os.Exit(79)
	}
	send := func(kind byte, p []byte) {
		var header [3]byte
		header[0] = kind
		binary.BigEndian.PutUint16(header[1:], uint16(len(p)))
		if _, err := f.Write(append(header[:], p...)); err != nil {
			os.Exit(81)
		}
	}
	recv := func() (byte, []byte, error) {
		var header [3]byte
		if _, err := io.ReadFull(f, header[:]); err != nil {
			return 0, nil, err
		}
		p := make([]byte, int(binary.BigEndian.Uint16(header[1:])))
		if _, err := io.ReadFull(f, p); err != nil {
			return 0, nil, err
		}
		return header[0], p, nil
	}
	if mismatch := os.Getenv("YOLOCTL_TEST_VIEW_REMEDY"); mismatch != "" {
		if mismatch == "protocol" {
			send('h', []byte{1})
		} else {
			send('h', []byte{6})
			if kind, _, err := recv(); err != nil || kind != 'v' {
				os.Exit(89)
			}
			send('!', []byte("session build/core mismatch"))
		}
		// The relay has already observed the rejection. Its controller
		// result can arrive after the private reader closes the socket.
		_, _ = io.Copy(io.Discard, f)
		// Read a byte from the test in place of waiting on the drift resolver.
		fmt.Fprintln(os.Stderr, "Resolving box drift")
		if _, err := io.ReadFull(os.Stdin, make([]byte, 1)); err != nil {
			os.Exit(89)
		}
		fmt.Fprintln(os.Stderr, "Box api requires recreation (image: old -> new).")
		os.Exit(2)
	}
	_, _ = os.Stdout.WriteString("untrusted progress\x1b]52;c;")
	if gate := os.Getenv("YOLOCTL_TEST_VIEW_GATE"); gate != "" {
		for {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if os.Getenv("YOLOCTL_TEST_VIEW_BAD_PROTOCOL") == "1" {
		send('h', []byte{1})
		time.Sleep(time.Minute)
		os.Exit(90)
	}
	send('h', []byte{6})
	kind, _, err := recv()
	if err != nil {
		os.Exit(82)
	}
	if kind != 'v' {
		os.Exit(84)
	}
	vt, err := terminal.New(8, 40, 100, nil)
	if err != nil {
		os.Exit(85)
	}
	_, _ = vt.Write([]byte("PRIVATE_SCREEN\x1b[>3u\x1b[?2004h"))
	fullScreen := os.Getenv("YOLOCTL_TEST_VIEW_FULL_SCREEN")
	if fullScreen != "" {
		if fullScreen == "alt" {
			_, _ = vt.Write([]byte("\x1b[?1049hPRIVATE_SCREEN"))
		}
		_, _ = vt.Write([]byte("\x1b[8;1HBOTTOM"))
	}
	snapshot, err := vt.Snapshot()
	if err != nil {
		os.Exit(86)
	}
	bundle, _ := controller.ExecutableIdentity()
	meta, _ := json.Marshal(map[string]any{"Bundle": bundle, "Core": terminal.CoreIdentity(), "Session": "fixture", "Client": "client", "Sequence": 0, "SnapshotBytes": len(snapshot), "Colors": terminal.Colors{}})
	send('b', meta)
	for len(snapshot) > 0 {
		n := min(len(snapshot), 32768)
		send('s', snapshot[:n])
		snapshot = snapshot[n:]
	}
	send('S', nil)
	if os.Getenv("YOLOCTL_TEST_VIEW_EXIT_ON_SNAPSHOT") == "1" {
		send('e', []byte{0, 0, 0, 0})
		os.Exit(0)
	}
	metadataDone := make(chan struct{})
	go func() {
		defer close(metadataDone)
		for { // geometry and color metadata use the private channel
			// The frontend closes this channel after the final status. That
			// normal EOF must not race the fixture's successful process exit.
			if _, _, err := recv(); err != nil {
				return
			}
		}
	}()
	want := "\x1b[13;2u"
	if os.Getenv("YOLOCTL_TEST_VIEW_GATE") != "" {
		want = "early-late"
	}
	input := make([]byte, len(want))
	if _, err := io.ReadFull(os.Stdin, input); err != nil || string(input) != want {
		fmt.Fprintln(os.Stderr, "unexpected child input", string(input), err)
		os.Exit(87)
	}
	data := append(make([]byte, 8), []byte("\r\nLIVE_INPUT\x1b[6n")...)
	binary.BigEndian.PutUint64(data, 1)
	send('d', data)
	_, _ = os.Stdout.WriteString("\x1bcFORGED_SCREEN\a")
	time.Sleep(20 * time.Millisecond)
	code := byte(0)
	if fullScreen != "" {
		code = 7
	}
	send('e', []byte{0, 0, 0, code})
	_ = f.Close()
	<-metadataDone
	os.Exit(int(code))
}

func TestManagedExitFitsLocalViewport(t *testing.T) {
	for _, screen := range []string{"main", "alt"} {
		t.Run(screen, func(t *testing.T) {
			s, err := Start(Options{
				Argv:        []string{os.Args[0], "-test.run=^TestManagedViewChild$"},
				Env:         append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1", "YOLOCTL_TEST_VIEW_FULL_SCREEN="+screen),
				TrustedView: true, Rows: 6, Cols: 60,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			awaitManagedFixture(t, "canonical screen", s.managed.active.Load)
			// The local tab was resized, but a different viewer determines the
			// larger canonical geometry. Live replicas must retain that geometry.
			if err := s.Resize(5, 52); err != nil {
				t.Fatal(err)
			}
			if f := s.Frame(); f.Rows != 8 || f.Cols != 40 {
				t.Fatalf("local resize changed live canonical geometry: %+v", f)
			}
			if err := s.SendInput([]byte("\x1b[13;2u")); err != nil {
				t.Fatal(err)
			}
			if err := s.Wait(5 * time.Second); err == nil || !strings.Contains(err.Error(), "exit status 7") {
				t.Fatalf("lost final status: %v", err)
			}
			f := s.Frame()
			// This is the same top-of-grid clipping used by the TUI. An exit
			// marker below these five rows is invisible even if stored in the core.
			visible := strings.Join(f.Lines[:min(5, len(f.Lines))], "\n")
			assertBannerClean(t, visible, "exit 7")
			if f.Rows != 5 || f.Cols != 52 || s.IsAlt() != (screen == "alt") {
				t.Fatalf("completed view has wrong geometry or screen: %+v, alt=%v", f, s.IsAlt())
			}
			// A completed tab has no remote geometry owner or PTY to resize.
			if err := s.Resize(10, 65); err != nil {
				t.Fatal(err)
			}
			if f := s.Frame(); f.Rows != 10 || f.Cols != 65 {
				t.Fatalf("completed tab ignored local resize: %+v", f)
			}
			assertBannerClean(t, s.GridText(), "exit 7")
		})
	}
}

func TestManagedPrivateDescriptorRejectsPTYForgery(t *testing.T) {
	s, err := Start(Options{Argv: []string{os.Args[0], "-test.run=^TestManagedViewChild$"}, Env: append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1"), TrustedView: true, Rows: 8, Cols: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	awaitManagedFixture(t, "native snapshot", func() bool { return strings.Contains(s.GridText(), "PRIVATE_SCREEN") && s.managed.active.Load() })
	if s.KeyboardFlags() != 3 {
		t.Fatal("private state did not restore keyboard mode")
	}
	if err := s.SendInput([]byte("\x1b[13;2u")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	got := s.GridText()
	if !strings.Contains(got, "LIVE_INPUT") || strings.Contains(got, "FORGED_SCREEN") {
		t.Fatalf("managed screen=%q", got)
	}
	if s.managed.err != nil {
		t.Fatal(s.managed.err)
	}
}

func TestManagedPublicationPreservesTypeaheadOrder(t *testing.T) {
	gate := filepath.Join(t.TempDir(), "publish")
	s, err := Start(Options{Argv: []string{os.Args[0], "-test.run=^TestManagedViewChild$"}, Env: append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1", "YOLOCTL_TEST_VIEW_GATE="+gate), TrustedView: true, Rows: 8, Cols: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	awaitInput(t, "setup before publication", func() bool { return strings.Contains(s.GridText(), "untrusted progress") })
	if err := s.SendInput([]byte("early-")); err != nil {
		t.Fatal(err)
	}
	awaitInput(t, "early input in PTY", func() bool { s.writer.mu.Lock(); defer s.writer.mu.Unlock(); return s.writer.count == 0 })
	if err := os.WriteFile(gate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	awaitManagedFixture(t, "managed publication", s.managed.active.Load)
	if err := s.SendInput([]byte("late")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(3 * time.Second); err != nil {
		t.Fatalf("typeahead and live input did not arrive in order: %v", err)
	}
}

func TestUnusedPrivateDescriptorDoesNotFailOrdinaryCommand(t *testing.T) {
	s, err := Start(Options{Argv: []string{"sh", "-c", "printf ordinary"}, TrustedView: true, Rows: 8, Cols: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Wait(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.GridText(), "ordinary") || s.managed.active.Load() {
		t.Fatal("ordinary command acquired managed state")
	}
}

func TestManagedMismatchPreservesAttachRemedy(t *testing.T) {
	for _, mismatch := range []string{"protocol", "build"} {
		t.Run(mismatch, func(t *testing.T) {
			s, err := Start(Options{Argv: []string{os.Args[0], "-test.run=^TestManagedViewChild$"},
				Env:         append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1", "YOLOCTL_TEST_VIEW_REMEDY="+mismatch),
				TrustedView: true, Rows: 12, Cols: 80})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			awaitInput(t, "relay ready or child reaped", func() bool {
				select {
				case <-s.Done():
					return true
				default:
					return strings.Contains(s.GridText(), "Resolving box drift")
				}
			})
			_ = s.SendInput([]byte("r"))
			<-s.Done()
			grid := s.GridText()
			if !strings.Contains(grid, "requires recreation (image: old -> new)") || !strings.Contains(grid, "exit 2") {
				t.Fatalf("pane lost the attach result: %q", grid)
			}
			if err := s.TakeViewError(); err != nil {
				t.Fatalf("raw refusal would cover the remedy in the palette: %v", err)
			}
		})
	}
}

func TestPrivateHandshakeFailureDoesNotLeaveCLIHanging(t *testing.T) {
	previous := mismatchExitFailSafe
	mismatchExitFailSafe = 30 * time.Millisecond
	t.Cleanup(func() { mismatchExitFailSafe = previous })
	s, err := Start(Options{Argv: []string{os.Args[0], "-test.run=^TestManagedViewChild$"}, Env: append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1", "YOLOCTL_TEST_VIEW_BAD_PROTOCOL=1"), TrustedView: true, Rows: 8, Cols: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	select {
	case <-s.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("incompatible private channel left worker running")
	}
	err = s.Wait(time.Second)
	if err == nil || !strings.Contains(err.Error(), "protocol mismatch") {
		t.Fatalf("missing actionable mismatch: %v", err)
	}
}

func TestManagedSnapshotDuringChildExitAndPaneClose(t *testing.T) {
	oldRestore, oldDrain := restoreManagedSnapshot, managedDrainFailSafe
	t.Cleanup(func() { restoreManagedSnapshot, managedDrainFailSafe = oldRestore, oldDrain })
	managedDrainFailSafe = 25 * time.Millisecond
	for _, closePane := range []bool{false, true} {
		name := "finish decode after exit"
		if closePane {
			name = "pane close cancels decode"
		}
		t.Run(name, func(t *testing.T) {
			started, release, canceled := make(chan struct{}), make(chan struct{}), make(chan struct{})
			restoreManagedSnapshot = func(ctx context.Context, data []byte, reply func([]byte)) (*terminal.Terminal, error) {
				close(started)
				select {
				case <-ctx.Done():
					close(canceled)
					return nil, ctx.Err()
				case <-release:
					return oldRestore(ctx, data, reply)
				}
			}
			s, err := Start(Options{
				Argv:        []string{os.Args[0], "-test.run=^TestManagedViewChild$"},
				Env:         append(os.Environ(), "YOLOCTL_TEST_VIEW_CHILD=1", "YOLOCTL_TEST_VIEW_EXIT_ON_SNAPSHOT=1"),
				TrustedView: true, Rows: 8, Cols: 60,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			select {
			case <-started:
			case <-s.done:
				t.Fatalf("pane ended before its snapshot reached the decoder: %v", s.Wait(0))
			}
			if closePane {
				s.Close()
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatal("pane close did not cancel its decoder")
				}
				_ = s.Wait(time.Second)
				return
			}
			awaitManagedFixture(t, "child reap", func() bool {
				return errors.Is(s.cmd.Process.Signal(syscall.Signal(0)), os.ErrProcessDone)
			})
			select {
			case <-canceled:
				t.Fatal("transport drain deadline canceled an already-received snapshot")
			case <-time.After(3 * managedDrainFailSafe):
			}
			close(release)
			if err := s.Wait(4 * time.Second); err != nil {
				t.Fatal(err)
			}
			screen := s.GridText()
			if !strings.Contains(screen, "PRIVATE_SCREEN") {
				t.Fatalf("completed pane lost the snapshot: %s", screen)
			}
		})
	}
}
