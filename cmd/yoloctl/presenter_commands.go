package main

import (
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// presenterView is what a native view knows for its ```yoloctl cards: the
// running command tree, the space a command without --space means there
// (empty when none), and, for Show, the view's own file navigation and the
// default workdir of its space ("" when not known). standalone is a view
// outside any TUI: it has no request channel, so a file it could show gets
// a note instead of a chip.
type presenterView struct {
	root        *cobra.Command
	space       string
	navigation  *filelink.Context
	workdir     string
	standalone  bool
	searchFiles bool
	// run offers ▶ Run in a host TUI (nil: Copy only).
	run *presenterRun
}

// commands gives a native view the card of each ```yoloctl fence: the
// command written in full, as the person would type it in the palette of the
// window showing it, and a Show chip when it names a file this view can
// open. It reads the running command tree with Find and flag lookups only,
// never parsing or running anything, and does no I/O.
func (v presenterView) commands() func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
	source := ""
	if v.run != nil {
		source = v.run.windowDisk
	}
	return v.commandsAt(source)
}

// commandsAt is commands for a view showing what it read from disk source:
// a ▶ Run chip needs that disk to be its window's and the disk that answers
// for the chip's target.
func (v presenterView) commandsAt(source string) func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
	return func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
		argv, ok := pinCommand(v.root, f.Argv, v.space)
		if !ok {
			return markdownview.CommandCard{}, false
		}
		card := markdownview.CommandCard{Line: strings.Join(argv, " ")}
		if destination, path, ok := v.followTarget(argv); ok && v.standalone {
			card.Note = "Open in the full yoloctl TUI to show " + filepath.Base(path)
		} else if ok {
			card.Label = "▤ Show " + filepath.Base(path)
			card.Chip = markdownview.Action{Kind: markdownview.IntentLocalFile, Value: destination, Extra: markdownview.ShowExtra(card.Line, path)}
		} else if v.run != nil {
			if line, err := presentArgv(v.root, argv, v.space); err == nil {
				v.run.card(&card, v.space, line, source)
			}
		}
		return card, true
	}
}

// followTarget is the file `follow [--space S | --host] [--] PATH` opens,
// represented as the literal operand for VM file search, or an exact
// document-relative destination for the bounded host view. The command
// must use the same mode and space.
func (v presenterView) followTarget(argv []string) (destination, path string, ok bool) {
	if v.navigation == nil || len(argv) < 2 || argv[0] != "follow" {
		return "", "", false
	}
	mode, space, target := "", "", ""
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--host" && mode == "":
			mode = "host"
		case a == "--space" && mode == "" && i+1 < len(argv):
			mode, space = "vm", argv[i+1]
			i++
		case strings.HasPrefix(a, "--space=") && mode == "":
			mode, space = "vm", strings.TrimPrefix(a, "--space=")
		case a == "--" && i+2 == len(argv) && target == "":
			target = argv[i+1]
			i++
		case !strings.HasPrefix(a, "-") && target == "":
			// The one path, before or after the flags: pinning writes
			// --space after a bare path, and the CLI reads both orders.
			target = a
		default:
			return "", "", false // any other flag or word: Copy only
		}
	}
	n := *v.navigation
	if target == "" || mode != n.Mode || space != n.Space {
		return "", "", false
	}
	if v.searchFiles && mode == "vm" {
		if target == "~" || strings.HasPrefix(target, "~/") || filepath.IsAbs(target) && filepath.Clean(target) != target {
			return "", "", false
		}
		return target, target, true // literal operand, resolved by the asynchronous file policy
	}
	switch {
	case strings.HasPrefix(target, "~"):
		return "", "", false // the CLI reads ~ as the home: Copy only
	case filepath.IsAbs(target) && filepath.Clean(target) == target:
		path = target
	case !filepath.IsAbs(target) && mode == "vm" && v.workdir != "" && filepath.IsAbs(v.workdir):
		path = filepath.Join(v.workdir, target)
	default:
		return "", "", false
	}
	rel, err := filepath.Rel(n.Base, path)
	if err != nil || !filelink.CleanAbsolute(path) {
		return "", "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	destination = strings.Join(parts, "/")
	// The view's own navigation decides: it refuses a file outside its root,
	// and the chip exists only when it opens exactly the command's file.
	if t, err := n.Resolve(destination); err != nil || t.Path != path {
		return "", "", false
	}
	return destination, path, true
}

// pinCommand is argv with `--space SPACE` written in when its command takes
// a space and does not name one: before a `--`, else at the end. A command
// the CLI does not know, a hidden command or flag, or an unknown flag is not
// a command here (false). A command that takes no space, names one already,
// asks for every space, or has no space to pin is returned as it is.
func pinCommand(root *cobra.Command, argv []string, space string) ([]string, bool) {
	if len(argv) == 0 {
		return nil, false
	}
	c, _, err := root.Find(argv)
	if err != nil || c == root || !c.Runnable() {
		return nil, false
	}
	for p := c; p != nil; p = p.Parent() {
		if p.Hidden {
			return nil, false
		}
	}
	end := len(argv)
	for i, a := range argv {
		if a == "--" {
			end = i
			break
		}
	}
	// A space is named by --space, or made moot by --host (a host file) or
	// --all-spaces whose last value is true, as the CLI reads them.
	spaceFlag, host, all := false, false, false
	for _, a := range argv[:end] {
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		f := lookupFlag(c, a)
		if f == nil || f.Hidden {
			return nil, false
		}
		switch f.Name {
		case "space":
			spaceFlag = true
		case "host":
			host = boolFlagOn(a)
		case "all-spaces":
			all = boolFlagOn(a)
		}
	}
	if m := commandMethod(c); (m == "space.stop" || m == "space.view") && space != "" && end == len(argv) && positionalCount(c, argv) == 0 {
		// space stop and space view name their space as an argument: the pane's, written
		// in, never the window's current one by default.
		return append(append([]string{}, argv...), space), true
	}
	if spaceFlag || host || all || space == "" || lookupFlag(c, "--space") == nil {
		return argv, true
	}
	pinned := append(append(append([]string{}, argv[:end]...), "--space", space), argv[end:]...)
	return pinned, true
}

// positionalCount is how many positional arguments argv gives command c,
// with each flag's value skipped as the CLI reads it.
func positionalCount(c *cobra.Command, argv []string) int {
	path := len(strings.Fields(c.CommandPath())) - 1 // the command words in argv
	n := 0
	for i := path; i < len(argv); i++ {
		a := argv[i]
		if a == "-" || !strings.HasPrefix(a, "-") {
			n++
			continue
		}
		if f := lookupFlag(c, a); f != nil && !strings.Contains(a, "=") && f.NoOptDefVal == "" {
			i++ // the flag's value
		}
	}
	return n
}

// boolFlagOn is a boolean flag token's value: true unless it says =false.
func boolFlagOn(token string) bool {
	_, value, ok := strings.Cut(token, "=")
	if !ok {
		return true
	}
	b, err := strconv.ParseBool(value)
	return err != nil || b
}

// lookupFlag finds a `--name`, `--name=value` or `-x` token among c's own
// and inherited flags; a bundle of short flags is looked up by each letter
// and refused (nil) when any is unknown or hidden.
func lookupFlag(c *cobra.Command, token string) *pflag.Flag {
	find := func(get func(*pflag.FlagSet) *pflag.Flag) *pflag.Flag {
		if f := get(c.Flags()); f != nil {
			return f
		}
		return get(c.InheritedFlags())
	}
	if name, ok := strings.CutPrefix(token, "--"); ok {
		name, _, _ = strings.Cut(name, "=")
		if name == "help" {
			return &pflag.Flag{Name: "help"}
		}
		return find(func(s *pflag.FlagSet) *pflag.Flag { return s.Lookup(name) })
	}
	short, _, _ := strings.Cut(token[1:], "=")
	var last *pflag.Flag
	for _, r := range short {
		if r == 'h' {
			last = &pflag.Flag{Name: "help"}
			continue
		}
		f := find(func(s *pflag.FlagSet) *pflag.Flag { return s.ShorthandLookup(string(r)) })
		if f == nil || f.Hidden {
			return nil
		}
		last = f
	}
	return last
}
