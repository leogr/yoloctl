package markdownview

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// CommandInfo is the info string of a fence holding one yoloctl command.
const CommandInfo = "yoloctl"

// CommandFence is one ```yoloctl fence that holds a single command, as the
// palette would read it: At is the byte offset of its opener line in
// Plain(text), where a renderer of the cleaned text finds the same fence.
// Line is the command line as written (trimmed); Argv is its palette split
// without the optional leading "yoloctl" word.
type CommandFence struct {
	At   int
	Line string
	Argv []string
}

// CommandFences returns the fences of raw text that a person can read as
// exactly one palette command. Each fence is decided on its own original
// bytes, before anything is cleaned for display: a fence that is nested in a
// list item or a quote, unclosed, holds more or less than one nonblank line,
// or whose line has a character the palette cannot represent or the eye
// cannot see (a control character included) is not returned and stays an
// ordinary code card. Invalid UTF-8 makes no fence a command. Parse attaches
// a card only to the cleaned fence that starts at the same position and has
// the same line.
func CommandFences(raw string) []CommandFence { return commandFences(raw, nil) }

// commandFences is CommandFences for a parsed text that is display(raw)
// cleaned (display keeps line breaks, as chat's image-character spaces do):
// each fence is still decided on raw, and At is where it starts in the
// cleaned display text.
func commandFences(raw string, display func(string) string) []CommandFence {
	if !strings.Contains(raw, CommandInfo) || !utf8.ValidString(raw) {
		return nil
	}
	// Line breaks as cleaning reads them (CRLF and a lone CR both end a
	// line), so the original and the cleaned text have the same lines.
	raw = strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	var srcs []LineSource
	lines := parseLines(ansi.WcWidth, raw, false, spaceview.Theme{}, nil, &srcs, nil, nil, nil, nil, false, true)
	if len(srcs) != len(lines) {
		return nil
	}
	var out []CommandFence
	for i, dl := range lines {
		if dl.Fence != FenceOpen || dl.Text != CommandInfo || dl.Nested || !closedFence(lines, i) {
			continue
		}
		line, ok := singleLine(dl.Block)
		if !ok {
			continue
		}
		argv, ok := CommandArgv(line)
		if !ok {
			continue
		}
		// Plain keeps line starts in place apart from what it drops before
		// them, so the cleaned opener starts at the cleaned prefix's length.
		prefix := raw[:srcs[i].Start]
		if display != nil {
			prefix = display(prefix)
		}
		out = append(out, CommandFence{At: len(Plain(prefix)), Line: line, Argv: argv})
	}
	return out
}

// closedFence reports whether the fence opened at lines[i] has its closer.
func closedFence(lines []DisplayLine, i int) bool {
	for _, dl := range lines[i+1:] {
		switch dl.Fence {
		case FenceClose:
			return true
		case FenceOpen:
			return false
		}
	}
	return false
}

// singleLine is block's one nonblank line, trimmed of plain spaces.
func singleLine(block string) (string, bool) {
	found := ""
	for _, l := range strings.Split(block, "\n") {
		if strings.Trim(l, " ") == "" {
			continue
		}
		if found != "" {
			return "", false
		}
		found = strings.Trim(l, " ")
	}
	return found, found != ""
}

// CommandArgv is line as the palette submits it (whitespace-split, no
// quoting), without one leading "yoloctl" word. It refuses a line holding
// quotes, escapes or shell characters (the palette cannot keep a spaced
// argument together, and no shell reads it), any character that is not
// drawn (see drawn), and a line with no command left.
func CommandArgv(line string) ([]string, bool) {
	if strings.ContainsFunc(line, refusedInCommand) {
		return nil, false
	}
	argv := strings.Fields(line)
	if len(argv) > 0 && argv[0] == CommandInfo {
		argv = argv[1:]
	}
	return argv, len(argv) > 0
}

func refusedInCommand(r rune) bool {
	switch {
	case strings.ContainsRune("\"'`\\$|;&<>", r):
		return true
	case r == ' ':
		return false
	}
	return !drawn(r)
}

// drawn reports whether a terminal draws r as something a person can see:
// a printable letter, mark, number, punctuation or symbol (unicode.IsPrint,
// which leaves out every space but U+0020, controls, format characters,
// unassigned and private-use code points), and not one that is drawn as
// nothing (default-ignorable, a variation selector, the braille blank).
func drawn(r rune) bool {
	return r != ' ' && unicode.IsPrint(r) && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) &&
		!unicode.Is(unicode.Variation_Selector, r) && r != '\u2800' && r != '\u034f'
}
