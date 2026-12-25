package termgate

import (
	"bytes"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/creack/pty"
	"github.com/muesli/cancelreader"
	"golang.org/x/term"
)

func pipe(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

// Bubble Tea stops only a reader that is a file, and leaves out its own wait
// at the end only for a writer that is none.
func TestBubbleTeaSeesOneFile(t *testing.T) {
	if _, ok := any(reader{}).(cancelreader.File); !ok {
		t.Error("the reader is no file: Bubble Tea can't stop it")
	}
	if _, ok := any(writer{}).(interface{ Fd() uintptr }); ok {
		t.Error("the writer is a file: Bubble Tea asks and waits at the end")
	}
}

func TestMarkerFollowsEachQuestion(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		question   bool
	}{
		{"mode", "\x1b[?2026$p\x1b[?2027$p", true},
		{"keyboard", "\x1b[=1;1u\x1b[?u", true},
		{"modify other keys", "\x1b[?4m", true},
		{"cell size", "\x1b[16t", true},
		{"device attributes", "\x1b[c", true},
		{"secondary attributes", "\x1b[>0c", true},
		{"version", "\x1b[>q", true},
		{"cursor position", "\x1b[6n", true},
		{"light or dark", "\x1b[?996n", true},
		{"palette", "\x1b]4;255;?\x1b\\", true},
		{"background", "\x1b]11;?\x07", true},
		{"clipboard", "\x1b]52;c;?\x07", true},
		{"notifications", "\x1b]99;i=1:p=?;\x1b\\", true},
		{"picture", "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\", true},
		{"terminfo", "\x1bP+q524742\x1b\\", true},
		{"several colors", "\x1b]4;1;?;2;?\x1b\\", true},
		{"settings", "\x1bP$q q\x1b\\", true},
		{"in a frame", "\x1b[2J\x1b[1;1Htext\x1b[16t\x1b[0m", true},

		{"text", "Which one? [16t] c", false},
		{"colors and cursor", "\x1b[38;5;4m\x1b[12;40H\x1b[2K\x1b[5 q\x1b[u", false},
		{"leaving", "\x1b[?1049l\x1b[?25h\x1b[<u\x1b[>4;0m\x1b[?2004l", false},
		{"title", "\x1b]2;ready?\x07", false},
		{"cut off", "\x1b", false},
		{"link", "\x1b]8;;https://example.org/?q=1\x1b\\", false},
		{"drawing a picture", "\x1b_Ga=T,f=100,q=2;AAAA\x1b\\", false},
		{"writing the clipboard", "\x1b]52;c;YQ==\x07", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w := pipe(t)
			g := &gate{out: w}
			n, err := writer{g}.Write([]byte(tc.text))
			if err != nil || n != len(tc.text) {
				t.Fatalf("wrote %d of %d bytes: %v", n, len(tc.text), err)
			}
			_ = w.Close()
			var got strings.Builder
			if _, err := r.WriteTo(&got); err != nil {
				t.Fatal(err)
			}
			want, open := tc.text, 0
			if tc.question {
				want, open = want+marker, 1
			}
			if got.String() != want || g.open != open {
				t.Errorf("got %q with %d open, want %q with %d", got.String(), g.open, want, open)
			}
		})
	}
}

func TestAnswersAreCounted(t *testing.T) {
	for _, tc := range []struct {
		name  string
		open  int
		reads []string
		want  int
	}{
		{"cut in two", 1, []string{"\x1b]4;1;rgb:0/0/0\x1b\\\x1b[", "0nx"}, 0},
		{"byte by byte", 2, strings.Split("\x1b[0n\x1b[0n", ""), 0},
		{"counted once", 2, []string{"\x1b[0n", "x", "y"}, 1},
		{"never below zero", 0, []string{"\x1b[0n"}, 0},
		{"another answer", 1, []string{"\x1b[?2026;1$y\x1b[10n"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &gate{open: tc.open}
			for _, b := range tc.reads {
				g.read([]byte(b))
			}
			if g.open != tc.want {
				t.Errorf("%d open, want %d", g.open, tc.want)
			}
		})
	}
}

// A marker given up at the limit must not hold up a later quit.
func TestAMarkerCountsUntilTheLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		ago  time.Duration
		want int
	}{{"before the limit", answerLimit / 2, 2}, {"after the limit", 2 * answerLimit, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			_, w := pipe(t)
			g := &gate{out: w, open: 1, asked: time.Now().Add(-tc.ago)}
			if _, err := (writer{g}).Write([]byte("\x1b[16t")); err != nil {
				t.Fatal(err)
			}
			if g.open != tc.want {
				t.Errorf("%d open, want %d", g.open, tc.want)
			}
		})
	}
}

// What follows the last answer stays for whoever reads next.
func TestWaitTakesNoByteAfterTheAnswer(t *testing.T) {
	r, w := pipe(t)
	if _, err := w.WriteString("\x1b[?2026;1$y\x1b[0nls\n"); err != nil {
		t.Fatal(err)
	}
	g := &gate{in: r, open: 1, asked: time.Now()}
	g.wait()
	b := make([]byte, 16)
	n, err := r.Read(b)
	if err != nil || string(b[:n]) != "ls\n" {
		t.Errorf("left %q, %v; want the keys after the answer", b[:n], err)
	}
}

func TestWaitEnds(t *testing.T) {
	t.Run("without a question", func(t *testing.T) {
		(&gate{}).wait() // reads nothing: there is no file
	})
	t.Run("when reading fails", func(t *testing.T) {
		r, w := pipe(t)
		_ = w.Close()
		start := time.Now()
		(&gate{in: r, open: 1, asked: start}).wait()
		if took := time.Since(start); took > answerLimit/2 {
			t.Errorf("took %v", took)
		}
	})
	t.Run("at the limit, counted from the question", func(t *testing.T) {
		r, _ := pipe(t)
		start := time.Now()
		(&gate{in: r, open: 1, asked: start.Add(100*time.Millisecond - answerLimit)}).wait()
		if took := time.Since(start); took < 50*time.Millisecond || took > answerLimit/2 {
			t.Errorf("took %v, want about 100ms", took)
		}
	})
}

// A stream may send to its view before Run. If the terminal is gone by then, the
// stream must not wait forever: Activity and chat wait for its end.
func TestRunReleasesSendersWhenItCannotStart(t *testing.T) {
	for name, tc := range map[string]struct {
		gone func(in, out *os.File) *os.File
		want string
	}{
		"no raw mode": {func(in, _ *os.File) *os.File { return in }, "error entering raw mode"},
		"no size":     {func(_, out *os.File) *os.File { return out }, "error getting terminal size"},
	} {
		t.Run(name, func(t *testing.T) {
			host, tty, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = host.Close(); _ = tty.Close() })
			open := func() *os.File {
				f, err := os.OpenFile(tty.Name(), os.O_RDWR|syscall.O_NOCTTY, 0)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			before, err := term.GetState(int(tty.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			in, out := open(), open()
			p := NewProgram(&handover{}, in, out)
			sent := make(chan struct{})
			go func() { p.Send(childEnded{}); close(sent) }()
			if err := tc.gone(in, out).Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Run(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ended with %v, want %s", err, tc.want)
			}
			select {
			case <-sent:
			case <-time.After(5 * time.Second):
				t.Error("whoever sends to the view still waits")
			}
			if after, err := term.GetState(int(tty.Fd())); err != nil || !reflect.DeepEqual(after, before) {
				t.Errorf("the terminal is not as before: %+v, %v; want %+v", after, err, before)
			}
		})
	}
}

// handover runs one program at the start and quits when it has the size and the
// key that was typed before the program began.
type handover struct {
	child      *exec.Cmd
	ran, sized bool
	keys       string
	err        error
}

type childEnded struct{ err error }

func (m *handover) Init() tea.Cmd {
	return ExecProcess(m.child, func(err error) tea.Msg { return childEnded{err} })
}

func (m *handover) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case childEnded:
		m.ran, m.err = true, msg.err
	case tea.WindowSizeMsg:
		m.sized = msg.Width == 91 // set by the child
	case tea.KeyPressMsg:
		m.keys += msg.Text
	}
	if m.ran && (m.sized && m.keys != "" || m.err != nil) {
		return m, tea.Quit
	}
	return m, nil
}

func (m *handover) View() tea.View { return tea.NewView("") }

// The other program gets the real terminal in its ordinary mode, with every
// answer already read. The view gets the size back, and a key typed while the
// gate waited.
func TestExecProcessHandsOverTheTerminal(t *testing.T) {
	host, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close(); _ = tty.Close() })
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 24, Cols: 80}); err != nil {
		t.Fatal(err)
	}
	go func() { // a terminal that answers each marker late
		b, typed := make([]byte, 4096), "k"
		for {
			n, err := host.Read(b)
			if err != nil {
				return
			}
			for range bytes.Count(b[:n], []byte(marker)) {
				time.Sleep(100 * time.Millisecond)
				_, _ = host.WriteString(typed + "\x1b[?2026;2$y" + answer)
				typed = ""
			}
		}
	}()
	// Raw, so that input shows without Enter; 0.3 s is longer than an answer takes.
	child := exec.Command("sh", "-c", `test -t 0 && test -t 1 || exit 3
stty -a | tr ';' ' ' | tr -s ' \n' '\n\n' | grep -qx icanon || exit 4
stty -icanon min 0 time 3; test -z "$(dd bs=64 count=1 2>/dev/null)" || exit 5
stty icanon cols 91`)
	m := &handover{child: child}
	p := NewProgram(m, tty, tty)
	stop := time.AfterFunc(time.Minute, p.Kill)
	defer stop.Stop()
	if _, err := p.Run(); err != nil {
		t.Errorf("%v; sized %v", err, m.sized)
	}
	if m.keys != "k" {
		t.Errorf("the view got the keys %q, want k", m.keys)
	}
	if !m.ran || m.err != nil {
		t.Errorf("the program ran: %v, %v; 3 is no terminal, 4 raw mode, 5 answers left", m.ran, m.err)
	}
}

func BenchmarkFrame(b *testing.B) {
	frame := []byte(strings.Repeat("\x1b[38;2;10;20;30m\x1b[48;5;4mword \x1b]8;;https://example.org/a\x1b\\x\x1b]8;;\x1b\\\x1b[0m", 2000))
	b.SetBytes(int64(len(frame)))
	for b.Loop() {
		if asks(frame) {
			b.Fatal("a frame holds no question")
		}
	}
}
