package main

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/spf13/cobra"
)

const (
	testDisk  = "0123456789abcdef0123456789abcdef"
	testBoxID = "4f2a91c0aaaaaaaaaaaaaaaaaaaaaaaa"
	otherID   = "7c1e0b55bbbbbbbbbbbbbbbbbbbbbbbb"
)

// The fixed one-click list, read from the running command tree.
func TestRunArgvIsTheFixedList(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct {
		line, box string
		run       bool
	}{
		{"box exec review --space dev -- git status --short", "review", true},
		{"box exec --space dev review -- git status", "review", true},
		{"box exec review --space=dev -- bash", "review", true},
		{"box list --space dev", "", true},
		{"box ls --space dev --json --running", "", true},
		{"box list --space dev --state running --workdir /project", "", true},
		{"box list --space dev --workdir ~/project", "", false},
		{"box list --space dev --workdir project", "", false},
		{"box list --space dev --workdir /project/../etc", "", false},
		{"box list --space dev --all-spaces", "", false},
		{"box list --all-spaces", "", false},
		{"box list --space prod", "", false},
		{"box list", "", false},
		{"box exec review --space dev git status", "", false},
		{"box exec review --space dev --", "", false},
		{"box exec review other --space dev -- ls", "", false},
		{"box exec review --space prod -- ls", "", false},
		{"box exec review --space dev --help -- ls", "", false},
		{"box exec review --space dev --bogus -- ls", "", false},
		{"box destroy review --space dev", "", false},
		{"box recreate review --space dev", "", false},
		{"box copy review other --space dev", "", false},
		{"box reconcile review --space dev", "", false},
		{"space list", "", false},
		{"follow --space dev -- /p/notes.md", "", false},
	} {
		box, err := runArgv(root, strings.Fields(tc.line), "dev")
		if (err == nil) != tc.run || box != tc.box {
			t.Errorf("%q: box %q, err %v; want run=%v box %q", tc.line, box, err, tc.run, tc.box)
		}
	}
}

func TestPresentValueIsReadOnceAndRemoved(t *testing.T) {
	t.Cleanup(func() { presented = nil })
	good := presentClaim{Class: controller.PresentRun, Space: "dev", DiskID: testDisk, BoxID: testBoxID}
	t.Setenv(presentEnv, good.encode())
	if err := claimPresent(); err != nil || presented == nil || !reflect.DeepEqual(*presented, good) {
		t.Fatal("claim", err, presented)
	}
	if _, set := os.LookupEnv(presentEnv); set {
		t.Fatal("the value stayed for programs this process starts")
	}
	for _, bad := range []string{
		"", "{}", "not json",
		`{"class":"confirm","space":"dev","disk_id":"` + testDisk + `"}`,
		`{"class":"run","space":"dev","disk_id":"short"}`,
		`{"class":"run","space":"dev","disk_id":"` + testDisk + `","extra":1}`,
		`{"class":"run","space":"dev","disk_id":"` + testDisk + `"} {}`,
		`{"class":"run","space":"Bad Space","disk_id":"` + testDisk + `"}`,
	} {
		presented = nil
		t.Setenv(presentEnv, bad)
		if err := claimPresent(); err == nil || presented != nil {
			t.Errorf("%q was accepted", bad)
		}
		if _, set := os.LookupEnv(presentEnv); set {
			t.Errorf("%q stayed in the environment", bad)
		}
	}
}

func TestChipProcessRunsOnlyAListedCommand(t *testing.T) {
	t.Cleanup(func() { presented = nil })
	root := newClientRootCmd()
	presented = &presentClaim{Class: controller.PresentRun, Space: "dev", DiskID: testDisk}
	for _, line := range []string{"follow --space dev -- /p/a.md", "box destroy review --space dev", "box list --space prod", "space list"} {
		if err := checkPresentedCommand(root, strings.Fields(line)); err == nil || !strings.Contains(err.Error(), "nothing was run") {
			t.Errorf("%q: %v", line, err)
		}
	}
	if err := checkPresentedCommand(root, strings.Fields("box list --space dev")); err != nil {
		t.Fatal(err)
	}
	presented = nil
	if err := checkPresentedCommand(root, strings.Fields("box destroy review --space dev")); err != nil {
		t.Fatal("a typed command was restricted", err)
	}
}

func TestPresentRequestCarriesTheChipAndChecksTheHost(t *testing.T) {
	t.Cleanup(func() { presented = nil })
	presented = &presentClaim{Class: controller.PresentRun, Space: "dev", DiskID: testDisk, BoxID: testBoxID}
	for _, tc := range []struct {
		target controllerTarget
		want   string
	}{
		{controllerTarget{Space: "dev", DiskID: testDisk, Operator: true}, "host TUI"},
		{controllerTarget{Space: "prod", DiskID: testDisk}, "space dev only"},
		{controllerTarget{Space: "dev", DiskID: otherID}, "not on the disk the chip showed"},
	} {
		var req controller.Request
		if err := presentRequest(&req, tc.target); err == nil || !strings.Contains(err.Error(), tc.want) || req.Present != nil {
			t.Errorf("%+v: %v", tc.target, err)
		}
	}
	var req controller.Request
	if err := presentRequest(&req, controllerTarget{Space: "dev", DiskID: testDisk}); err != nil || req.Present == nil ||
		!reflect.DeepEqual(*req.Present, controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}) {
		t.Fatal(err, req.Present)
	}
	presented = nil
	req = controller.Request{}
	if err := presentRequest(&req, controllerTarget{Space: "dev", DiskID: testDisk, Operator: true}); err != nil || req.Present != nil {
		t.Fatal("a typed command was marked", err)
	}
}

// Request admission: Authorize applies the operator rules, then the worker
// checks the fixed list and the disk, before the operation runs.
func TestPresentedRequestAdmission(t *testing.T) {
	present := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
	exec := func() controller.Request {
		return controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "box.exec", Space: "dev",
			Args: []string{"review", "git", "status"}, Dash: 1, Flags: map[string][]string{"space": {"dev"}}, Present: present}
	}
	admit := func(req controller.Request, disk string) error {
		if err := controller.Authorize(controller.Principal{}, req, "dev", controllerOperations); err != nil {
			return err
		}
		return admitPresentedRequest(req, disk)
	}
	if err := admit(exec(), testDisk); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		edit func(*controller.Request)
		disk string
		want string
	}{
		"a Confirm line sent as a Run":    {func(r *controller.Request) { r.Method, r.Dash, r.Args = "box.destroy", -1, []string{"review"} }, testDisk, "class does not fit"},
		"operator-allowed but not listed": {func(r *controller.Request) { r.Method, r.Dash, r.Args = "box.copy", -1, []string{"review", "other"} }, testDisk, "not on the one-click list"},
		"host-only":                       {func(r *controller.Request) { r.Method, r.Dash, r.Args = "account.list", -1, nil }, testDisk, "box operator of space dev"},
		"all spaces": {func(r *controller.Request) {
			r.Method, r.Dash, r.Args, r.Flags = "box.list", -1, nil, map[string][]string{"all-spaces": {"true"}}
		}, testDisk, "all spaces"},
		"another space": {func(r *controller.Request) { r.Flags = map[string][]string{"space": {"prod"}} }, testDisk, "another space"},
		"another flag":  {func(r *controller.Request) { r.Flags["log-level"] = []string{"debug"} }, testDisk, "without --log-level"},
		"no dash":       {func(r *controller.Request) { r.Dash = -1 }, testDisk, "plain form"},
		"another disk":  {func(*controller.Request) {}, otherID, "not on the disk the chip showed"},
		"no box ID": {func(r *controller.Request) {
			r.Present = &controller.Present{Class: controller.PresentRun, DiskID: testDisk}
		}, testDisk, "no box ID"},
		"relative workdir": {func(r *controller.Request) {
			r.Method, r.Dash, r.Args, r.Flags = "box.list", -1, nil, map[string][]string{"workdir": {"project"}}
		}, testDisk, "clean absolute path"},
	} {
		req := exec()
		req.Flags = map[string][]string{"space": {"dev"}}
		tc.edit(&req)
		if err := admit(req, tc.disk); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	list := controller.Request{ID: "0123456789abcdef0123456789abcdef", Method: "box.list", Space: "dev", Dash: -1,
		Present: &controller.Present{Class: controller.PresentRun, DiskID: testDisk}}
	if err := admit(list, testDisk); err != nil {
		t.Fatal("an empty space's box list", err)
	}
}

func confinedDetails() *container.Details {
	no := false
	return &container.Details{Name: "review", Running: true, Privileged: &no, Command: []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"}}
}

func declared(id string, privileged bool) boxstate.Box {
	return boxstate.Box{Name: "review", Declaration: boxstate.DeclarationDeclared, Config: &agentbox.Config{Name: "review", ID: id, Privileged: privileged}}
}

func TestRunTargetVerdict(t *testing.T) {
	yes := true
	privileged := confinedDetails()
	privileged.Privileged = &yes
	unknown := confinedDetails()
	unknown.Privileged = nil
	stopped := confinedDetails()
	stopped.Running = false
	server := confinedDetails()
	server.Mounts = []container.DetailMount{{Destination: managedchat.ServerDataMount}}
	for name, tc := range map[string]struct {
		box     boxstate.Box
		room    *managedchat.Room
		details *container.Details
		want    string
	}{
		"ordinary running":                          {declared(testBoxID, false), nil, confinedDetails(), ""},
		"declared privileged":                       {declared(testBoxID, true), nil, confinedDetails(), runPrivileged},
		"edited to ordinary, unverified privileged": {declared(testBoxID, false), nil, privileged, runUnverified},
		"runtime does not say":                      {declared(testBoxID, false), nil, unknown, runUnverified},
		"stopped":                                   {declared(testBoxID, false), nil, stopped, runStopped},
		"no container":                              {declared(testBoxID, false), nil, nil, runStopped},
		"no ID":                                     {declared("", false), nil, confinedDetails(), runNoID},
		"not declared":                              {boxstate.Box{Name: "review", Declaration: boxstate.DeclarationMissing}, nil, nil, runMissing},
		"server by its room reservation":            {declared(testBoxID, false), &managedchat.Room{Server: managedchat.Box{Name: "review"}}, confinedDetails(), runServer},
		"server by its mounts":                      {declared(testBoxID, false), nil, server, runServer},
		"another box is the server":                 {declared(testBoxID, false), &managedchat.Room{Server: managedchat.Box{Name: "chat"}}, confinedDetails(), ""},
	} {
		if got := verdictRunTarget(tc.box, tc.room, tc.details); got.Reason != tc.want {
			t.Errorf("%s: %q, want %q", name, got.Reason, tc.want)
		}
	}
}

// One sentence per cause, each saying nothing was run.
func TestPresentedExecRefusalSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		target runTarget
		want   string
	}{
		{runTarget{Name: "review", Reason: runMissing}, "dev/review no longer exists"},
		{runTarget{Name: "review", Reason: runNoID}, "dev/review has no declaration ID now, so it is not the box the chip showed (4f2a91c0)"},
		{runTarget{Name: "review", ID: otherID}, "dev/review is not the box the chip showed (4f2a91c0; now 7c1e0b55)"},
		{runTarget{Name: "review", ID: testBoxID, Reason: runServer}, "dev/review is the space's chat server"},
		{runTarget{Name: "review", ID: testBoxID, Reason: runPrivileged}, "dev/review is now a privileged box"},
		{runTarget{Name: "review", ID: testBoxID, Reason: runUnverified}, "cannot be verified as confined"},
	} {
		err := presentedExecRefusal("dev", tc.target, testBoxID)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasSuffix(err.Error(), "Nothing was run") {
			t.Errorf("%+v: %v", tc.target, err)
		}
	}
	for _, ok := range []runTarget{{Name: "review", ID: testBoxID}, {Name: "review", ID: testBoxID, Reason: runStopped}} {
		if err := presentedExecRefusal("dev", ok, testBoxID); err != nil {
			t.Errorf("%+v refused: %v", ok, err)
		}
	}
}

// A host exec takes no lock; one started from a chip takes it, and its
// target is checked under it before the command's own code runs.
func TestPresentedExecIsCheckedUnderTheLock(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	for _, tc := range []struct {
		name    string
		present *controller.Present
		current runTarget
		ran     bool
	}{
		{"typed", nil, runTarget{Name: "peer", ID: otherID}, true},
		{"same box", &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}, runTarget{Name: "peer", ID: testBoxID}, true},
		{"replaced", &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}, runTarget{Name: "peer", ID: otherID}, false},
		{"now privileged", &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}, runTarget{Name: "peer", ID: testBoxID, Reason: runPrivileged}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed := false
			observeRunTargetsFn = func(ctx context.Context, space string, names []string) ([]runTarget, error) {
				observed = true
				if !spaceOperationHeld(ctx) {
					t.Error("target read outside the lock")
				}
				return []runTarget{tc.current}, nil
			}
			ran, locked := false, false
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			box := &cobra.Command{Use: "box"}
			command := &cobra.Command{Use: "exec", RunE: func(cmd *cobra.Command, _ []string) error {
				ran = true
				probe, cancel := context.WithTimeout(cmd.Context(), 25*time.Millisecond)
				defer cancel()
				if unlock, err := spacelock.Acquire(probe, "work", true); err == nil {
					unlock()
				} else {
					locked = true
				}
				return releaseSpaceOperation(cmd.Context())
			}}
			command.Flags().String("space", "work", "")
			box.AddCommand(command)
			root.AddCommand(box)
			registerSpaceOperations(root)
			root.SetArgs([]string{"box", "exec", "--space", "work", "peer", "--", "ls"})
			err := root.ExecuteContext(withPresentedRequest(t.Context(), tc.present))
			if ran != tc.ran || tc.ran && err != nil || !tc.ran && (err == nil || !strings.Contains(err.Error(), "Nothing was run")) {
				t.Fatal("ran", ran, err)
			}
			if tc.present == nil && (observed || locked) || tc.present != nil && (!observed || ran && !locked) {
				t.Fatal("lock and check", observed, locked)
			}
		})
	}
}

func TestRunTargetReadIsHostOnly(t *testing.T) {
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	observeRunTargetsFn = func(_ context.Context, _ string, names []string) ([]runTarget, error) {
		var out []runTarget
		for _, name := range names {
			out = append(out, runTarget{Name: name, ID: testBoxID})
		}
		return out, nil
	}
	var out strings.Builder
	req := controller.Request{Method: "box.run-target", Space: "dev", Dash: -1}
	if handled, err := runControllerRunTarget(t.Context(), req, testDisk, &out); !handled || err != nil || !strings.Contains(out.String(), `"disk_id":"`+testDisk+`","boxes":[]`) {
		t.Fatal("zero names must answer the disk", handled, err, out.String())
	}
	out.Reset()
	req.Args = []string{"review"}
	if _, err := runControllerRunTarget(t.Context(), req, testDisk, &out); err != nil || !strings.Contains(out.String(), `"name":"review","id":"`+testBoxID+`"`) {
		t.Fatal(err, out.String())
	}
	ctx := withControllerPrincipal(t.Context(), controller.Principal{Box: "caller", Incarnation: "live"})
	if _, err := runControllerRunTarget(ctx, req, testDisk, &out); err == nil {
		t.Fatal("a box operator read the host-only verdict")
	}
	if op, ok := controllerOperations["box.run-target"]; !ok || op.BoxAllowed || op.Mutates {
		t.Fatal("box.run-target must be a registered host-only read", op, ok)
	}
}

// runArgv is the Run line a pinned argv is, with its box ("" for a
// space-wide line), or why it is not one: a line that always asks first is
// never one click.
func runArgv(root *cobra.Command, argv []string, sourceSpace string) (box string, err error) {
	p, err := presentArgv(root, argv, sourceSpace)
	if err != nil {
		return "", err
	}
	if p.line.confirm || p.other || flagClassed(p.method) && len(lineWarning(p, runTarget{})) > 0 {
		return "", fmt.Errorf("%s always asks first", strings.ReplaceAll(p.method, ".", " "))
	}
	return p.box, nil
}
