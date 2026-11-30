package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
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
		c.BoxID != "" && layout.ValidateIdentity(c.BoxID) != nil || !validWarning(c.Class, c.Warning) {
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
		flags: map[string]bool{"space": true, "json": true, "running": true, "runtime": true, "state": true, "workdir": true},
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
	// The named reads are one click on any declared box with an ID; each
	// is checked where it reads (runPresentedRead).
	"box.logs": {flags: map[string]bool{"space": true, "follow": true}, args: oneBox, box: true},
}

// readLines are the named reads: they take no lock, so a chip's read is
// checked around the read itself.
var readLines = map[string]bool{"box.logs": true}

// lifecycleLines are the lines whose class comes from presentWarning on
// any target, stopped or running: one click when it names nothing.
var lifecycleLines = map[string]bool{"box.start": true, "box.stop": true, "box.restart": true}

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
}

// The losses a Confirm popup names, as tokens: presentWarning makes them
// from what the controller reads about the box, the TUI draws them, and the
// worker makes them again under the lock and refuses when they differ.
const (
	warnContainer      = "container"         // destroy: the container and its VM-local runtime
	warnDeclaration    = "declaration"       // destroy: the declaration and the box's chat membership
	warnCache          = "cache"             // destroy, recreate --clear-cache, cache clear: the separate cache
	warnEphemeral      = "ephemeral-workdir" // destroy --force: a VM-local /workdir
	warnContainerFiles = "container-files"   // recreate: files outside the binds, and running sessions
	warnPrivileged     = "privileged"        // exec: a privileged box, access to root in the space VM
	warnServer         = "chat-server"       // exec: the space's chat server
	// start, restart: a stopped privileged box is launched, which only the
	// host does (AGENTS.md); a running one is restarted as an operator may.
	warnPrivilegedStart = "privileged-start"
	// start, restart: the space's chat server box, which the tab may then
	// attach to.
	warnServerLifecycle = "chat-server-lifecycle"
)

var knownWarnings = map[string]bool{warnContainer: true, warnDeclaration: true, warnCache: true, warnEphemeral: true,
	warnContainerFiles: true, warnPrivileged: true, warnServer: true, warnPrivilegedStart: true, warnServerLifecycle: true}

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
		out = append(out, warnContainer, warnCache)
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
	case "box.cache.clear":
		out = append(out, warnCache)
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
	box    string // "" for a space-wide line
	line   runLine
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
	if spaces := flags["space"]; sourceSpace == "" || len(spaces) == 0 || spaces[len(spaces)-1] != sourceSpace {
		return presentedLine{}, errors.New("a chip runs commands of its own space only")
	}
	p := presentedLine{method: method, flags: flags, line: runLines[method]}
	if p.line.box {
		p.box = args[0]
	}
	return p, nil
}

// runArgv is the Run line a pinned argv is, with its box ("" for a
// space-wide line), or why it is not one: a line that always asks first is
// never one click.
func runArgv(root *cobra.Command, argv []string, sourceSpace string) (box string, err error) {
	p, err := presentArgv(root, argv, sourceSpace)
	if err != nil {
		return "", err
	}
	if p.line.confirm {
		return "", fmt.Errorf("%s always asks first", strings.ReplaceAll(p.method, ".", " "))
	}
	return p.box, nil
}

// classFits reports whether class (with its warning) is one a line of
// method can have: box list is Run, box exec Run or a Confirm warning about
// the chat server or a privileged box, the others Confirm. The exact
// warning is checked against the box under the lock.
func classFits(method, class string, warning []string) bool {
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

// presentRunForTUI is the host TUI's own decision on a chip's activation:
// the line parsed again with the fence parser's refusals, a line of the
// presented list for space whose class (and warning) fits it, a box ID
// exactly when the line names a box. It returns the argv and the value
// binding the run to what the chip showed.
func presentRunForTUI(line, space, disk, boxID, class string, warning []string) (tui.PresentDecision, error) {
	argv, ok := markdownview.CommandArgv(line)
	if !ok {
		return tui.PresentDecision{}, errors.New("the line holds characters a chip never runs")
	}
	p, err := presentArgv(newClientRootCmd(), argv, space)
	if err != nil {
		return tui.PresentDecision{}, err
	}
	if !classFits(p.method, class, warning) {
		return tui.PresentDecision{}, errors.New("the chip's class does not fit its command")
	}
	if (p.box != "") != (boxID != "") {
		return tui.PresentDecision{}, errors.New("the chip showed no box ID")
	}
	claim := presentClaim{Class: class, Space: space, DiskID: disk, BoxID: boxID, Warning: warning}
	if _, err := decodePresent(claim.encode()); err != nil {
		return tui.PresentDecision{}, err
	}
	// The flag as the CLI reads it: -f --force=false is unforced, --force=1
	// forced.
	asks := p.method == "box.recreate" && !flagOn(p.flags, "force")
	return tui.PresentDecision{Argv: argv, Env: presentEnv + "=" + claim.encode(), Box: p.box, AsksAgain: asks}, nil
}

// checkPresentedCommand refuses, before anything is sent, a chip-started
// process whose command is not a line of the fixed list.
func checkPresentedCommand(root *cobra.Command, argv []string) error {
	if presented == nil {
		return nil
	}
	p, err := presentArgv(root, argv, presented.Space)
	if err == nil && !classFits(p.method, presented.Class, presented.Warning) {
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
	if err := checkRunLine(req.Method, req.Flags, req.Args, req.Dash); err != nil {
		return asUserError(fmt.Errorf("%w; nothing was run", err))
	}
	if !classFits(req.Method, p.Class, p.Warning) {
		return asUserError(errors.New("the chip's class does not fit its command; nothing was run"))
	}
	if p.DiskID != disk {
		return asUserError(fmt.Errorf("space %s is not on the disk the chip showed; nothing was run", req.Space))
	}
	if runLines[req.Method].box && p.BoxID == "" {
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
	// running privileged runtime. Unverified: a running runtime that is
	// not positively confined. Server: the space's chat server.
	// Ephemeral: its /workdir is VM-local.
	Running    bool `json:"running,omitempty"`
	Privileged bool `json:"privileged,omitempty"`
	Unverified bool `json:"unverified,omitempty"`
	Server     bool `json:"server,omitempty"`
	Ephemeral  bool `json:"ephemeral,omitempty"`
	// Continuable: a running privileged launch on the current endpoint
	// protocol, which an operator may restart (currentPrivilegedLaunch).
	Continuable bool `json:"continuable,omitempty"`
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
		out = append(out, verdictRunTarget(box, room, details))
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
	case p.Class == controller.PresentRun && method == "box.exec":
		return t, asUserError(presentedExecRefusal(space, t, p.BoxID))
	case p.Class == controller.PresentRun:
		return t, asUserError(presentedRunRefusal(space, method, flags, t, p.BoxID))
	}
	return t, asUserError(presentedConfirmRefusal(space, method, flags, t, p))
}

// runPresentedRead runs a named read a chip started: box logs, which
// takes no lock. The box must be the one the chip showed, read twice to the
// same declaration and container (checkPresentedSettled); the stream then
// follows that container by its ID for its lifetime. Reads that answer from
// several lookups by name (show, inspect, session) stay Copy.
func runPresentedRead(cmd *cobra.Command, args []string, space string, p *controller.Present, read func(*cobra.Command, []string) error) error {
	before, err := checkPresentedSettled(cmd, space, args[0], p)
	if err != nil {
		return err
	}
	if before.container == "" {
		return asUserError(fmt.Errorf("%s/%s has no container to read logs from. Nothing was read", space, args[0]))
	}
	cmd.SetContext(context.WithValue(cmd.Context(), presentedContainerKey{}, before.container))
	return read(cmd, args)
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

type presentedContainerKey struct{}

// presentedContainer is the container ID a chip's box logs streams, or "".
func presentedContainer(ctx context.Context) string {
	id, _ := ctx.Value(presentedContainerKey{}).(string)
	return id
}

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
	switch {
	case t.Reason == runMissing:
		return fmt.Errorf("%s no longer exists. Nothing was run", where)
	case t.ID == "":
		return fmt.Errorf("%s has no declaration ID now, so it is not the box the chip showed (%s). Nothing was run", where, shortBoxID(p.BoxID))
	case t.ID != p.BoxID:
		return fmt.Errorf("%s is not the box the chip showed (%s; now %s). Nothing was run", where, shortBoxID(p.BoxID), shortBoxID(t.ID))
	case method == "box.exec" && !t.Running:
		return fmt.Errorf("%s is not running. Nothing was run", where)
	case (method == "box.exec" || launches(method)) && t.Unverified:
		return fmt.Errorf("%s's runtime cannot be verified now. Nothing was run", where)
	}
	if now := presentWarning(method, flags, t); !slices.Equal(now, p.Warning) {
		return fmt.Errorf("%s changed since you confirmed: %s. Nothing was run or removed; click the chip again to decide on what it would do now", where, warningChange(p.Warning, now))
	}
	return nil
}

// presentedRunRefusal is why a one-click start, stop or restart does not
// run on t, or nil: another box, or one that now asks first.
func presentedRunRefusal(space, method string, flags map[string][]string, t runTarget, shown string) error {
	where := space + "/" + t.Name
	switch {
	case t.Reason == runMissing:
		return fmt.Errorf("%s no longer exists. Nothing was run", where)
	case t.ID == "":
		return fmt.Errorf("%s has no declaration ID now, so it is not the box the chip showed (%s). Nothing was run", where, shortBoxID(shown))
	case t.ID != shown:
		return fmt.Errorf("%s is not the box the chip showed (%s; now %s). Nothing was run", where, shortBoxID(shown), shortBoxID(t.ID))
	case launches(method) && t.Unverified:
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

// warningWords names each loss token in a refusal.
var warningWords = map[string]string{
	warnContainer: "its container", warnDeclaration: "its declaration and chat membership", warnCache: "its separate cache",
	warnEphemeral: "its VM-local /workdir (no host copy)", warnContainerFiles: "files inside the container and running sessions",
	warnPrivileged: "a privileged box", warnServer: "the chat server",
	warnPrivilegedStart: "starting a privileged box", warnServerLifecycle: "the chat server",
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
