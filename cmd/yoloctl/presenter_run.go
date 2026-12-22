package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxexport"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/tui"
	"github.com/spf13/cobra"
)

// presentEnv is the value a host TUI sets for one tab it opened from a
// ```yoloctl chip's ▶ Run. It is outside the argv, so no fence can write it,
// and it only adds refusals: a copied or forged value makes the command
// stricter, never stronger.
const presentEnv = "YOLOCTL_PRESENT"

// presentClaim is what the chip showed: the class, the space of the view
// that drew it, that space's disk, for a box its declaration ID and, for a
// Confirm, the losses the popup named.
type presentClaim struct {
	Class   string   `json:"class"`
	Space   string   `json:"space"`
	DiskID  string   `json:"disk_id"`
	BoxID   string   `json:"box_id,omitempty"`
	Warning []string `json:"warning,omitempty"`
	// Dest and DestKind are a box cp's host destination and its effect
	// (boxexport.Resolve) as the popup named them. They stay on the host:
	// Request.Present never carries them.
	Dest     string `json:"dest,omitempty"`
	DestKind string `json:"dest_kind,omitempty"`
	// Source is the space of the view that drew the chip when the line
	// names another one (Space is then the line's).
	Source string `json:"source,omitempty"`
}

// sourceSpace is the space of the view that drew the chip.
func (c presentClaim) sourceSpace() string {
	if c.Source != "" {
		return c.Source
	}
	return c.Space
}

// presented is this process's claim, read and removed at start.
var presented *presentClaim

// claimPresent reads presentEnv once and removes it, so no program this
// process starts inherits it. A value that does not decode refuses the
// whole command: it was meant to restrict it.
func claimPresent() error {
	value, ok := os.LookupEnv(presentEnv)
	if !ok {
		return nil
	}
	_ = os.Unsetenv(presentEnv)
	c, err := decodePresent(value)
	if err != nil {
		return err
	}
	presented = &c
	return nil
}

func decodePresent(value string) (presentClaim, error) {
	var c presentClaim
	d := json.NewDecoder(strings.NewReader(value))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil || d.More() ||
		layout.ValidateExistingSpaceName(c.Space) != nil || layout.ValidateIdentity(c.DiskID) != nil ||
		c.BoxID != "" && layout.ValidateIdentity(c.BoxID) != nil || !validWarning(c.Class, c.Warning) ||
		(c.Dest == "") != (c.DestKind == "") || c.Dest != "" && !filepath.IsAbs(c.Dest) ||
		c.Source != "" && (layout.ValidateExistingSpaceName(c.Source) != nil || c.Source == c.Space) {
		return presentClaim{}, errors.New("this tab's chip value is not valid; nothing was run")
	}
	return c, nil
}

func (c presentClaim) encode() string {
	raw, _ := json.Marshal(c)
	return string(raw)
}

// runLine is one line of the presented list: the flags it accepts, the
// shape of its arguments and its class. Anything else is not a chip.
type runLine struct {
	flags map[string]bool
	args  func(args []string, dash int) bool
	box   bool // the first argument is a box the chip must show
	// confirm: the line always asks first (⚠ Confirm). box exec is Run on
	// an ordinary box and Confirm where its warning is not empty.
	confirm bool
}

// oneBox is the argument shape of a line that names one box and nothing
// else.
func oneBox(args []string, dash int) bool {
	return len(args) == 1 && dash < 0 && layout.ValidateName("agentbox", args[0]) == nil
}

// runLines is the presented list. Run: commands a box operator of the
// space could run that remove or replace nothing. Confirm: box destroy, box
// recreate and box cache clear, and box exec on a privileged box or the
// chat server, which the person approves in the TUI's popup first. The
// view, the TUI and the controller all check this one table.
var runLines = map[string]runLine{
	"box.list": {
		flags: map[string]bool{"space": true, "json": true, "running": true, "runtime": true, "state": true, "workdir": true, "all-spaces": true},
		args:  func(args []string, dash int) bool { return len(args) == 0 && dash < 0 },
	},
	"box.exec": {
		flags: map[string]bool{"space": true},
		args: func(args []string, dash int) bool {
			return len(args) >= 2 && dash == 1 && layout.ValidateName("agentbox", args[0]) == nil
		},
		box: true,
	},
	"box.destroy": {
		flags: map[string]bool{"space": true, "force": true, "keep-manifest": true},
		args:  oneBox, box: true, confirm: true,
	},
	"box.recreate": {
		flags: map[string]bool{"space": true, "force": true, "clear-cache": true, "no-attach": true},
		args:  oneBox, box: true, confirm: true,
	},
	"box.cache.clear": {
		flags: map[string]bool{"space": true},
		args:  oneBox, box: true, confirm: true,
	},
	// start, stop and restart are Run on a box an operator could manage,
	// and Confirm where presentWarning names something (lifecycleLines).
	"box.start":   {flags: map[string]bool{"space": true}, args: oneBox, box: true},
	"box.stop":    {flags: map[string]bool{"space": true}, args: oneBox, box: true},
	"box.restart": {flags: map[string]bool{"space": true}, args: oneBox, box: true},
	// The named reads are one click on any declared box. They
	// resolve the box by name, as the CLI does (leogr, 2026-12-02: a box
	// replaced by name was replaced on purpose).
	"box.logs":    {flags: map[string]bool{"space": true, "follow": true}, args: oneBox, box: true},
	"box.show":    {flags: map[string]bool{"space": true, "json": true}, args: oneBox, box: true},
	"box.inspect": {flags: map[string]bool{"space": true, "json": true}, args: oneBox, box: true},
	"box.session": {flags: map[string]bool{"space": true, "json": true}, args: oneBox, box: true},
	"box.diff":    {flags: map[string]bool{"space": true}, args: oneBox, box: true},
	// The live views open in a tab as the palette opens them: attach joins
	// a running ordinary box (offered only while it runs), space view watches the
	// space its argument names.
	"box.attach": {flags: map[string]bool{"space": true}, args: oneBox, box: true},
	"space.view": {flags: map[string]bool{"interval": true, "no-motion": true}, args: oneSpace},
	// The audit view on its space, at one operation: what a failed Activity
	// line's chip presents. It opens a tab as the palette does and runs
	// nothing; --operation is required, once, with a valid ID (checkRunLine).
	"activity": {flags: map[string]bool{"operation": true}, args: oneSpace},
	// Host commands (2b-3): always asked first.
	"box.cp":     {flags: map[string]bool{"space": true, "overwrite": true}, args: cpArgs, box: true, confirm: true},
	"space.list": {flags: map[string]bool{"json": true}, args: noArgs, confirm: true},
	"space.stop": {flags: map[string]bool{}, args: oneSpace, confirm: true},
}

// cpArgs is box cp's argument shape: BOX:PATH and a host destination or -.
func cpArgs(args []string, dash int) bool {
	if len(args) != 2 || dash >= 0 || args[1] == "" {
		return false
	}
	_, err := parseBoxFilesSource(args[0])
	return err == nil
}

// noArgs is the argument shape of a line with no positional argument.
func noArgs(args []string, dash int) bool { return len(args) == 0 && dash < 0 }

// oneSpace is the argument shape of space stop as pinned: one space name.
func oneSpace(args []string, dash int) bool {
	return len(args) == 1 && dash < 0 && layout.ValidateExistingSpaceName(args[0]) == nil
}

// hostWide reports whether a line reads every space on the host: it names
// no space of its own and binds nothing.
func hostWide(method string, flags map[string][]string) bool {
	return method == "space.list" || method == "box.list" && flagOn(flags, "all-spaces")
}

// flagClassed reports whether a line's warning comes from its flags alone,
// so its class must be exactly the one they give.
func flagClassed(method string) bool {
	return method == "box.list" || method == "space.list" || method == "space.stop" || method == "box.cp" || method == "space.view"
}

// liveLines open a live view: the TUI opens them as the palette would.
var liveLines = map[string]bool{"box.attach": true, "space.view": true, "activity": true}

// lineWarning is presentWarning for a parsed line: box cp's words come from
// its destination argument.
func lineWarning(p presentedLine, t runTarget) []string {
	var out []string
	switch {
	case p.method == "box.cp" && p.args[1] == "-":
		out = []string{warnHostStdout}
	case p.method == "box.cp":
		out = []string{warnHostFile}
	default:
		out = presentWarning(p.method, p.flags, t)
	}
	if p.other {
		out = append(out, warnOtherSpace)
	}
	return out
}

// withoutOther is warning without other-space, and whether it named it.
func withoutOther(warning []string) ([]string, bool) {
	i := slices.Index(warning, warnOtherSpace)
	if i < 0 {
		return warning, false
	}
	return slices.Delete(slices.Clone(warning), i, i+1), true
}

// readLines are the named reads: one click on any declared box.
var readLines = map[string]bool{"box.logs": true, "box.show": true, "box.inspect": true, "box.session": true, "box.diff": true}

// lifecycleLines are the lines whose class comes from presentWarning on
// any target, stopped or running: one click when it names nothing.
var lifecycleLines = map[string]bool{"box.start": true, "box.stop": true, "box.restart": true}

func canPresentBoxByName(method string) bool {
	return readLines[method] || lifecycleLines[method]
}

// launches reports whether method may launch the box's container, which
// then runs as it was created: a runtime that cannot be verified is no
// chip target for it (stop only ends one).
func launches(method string) bool { return method == "box.start" || method == "box.restart" }

// confirmTokens are the warnings a line that is Run on an ordinary target
// may name when it asks first instead.
var confirmTokens = map[string]map[string]bool{
	"box.exec":    {warnServer: true, warnPrivileged: true},
	"box.start":   {warnServerLifecycle: true, warnPrivilegedStart: true},
	"box.restart": {warnServerLifecycle: true, warnPrivilegedStart: true},
	"box.list":    {warnHostWideRead: true},
}

// The losses a Confirm popup names, as tokens: presentWarning makes them
// from what the controller reads about the box, the TUI draws them, and the
// worker makes them again under the lock and refuses when they differ.
const (
	warnContainer      = "container"         // destroy: the container and its VM-local runtime
	warnDeclaration    = "declaration"       // destroy: the declaration and the box's chat membership
	warnBoxData        = "box-data"          // destroy: persistent folders owned by the box
	warnCache          = "cache"             // destroy, recreate --clear-cache, cache clear: the separate cache
	warnEphemeral      = "ephemeral-workdir" // destroy --force: a VM-local /workdir
	warnContainerFiles = "container-files"   // recreate: files outside the binds, and running sessions
	warnPrivileged     = "privileged"        // exec: a privileged box, access to root in the space VM
	warnServer         = "chat-server"       // exec: the space's chat server
	// start, restart: a stopped privileged box is launched, which only the
	// host does (AGENTS.md); a running one is restarted as an operator may.
	warnPrivilegedStart = "privileged-start"
	// start, restart: the box at the chat room's reserved server name, which
	// the tab may then attach to.
	warnServerLifecycle = "chat-server-lifecycle"
	// space list, box list --all-spaces: every space on the host.
	warnHostWideRead = "host-wide-read"
	// space stop: every box and session of the space ends.
	warnSpaceStop = "space-stop"
	// box cp: files written on this host, or a tar stream in the tab.
	warnHostFile   = "host-file"
	warnHostStdout = "host-stdout"
	// any line naming a space other than the one its view shows.
	warnOtherSpace = "other-space"
)

var knownWarnings = map[string]bool{warnContainer: true, warnDeclaration: true, warnCache: true, warnBoxData: true, warnEphemeral: true,
	warnContainerFiles: true, warnPrivileged: true, warnServer: true, warnPrivilegedStart: true, warnServerLifecycle: true,
	warnHostWideRead: true, warnSpaceStop: true, warnHostFile: true, warnHostStdout: true, warnOtherSpace: true}

// validWarning reports whether tokens fit class: none for a Run, at least
// one known token for a Confirm, each once.
func validWarning(class string, tokens []string) bool {
	switch class {
	case controller.PresentRun:
		return len(tokens) == 0
	case controller.PresentConfirm:
		seen := map[string]bool{}
		for _, w := range tokens {
			if !knownWarnings[w] || seen[w] {
				return false
			}
			seen[w] = true
		}
		return len(tokens) > 0
	}
	return false
}

// flagOn is a boolean flag's last value as the CLI reads it.
func flagOn(flags map[string][]string, name string) bool {
	values := flags[name]
	if len(values) == 0 {
		return false
	}
	on, err := strconv.ParseBool(values[len(values)-1])
	return err == nil && on
}

// presentWarning is what a presented line of method would lose on target t,
// in a fixed order; empty for a Run. It is the one rule the chip, the popup
// and the worker's check under the lock share.
func presentWarning(method string, flags map[string][]string, t runTarget) []string {
	var out []string
	switch method {
	case "box.exec":
		if t.Server {
			out = append(out, warnServer)
		}
		if t.Privileged {
			out = append(out, warnPrivileged)
		}
	case "box.destroy":
		out = append(out, warnContainer, warnCache, warnBoxData)
		if !flagOn(flags, "keep-manifest") {
			out = append(out, warnDeclaration)
		}
		if flagOn(flags, "force") && t.Ephemeral {
			out = append(out, warnEphemeral)
		}
	case "box.recreate":
		out = append(out, warnContainerFiles)
		if flagOn(flags, "clear-cache") {
			out = append(out, warnCache)
		}
		// The new container follows the declaration, not the old container.
		if t.DeclaredPrivileged && !t.Continuable {
			out = append(out, warnPrivilegedStart)
		}
	case "box.cache.clear":
		out = append(out, warnCache)
	case "box.list":
		if flagOn(flags, "all-spaces") {
			out = append(out, warnHostWideRead)
		}
	case "space.list":
		out = append(out, warnHostWideRead)
	case "space.stop":
		out = append(out, warnSpaceStop)
	case "box.start", "box.restart":
		// A stop ends a run, as an operator may, the chat server's too;
		// a start or restart may also attach the tab to it.
		if t.Server {
			out = append(out, warnServerLifecycle)
		}
		// A restart continues a running privileged launch only as an
		// operator may: on the current endpoint protocol. Anything else
		// launches it with the host's authority.
		continues := method == "box.restart" && t.Continuable || method == "box.start" && t.Running
		if t.Privileged && !continues {
			out = append(out, warnPrivilegedStart)
		}
	}
	return out
}

// checkRunLine reports why a parsed command is not a line of the fixed
// list, or nil.
func checkRunLine(method string, flags map[string][]string, args []string, dash int) error {
	line, ok := runLines[method]
	if !ok {
		return fmt.Errorf("%s is not on the one-click list", strings.ReplaceAll(method, ".", " "))
	}
	for name, values := range flags {
		if !line.flags[name] {
			return fmt.Errorf("a chip runs %s without --%s", strings.ReplaceAll(method, ".", " "), name)
		}
		if name == "workdir" {
			// The tab's process would resolve ~ or a relative path against
			// a home or folder the card does not show.
			for _, v := range values {
				if !filepath.IsAbs(v) || filepath.Clean(v) != v {
					return errors.New("a chip runs box list --workdir only with a clean absolute path")
				}
			}
		}
	}
	if !line.args(args, dash) {
		return fmt.Errorf("a chip runs %s only in its plain form", strings.ReplaceAll(method, ".", " "))
	}
	if method == "activity" {
		if ops := flags["operation"]; len(ops) != 1 || (controller.Request{ID: ops[0], Dash: -1}).Validate() != nil {
			return errors.New("a chip runs activity only with one --operation ID from the list")
		}
	}
	return nil
}

// parseRunLine reads a pinned argv the way the CLI would, on the running
// tree and without touching its flag state: the method, the flags given
// (by name), the positional arguments and where `--` fell among them.
func parseRunLine(root *cobra.Command, argv []string) (method string, flags map[string][]string, args []string, dash int, ok bool) {
	c, rest, err := root.Find(argv)
	if err != nil || c == root || !c.Runnable() {
		return "", nil, nil, -1, false
	}
	flags, dash = map[string][]string{}, -1
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if dash >= 0 || a == "-" || !strings.HasPrefix(a, "-") {
			args = append(args, a)
			continue
		}
		if a == "--" {
			dash = len(args)
			continue
		}
		f := lookupFlag(c, a)
		if f == nil || f.Hidden || f.Name == "help" || !strings.HasPrefix(a, "--") && len(a) > 2 && !strings.Contains(a, "=") && f.NoOptDefVal == "" {
			return "", nil, nil, -1, false // unknown, help, or a short bundle with a value
		}
		value, given := "", false
		if _, v, has := strings.Cut(a, "="); has {
			value, given = v, true
		}
		switch {
		case given:
		case f.NoOptDefVal != "":
			value = f.NoOptDefVal
		case i+1 < len(rest):
			i++
			value = rest[i]
		default:
			return "", nil, nil, -1, false
		}
		flags[f.Name] = append(flags[f.Name], value)
	}
	return commandMethod(c), flags, args, dash, true
}

// presentedLine is a pinned argv as a line of the presented list.
type presentedLine struct {
	method string
	flags  map[string][]string
	args   []string
	box    string // "" for a space-wide line
	line   runLine
	// space is the space the line acts on ("" for a host-wide read);
	// other: it is not the space of the view that drew it.
	space string
	other bool
}

// presentArgv is the presented-list line a pinned argv is, Run or Confirm,
// or why it is not one. sourceSpace is the space of the view the card is
// in: a chip runs commands of that space only.
func presentArgv(root *cobra.Command, argv []string, sourceSpace string) (presentedLine, error) {
	method, flags, args, dash, ok := parseRunLine(root, argv)
	if !ok {
		return presentedLine{}, errors.New("not a command a chip can run")
	}
	if err := checkRunLine(method, flags, args, dash); err != nil {
		return presentedLine{}, err
	}
	// The space it acts on: written in (--space, or space stop's argument)
	// by the card, the view's own or another one (asked first).
	target := ""
	switch spaces := flags["space"]; {
	case hostWide(method, flags):
		// It reads every space; it names none of its own.
	case method == "space.stop" || method == "space.view" || method == "activity":
		target = args[0]
	case len(spaces) > 0:
		target = spaces[len(spaces)-1]
	}
	if sourceSpace == "" || !hostWide(method, flags) && layout.ValidateExistingSpaceName(target) != nil {
		return presentedLine{}, errors.New("a chip runs only a command that names its space")
	}
	p := presentedLine{method: method, flags: flags, args: args, line: runLines[method], space: target, other: target != "" && target != sourceSpace}
	if p.line.box {
		p.box, _, _ = strings.Cut(args[0], ":") // box cp names BOX:PATH
	}
	return p, nil
}

// classFits reports whether class (with its warning) is one a line of
// method can have: box list is Run, box exec Run or a Confirm warning about
// the chat server or a privileged box, the others Confirm. The exact
// warning is checked against the box under the lock.
func classFits(method, class string, warning []string) bool {
	if base, other := withoutOther(warning); other {
		// Another space asks first whatever the line is: what remains is
		// the line's own words, or none for a line that is one click.
		if class != controller.PresentConfirm {
			return false
		}
		if len(base) == 0 {
			return classFits(method, controller.PresentRun, nil)
		}
		return classFits(method, class, base)
	}
	line, ok := runLines[method]
	switch {
	case !ok || !validWarning(class, warning):
		return false
	case line.confirm:
		return class == controller.PresentConfirm
	case class == controller.PresentConfirm:
		for _, w := range warning {
			if !confirmTokens[method][w] {
				return false
			}
		}
		return true
	}
	return class == controller.PresentRun
}

// lineClassFits is classFits for a parsed line: a line classed by its flags
// alone must carry exactly the class and warning they give.
func lineClassFits(p presentedLine, class string, warning []string) bool {
	if _, other := withoutOther(warning); other != p.other || !classFits(p.method, class, warning) {
		return false
	}
	if flagClassed(p.method) {
		want, wantClass := lineWarning(p, runTarget{}), controller.PresentRun
		if len(want) > 0 {
			wantClass = controller.PresentConfirm
		}
		return class == wantClass && slices.Equal(want, warning)
	}
	return true
}

// presentRunForTUI is the host TUI's own decision on a chip's activation:
// the line parsed again with the fence parser's refusals, a line of the
// presented list for space whose class (and warning) fits it. A box line
// binds its ID unless that command can resolve a box by name. This returns
// the argv and the value binding the run to what the chip showed.
func presentRunForTUI(line, space, disk, boxID, class string, warning []string) (tui.PresentDecision, error) {
	argv, ok := markdownview.CommandArgv(line)
	if !ok {
		return tui.PresentDecision{}, errors.New("the line holds characters a chip never runs")
	}
	p, err := presentArgv(newClientRootCmd(), argv, space)
	if err != nil {
		return tui.PresentDecision{}, err
	}
	if !lineClassFits(p, class, warning) {
		return tui.PresentDecision{}, errors.New("the chip's class does not fit its command")
	}
	if byName := canPresentBoxByName(p.method) && boxID == ""; (p.box != "") != (boxID != "") && !byName {
		return tui.PresentDecision{}, errors.New("the chip showed no box ID")
	}
	claim := presentClaim{Class: class, Space: space, DiskID: disk, BoxID: boxID, Warning: warning}
	if p.other {
		claim.Space, claim.Source = p.space, space
	}
	var detail []string
	if p.method == "box.cp" && p.args[1] != "-" {
		e, err := resolveCPDestination(p)
		if err != nil {
			return tui.PresentDecision{}, err
		}
		if e.Kind == "refuse" {
			return tui.PresentDecision{}, errors.New(e.Reason)
		}
		claim.Dest, claim.DestKind = e.Path, e.Kind
		detail = []string{cpEffectWords(e, p)}
	}
	if _, err := decodePresent(claim.encode()); err != nil {
		return tui.PresentDecision{}, err
	}
	// The flag as the CLI reads it: -f --force=false is unforced, --force=1
	// forced.
	asks := p.method == "box.recreate" && !flagOn(p.flags, "force")
	return tui.PresentDecision{Argv: argv, Env: presentEnv + "=" + claim.encode(), Box: p.box, AsksAgain: asks, Detail: detail, Space: p.space, Live: liveLines[p.method]}, nil
}

// resolveCPDestination is what box cp's destination would receive now, as
// the copy itself decides it (boxexport.Resolve), from this process's
// working directory: the tab a chip opens runs there.
func resolveCPDestination(p presentedLine) (boxexport.Effect, error) {
	source, err := parseBoxFilesSource(p.args[0])
	if err != nil {
		return boxexport.Effect{}, err
	}
	destination, err := expandCopyDestination(p.args[1])
	if err != nil {
		return boxexport.Effect{}, err
	}
	return boxexport.Resolve(destination, boxexport.Options{Overwrite: flagOn(p.flags, "overwrite"), Contents: path.Base(source.Source) == "."}, path.Base(source.Source))
}

// cpEffectWords is the popup's sentence for a box cp's resolved effect, on
// the path the copy publishes. A named source's kind (file or directory) is
// known only once it is read, so an effect that depends on it says so.
func cpEffectWords(e boxexport.Effect, p presentedLine) string {
	overwrite := flagOn(p.flags, "overwrite")
	source, _ := parseBoxFilesSource(p.args[0])
	contents := path.Base(source.Source) == "."
	switch {
	case e.Kind == "create":
		return "Creates " + e.Path + "."
	case e.Kind == "merge" && contents && overwrite:
		return "Merges into the existing directory " + e.Path + " and may replace existing regular files there."
	case e.Kind == "merge" && contents:
		return "Merges into the existing directory " + e.Path + "; an existing file of the same name stops the copy."
	case e.Kind == "merge" && overwrite:
		return "If the source is a directory, merges into the existing directory " + e.Path + " and may replace existing regular files there; a file is refused."
	case e.Kind == "merge":
		return "If the source is a directory, merges into the existing directory " + e.Path + " (an existing file of the same name stops the copy); a file is refused."
	case e.Kind == "replace":
		return "If the source is a file, replaces the regular file " + e.Path + " (--overwrite); a directory is refused."
	}
	return e.Reason
}

// checkPresentedCPDestination refuses a chip's box cp whose destination
// would now receive the files differently from what the popup named.
func checkPresentedCPDestination(destination string, o boxexport.Options, child string) error {
	if presented == nil || presented.Dest == "" {
		return nil
	}
	e, err := boxexport.Resolve(destination, o, child)
	if err != nil {
		return err
	}
	if e.Path != presented.Dest || e.Kind != presented.DestKind {
		return asUserError(fmt.Errorf("%s changed since you confirmed (it would now: %s). Nothing was copied; click the chip again", presented.Dest, e.Kind))
	}
	return nil
}

// checkPresentedCommand refuses, before anything is sent, a chip-started
// process whose command is not a line of the fixed list.
func checkPresentedCommand(root *cobra.Command, argv []string) error {
	if presented == nil {
		return nil
	}
	p, err := presentArgv(root, argv, presented.sourceSpace())
	if err == nil && !lineClassFits(p, presented.Class, presented.Warning) {
		err = errors.New("the chip's class does not fit its command")
	}
	if err != nil {
		return asUserError(fmt.Errorf("%w; nothing was run", err))
	}
	return nil
}

// presentRequest marks a request sent by a chip-started process and checks
// what the host can already see: the space and the disk the chip showed.
func presentRequest(req *controller.Request, target controllerTarget) error {
	if presented == nil {
		return nil
	}
	if slices.Contains(presented.Warning, warnHostWideRead) || slices.Contains(presented.Warning, warnSpaceStop) {
		// A host command: it runs with the host's authority and binds
		// nothing in any controller (space stop checks its disk itself).
		return nil
	}
	switch {
	case target.Operator:
		return asUserError(errors.New("a chip runs only from a host TUI; nothing was run"))
	case target.Space != presented.Space:
		return asUserError(fmt.Errorf("a chip runs commands of space %s only; nothing was run", presented.Space))
	case target.DiskID != presented.DiskID:
		return asUserError(fmt.Errorf("space %s is not on the disk the chip showed; nothing was run", target.Space))
	}
	req.Present = &controller.Present{Class: presented.Class, DiskID: presented.DiskID, BoxID: presented.BoxID, Warning: presented.Warning}
	return nil
}

// admitPresentedRequest is the worker's check at request admission, before
// the operation runs: a line of the fixed list, on this disk, with the box
// ID a box line needs. Authorize has already applied the operator rules.
func admitPresentedRequest(req controller.Request, disk string) error {
	p := req.Present
	if p == nil {
		return nil
	}
	if req.Method == "box.files.export" {
		// A chip's box cp: its line was checked by the host; here the class,
		// the disk and the box the export must be.
		// another space adds other-space on top of the copy's own word.
		own, _ := withoutOther(p.Warning)
		ok := p.Class == controller.PresentConfirm && len(own) == 1 && (own[0] == warnHostFile || own[0] == warnHostStdout)
		switch {
		case !ok:
			return asUserError(errors.New("the chip's class does not fit its command; nothing was copied"))
		case p.DiskID != disk:
			return asUserError(fmt.Errorf("space %s is not on the disk the chip showed; nothing was copied", req.Space))
		case p.BoxID == "":
			return asUserError(errors.New("the chip showed no box ID; nothing was copied"))
		}
		return nil
	}
	if err := checkRunLine(req.Method, req.Flags, req.Args, req.Dash); err != nil {
		return asUserError(fmt.Errorf("%w; nothing was run", err))
	}
	if !classFits(req.Method, p.Class, p.Warning) {
		return asUserError(errors.New("the chip's class does not fit its command; nothing was run"))
	}
	if p.DiskID != disk {
		return asUserError(fmt.Errorf("space %s is not on the disk the chip showed; nothing was run", req.Space))
	}
	if runLines[req.Method].box && p.BoxID == "" && !canPresentBoxByName(req.Method) {
		return asUserError(errors.New("the chip showed no box ID; nothing was run"))
	}
	return nil
}

type controllerPresentKey struct{}

func withPresentedRequest(ctx context.Context, p *controller.Present) context.Context {
	if p == nil {
		return ctx
	}
	return context.WithValue(ctx, controllerPresentKey{}, p)
}

// presentedRequest is the chip claim of the request this worker serves.
func presentedRequest(ctx context.Context) *controller.Present {
	p, _ := ctx.Value(controllerPresentKey{}).(*controller.Present)
	return p
}

// runTarget is the controller's verdict on one box for a chip: its
// declaration ID, why exec there is not one click ("" when it is), and the
// facts a Confirm's warning is made of (presentWarning).
type runTarget struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Running: the container runs. Privileged: declared privileged or a
	// running privileged runtime. DeclaredPrivileged: the declaration alone,
	// which a recreate launches. Unverified: a running runtime that is
	// not positively confined. Server: the space's chat server.
	// Ephemeral: its /workdir is VM-local.
	Running            bool `json:"running,omitempty"`
	Privileged         bool `json:"privileged,omitempty"`
	DeclaredPrivileged bool `json:"declared_privileged,omitempty"`
	Unverified         bool `json:"unverified,omitempty"`
	Server             bool `json:"server,omitempty"`
	Ephemeral          bool `json:"ephemeral,omitempty"`
	// Continuable: a running privileged launch on the current endpoint
	// protocol, which an operator may restart (currentPrivilegedLaunch).
	Continuable     bool   `json:"continuable,omitempty"`
	ChatDeclared    *bool  `json:"chat_declared,omitempty"`
	ChatEnrollReady bool   `json:"chat_enroll_ready,omitempty"`
	ChatEnrollCause string `json:"chat_enroll_cause,omitempty"`
	// ChatMove is the one remedy when this declaration is the old server box
	// of a room that still has to move: only its stop and named reads stay.
	ChatMove string `json:"chat_move,omitempty"`
	// container is the inspected container's ID ("" when there is none),
	// for the worker's own checks; never sent to a view.
	container string
}

// Reasons a box is not a one-click exec target. The chip shows each in its
// own words; admission refuses with the same cause.
const (
	runMissing    = "missing"
	runNoID       = "no-id"
	runStopped    = "stopped"
	runPrivileged = "privileged"
	runUnverified = "unverified"
	runServer     = "chat-server"
)

// verdictRunTarget decides one box from the same evidence exec admission
// reads: its declaration, the inspected container (nil when there is none)
// and the chat room's server reservation, role label and protected mounts.
func verdictRunTarget(box boxstate.Box, room *managedchat.Room, details *container.Details) runTarget {
	t := runTarget{Name: box.Name}
	if box.Declaration != boxstate.DeclarationDeclared || box.Config == nil {
		t.Reason = runMissing
		return t
	}
	t.ID = box.Config.ID
	t.Running = details != nil && details.Running
	t.Server = protectedManagedServerTarget(room, box.Name, details)
	t.Privileged = box.Config.Privileged
	t.DeclaredPrivileged = box.Config.Privileged
	t.Ephemeral = !box.Config.Workdir.IsHost()
	if details != nil {
		t.container = details.ID
		// Verification is its own fact, straight from the classifier: a
		// privileged signal never stands in for a known mode. A stopped
		// container is classified too: starting it launches what it was
		// created as, whatever the declaration says now.
		evidence := classifyRuntimeFn(details)
		t.Privileged = t.Privileged || evidence.AnyPrivileged
		t.Unverified = evidence.Mode == agentbox.RuntimeModeUnknown
		t.Continuable = t.Running && evidence.Mode == agentbox.RuntimeModePrivileged && evidence.Protocol == boxendpoint.ProtocolVersion
	}
	// Liveness first, then verification: a stopped box or an unverified
	// runtime is no exec target of either class.
	switch {
	case t.ID == "":
		t.Reason = runNoID
	case !t.Running:
		t.Reason = runStopped
	case t.Unverified:
		t.Reason = runUnverified
	case t.Server:
		t.Reason = runServer
	case t.Privileged:
		t.Reason = runPrivileged
	}
	return t
}

// classifyRuntimeFn is agentbox.ClassifyRuntime; tests replace it.
var classifyRuntimeFn = agentbox.ClassifyRuntime

// oldChatServerRemedy is the one remedy for the exact declaration a room
// reserves as its server while that room still has to move, or "" for any
// other box, including one with the same argv.
func oldChatServerRemedy(space string, store managedchat.Store, room *managedchat.Room, cfg *agentbox.Config) string {
	if room == nil || cfg == nil || cfg.Name != room.Server.Name || cfg.ID != room.Server.ID {
		return ""
	}
	if err := requireServiceChatRoom(space, store, room); errors.Is(err, legacychat.ErrRoom) {
		return err.Error()
	}
	return ""
}

// observeRunTargetsFn reads the verdicts of names in space, in order; tests
// replace it.
var observeRunTargetsFn = observeRunTargets

// observeRunTargets reads the boxes once (one inventory), the room's server
// reservation once, and inspects each existing container.
func observeRunTargets(ctx context.Context, space string, names []string) ([]runTarget, error) {
	boxes, err := newBoxStateResolver().ResolveNamed(ctx, space, names, boxstate.RuntimeInventory)
	if err != nil {
		return nil, err
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return nil, err
	}
	room, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot read the space's chat server reservation: %w", err)
	}
	runtime := container.New(space)
	out := make([]runTarget, 0, len(boxes))
	for _, box := range boxes {
		var details *container.Details
		if box.Container != nil {
			if details, err = runtime.Inspect(ctx, box.Name); err != nil {
				return nil, err
			}
		}
		target := verdictRunTarget(box, room, details)
		target.ChatMove = oldChatServerRemedy(space, store, room, box.Config)
		if room != nil && room.Schema == managedchat.LiveAccessRoomSchema && box.Config != nil && !target.Server {
			if declared, err := agentbox.DeclaresChat(box.Config); err == nil {
				target.ChatDeclared = &declared
				if declared {
					if details != nil && box.Container != nil && details.ID != box.Container.ID && shortID(details.ID) != box.Container.ID {
						target.ChatEnrollCause = enrollReviewChanged().Error()
					} else if details != nil && box.Container != nil {
						copy := *box.Config
						if err := agentbox.VerifyChatRuntime(&copy, details); err != nil {
							target.ChatEnrollCause = err.Error()
						} else if !copy.FixedChatInstalled() {
							target.ChatEnrollCause = agentbox.StartRecreateError(&copy, "the box lacks the current chat allocation").Error()
						} else {
							target.ChatEnrollReady = true
						}
					} else {
						target.ChatEnrollReady = box.Runtime == boxstate.RuntimeMissing && box.Container == nil
						if !target.ChatEnrollReady {
							target.ChatEnrollCause = fmt.Sprintf("box %s runtime could not be verified; run yoloctl box inspect %s --space %s", box.Name, box.Name, box.Space)
						}
					}
				}
			} else {
				target.ChatEnrollCause = err.Error()
			}
		}
		out = append(out, target)
	}
	return out, nil
}

// validatePresentedBox runs under the native lock, before exec chooses its
// endpoint or any other line's first effect: the box is the one the chip
// showed. A Run exec must still be a one-click target; a Confirm must lose
// exactly what the person confirmed, made again from what is read here
// with the command's own flags, else nothing happens and the person decides
// again.
func validatePresentedBox(cmd *cobra.Command, space, name string, p *controller.Present) error {
	_, err := checkPresentedBox(cmd, space, name, p)
	return err
}

// checkPresentedBox is validatePresentedBox, also returning the verdict it
// read.
func checkPresentedBox(cmd *cobra.Command, space, name string, p *controller.Present) (runTarget, error) {
	method := commandMethod(cmd)
	targets, err := observeRunTargetsFn(cmd.Context(), space, []string{name})
	if err != nil {
		return runTarget{}, err
	}
	if len(targets) != 1 {
		return runTarget{}, errors.New("the box's verdict is unavailable; nothing was run")
	}
	t := targets[0]
	flags := map[string][]string{}
	for flag := range runLines[method].flags {
		if f := cmd.Flags().Lookup(flag); f != nil && f.Changed {
			flags[flag] = []string{f.Value.String()}
		}
	}
	switch {
	case method == "box.attach":
		err := presentedRunRefusal(space, method, flags, t, p.BoxID)
		if p.Class == controller.PresentConfirm {
			err = presentedConfirmRefusal(space, method, flags, t, p)
		}
		if err == nil {
			err = presentedAttachRefusal(space+"/"+t.Name, t)
		}
		return t, asUserError(err)
	case p.Class == controller.PresentRun && method == "box.exec":
		return t, asUserError(presentedExecRefusal(space, t, p.BoxID))
	case p.Class == controller.PresentRun:
		return t, asUserError(presentedRunRefusal(space, method, flags, t, p.BoxID))
	}
	return t, asUserError(presentedConfirmRefusal(space, method, flags, t, p))
}

// checkPresentedSettled is checkPresentedBox where no lock is held: the
// verdict pairs a declaration with a container inspected by name after it,
// so a second read must find the same pair before either is trusted.
func checkPresentedSettled(cmd *cobra.Command, space, name string, p *controller.Present) (runTarget, error) {
	first, err := checkPresentedBox(cmd, space, name, p)
	if err != nil {
		return first, err
	}
	second, err := checkPresentedBox(cmd, space, name, p)
	if err == nil && second.container != first.container {
		err = asUserError(fmt.Errorf("%s/%s changed while it was checked. Nothing was run; click the chip again", space, name))
	}
	return second, err
}

// checkPresentedFastAttach checks a chip's attach that joins a live holder
// without the lock: against the chip, as the busy stop is checked.
func checkPresentedFastAttach(cmd *cobra.Command, space, name string) error {
	p := presentedRequest(cmd.Context())
	if p == nil {
		return nil
	}
	_, err := checkPresentedSettled(cmd, space, name, p)
	return err
}

// presentedAttachRefusal is why a chip's attach does not join t, or nil: a
// chip joins only a box that is running, confined and ordinary when checked.
func presentedAttachRefusal(where string, t runTarget) error {
	switch {
	case !t.Running:
		return fmt.Errorf("%s is not running; a chip attaches only to a running box. Nothing was run", where)
	case t.Server:
		return fmt.Errorf("%s is the space's chat server; a chip does not attach there. Nothing was run", where)
	case t.Privileged:
		return fmt.Errorf("%s is a privileged box; a chip does not attach there. Nothing was run", where)
	case t.Unverified:
		return fmt.Errorf("%s's runtime cannot be verified as confined. Nothing was run", where)
	}
	return nil
}

// checkPresentedStopDisk compares the target's locked bootstrap with the
// disk the stop card showed.
func checkPresentedStopDisk(space, disk string) error {
	if presented != nil && disk != presented.DiskID {
		return asUserError(fmt.Errorf("Space %[1]s is now on a different disk. Nothing was stopped. If you want to stop the space now named %[1]s, run yoloctl space stop %[1]s on the host.", space)) //nolint:staticcheck // shown to the person as approved
	}
	return nil
}

// checkPresentedSpaceDisk checks the disk before opening a presented view.
func checkPresentedSpaceDisk(space, nothing string) error {
	boot, err := loadSpaceBootstrapFn(space)
	if err != nil {
		return err
	}
	if boot.DiskID != presented.DiskID {
		return asUserError(fmt.Errorf("space %s is not on the disk the chip showed. %s; click the chip again", space, nothing))
	}
	return nil
}

// loadSpaceBootstrapFn is spaceconfig.LoadBootstrap; tests replace it.
var loadSpaceBootstrapFn = spaceconfig.LoadBootstrap

// presentedBesideSteps binds a presented stop beside a running operation,
// which holds no lock, to the container its check read: the stop's
// selection of the box must find that container (or none), never a
// replacement made in between. Only that first read is bound; the stop's
// final observation reports whatever the box shows then, as for any stop.
func presentedBesideSteps(steps besideSteps, space, name, container string) besideSteps {
	read, selected := steps.read, false
	steps.read = func(ctx context.Context) (boxTarget, error) {
		got, err := read(ctx)
		if selected {
			return got, err
		}
		selected = true
		if err == nil && !got.Absent && got.ID != container {
			return boxTarget{}, asUserError(fmt.Errorf("%s/%s's container changed since the chip's box was checked. Nothing was stopped", space, name))
		}
		return got, err
	}
	return steps
}

// presentedConfirmRefusal is why a confirmed line does not run on t, or
// nil: another box, a stopped or unverified exec target, or losses that are
// no longer the ones the popup named.
func presentedConfirmRefusal(space, method string, flags map[string][]string, t runTarget, p *controller.Present) error {
	where := space + "/" + t.Name
	if err := presentedBoxIdentityRefusal(where, method, t, p.BoxID); err != nil {
		return err
	}
	switch {
	case method == "box.exec" && !t.Running:
		return fmt.Errorf("%s is not running. Nothing was run", where)
	case (method == "box.exec" || launches(method)) && t.Unverified:
		return fmt.Errorf("%s's runtime cannot be verified now. Nothing was run", where)
	}
	if base, _ := withoutOther(p.Warning); !slices.Equal(presentWarning(method, flags, t), base) {
		now := presentWarning(method, flags, t)
		return fmt.Errorf("%s changed since you confirmed: %s. Nothing was run or removed; click the chip again to decide on what it would do now", where, warningChange(base, now))
	}
	return nil
}

// presentedRunRefusal is why a one-click start, stop or restart does not
// run on t, or nil: another box, or one that now asks first.
func presentedRunRefusal(space, method string, flags map[string][]string, t runTarget, shown string) error {
	where := space + "/" + t.Name
	if err := presentedBoxIdentityRefusal(where, method, t, shown); err != nil {
		return err
	}
	if launches(method) && t.Unverified {
		return fmt.Errorf("%s's runtime cannot be verified now. Nothing was run", where)
	}
	if now := presentWarning(method, flags, t); len(now) > 0 {
		words := make([]string, len(now))
		for i, w := range now {
			words[i] = warningWords[w]
		}
		return fmt.Errorf("%s now needs your confirmation first (%s). Nothing was run; click the chip again", where, strings.Join(words, ", "))
	}
	return nil
}

// A lifecycle card drawn without an ID resolves its box by name at admission.
// Cards that showed an ID keep that declaration binding.
func presentedBoxIdentityRefusal(where, method string, t runTarget, shown string) error {
	switch {
	case t.Reason == runMissing:
		return fmt.Errorf("%s no longer exists. Nothing was run", where)
	case shown == "" && canPresentBoxByName(method):
		return nil
	case t.ID == "":
		return fmt.Errorf("%s has no declaration ID now, so it is not the box the chip showed (%s). Nothing was run", where, shortBoxID(shown))
	case t.ID != shown:
		return fmt.Errorf("%s is not the box the chip showed (%s; now %s). Nothing was run", where, shortBoxID(shown), shortBoxID(t.ID))
	}
	return nil
}

// warningWords names each loss token in a refusal.
var warningWords = map[string]string{
	warnContainer: "its container", warnDeclaration: "its declaration and chat membership", warnCache: "its separate cache",
	warnBoxData:   "its persistent data folders",
	warnEphemeral: "its VM-local /workdir (no host copy)", warnContainerFiles: "files inside the container and running sessions",
	warnPrivileged: "a privileged box", warnServer: "the chat server",
	warnPrivilegedStart: "starting a privileged box", warnServerLifecycle: "the chat server",
	warnHostWideRead: "every space on this host", warnSpaceStop: "stopping the whole space",
	warnHostFile: "writing files on this host", warnHostStdout: "printing a tar stream",
	warnOtherSpace: "another space",
}

// warningChange says how the losses changed, in plain words.
func warningChange(was, now []string) string {
	var added, gone []string
	for _, w := range now {
		if !slices.Contains(was, w) {
			added = append(added, warningWords[w])
		}
	}
	for _, w := range was {
		if !slices.Contains(now, w) {
			gone = append(gone, warningWords[w])
		}
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, "now also "+strings.Join(added, ", "))
	}
	if len(gone) > 0 {
		parts = append(parts, "no longer "+strings.Join(gone, ", "))
	}
	return strings.Join(parts, "; ")
}

// presentedExecRefusal is the refusal for a box that is not the one the
// chip showed or no longer a one-click target, in one sentence per cause.
func presentedExecRefusal(space string, t runTarget, shown string) error {
	where := space + "/" + t.Name
	switch {
	case t.Reason == runMissing:
		return fmt.Errorf("%s no longer exists. Nothing was run", where)
	case t.Reason == runNoID:
		return fmt.Errorf("%s has no declaration ID now, so it is not the box the chip showed (%s). Nothing was run", where, shortBoxID(shown))
	case t.ID != shown:
		return fmt.Errorf("%s is not the box the chip showed (%s; now %s). Nothing was run", where, shortBoxID(shown), shortBoxID(t.ID))
	case t.Reason == runServer:
		return fmt.Errorf("%s is the space's chat server; a chip cannot run commands there. Nothing was run", where)
	case t.Reason == runPrivileged:
		return fmt.Errorf("%s is now a privileged box; exec there needs your confirmation. Nothing was run", where)
	case t.Reason == runUnverified:
		return fmt.Errorf("%s's runtime cannot be verified as confined. Nothing was run", where)
	}
	return nil // a stopped box is refused by exec's own check
}

func shortBoxID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// runTargetBatch is the most names one box.run-target read takes; a view
// with more asks in several reads.
const runTargetBatch = 64

// runTargetReply is box.run-target's answer: the disk that answered and a
// verdict for each named box, in order.
type runTargetReply struct {
	DiskID string      `json:"disk_id"`
	Boxes  []runTarget `json:"boxes"`
}

// runControllerRunTarget serves box.run-target, the host-only read a host
// TUI's chat and Follow views use to draw a Run chip. Zero names answer the
// disk alone (a box list chip).
func runControllerRunTarget(ctx context.Context, req controller.Request, disk string, out io.Writer) (bool, error) {
	if req.Method != "box.run-target" {
		return false, nil
	}
	if !currentControllerPrincipal(ctx).Admin() || len(req.Flags) != 0 || req.Dash != -1 || req.Terminal || req.View || req.Session != nil || req.Present != nil || len(req.Args) > runTargetBatch {
		return true, errors.New("box run-target takes only box names")
	}
	for _, name := range req.Args {
		if err := layout.ValidateName("agentbox", name); err != nil {
			return true, err
		}
	}
	reply := runTargetReply{DiskID: disk, Boxes: []runTarget{}}
	if len(req.Args) > 0 {
		targets, err := observeRunTargetsFn(ctx, req.Space, req.Args)
		if err != nil {
			return true, err
		}
		reply.Boxes = targets
	}
	return true, json.NewEncoder(out).Encode(reply)
}
