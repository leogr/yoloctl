package tui

import (
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/spf13/pflag"
)

// A viewKey names what a pane shows, so every open, focus and reattach
// finds a view by its content rather than by its command text.
//
//   - attach: the space, the box and every other flag with its value as
//     parsed (chat guards, --no-autoupdate, --passthrough, ...). Argument
//     order, `--flag=value` against `--flag value` and the `attach` alias
//     are the only differences it ignores.
//   - follow: today's rule: the same argv, or the same path, link root,
//     navigation root, space and host mode.
//   - text: any other command keeps today's rule, the identical command
//     line.
type viewKey struct {
	kind string // "attach", "follow" or "text"

	space, box string
	flags      string // attach: every other flag=value, in name order

	args       []string // follow: the opener argv
	path, root string
	navRoot    string // follow: --navigation-root, apart from --link-root
	host       bool
	// format is follow's resolved format, "markdown" or "text": two views of
	// one file in different formats are different views. A saved layout does
	// not keep it (savedViewOf): its opener already holds the flag.
	format string

	text string // text: the verbatim command line
}

const (
	viewAttach = "attach"
	viewFollow = "follow"
	viewText   = "text"
)

// paneViewKey is the key of what p shows.
func paneViewKey(p *panes.Pane) viewKey { return viewKeyOf(p.Args, p.Command) }

func isFollowPane(p *panes.Pane) bool {
	return p != nil && paneViewKey(p).kind == viewFollow
}

// openerViewKey is the key of the view argv would open: the same key a
// pane opened with argv has.
func openerViewKey(args []string) viewKey { return viewKeyOf(args, "yoloctl "+strings.Join(args, " ")) }

func viewKeyOf(args []string, command string) viewKey {
	if k, ok := attachViewKey(args); ok {
		return k
	}
	if v, ok := parseReopenView(args); ok && v.kind == viewFollow {
		return viewKey{kind: viewFollow, args: slices.Clone(args), path: v.path, root: v.root, navRoot: v.navigationRoot, space: v.space, host: v.host, format: followFormat(v.path, v.format)}
	}
	return viewKey{kind: viewText, text: command}
}

// followViewKey is the key of a requested local file view.
func followViewKey(t filelink.Target) viewKey {
	return viewKey{kind: viewFollow, args: followTargetArgs(t), path: t.Path, root: t.Root, space: t.Space, host: t.Mode == "host", format: followFormat(t.Path, "auto")}
}

// followFormat is the format `follow` shows path in: an explicit one, or
// for auto Markdown by the .md/.markdown extension and text otherwise.
func followFormat(path, format string) string {
	if format != "" && format != "auto" {
		return format
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".md" || ext == ".markdown" {
		return "markdown"
	}
	return "text"
}

// attachViewKey parses `attach` or `box attach` argv with the attach
// flags the TUI knows; anything else, a help request, `--` or a flag it
// does not know is not an attach key, so it keeps the text rule.
func attachViewKey(args []string) (viewKey, bool) {
	var rest []string
	switch {
	case len(args) >= 1 && args[0] == "attach":
		rest = args[1:]
	case len(args) >= 2 && args[0] == "box" && args[1] == "attach":
		rest = args[2:]
	default:
		return viewKey{}, false
	}
	if repeatsAFlag(rest) {
		return viewKey{}, false // the last value would hide an earlier one
	}
	f := pflag.NewFlagSet("view", pflag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolP("help", "h", false, "")
	f.String("space", "", "")
	reopenAttachFlags(f)
	// The exact-session guards are part of what the view is.
	f.Uint64("chat-generation", 0, "")
	f.String("chat-holder", "", "")
	f.String("chat-disk-id", "", "")
	f.String("chat-declaration-id", "", "")
	if f.Parse(rest) != nil || f.ArgsLenAtDash() >= 0 || len(f.Args()) != 1 {
		return viewKey{}, false
	}
	if help, _ := f.GetBool("help"); help {
		return viewKey{}, false
	}
	var flags []string
	f.Visit(func(fl *pflag.Flag) { // in name order
		if fl.Name != "space" {
			flags = append(flags, fl.Name+"="+fl.Value.String())
		}
	})
	space, _ := f.GetString("space")
	return viewKey{kind: viewAttach, space: space, box: f.Args()[0], flags: strings.Join(flags, "\x00")}, true
}

// repeatsAFlag reports a flag given more than once before any `--`.
func repeatsAFlag(args []string) bool {
	seen := map[string]bool{}
	for _, a := range args {
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if seen[name] {
			return true
		}
		seen[name] = true
	}
	return false
}

// live reports a pane whose view still runs: not marked exited, and its
// session not done, even before its exit event arrives.
func live(p *panes.Pane) bool {
	if p.Exited {
		return false
	}
	if p.Session == nil {
		return true
	}
	select {
	case <-p.Session.Done():
		return false
	default:
		return true
	}
}

// openView is the one path that opens a view: into slot when it is the
// empty pane of tab, in place of slot when it is an ended view of tab (the
// same instance, keeping its ID), else in a new tab. It reports whether the
// view started; a failed start leaves everything as it was.
func (m *model) openView(args []string, tab *tabs.Tab, slot *panes.Pane, launchFlags ...string) bool {
	switch {
	case tab == nil || slot == nil:
		return m.openTab(args)
	case slot.Empty():
		return m.fillPlaceholder(tab, slot, args)
	}
	m.laidOut(tab)
	r := slot.Rect()
	p := m.startPane(args, max(r.H, 1), max(r.W, 1), launchFlags...)
	if p == nil {
		return false // startPane set the status; the ended view is kept
	}
	m.dropPaneOwners(slot)
	p.ID = slot.ID // the same view instance, reopened in its place
	tab.Layout.Replace(slot, p)
	slot.Session.Close()
	m.layoutTab(tab)
	m.activatePane(tab, p)
	m.scrollToLive()
	m.watchPaneExit(p)
	return true
}

// shows reports whether a pane with key k shows the view o names.
func (k viewKey) shows(o viewKey) bool {
	if k.kind != o.kind {
		return false
	}
	switch k.kind {
	case viewAttach:
		return k.space == o.space && k.box == o.box && k.flags == o.flags
	case viewFollow:
		return slices.Equal(k.args, o.args) || k.path == o.path && k.root == o.root && k.navRoot == o.navRoot && k.space == o.space && k.host == o.host && k.format == o.format
	}
	return k.text == o.text
}

// findView is the one lookup for an existing view: the first pane that
// shows key and passes usable, in the current tab first, then in tab and
// pane order.
func (m *model) findView(key viewKey, usable func(*panes.Pane) bool) (*tabs.Tab, *panes.Pane) {
	match := func(p *panes.Pane) bool { return usable(p) && paneViewKey(p).shows(key) }
	if t := m.tabs.Current(); t != nil {
		for _, p := range t.Layout.Panes() {
			if match(p) {
				return t, p
			}
		}
	}
	return m.tabs.Owner(match)
}
