// Package termgate starts yoloctl's terminal views and gives the terminal back,
// to the shell or to another program, only when no question to it is open: an
// answer that comes later would land in the shell as typed text.
//
// Behind each question the gate sends a marker question. Terminals answer in
// order, so once the marker's answer is in, so are all answers before it.
package termgate

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/muesli/cancelreader"
	"golang.org/x/term"
)

const (
	marker = "\x1b[5n" // "are you all right?"
	answer = "\x1b[0n"

	// answerLimit is how long after the last question its answer may take. It
	// ends the wait where nothing answers, such as a script's pseudo-terminal.
	answerLimit = 2 * time.Second
)

// asks reports whether b holds a question, a sequence that a terminal answers.
// One too many costs a marker; one too few leaves its answer in the shell.
func asks(b []byte) bool {
	for {
		i := bytes.IndexByte(b, '\x1b')
		if i < 0 || i+1 >= len(b) {
			return false
		}
		kind := b[i+1]
		b = b[i+2:]
		switch kind {
		case '[':
			end := bytes.IndexFunc(b, func(r rune) bool { return r < ' ' || r > '?' })
			if end >= 0 && asksCSI(string(b[:end]), b[end]) {
				return true
			}
		case ']', '_', 'P':
			end := bytes.IndexAny(b, "\a\x1b")
			if end < 0 {
				end = len(b)
			}
			if asksString(kind, b[:end]) {
				return true
			}
		}
	}
}

func asksCSI(params string, final byte) bool {
	switch final {
	case 'c': // device attributes
		return true
	case 'n': // status, cursor position, light or dark
		return !strings.HasPrefix(params, ">")
	case 'p': // modes
		return strings.HasSuffix(params, "$")
	case 'q': // version
		return strings.HasPrefix(params, ">")
	case 'u': // keyboard
		return params == "?"
	case 'm': // modified keys
		return strings.HasPrefix(params, "?")
	case 't': // sizes and titles
		op, _, _ := strings.Cut(params, ";")
		n, err := strconv.Atoi(op)
		return err == nil && n >= 11 && n <= 21
	}
	return false
}

func asksString(kind byte, body []byte) bool {
	switch kind {
	case ']': // colors, clipboard, notifications
		return bytes.HasSuffix(body, []byte(";?")) || bytes.Contains(body, []byte(";?;")) ||
			bytes.HasPrefix(body, []byte("99;")) && bytes.Contains(body, []byte("p=?"))
	case '_': // pictures
		control, _, _ := bytes.Cut(body, []byte(";"))
		return bytes.HasPrefix(control, []byte("G")) && bytes.Contains(control, []byte("a=q"))
	default: // terminfo, settings
		return bytes.HasPrefix(body, []byte("+q")) || bytes.HasPrefix(body, []byte("$q"))
	}
}

// gate counts the markers a terminal hasn't answered yet.
type gate struct {
	in, out *os.File
	state   *term.State // before the view
	program *tea.Program

	mu    sync.Mutex
	open  int
	asked time.Time // when the last question was written
	tail  []byte    // the start of an answer that a read cut in two
}

// reader stays a file for Bubble Tea, which otherwise can't stop reading: it
// would take the next keys of the shell.
type reader struct {
	*os.File
	gate *gate
}

func (r reader) Read(b []byte) (int, error) {
	n, err := r.File.Read(b)
	r.gate.read(b[:max(n, 0)])
	return n, err
}

// writer is no file for Bubble Tea, which then leaves out its own question and
// wait at the end.
type writer struct{ gate *gate }

func (w writer) Write(b []byte) (int, error) { return w.gate.write(b) }

func (g *gate) read(b []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tail = append(g.tail, b...)
	g.open = max(0, g.open-bytes.Count(g.tail, []byte(answer)))
	if i := bytes.LastIndex(g.tail, []byte(answer)); i >= 0 {
		g.tail = g.tail[i+len(answer):]
	}
	g.tail = bytes.Clone(g.tail[max(0, len(g.tail)-len(answer)+1):])
}

func (g *gate) write(b []byte) (int, error) {
	if !asks(b) {
		return g.out.Write(b)
	}
	g.mu.Lock()
	if time.Since(g.asked) > answerLimit {
		g.open = 0 // given up: those answers no longer hold anything up
	}
	g.open++ // before the write: the answer can be faster than its return
	g.mu.Unlock()
	n, err := g.out.Write(append(bytes.Clone(b), marker...))
	g.mu.Lock()
	g.asked = time.Now()
	g.mu.Unlock()
	return min(n, len(b)), err
}

// wait reads until no marker is open, the limit is over or reading fails, and
// returns what it has read.
func (g *gate) wait() (read []byte) {
	g.mu.Lock()
	open, left := g.open, time.Until(g.asked.Add(answerLimit))
	g.mu.Unlock()
	if open == 0 || left <= 0 {
		return nil
	}
	in, err := cancelreader.NewReader(reader{g.in, g})
	if err != nil {
		return nil
	}
	defer func() { _ = in.Close() }()
	timer := time.AfterFunc(left, func() { in.Cancel() })
	defer timer.Stop()
	var b [1]byte // what follows the last answer belongs to the shell
	for open > 0 {
		if _, err := in.Read(b[:]); err != nil {
			break
		}
		read = append(read, b[0])
		g.mu.Lock()
		open = g.open
		g.mu.Unlock()
	}
	return read
}

// Program is a Bubble Tea program behind the gate.
type Program struct {
	*tea.Program
	gate *gate // nil without a terminal
}

// NewProgram is the only way to start a view. in and out are nil for the
// process's own. Without a terminal on both sides it is tea.NewProgram.
func NewProgram(model tea.Model, in io.Reader, out io.Writer, opts ...tea.ProgramOption) *Program {
	var own []tea.ProgramOption
	if in == nil {
		in = os.Stdin
	} else {
		own = append(own, tea.WithInput(in))
	}
	if out == nil {
		out = os.Stdout
	} else {
		own = append(own, tea.WithOutput(out))
	}
	inFile, inOK := in.(*os.File)
	outFile, outOK := out.(*os.File)
	if !inOK || !outOK || !term.IsTerminal(int(inFile.Fd())) || !term.IsTerminal(int(outFile.Fd())) {
		return &Program{Program: tea.NewProgram(model, append(own, opts...)...)}
	}
	g := &gate{in: inFile, out: outFile}
	// The last option wins: a view may choose its colors, not its way around
	// the gate.
	all := []tea.ProgramOption{tea.WithColorProfile(colorprofile.Detect(outFile, os.Environ()))}
	all = append(all, opts...)
	all = append(all, tea.WithInput(reader{inFile, g}), tea.WithOutput(writer{g}))
	g.program = tea.NewProgram(model, all...)
	return &Program{Program: g.program, gate: g}
}

// Run shows the view and gives the terminal back on every way out.
func (p *Program) Run() (tea.Model, error) {
	g := p.gate
	if g == nil {
		return p.Program.Run()
	}
	// Raw before the first question, so that no answer is echoed. The errors
	// here and in command.Run have Bubble Tea's words.
	state, err := term.MakeRaw(int(g.in.Fd()))
	if err != nil {
		p.Kill() // releases whoever already sends to the view
		return nil, fmt.Errorf("error entering raw mode: %w", err)
	}
	g.state = state
	defer func() {
		g.wait()
		_ = term.Restore(int(g.in.Fd()), g.state)
	}()

	// Bubble Tea reads the size only from a file.
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)
	defer close(resized)
	defer signal.Stop(resized)
	width, height, err := size(g.out)
	if err != nil {
		p.Kill()
		return nil, fmt.Errorf("bubbletea: error getting terminal size: %w", err)
	}
	tea.WithWindowSize(width, height)(p.Program)
	go func() {
		for range resized {
			g.sendSize()
		}
	}()
	return p.Program.Run()
}

func (g *gate) sendSize() {
	if width, height, err := size(g.out); err == nil {
		g.program.Send(tea.WindowSizeMsg{Width: width, Height: height})
	}
}

// size falls back as Bubble Tea does where a terminal doesn't know its size.
func size(out *os.File) (width, height int, err error) {
	width, height, err = term.GetSize(int(out.Fd()))
	if err != nil {
		return 0, 0, err
	}
	return known(width, "COLUMNS", 80), known(height, "LINES", 24), nil
}

func known(n int, variable string, fallback int) int {
	if n > 0 {
		return n
	}
	if n, err := strconv.Atoi(os.Getenv(variable)); err == nil && n > 0 {
		return n
	}
	return fallback
}

// ExecProcess is tea.ExecProcess for a view behind the gate: the program gets
// the real terminal, in its ordinary mode and with no answer on its way.
func ExecProcess(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
	return tea.Exec(&command{Cmd: c}, fn)
}

type command struct {
	*exec.Cmd
	gate *gate // nil when the view runs without one
}

// handBack gives the view the keys and answers that came in while the gate
// waited, as Bubble Tea's own wait does.
func (g *gate) handBack(read []byte) {
	events := make(chan uv.Event)
	go func() {
		defer close(events)
		_ = uv.NewTerminalReader(bytes.NewReader(read), os.Getenv("TERM")).StreamEvents(context.Background(), events)
	}()
	for event := range events {
		g.program.Send(event)
	}
}

func (c *command) SetStdin(r io.Reader) {
	if in, ok := r.(reader); ok {
		c.gate, r = in.gate, in.File
	}
	if c.Stdin == nil {
		c.Stdin = r
	}
}

func (c *command) SetStdout(w io.Writer) {
	if out, ok := w.(writer); ok {
		w = out.gate.out
	}
	if c.Stdout == nil {
		c.Stdout = w
	}
}

func (c *command) SetStderr(w io.Writer) {
	if c.Stderr == nil {
		c.Stderr = w
	}
}

// Run waits here, where Bubble Tea has stopped reading and has written its
// last bytes.
func (c *command) Run() error {
	g := c.gate
	if g == nil {
		return c.Cmd.Run()
	}
	read := g.wait()
	if err := term.Restore(int(g.in.Fd()), g.state); err != nil {
		return fmt.Errorf("bubbletea: error restoring console: %w", err)
	}
	err := c.Cmd.Run()
	_, _ = term.MakeRaw(int(g.in.Fd())) // Bubble Tea does it again and reports an error
	go func() {                         // the event loop runs this command and can't receive yet
		g.handBack(read)
		g.sendSize()
	}()
	return err
}
