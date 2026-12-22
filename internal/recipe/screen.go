package recipe

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/leogr/yoloctl/internal/boxuse"
)

// Frame is one screen observation as `box use` reports it: Lines are the
// screen rows from StartRow (the cursor row is absolute) of a screen Rows
// tall, and Truncated says rows above StartRow, or text at the end, were left
// out.
type Frame struct {
	Revision          uint64
	Lines             []string
	Rows              int
	StartRow          int
	Truncated         bool
	CursorRow         int
	CursorCol         int
	CursorVisible     bool
	CursorSuffixStyle boxuse.CursorSuffixStyle
	Full              bool
	Cols              int
	// PeerRevision is the input sequence of the last input someone else
	// sent to the session (box use's input.peer_revision); Holding says the
	// session holds its output, so the lines may be stale.
	PeerRevision uint64
	// LastNonFocus includes real input from this attachment and its peers.
	LastNonFocus uint64
	Holding      bool
}

// lastMayBeCut reports whether the last line may be incomplete. box use sets
// Truncated both when it leaves out top rows (StartRow > 0) and when its byte
// budget cuts the text; only the second leaves a partial last line: fewer
// lines than rows, or lines that fill the budget (less the up to 3 bytes a
// cut at a UTF-8 boundary leaves unused).
func (f Frame) lastMayBeCut() bool {
	if !f.Truncated || len(f.Lines) == 0 {
		return false
	}
	if f.StartRow == 0 || f.Rows == 0 || len(f.Lines) < f.Rows-f.StartRow {
		return true
	}
	// The encoder cuts at a UTF-8 boundary, leaving up to 3 bytes unused.
	n := 0
	for _, l := range f.Lines {
		n += len(l) + 1
	}
	return n >= boxuse.MaxScreenTextBytes-3
}

// certain is how many lines from the top are known complete.
func (f Frame) certain() int {
	if f.lastMayBeCut() {
		return len(f.Lines) - 1
	}
	return len(f.Lines)
}

// CertainLines are the lines known complete: every positive match and read
// uses only these.
func (f Frame) CertainLines() []string { return f.Lines[:f.certain()] }

// Screens is the resolved set for one agent: this recipe's extra screens
// first, then the set's, each in file order.
type Screens struct {
	Agent      string
	Set        string
	names      []string
	byName     map[string]Screen
	cursorHint *CursorHint
	// shadowed are set screens a recipe's own screen of the same name hid.
	shadowed []string
}

// Names lists the screens in the order they are tested.
func (s *Screens) Names() []string { return append([]string(nil), s.names...) }

// Get returns a screen by name.
func (s *Screens) Get(name string) (Screen, bool) {
	sc, ok := s.byName[name]
	return sc, ok
}

func newScreens(agent, set string) *Screens {
	return &Screens{Agent: agent, Set: set, byName: map[string]Screen{}}
}

func (s *Screens) add(name string, sc Screen) {
	if _, dup := s.byName[name]; dup {
		s.shadowed = append(s.shadowed, name)
		return
	}
	s.names = append(s.names, name)
	s.byName[name] = sc
}

// inputGroup marks where an input enters a pattern: always as one group, so an
// input like `a|b` cannot widen the pattern around it.
var inputRef = regexp.MustCompile(`\$\{input\.([A-Za-z_][A-Za-z0-9_]*)\}`)

// Pattern compiles a screen or field pattern, putting each ${input.NAME} in as
// one non-capturing group. With inputs nil every input is a placeholder, for
// checking a file before a run.
func Pattern(p string, inputs map[string]string) (*regexp.Regexp, error) {
	var missing, bad string
	expanded := inputRef.ReplaceAllStringFunc(p, func(m string) string {
		name := inputRef.FindStringSubmatch(m)[1]
		if inputs == nil {
			return "(?:x)"
		}
		v, ok := inputs[name]
		if !ok {
			missing = name
			return ""
		}
		if _, err := regexp.Compile(v); err != nil {
			bad = name
			return ""
		}
		return "(?:" + v + ")"
	})
	if missing != "" {
		return nil, fmt.Errorf("pattern %q uses input %q, which was not given", p, missing)
	}
	// Each input must be a pattern by itself, so it cannot close the group
	// it is put in (allow='x)|(?:.*' would otherwise match any line).
	if bad != "" {
		return nil, fmt.Errorf("input %q is not a pattern by itself", bad)
	}
	re, err := regexp.Compile(expanded)
	if err != nil {
		return nil, fmt.Errorf("pattern %q: %v", p, err)
	}
	return re, nil
}

// Match reports whether all of a screen's conditions hold on f.
func (sc Screen) Match(f Frame, inputs map[string]string) (bool, error) {
	return sc.match(f, cursorLine(f), inputs)
}

func (sc Screen) match(f Frame, cursorRow string, inputs map[string]string) (bool, error) {
	lines, err := sc.readLines(f, inputs)
	if err != nil || sc.Scope != nil && len(lines) == 0 {
		return false, err
	}
	for _, p := range sc.Line {
		re, err := Pattern(p, inputs)
		if err != nil {
			return false, err
		}
		if !anyLine(lines, re) {
			return false, nil
		}
	}
	if len(sc.NotLine) > 0 && f.Truncated && sc.Scope == nil {
		return false, nil // a left-out line could hold what must be absent
	}
	for _, p := range sc.NotLine {
		re, err := Pattern(p, inputs)
		if err != nil {
			return false, err
		}
		if anyLine(lines, re) {
			return false, nil
		}
	}
	if sc.CursorRow != "" {
		re, err := Pattern(sc.CursorRow, inputs)
		if err != nil {
			return false, err
		}
		row := f.CursorRow - f.StartRow
		if row < 0 || row >= f.certain() || !re.MatchString(cursorRow) {
			return false, nil
		}
	}
	if c := sc.CursorCol; c != nil {
		if c.IsMin && f.CursorCol < c.Min || !c.IsMin && f.CursorCol != c.Exact {
			return false, nil
		}
	}
	if sc.CursorPrefix != "" {
		re, err := Pattern(sc.CursorPrefix, inputs)
		if err != nil || !re.MatchString(cellPrefix(cursorLine(f), f.CursorCol)) {
			return false, err
		}
	}
	if sc.CursorBorder != "" {
		re, err := Pattern(sc.CursorBorder, inputs)
		if err != nil || !cursorBorder(f, re) {
			return false, err
		}
	}
	if a := sc.After; a != nil {
		label, err := Pattern(a.Label, inputs)
		if err != nil {
			return false, err
		}
		re, err := Pattern(a.Pattern, inputs)
		if err != nil {
			return false, err
		}
		// Exactly one line after the label, ended by an empty line on the
		// frame: a command wrapped over two lines, or cut by the frame's end,
		// never matches, so it gets no key.
		block, ok := afterBlock(lines, label)
		if !ok || len(block) != 1 || !re.MatchString(block[0]) {
			return false, nil
		}
	}
	return true, nil
}

func (sc Screen) readLines(f Frame, inputs map[string]string) ([]string, error) {
	if sc.Scope == nil {
		return f.CertainLines(), nil
	}
	start, err := Pattern(sc.Scope.Start, inputs)
	if err != nil {
		return nil, err
	}
	end, err := Pattern(sc.Scope.End, inputs)
	if err != nil {
		return nil, err
	}
	row := f.CursorRow - f.StartRow
	for _, region := range blocks(f, start, end) {
		if region.start >= 0 && region.start <= row && row <= region.end {
			return region.lines, nil
		}
	}
	return nil, nil
}

func cursorBorder(f Frame, re *regexp.Regexp) bool {
	row := f.CursorRow - f.StartRow
	lines := f.CertainLines()
	return row > 0 && row+1 < len(lines) && re.MatchString(lines[row-1]) && re.MatchString(lines[row+1])
}

func anyLine(lines []string, re *regexp.Regexp) bool {
	for _, l := range lines {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

// afterBlock is the non-empty lines after the first line matching label, up
// to the next empty line; ok is false when no empty line ends them.
func afterBlock(lines []string, label *regexp.Regexp) ([]string, bool) {
	for i, l := range lines {
		if !label.MatchString(l) {
			continue
		}
		j := i + 1
		for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		var out []string
		for ; j < len(lines) && strings.TrimSpace(lines[j]) != ""; j++ {
			out = append(out, lines[j])
		}
		return out, j < len(lines)
	}
	return nil, false
}

// Showing is the screen f shows (the first match in order) and every screen
// that matches, in order.
func (s *Screens) Showing(f Frame, inputs map[string]string) (string, []string, error) {
	row := cursorLine(f)
	if head, ok, err := s.cursorHint.match(f, row, inputs); err != nil {
		return "", nil, err
	} else if ok {
		row = head
	}
	var all []string
	for _, name := range s.names {
		ok, err := s.byName[name].match(f, row, inputs)
		if err != nil {
			return "", nil, fmt.Errorf("screen %s: %w", name, err)
		}
		if ok {
			all = append(all, name)
		}
	}
	if len(all) == 0 {
		return "", nil, nil
	}
	return all[0], all, nil
}

// Unavailable is the value of a field that was not found.
const Unavailable = "unavailable"

// ReadFields reads each field from lines: Pattern's first group, searched from
// the first line matching After (that line included) to the next empty line,
// or over all lines without After; Count counts the lines matching.
func ReadFields(lines []string, fields map[string]Field, inputs map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(fields))
	for name, fd := range fields {
		v, err := readField(lines, fd, inputs)
		if err != nil {
			return nil, fmt.Errorf("field %s: %w", name, err)
		}
		out[name] = v
	}
	return out, nil
}

func readField(lines []string, fd Field, inputs map[string]string) (string, error) {
	if fd.Count != "" {
		re, err := Pattern(fd.Count, inputs)
		if err != nil {
			return "", err
		}
		n := 0
		for _, l := range lines {
			if re.MatchString(l) {
				n++
			}
		}
		return fmt.Sprint(n), nil
	}
	re, err := Pattern(fd.Pattern, inputs)
	if err != nil {
		return "", err
	}
	scope := lines
	if fd.After != "" {
		label, err := Pattern(fd.After, inputs)
		if err != nil {
			return "", err
		}
		scope = nil
		for i, l := range lines {
			if !label.MatchString(l) {
				continue
			}
			for j := i; j < len(lines); j++ {
				if j > i && strings.TrimSpace(lines[j]) == "" {
					break
				}
				scope = append(scope, lines[j])
			}
			break
		}
	}
	for _, l := range scope {
		if m := re.FindStringSubmatch(l); len(m) > 1 {
			return strings.TrimSpace(m[1]), nil
		}
	}
	return Unavailable, nil
}

// block is one reply block on a frame: its rows and whether both ends show.
type block struct {
	start, end int // rows; start -1 when cut at the top, end -1 when cut at the bottom
	lines      []string
}

func blocks(f Frame, start, end *regexp.Regexp) []block {
	var out []block
	open := -1
	lines := f.CertainLines()
	// A reply whose start scrolled off: its end line before any start.
	for i, l := range lines {
		switch {
		case start.MatchString(l):
			if open >= 0 { // a start without an end: cut by the next reply
				out = append(out, block{start: open, end: -1, lines: lines[open:i]})
			}
			open = i
		case end.MatchString(l):
			if open >= 0 {
				out = append(out, block{start: open, end: i, lines: lines[open : i+1]})
				open = -1
			} else {
				out = append(out, block{start: -1, end: i, lines: lines[:i+1]})
			}
		}
	}
	if open >= 0 {
		out = append(out, block{start: open, end: -1, lines: lines[open:]})
	}
	return out
}

// NewReply finds the reply a command appended: a whole block right below the
// command's own line whose text matches no whole or cut block from before
// the command was sent. A recipe can also describe the visible prefix of a
// reply body whose title and command have scrolled off.
func NewReply(before, after Frame, nb NewBlock, earlier ...Frame) ([]string, bool, error) {
	start, err := Pattern(nb.Start, nil)
	if err != nil {
		return nil, false, err
	}
	previous := append([]Frame{before}, earlier...)
	if nb.Standalone {
		return standaloneReply(previous, after, start)
	}
	end, err := Pattern(nb.End, nil)
	if err != nil {
		return nil, false, err
	}
	var old []block
	for _, frame := range previous {
		old = append(old, blocks(frame, start, end)...)
	}
	var found []string
	for _, b := range blocks(after, start, end) {
		if b.start < 0 || b.end < 0 || !belowCommand(after.Lines, b.start, nb.AfterCommand) {
			continue
		}
		if seenBefore(b.lines, old) {
			continue
		}
		found = b.lines // the last such block is the newest
	}
	if found != nil {
		return found, true, nil
	}
	return clippedReply(previous, after, start, end, nb.ClippedPrefix)
}

// standaloneReply accepts one new occurrence in the same complete viewport.
// The caller has already checked the submitted command and its cleared draft.
func standaloneReply(previous []Frame, after Frame, result *regexp.Regexp) ([]string, bool, error) {
	if !freshReplyFrames(previous, after) {
		return nil, false, nil
	}
	seen := map[string]int{}
	for _, before := range previous {
		counts := map[string]int{}
		for _, line := range before.CertainLines() {
			if result.MatchString(line) {
				line = strings.TrimSpace(line)
				counts[line]++
				seen[line] = max(seen[line], counts[line])
			}
		}
	}
	var fresh []string
	for _, line := range after.CertainLines() {
		if !result.MatchString(line) {
			continue
		}
		key := strings.TrimSpace(line)
		if seen[key] > 0 {
			seen[key]--
			continue
		}
		if fresh != nil {
			return nil, false, nil
		}
		fresh = []string{line}
	}
	return fresh, fresh != nil, nil
}

func freshReplyFrames(previous []Frame, after Frame) bool {
	if after.Truncated {
		return false
	}
	for _, before := range previous {
		if after.Revision <= before.Revision || before.Truncated ||
			before.Rows != after.Rows || before.Cols != after.Cols || before.StartRow != after.StartRow ||
			before.PeerRevision != after.PeerRevision {
			return false
		}
	}
	return true
}

func clippedReply(previous []Frame, after Frame, title, end *regexp.Regexp, prefix []string) ([]string, bool, error) {
	if len(prefix) == 0 || !freshReplyFrames(previous, after) || anyLine(after.CertainLines(), title) {
		return nil, false, nil
	}
	first, err := Pattern(prefix[0], nil)
	if err != nil {
		return nil, false, err
	}
	visible := blocks(after, first, end)
	if len(visible) != 1 || visible[0].start < 0 || visible[0].end < 0 {
		return nil, false, nil
	}
	lines := visible[0].lines
	row, last := 1, len(lines)-1
	for _, p := range prefix[1:] {
		re, err := Pattern(p, nil)
		if err != nil {
			return nil, false, err
		}
		for row < last && !re.MatchString(lines[row]) {
			row++
		}
		if row == last {
			return nil, false, nil
		}
		row++
	}
	for _, before := range previous {
		if seenBefore(lines, blocks(before, first, end)) {
			return nil, false, nil
		}
	}
	return lines, true, nil
}

func belowCommand(lines []string, start int, command string) bool {
	for i := start - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t == command
		}
	}
	return false
}

// seenBefore reports whether lines equal a block on the earlier frame: a whole
// one exactly, a cut one where its visible lines sit in the candidate.
func seenBefore(lines []string, old []block) bool {
	for _, o := range old {
		switch {
		case o.start >= 0 && o.end >= 0:
			if equal(lines, o.lines) {
				return true
			}
		case o.start < 0: // cut at the top: its lines are the candidate's tail
			if len(o.lines) <= len(lines) && equal(lines[len(lines)-len(o.lines):], o.lines) {
				return true
			}
		default: // cut at the bottom: its lines are the candidate's head
			if len(o.lines) <= len(lines) && equal(lines[:len(o.lines)], o.lines) {
				return true
			}
		}
	}
	return false
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
