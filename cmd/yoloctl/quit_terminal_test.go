package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

const (
	marker       = "\x1b[5n" // "are you all right?", asked behind each question
	markerAnswer = "\x1b[0n"
	silent       = time.Duration(-1) // the delay of a terminal that never answers
)

// strictTerminal is a person's terminal with yoloctl in it. It answers late
// and in order, as over a slow line, and its shell gets what yoloctl leaves.
// It knows every kind of question by itself, never from yoloctl's own list,
// and reports each one that no marker follows.
type strictTerminal struct {
	t      *testing.T
	delay  time.Duration
	master *os.File
	slave  *os.File
	wire   *os.File // master, for reads and writes that Close ends
	before *term.State
	child  *exec.Cmd
	said   *os.File // what the child reports: one line each
	let    *os.File // the child ends once this closes

	mu        sync.Mutex
	output    bytes.Buffer
	unread    []byte // the start of a sequence that is still arriving
	questions []question
	faults    []string
	reports   []string
	queue     []string // answers on their way
	answered  int
	asked     time.Time      // the last question
	typed     map[int]string // keys right behind this answer, in the same write
	typedLast string         // keys right behind the last answer, once the view is gone
	due       chan dueAnswer
}

type question struct {
	family, seq string
	at          time.Time
	marked      time.Time // the next marker behind it
}

// unmarked is a question whose marker is missing. The terminal sees no writes,
// only bytes, but what is written together arrives together.
func (q question) unmarked() bool {
	return q.marked.IsZero() || q.marked.Sub(q.at) > 700*time.Millisecond
}

type dueAnswer struct {
	at   time.Time
	text string
}

// startStrictTerminal runs this test binary's view in a new terminal.
func startStrictTerminal(t *testing.T, view string, delay time.Duration, env ...string) *strictTerminal {
	t.Helper()
	s := &strictTerminal{t: t, delay: delay, typed: map[int]string{}, due: make(chan dueAnswer, 4096)}
	var err error
	if s.master, s.slave, err = pty.Open(); err != nil {
		t.Fatal(err)
	}
	s.resize(100, 30)
	if s.before, err = term.GetState(int(s.slave.Fd())); err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(s.master.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	syscall.CloseOnExec(fd)
	if err := syscall.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	s.wire = os.NewFile(uintptr(fd), "strict-terminal")
	said, childSays, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	childWaits, let, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	s.said, s.let = said, let
	s.child = exec.Command(os.Args[0], "-test.run=^TestQuitViewProcess$", "-test.timeout=60s")
	s.child.Env = append(append(os.Environ(), quitViewEnv+"="+view, "TERM=xterm-ghostty", "TERM_PROGRAM=ghostty", "COLORTERM=truecolor",
		"NO_COLOR=", "TMUX=", "STY=", "SSH_TTY=", "SSH_CONNECTION=", "YOLOCTL_TUI=", "YOLOCTL_TUI_HOST_COLORS=", "GOMAXPROCS=2"), env...)
	s.child.Stdin, s.child.Stdout, s.child.Stderr = s.slave, s.slave, s.slave
	s.child.ExtraFiles = []*os.File{childSays, childWaits}
	s.child.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := s.child.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = childSays.Close(), childWaits.Close()
	var running sync.WaitGroup
	running.Go(s.read)
	running.Go(s.answer)
	running.Go(s.listen)
	t.Cleanup(func() {
		_ = s.let.Close()
		ended := make(chan struct{})
		go func() { _ = s.child.Wait(); close(ended) }()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Errorf("the process stays after its view: %q", s.shown())
		}
		s.hangUp()
		_ = s.child.Process.Kill()
		<-ended
		running.Wait()
		_ = s.said.Close()
	})
	return s
}

// resize uses yoloctl's side: on the other one it would make reads block.
func (s *strictTerminal) resize(cols, rows uint16) {
	s.t.Helper()
	if err := pty.Setsize(s.slave, &pty.Winsize{Cols: cols, Rows: rows, X: cols * 8, Y: rows * 16}); err != nil {
		s.t.Fatal(err)
	}
}

// hangUp closes the window.
func (s *strictTerminal) hangUp() { _, _, _ = s.wire.Close(), s.master.Close(), s.slave.Close() }

func (s *strictTerminal) read() {
	defer close(s.due)
	for buf := make([]byte, 32768); ; {
		n, err := s.wire.Read(buf)
		s.take(buf[:n])
		if err != nil {
			return
		}
	}
}

func (s *strictTerminal) listen() {
	raw := make([]byte, 0, 256)
	for buf := make([]byte, 256); ; {
		n, err := s.said.Read(buf)
		raw = append(raw, buf[:n]...)
		for {
			line, rest, whole := bytes.Cut(raw, []byte("\n"))
			if !whole {
				break
			}
			s.mu.Lock()
			s.reports = append(s.reports, string(line))
			s.mu.Unlock()
			raw = rest
		}
		if err != nil {
			return
		}
	}
}

// answer sends each answer when it is due. A slow line keeps their order.
func (s *strictTerminal) answer() {
	for a := range s.due {
		time.Sleep(time.Until(a.at))
		s.mu.Lock()
		s.answered++
		text := a.text + s.typed[s.answered]
		if len(s.queue) == 1 && bytes.Contains(s.output.Bytes(), []byte("\x1b[?1049l")) {
			text, s.typedLast = text+s.typedLast, ""
		}
		s.mu.Unlock()
		_, _ = io.WriteString(s.wire, text) // fails once the window is closed
		s.mu.Lock()
		s.queue = s.queue[1:]
		s.mu.Unlock()
	}
}

// take sorts what yoloctl writes.
func (s *strictTerminal) take(b []byte) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.output.Write(b)
	s.unread = append(s.unread, b...)
	for len(s.unread) > 0 {
		n, whole := sequenceLength(s.unread)
		if n == 0 {
			return
		}
		seq := string(s.unread[:n])
		s.unread = s.unread[n:]
		if !whole {
			s.faults = append(s.faults, fmt.Sprintf("a sequence is broken: %q before %q", seq, s.unread[:min(len(s.unread), 12)]))
			continue
		}
		family, answer, asks := sortSequence(seq)
		if family == "" {
			s.faults = append(s.faults, fmt.Sprintf("%q belongs to no family this terminal knows: does it ask something?", seq))
			continue
		}
		if !asks {
			continue
		}
		if seq == marker {
			for i := range s.questions {
				if s.questions[i].marked.IsZero() {
					s.questions[i].marked = now
				}
			}
		} else {
			s.questions = append(s.questions, question{family: family, seq: seq, at: now})
		}
		s.asked = now
		if s.delay != silent {
			s.queue = append(s.queue, answer)
			s.due <- dueAnswer{now.Add(s.delay), answer}
		}
	}
}

// sequenceLength is the length of the first sequence, or of the text before
// one: 0 while the rest is still on its way. A broken one ends where the byte
// stands that can't be in it.
func sequenceLength(b []byte) (n int, whole bool) {
	if b[0] != 0x1b {
		if b[0] < 0x20 {
			return 1, true
		}
		n = bytes.IndexFunc(b, func(r rune) bool { return r < 0x20 })
		if n < 0 {
			n = len(b)
		}
		return n, true
	}
	if len(b) == 1 {
		return 0, true
	}
	switch b[1] {
	case '[':
		for i, c := range b[2:] {
			if c >= 0x40 && c <= 0x7e {
				return i + 3, true
			}
			if c < 0x20 || c > 0x3f {
				return i + 2, false
			}
		}
		return 0, true
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(b); i++ {
			switch {
			case b[1] == ']' && b[i] == 0x07:
				return i + 1, true
			case b[i] == 0x1b && i+1 == len(b):
				return 0, true
			case b[i] == 0x1b:
				return i + 2, b[i+1] == '\\'
			}
		}
		return 0, true
	}
	for i, c := range b[1:] {
		if c < 0x20 || c > 0x7e {
			return i + 1, false
		}
		if c >= 0x30 {
			return i + 2, true
		}
	}
	return 0, true
}

var (
	csi = regexp.MustCompile(`^\x1b\[([<-?]?)([0-9:;]*)([ -/]*)([@-~])$`)
	osc = regexp.MustCompile(`(?s)^\x1b\]([0-9]+);?(.*?)(?:\x07|\x1b\\)$`)

	// The families that ask nothing. One that is in no list here fails the
	// test, so that whoever adds it looks up whether terminals answer it.
	csiSays = append(strings.Fields("A B C D E F G H I J K L M P S T X Z @ ` a b d e f g h l m r s u ?h ?l ?J ?K ?W >m >s >u <u =u !p"), " q")
	oscSays = strings.Fields("0 1 2 7 8 9 104 110 111 112")
)

// sortSequence says which family a sequence belongs to, by its last byte,
// prefix or number, and what this terminal answers if it is a question.
func sortSequence(seq string) (family, answer string, asks bool) {
	switch {
	case seq == "\x05": // asks who is there
		return "", "", false
	case seq[0] != 0x1b:
		return "text", "", false
	case seq[1] == '[':
		m := csi.FindStringSubmatch(seq)
		if m == nil {
			return "", "", false
		}
		prefix, params, last := m[1], m[2], m[3]+m[4]
		family = "CSI " + prefix + last
		first, _, _ := strings.Cut(params, ";")
		switch prefix + last {
		case "n":
			if params == "5" {
				return family, markerAnswer, true
			}
		case "c":
			return family, "\x1b[?62;22c", true
		case ">q":
			return family, "\x1bP>|ghostty 1.3.1\x1b\\", true
		case "?u":
			return family, "\x1b[?0u", true
		case "?$p":
			return family, "\x1b[?" + params + ";2$y", true
		case "t":
			// 22 and 23 keep and bring back the title, up to 10 move the window.
			switch number, _ := strconv.Atoi(first); {
			case number == 16:
				return family, "\x1b[6;16;8t", true
			case number <= 10 || number == 22 || number == 23:
				return family, "", false
			}
		}
		if slices.Contains(csiSays, prefix+last) {
			return family, "", false
		}
	case seq[1] == ']':
		m := osc.FindStringSubmatch(seq)
		if m == nil {
			return "", "", false
		}
		family = "OSC " + m[1]
		switch m[1] {
		case "4":
			index, _, _ := strings.Cut(m[2], ";")
			return family, "\x1b]4;" + index + ";rgb:1111/2222/3333\x1b\\", strings.HasSuffix(m[2], "?")
		case "10", "11":
			return family, "\x1b]" + m[1] + ";rgb:1c1c/1c1c/1c1c\x1b\\", m[2] == "?"
		}
		if slices.Contains(oscSays, m[1]) {
			return family, "", false
		}
	case strings.HasPrefix(seq, "\x1b_G"):
		// A picture is answered too, unless it says "quiet" (q=2).
		control, _, _ := strings.Cut(seq[3:], ";")
		id := ""
		for field := range strings.SplitSeq(strings.TrimSuffix(control, "\x1b\\"), ",") {
			if field == "q=2" {
				return "APC G", "", false
			}
			if value, ok := strings.CutPrefix(field, "i="); ok {
				id = value
			}
		}
		return "APC G", "\x1b_Gi=" + id + ";OK\x1b\\", true
	case strings.ContainsAny(seq[1:2], "78=>cDEHM(") && len(seq) <= 3:
		return "ESC " + seq[1:2], "", false
	}
	return "", "", false
}

func (s *strictTerminal) shown() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.output.String()
}

// await waits until ok, which holds the terminal's lock, is true.
func (s *strictTerminal) await(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		s.mu.Lock()
		done := ok()
		s.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.t.Fatalf("never seen: %s; reported %q, shown %q", what, s.reports, s.output.String())
		}
	}
}

func (s *strictTerminal) awaitText(text string) {
	s.t.Helper()
	s.await(text, func() bool { return bytes.Contains(s.output.Bytes(), []byte(text)) })
}

func (s *strictTerminal) awaitReport(line string) {
	s.t.Helper()
	s.await(line, func() bool { return slices.Contains(s.reports, line) })
}

// stands waits for the view's nth screen: the start, or coming back.
func (s *strictTerminal) stands(nth int) {
	s.t.Helper()
	s.await("the view's screen", func() bool { return bytes.Count(s.output.Bytes(), []byte("\x1b[?1049h")) >= nth })
}

// calm waits until no question is open and none has come for that long.
func (s *strictTerminal) calm(quiet time.Duration) {
	s.t.Helper()
	s.await("a calm terminal", func() bool {
		return len(s.queue) == 0 && !s.asked.IsZero() && time.Since(s.asked) > max(s.delay, 0)+quiet
	})
}

// count is how many questions yoloctl has asked so far.
func (s *strictTerminal) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.questions)
}

// asksAgain does something and waits until yoloctl has asked because of it.
func (s *strictTerminal) asksAgain(do func()) {
	s.t.Helper()
	before := s.count()
	do()
	s.await("a new question", func() bool { return len(s.questions) > before })
}

func (s *strictTerminal) press(keys string) {
	s.t.Helper()
	if _, err := io.WriteString(s.wire, keys); err != nil {
		s.t.Fatal(err)
	}
}

// ends does something that ends the view, and says how long it took until
// yoloctl gave the terminal back, and with what result.
func (s *strictTerminal) ends(do func()) (took time.Duration, result string) {
	s.t.Helper()
	start := time.Now()
	do()
	s.await("the view's end", func() bool {
		if len(s.reports) == 0 {
			return false
		}
		var ended bool
		result, ended = strings.CutPrefix(s.reports[len(s.reports)-1], "ended ")
		return ended
	})
	took = time.Since(start)
	s.t.Logf("ended after %v: %s", took.Round(time.Millisecond), result)
	return took, result
}

// shell is what a shell reads after yoloctl has ended, once the last answer
// is in. The terminal must be as it was before.
func (s *strictTerminal) shell() string {
	s.t.Helper()
	after, err := term.GetState(int(s.slave.Fd()))
	if err != nil {
		s.t.Fatal(err)
	}
	if !reflect.DeepEqual(after, s.before) {
		s.t.Errorf("the terminal is not as before: %+v, was %+v", after, s.before)
	}
	if _, err := term.MakeRaw(int(s.slave.Fd())); err != nil {
		s.t.Fatal(err)
	}
	// Opened again: reads that don't wait must not reach yoloctl's side.
	shell, err := syscall.Open(s.slave.Name(), syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = syscall.Close(shell) }()
	var left bytes.Buffer
	last, buf := time.Now(), make([]byte, 4096)
	for {
		n, err := syscall.Read(shell, buf)
		if n > 0 {
			left.Write(buf[:n])
			last = time.Now()
			continue
		}
		if err != nil && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			s.t.Fatal(err)
		}
		s.mu.Lock()
		open := len(s.queue)
		s.mu.Unlock()
		if open > 0 {
			last = time.Now()
		} else if time.Since(last) > 100*time.Millisecond {
			return left.String()
		}
		time.Sleep(time.Millisecond)
	}
}

// complaints are the questions that no marker follows in the same write, by
// family, and everything the terminal couldn't sort.
func (s *strictTerminal) complaints() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	unmarked := map[string]int{}
	for _, q := range s.questions {
		if q.unmarked() {
			unmarked[q.family]++
		}
	}
	found := slices.Clone(s.faults)
	for family, count := range unmarked {
		found = append(found, fmt.Sprintf("no marker behind %d of the questions %s", count, family))
	}
	slices.Sort(found)
	return found
}

// strict reports the complaints.
func (s *strictTerminal) strict() {
	s.t.Helper()
	for _, complaint := range s.complaints() {
		s.t.Error(complaint)
	}
}

// The strict terminal itself: what it takes, and what it complains about.
func TestStrictTerminal(t *testing.T) {
	const colors = "\x1b]4;1;?\x1b\\\x1b]4;2;?\x07"
	for name, c := range map[string]struct {
		written []string
		answers []string
		want    []string
	}{
		"no question":         {written: []string{"text é\r\n\x1b[1;31m\x1b[?25l\x1b]2;title\x07\x1b_Ga=d,d=I,q=2,i=4\x1b\\\x1b[22;0t\x1b7\x1b(B"}},
		"marked":              {written: []string{colors + marker}, answers: []string{"\x1b]4;1;rgb:1111/2222/3333\x1b\\", "\x1b]4;2;rgb:1111/2222/3333\x1b\\", markerAnswer}},
		"cut anywhere":        {written: strings.Split(colors+marker, ""), answers: []string{"\x1b]4;1;rgb:1111/2222/3333\x1b\\", "\x1b]4;2;rgb:1111/2222/3333\x1b\\", markerAnswer}},
		"text before marker":  {written: []string{"\x1b[?2026$pframe" + marker}, answers: []string{"\x1b[?2026;2$y", markerAnswer}},
		"no marker":           {written: []string{marker + "\x1b[16t"}, answers: []string{markerAnswer, "\x1b[6;16;8t"}, want: []string{"no marker behind 1 of the questions CSI t"}},
		"a picture that asks": {written: []string{"\x1b_Gi=7,a=q;AAAA\x1b\\"}, answers: []string{"\x1b_Gi=7;OK\x1b\\"}, want: []string{"no marker behind 1 of the questions APC G"}},
		"a marker inside":     {written: []string{"\x1b]2;ti" + marker + "tle\x07"}, want: []string{`a sequence is broken: "\x1b]2;ti\x1b[" before "5ntle\a"`}},
		"an unknown family":   {written: []string{"\x1b[?1;2~"}, want: []string{`"\x1b[?1;2~" belongs to no family this terminal knows: does it ask something?`}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &strictTerminal{t: t, due: make(chan dueAnswer, 16)}
			for _, text := range c.written {
				s.take([]byte(text))
			}
			if !slices.Equal(s.queue, c.answers) {
				t.Errorf("answers %q, want %q", s.queue, c.answers)
			}
			if got := s.complaints(); !slices.Equal(got, c.want) {
				t.Errorf("complains %q, want %q", got, c.want)
			}
		})
	}
}
