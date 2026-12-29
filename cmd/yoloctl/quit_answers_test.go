package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/tui"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

const (
	quitViewEnv = "YOLOCTL_TEST_QUIT_VIEW"
	quitAskEnv  = "YOLOCTL_TEST_QUIT_ASK" // what the probe asks, a list in JSON

	slowLine      = 700 * time.Millisecond // longer than the library waits by itself
	libraryWindow = time.Second            // later it doesn't wait at all
	gateLimit     = 2 * time.Second        // for a terminal that doesn't answer
	// Nothing to wait for takes about 10 ms. The library's own wait takes 500.
	atOnce = 250 * time.Millisecond
)

// quitKeys has every view that yoloctl starts, and what closes it.
var quitKeys = map[string]string{
	"palette": "\x04", "attach": "q", "space view": "q", "follow": "q",
	"picker": "q", "chat": "\x03\x03", "activity": "q", "audit": "q",
}

// inTime runs a case, and again if that takes longer than the limit: a fault is
// there every time, a slow machine isn't. The limit lies halfway to the fault.
func inTime(t *testing.T, limit time.Duration, run func() time.Duration) {
	t.Helper()
	var took time.Duration
	for range 3 {
		if took = run(); took <= limit {
			return
		}
	}
	t.Errorf("quitting took %v, want at most %v, also at the third try", took, limit)
}

// yoloctl gives the terminal back once every question to it is answered, and
// not a byte later. The shell gets no answers, and all keys typed after them.
func TestQuittingLeavesNoAnswersInTheShell(t *testing.T) {
	left := func(t *testing.T, s *strictTerminal, want string) {
		t.Helper()
		if got := s.shell(); got != want {
			t.Errorf("the shell gets %d bytes, want %q: %.60q …", len(got), want, got)
		}
		s.strict()
	}
	var mu sync.Mutex
	asked := map[string]string{} // everything the views ask, by family
	t.Run("view", func(t *testing.T) {
		for view, keys := range quitKeys {
			t.Run(view+"/right after the start", func(t *testing.T) {
				t.Parallel()
				inTime(t, (slowLine+gateLimit)/2, func() time.Duration {
					s := startStrictTerminal(t, view, slowLine)
					s.stands(1)
					took, _ := s.ends(func() { s.press(keys) })
					left(t, s, "")
					return took
				})
			})
			t.Run(view+"/nothing open", func(t *testing.T) {
				t.Parallel()
				inTime(t, atOnce, func() time.Duration {
					s := startStrictTerminal(t, view, 20*time.Millisecond)
					s.stands(1)
					s.calm(300 * time.Millisecond)
					before := s.count()
					took, _ := s.ends(func() { s.press(keys) })
					if more := s.count() - before; more > 0 {
						t.Errorf("quitting asks %d more questions", more)
					}
					s.press("ls")
					left(t, s, "ls")
					mu.Lock()
					defer mu.Unlock()
					for _, q := range s.questions {
						asked[q.family] = q.seq
					}
					return took
				})
			})
		}
	})
	// A marker of the next question can hide a missing one.
	t.Run("each question alone", func(t *testing.T) {
		t.Parallel()
		if len(asked) == 0 {
			t.Fatal("no view asks anything")
		}
		questions, err := json.Marshal(slices.Sorted(maps.Values(asked)))
		if err != nil {
			t.Fatal(err)
		}
		s := startStrictTerminal(t, "probe", 20*time.Millisecond, quitAskEnv+"="+string(questions))
		s.stands(1)
		s.calm(0)
		for range asked {
			s.asksAgain(func() { s.press("a") })
			s.await("its marker, or the time for it", func() bool {
				last := s.questions[len(s.questions)-1]
				return !last.marked.IsZero() || time.Since(last.at) > time.Second
			})
		}
		s.ends(func() { s.press("q") })
		left(t, s, "")
	})

	t.Run("a key right behind the last answer", func(t *testing.T) {
		t.Parallel()
		s := startStrictTerminal(t, "palette", slowLine)
		s.stands(1)
		s.mu.Lock()
		s.typedLast = "ls"
		s.mu.Unlock()
		s.ends(func() { s.press("\x04") })
		left(t, s, "ls")
	})
	t.Run("the key in the middle of the answers", func(t *testing.T) {
		t.Parallel()
		inTime(t, atOnce, func() time.Duration {
			s := startStrictTerminal(t, "palette", 150*time.Millisecond)
			s.mu.Lock()
			s.typed[128] = "\x04"
			s.mu.Unlock()
			s.await("half of the answers", func() bool { return s.answered >= 128 })
			took, _ := s.ends(func() {})
			left(t, s, "")
			return took
		})
	})
	for name, moment := range map[string]func(*strictTerminal){
		"the window gets the focus": func(s *strictTerminal) { s.press("\x1b[I") },
		"a new window size":         func(s *strictTerminal) { s.resize(120, 40) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startStrictTerminal(t, "palette", 150*time.Millisecond)
			s.stands(1)
			s.calm(libraryWindow)
			s.asksAgain(func() { moment(s) })
			s.ends(func() { s.press("\x04") })
			left(t, s, "")
		})
	}
	t.Run("a program changes the mouse", func(t *testing.T) {
		t.Parallel()
		s := startStrictTerminal(t, "attach", 150*time.Millisecond)
		s.awaitText("PANE")
		s.calm(libraryWindow)
		s.asksAgain(func() { s.press("m") })
		s.ends(func() { s.press("q") })
		left(t, s, "")
	})
	t.Run("a signal", func(t *testing.T) {
		t.Parallel()
		s := startStrictTerminal(t, "palette", slowLine)
		s.stands(1)
		s.ends(func() {
			if err := s.child.Process.Signal(syscall.SIGTERM); err != nil {
				t.Error(err)
			}
		})
		left(t, s, "")
	})
	t.Run("a panic", func(t *testing.T) {
		t.Parallel()
		s := startStrictTerminal(t, "probe", slowLine)
		s.stands(1)
		_, result := s.ends(func() { s.press("p") })
		s.awaitText("of the test\r")
		if !strings.Contains(result, tea.ErrProgramPanic.Error()) {
			t.Errorf("ended with %s", result)
		}
		left(t, s, "")
	})
	t.Run("an error before the start", func(t *testing.T) {
		t.Parallel()
		view, want := "palette", "YOLOCTL_SPACE"
		// A bound palette uses the operator's space and ignores the pin.
		// Fail on the child's private configuration in that case.
		client, err := controller.LoadOperatorClient()
		if err != nil {
			t.Fatal(err)
		}
		if client != nil {
			view, want = "palette with bad config", "tui.yaml: yaml:"
		}
		s := startStrictTerminal(t, view, slowLine, "YOLOCTL_SPACE=no/space")
		if _, result := s.ends(func() {}); !strings.Contains(result, want) {
			t.Errorf("ended with %q, want %q", result, want)
		}
		if asked := s.count(); asked > 0 {
			t.Errorf("%d questions without a view", asked)
		}
		left(t, s, "")
	})

	// Nobody answers a program that starts yoloctl on a terminal of its own.
	t.Run("no answer at all", func(t *testing.T) {
		t.Parallel()
		inTime(t, gateLimit+atOnce, func() time.Duration {
			s := startStrictTerminal(t, "palette", silent)
			s.stands(1)
			took, _ := s.ends(func() { s.press("\x04") })
			left(t, s, "")
			return took
		})
	})
	t.Run("no answer at all, later", func(t *testing.T) {
		t.Parallel()
		inTime(t, atOnce, func() time.Duration {
			s := startStrictTerminal(t, "palette", silent)
			s.await("two quiet seconds", func() bool { return !s.asked.IsZero() && time.Since(s.asked) > gateLimit+100*time.Millisecond })
			took, _ := s.ends(func() { s.press("\x04") })
			left(t, s, "")
			return took
		})
	})
	t.Run("the window closes meanwhile", func(t *testing.T) {
		t.Parallel()
		inTime(t, atOnce, func() time.Duration {
			s := startStrictTerminal(t, "palette", silent)
			s.stands(1)
			s.press("\x04")
			s.awaitText("\x1b[?1049l")
			took, _ := s.ends(s.hangUp)
			return took
		})
	})
}

// A box gets the terminal itself, in its ordinary mode and with no answers in
// it, and the view knows its place again afterwards.
func TestHandingTheTerminalToABoxLeavesNoAnswersInIt(t *testing.T) {
	for view, key := range map[string]string{"space view": "\r", "probe": "b"} {
		t.Run(view, func(t *testing.T) {
			t.Parallel()
			s := startStrictTerminal(t, view, slowLine)
			s.stands(1)
			if view == "space view" {
				s.awaitText("helper")
			}
			s.press(key)
			s.awaitText("BOX-READY")
			s.await("the last answer", func() bool { return len(s.queue) == 0 })
			s.resize(120, 40)
			s.press("hello.")
			s.awaitText("BOX-ENDS")
			_, got, _ := strings.Cut(s.shown(), "BOX-READ ")
			if got, _, _ = strings.Cut(got, "\r\n"); got != `"hello."` {
				t.Errorf("the box reads %s", got)
			}
			if want := fmt.Sprintf("BOX-MODE %+v, %+v, %+v\r\n", s.before, s.before, s.before); !strings.Contains(s.shown(), want) {
				_, mode, _ := strings.Cut(s.shown(), "BOX-MODE ")
				t.Errorf("the box gets %.900q, want %q", mode, want)
			}
			s.stands(2)
			if view == "probe" {
				s.awaitReport("size 120x40")
			}
			s.ends(func() { s.press("q") })
			if got := s.shell(); got != "" {
				t.Errorf("the shell gets %d bytes: %.60q …", len(got), got)
			}
			s.strict()
		})
	}
}

// The view learns the window's size and colors, also when it sets its own.
func TestViewsKnowTheTerminal(t *testing.T) {
	for want, env := range map[string][]string{
		"TrueColor": nil,
		"ANSI256":   {"TERM=xterm-256color", "TERM_PROGRAM=", "COLORTERM="},
		"ANSI":      {"YOLOCTL_TUI_HOST_COLORS=16"},
	} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			s := startStrictTerminal(t, "probe", 20*time.Millisecond, env...)
			s.awaitReport("size 100x30")
			s.awaitReport("colors " + want)
			s.resize(120, 40)
			s.awaitReport("size 120x40")
			s.ends(func() { s.press("q") })
			s.shell()
			s.strict()
		})
	}
}

// Only the gate starts a view or hands the terminal over: what goes past it
// asks without a marker. The library's suspend would give the shell a raw
// terminal.
func TestOnlyTheGateTouchesTheTerminal(t *testing.T) {
	const library, gate = "charm.land/bubbletea/v2", "internal/termgate"
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
				filepath.Dir(path) == filepath.Join(root, filepath.FromSlash(gate)) {
				return err
			}
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, path, nil, 0)
			if err != nil {
				return err
			}
			name := ""
			for _, spec := range file.Imports {
				if value, _ := strconv.Unquote(spec.Path.Value); value == library {
					name = "tea"
					if spec.Name != nil {
						name = spec.Name.Name
					}
				}
			}
			ast.Inspect(file, func(node ast.Node) bool {
				use, ok := node.(*ast.SelectorExpr)
				if !ok || name == "" {
					return true
				}
				if from, ok := use.X.(*ast.Ident); !ok || from.Name != name {
					return true
				}
				switch use.Sel.Name {
				case "NewProgram", "Exec", "ExecProcess", "RequestWindowSize", "Suspend", "SuspendMsg":
					t.Errorf("%s: %s.%s goes past %s", files.Position(use.Pos()), name, use.Sel.Name, gate)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestQuitViewProcess is yoloctl in a strictTerminal: it opens one view, as
// the command does, and reports when that has given the terminal back.
func TestQuitViewProcess(t *testing.T) {
	view := os.Getenv(quitViewEnv)
	if view == "" {
		return
	}
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	reports, release := os.NewFile(3, "reports"), os.NewFile(4, "release")
	ctx, stop := commandSignalContext()
	defer stop()
	err := openQuitView(ctx, t, view, reports)
	_, _ = fmt.Fprintf(reports, "ended %q\n", fmt.Sprint(err))
	// The terminal stays until it has been looked at: Darwin takes it away
	// from everybody when this process ends.
	_, _ = io.Copy(io.Discard, release)
}

func openQuitView(ctx context.Context, t *testing.T, view string, reports io.Writer) error {
	home := t.TempDir()
	t.Setenv("YOLOCTL_HOME", home)
	settings := "seams:\n  browser: \"off\"\n"
	if view == "palette with bad config" {
		settings = "seams: [\n"
	}
	if err := os.WriteFile(filepath.Join(home, "tui.yaml"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) error {
		cmd := newClientRootCmd()
		cmd.SilenceErrors = true
		cmd.SetArgs(args)
		return cmd.ExecuteContext(ctx)
	}
	switch view {
	case "palette", "palette with bad config":
		return tui.Run(ctx, nil, nil, nil)
	case "attach":
		_, err := tui.RunAttached(ctx, nil, "work", []string{"pane"})
		return err
	case "space view":
		return spaceview.Run(ctx, spaceview.Options{Space: "work", Interval: time.Second,
			Connect: func(ctx context.Context, send func(spacetelemetry.Frame)) error {
				send(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: time.Now(), Inventory: &spacetelemetry.Inventory{
					Space: "work", Boxes: []spacetelemetry.Box{{Name: "helper", State: "running", Runtime: "running", Session: "running"}}}})
				<-ctx.Done()
				return ctx.Err()
			},
			AttachCmd: func(box string) *exec.Cmd { return exec.Command(os.Args[0], "box", "attach", box) },
		})
	case "follow":
		followHostAllowed = func() error { return nil }
		file := filepath.Join(home, "notes.md")
		if err := os.WriteFile(file, []byte("# Notes\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return command("follow", "--host", file)
	case "picker":
		_, _, err := linkview.ResolveInitial(ctx, &filelink.Search{
			Default: filelink.Context{Mode: "vm", Space: "work", Root: "/p", Base: "/p"},
			Grants:  func(context.Context) ([]string, error) { return []string{"/p"}, nil },
			Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
				missing := map[filelink.Target]error{}
				for _, target := range targets {
					missing[target] = fs.ErrNotExist
				}
				return missing, nil
			},
		}, filelink.Input{Value: "missing.md", Literal: true})
		return err
	case "chat":
		runningSpaceFixture(t)
		return command("chat", "--space", "work")
	case "activity":
		runningSpaceFixture(t)
		return command("activity", "work")
	case "audit":
		runningSpaceFixture(t)
		if err := os.Unsetenv("OPENSHELL_SANDBOX"); err != nil { // the tests may run in a box
			t.Fatal(err)
		}
		auditContainerSignal = func() string { return "" }
		return command("audit", "--space", "work")
	case "probe":
		return followview.Run(ctx, followview.Options{Path: "probe", Wrap: func(tea.Model) tea.Model {
			probe := quitProbe{reports: reports}
			if list := os.Getenv(quitAskEnv); list != "" {
				if err := json.Unmarshal([]byte(list), &probe.ask); err != nil {
					t.Fatal(err)
				}
			}
			return probe
		}})
	}
	return errors.New("no such view")
}

// runningSpaceFixture is a running space whose controller says once that its
// chat is ready, then nothing more: an answer that chat can't use makes it show
// a message, and any message of its own cancels a first Ctrl+C.
func runningSpaceFixture(t *testing.T) {
	boot := saveSpaceLookupFixture(t, "work")
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: "work", Status: "Running"}, true, nil
	}
	callControllerView = func(_ context.Context, boot *spaceconfig.Bootstrap, _ controller.Request, streams controller.ClientIO) error {
		return json.NewEncoder(streams.Out).Encode(spaceconfig.Config{Name: boot.Name, DefaultWorkdir: "/p", DefaultAccount: "personal", AccountDiskID: boot.DiskID})
	}
	status, err := json.Marshal(managedchat.Status{ServerReady: true, Room: &managedchat.Room{ID: managedchat.NewID(), DiskID: managedchat.NewID(), Generation: 1,
		Prepared: true, RuntimeEnabled: true, Channel: "#space", Server: managedchat.Box{Name: "chat"}, Human: managedchat.Member{ID: managedchat.NewID(), Name: "me"}}})
	if err != nil {
		t.Fatal(err)
	}
	var frames bytes.Buffer
	wire := controller.NewWire(nil, &frames)
	bin := t.TempDir()
	if err := errors.Join(wire.Write(controller.Frame{Type: "hello", Hello: &controller.Hello{Protocol: controller.ProtocolVersion, Bundle: boot.Bundle, Space: boot.Name, Generation: boot.Generation}}),
		wire.Write(controller.Frame{Type: "stdout", Data: status}), wire.Write(controller.Frame{Type: "exit"}),
		os.WriteFile(filepath.Join(bin, "frames"), frames.Bytes(), 0o600),
		os.WriteFile(filepath.Join(bin, "limactl"), []byte("#!/bin/sh\ncase $* in *' connect') mkdir \"${0%/*}/asked\" 2>/dev/null && cat \"${0%/*}/frames\" ;; esac\nexec cat >/dev/null\n"), 0o700)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// quitProbe is a view that reports what it is told about the terminal.
type quitProbe struct {
	reports io.Writer
	ask     []string
}

func (quitProbe) Init() tea.Cmd { return nil }

func (m quitProbe) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		_, _ = fmt.Fprintf(m.reports, "size %dx%d\n", msg.Width, msg.Height)
	case tea.ColorProfileMsg:
		_, _ = fmt.Fprintf(m.reports, "colors %v\n", msg.Profile)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q":
			return m, tea.Quit
		case "p":
			panic("of the test")
		case "a":
			next := m.ask[0]
			m.ask = m.ask[1:]
			return m, tea.Raw(next)
		case "b": // as from the chat
			return m, chatAttacher("work", nil)(chatui.AttachTarget{Box: "helper", State: "running",
				RoomID: strings.Repeat("a", 32), MemberID: strings.Repeat("b", 32), BoxID: strings.Repeat("c", 32)})
		}
	}
	return m, nil
}

func (quitProbe) View() tea.View {
	v := tea.NewView("probe")
	v.AltScreen = true
	return v
}

// quitViewProgram is what a view starts: the program in an attached pane, or
// a box that gets the terminal. Both read keys as they are typed.
func quitViewProgram(kind string) {
	var modes []*term.State // nil for what is no terminal
	for _, file := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		mode, _ := term.GetState(int(file.Fd()))
		modes = append(modes, mode)
	}
	greeting, last := "PANE", byte('q')
	if kind == "box" {
		greeting, last = "BOX-READY", '.'
	}
	fmt.Println(greeting)
	if mode, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
		defer func() { _ = term.Restore(int(os.Stdin.Fd()), mode) }()
	}
	var read []byte
	for b := make([]byte, 1); len(read) == 0 || read[len(read)-1] != last; {
		if _, err := os.Stdin.Read(b); err != nil {
			break
		}
		read = append(read, b...)
		if kind == "pane" && b[0] == 'm' {
			fmt.Print("\x1b[?1003h\x1b[?1016h")
		}
	}
	if kind == "box" {
		fmt.Printf("BOX-MODE %+v, %+v, %+v\r\nBOX-READ %q\r\nBOX-ENDS\r\n", modes[0], modes[1], modes[2], read)
	}
}
