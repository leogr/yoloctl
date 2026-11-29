package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/spf13/cobra"
)

// presentEnv is the value a host TUI sets for one tab it opened from a
// ```yoloctl chip's ▶ Run. It is outside the argv, so no fence can write it,
// and it only adds refusals: a copied or forged value makes the command
// stricter, never stronger.
const presentEnv = "YOLOCTL_PRESENT"

// presentClaim is what the chip showed: the class, the space of the view
// that drew it, that space's disk and, for a box, its declaration ID.
type presentClaim struct {
	Class  string `json:"class"`
	Space  string `json:"space"`
	DiskID string `json:"disk_id"`
	BoxID  string `json:"box_id,omitempty"`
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
	if err := d.Decode(&c); err != nil || d.More() || c.Class != controller.PresentRun ||
		layout.ValidateExistingSpaceName(c.Space) != nil || layout.ValidateIdentity(c.DiskID) != nil ||
		c.BoxID != "" && layout.ValidateIdentity(c.BoxID) != nil {
		return presentClaim{}, errors.New("this tab's chip value is not valid; nothing was run")
	}
	return c, nil
}

func (c presentClaim) encode() string {
	raw, _ := json.Marshal(c)
	return string(raw)
}

// runLine is one line of the fixed one-click list: the flags it accepts and
// the shape of its arguments. Anything else is not one click.
type runLine struct {
	flags map[string]bool
	args  func(args []string, dash int) bool
	box   bool // the first argument is a box the chip must show
}

// runLines is the fixed one-click list of B2b-1: commands a box operator of
// the space could run that remove or replace nothing (box destroy and box
// recreate are operator commands too, and always ask first). The view, the
// TUI and the controller all check this one table.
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

// runArgv is the fixed-list line a pinned argv is, with its box ("" for a
// space-wide line), or why it is not one. sourceSpace is the space of the
// view the card is in: an operator of that space has no authority in
// another.
func runArgv(root *cobra.Command, argv []string, sourceSpace string) (box string, err error) {
	method, flags, args, dash, ok := parseRunLine(root, argv)
	if !ok {
		return "", errors.New("not a command a chip can run")
	}
	if err := checkRunLine(method, flags, args, dash); err != nil {
		return "", err
	}
	if spaces := flags["space"]; sourceSpace == "" || len(spaces) == 0 || spaces[len(spaces)-1] != sourceSpace {
		return "", errors.New("a chip runs commands of its own space only")
	}
	if runLines[method].box {
		box = args[0]
	}
	return box, nil
}

// presentRunForTUI is the host TUI's own decision on a ▶ Run activation:
// the line parsed again with the fence parser's refusals, a line of the
// fixed list for space, a box ID exactly when the line names a box. It
// returns the argv and the value binding the run to what the chip showed.
func presentRunForTUI(line, space, disk, boxID string) ([]string, string, error) {
	argv, ok := markdownview.CommandArgv(line)
	if !ok {
		return nil, "", errors.New("the line holds characters a chip never runs")
	}
	box, err := runArgv(newClientRootCmd(), argv, space)
	if err != nil {
		return nil, "", err
	}
	if (box != "") != (boxID != "") {
		return nil, "", errors.New("the chip showed no box ID")
	}
	claim := presentClaim{Class: controller.PresentRun, Space: space, DiskID: disk, BoxID: boxID}
	if _, err := decodePresent(claim.encode()); err != nil {
		return nil, "", err
	}
	return argv, presentEnv + "=" + claim.encode(), nil
}

// checkPresentedCommand refuses, before anything is sent, a chip-started
// process whose command is not a line of the fixed list.
func checkPresentedCommand(root *cobra.Command, argv []string) error {
	if presented == nil {
		return nil
	}
	if _, err := runArgv(root, argv, presented.Space); err != nil {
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
	req.Present = &controller.Present{Class: presented.Class, DiskID: presented.DiskID, BoxID: presented.BoxID}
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

// runTarget is the controller's verdict on one box for a Run chip: its
// declaration ID and why exec there is not one click ("" when it is).
type runTarget struct {
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"`
	Reason string `json:"reason,omitempty"`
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
	switch {
	case t.ID == "":
		t.Reason = runNoID
	case protectedManagedServerTarget(room, box.Name, details):
		t.Reason = runServer
	case box.Config.Privileged:
		t.Reason = runPrivileged
	case details == nil || !details.Running:
		t.Reason = runStopped
	default:
		evidence := agentbox.ClassifyRuntime(details)
		if evidence.AnyPrivileged {
			t.Reason = runPrivileged
		} else if evidence.Mode == agentbox.RuntimeModeUnknown {
			t.Reason = runUnverified
		}
	}
	return t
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
		out = append(out, verdictRunTarget(box, room, details))
	}
	return out, nil
}

// validatePresentedExec runs under the native lock, before the endpoint is
// chosen: the box is the one the chip showed and still a one-click target.
func validatePresentedExec(ctx context.Context, space, name string, p *controller.Present) error {
	targets, err := observeRunTargetsFn(ctx, space, []string{name})
	if err != nil {
		return err
	}
	if len(targets) != 1 {
		return errors.New("the box's verdict is unavailable; nothing was run")
	}
	return asUserError(presentedExecRefusal(space, targets[0], p.BoxID))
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
