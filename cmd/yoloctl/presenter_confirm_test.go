package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/spf13/cobra"
)

// The Confirm lines: their flags kept as written, every other flag Copy, and
// never one click.
func TestConfirmLinesOfTheTable(t *testing.T) {
	root := newClientRootCmd()
	for _, tc := range []struct {
		line, method string
		ok           bool
	}{
		{"box destroy review --space dev", "box.destroy", true},
		{"box destroy review --space dev -f --keep-manifest", "box.destroy", true},
		{"box recreate review --space dev -f --no-attach", "box.recreate", true},
		{"box recreate review --space dev --clear-cache", "box.recreate", true},
		{"box cache clear review --space dev", "box.cache.clear", true},
		{"box destroy review --space prod", "box.destroy", true}, // another space: asked first (other-space)
		{"box destroy review other --space dev", "", false},
		{"box recreate review --space dev --log-level debug", "", false},
	} {
		p, err := presentArgv(root, strings.Fields(tc.line), "dev")
		if (err == nil) != tc.ok || tc.ok && (p.method != tc.method || p.box != "review" || !p.line.confirm) {
			t.Errorf("%q: %+v %v", tc.line, p, err)
		}
		if _, err := runArgv(root, strings.Fields(tc.line), "dev"); err == nil {
			t.Errorf("%q is one click", tc.line)
		}
	}
	for _, tc := range []struct {
		method, class string
		warning       []string
		fits          bool
	}{
		{"box.destroy", "confirm", []string{warnContainer}, true},
		{"box.destroy", "run", nil, false},
		{"box.list", "confirm", []string{warnCache}, false},
		{"box.exec", "run", nil, true},
		{"box.exec", "confirm", []string{warnServer, warnPrivileged}, true},
		{"box.exec", "confirm", []string{warnCache}, false},
		{"box.exec", "confirm", nil, false},
		{"box.destroy", "confirm", []string{"wipe-everything"}, false},
	} {
		if classFits(tc.method, tc.class, tc.warning) != tc.fits {
			t.Errorf("%s %s %v: want %v", tc.method, tc.class, tc.warning, tc.fits)
		}
	}
}

// What the popup names: one rule for every Confirm line.
func TestPresentWarning(t *testing.T) {
	host, local := runTarget{Name: "review"}, runTarget{Name: "review", Ephemeral: true}
	flags := func(kv ...string) map[string][]string {
		f := map[string][]string{"space": {"dev"}}
		for i := 0; i+1 < len(kv); i += 2 {
			f[kv[i]] = []string{kv[i+1]}
		}
		return f
	}
	for _, tc := range []struct {
		name, method string
		flags        map[string][]string
		t            runTarget
		want         []string
	}{
		{"destroy", "box.destroy", flags(), host, []string{warnContainer, warnCache, warnBoxData, warnDeclaration}},
		{"destroy keeps the manifest, not the cache", "box.destroy", flags("keep-manifest", "true"), host, []string{warnContainer, warnCache, warnBoxData}},
		{"forced destroy of a host workdir", "box.destroy", flags("force", "true"), host, []string{warnContainer, warnCache, warnBoxData, warnDeclaration}},
		{"forced destroy of a VM-local workdir", "box.destroy", flags("force", "true"), local, []string{warnContainer, warnCache, warnBoxData, warnDeclaration, warnEphemeral}},
		{"unforced destroy of a VM-local workdir (destroy refuses)", "box.destroy", flags(), local, []string{warnContainer, warnCache, warnBoxData, warnDeclaration}},
		{"recreate", "box.recreate", flags("force", "true", "no-attach", "true"), host, []string{warnContainerFiles}},
		{"recreate clearing the cache", "box.recreate", flags("clear-cache", "true"), host, []string{warnContainerFiles, warnCache}},
		{"recreate of a box declared privileged", "box.recreate", flags("clear-cache", "true"), runTarget{Privileged: true, DeclaredPrivileged: true}, []string{warnContainerFiles, warnCache, warnPrivilegedStart}},
		{"cache clear", "box.cache.clear", flags(), host, []string{warnCache}},
		{"exec in the chat server", "box.exec", flags(), runTarget{Server: true}, []string{warnServer}},
		{"exec in a privileged chat server", "box.exec", flags(), runTarget{Server: true, Privileged: true}, []string{warnServer, warnPrivileged}},
		{"exec in an ordinary box", "box.exec", flags(), runTarget{}, nil},
	} {
		if got := presentWarning(tc.method, tc.flags, tc.t); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Liveness comes first, and the server reservation and a privileged
// runtime on one box are both kept.
func TestRunTargetFacts(t *testing.T) {
	yes := true
	stoppedPrivileged := confinedDetails()
	stoppedPrivileged.Running, stoppedPrivileged.Privileged = false, &yes
	if got := verdictRunTarget(declared(testBoxID, true), nil, stoppedPrivileged); got.Reason != runStopped || got.Running {
		t.Fatalf("a stopped privileged box: %+v", got)
	}
	// A positively verified privileged runtime (the classifier says so) on
	// the chat server keeps both facts; an unknown mode is unverified
	// whatever the privileged signals.
	previous := classifyRuntimeFn
	t.Cleanup(func() { classifyRuntimeFn = previous })
	classifyRuntimeFn = func(*container.Details) agentbox.RuntimeEvidence {
		return agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModePrivileged, AnyPrivileged: true}
	}
	room := &managedchat.Room{Server: managedchat.Box{Name: "review"}}
	got := verdictRunTarget(declared(testBoxID, false), room, confinedDetails())
	if !got.Server || !got.Privileged || !got.Running || got.Unverified || got.Reason != runServer {
		t.Fatalf("a verified privileged chat server: %+v", got)
	}
	classifyRuntimeFn = func(*container.Details) agentbox.RuntimeEvidence {
		return agentbox.RuntimeEvidence{AnyPrivileged: true}
	}
	for name, box := range map[string]boxstate.Box{"declared privileged": declared(testBoxID, true), "chat server": declared(testBoxID, false)} {
		if got := verdictRunTarget(box, room, confinedDetails()); !got.Unverified || got.Reason != runUnverified {
			t.Fatalf("%s, unknown mode: %+v", name, got)
		}
	}
	classifyRuntimeFn = previous
	if w := presentWarning("box.exec", nil, got); !slices.Equal(w, []string{warnServer, warnPrivileged}) {
		t.Fatalf("its warning %v", w)
	}
	local := declared(testBoxID, false)
	local.Config.Workdir = agentbox.Workdir{}
	if got := verdictRunTarget(local, nil, confinedDetails()); !got.Ephemeral {
		t.Fatalf("a VM-local workdir: %+v", got)
	}
}

// A recreate launches what the declaration says, whatever the old container
// was; only a running launch on the current endpoint is continued.
func TestRecreateWarnsOfAPrivilegedLaunch(t *testing.T) {
	launch := func(protocol string, running bool) *container.Details {
		return privilegedTestRuntime(strings.Repeat("a", 64), protocol, protocol, running)
	}
	for _, tc := range []struct {
		name       string
		privileged bool // the declaration
		details    *container.Details
		warns      bool
	}{
		{"confined to privileged", true, confinedDetails(), true},
		{"declared privileged, no container", true, nil, true},
		{"stopped privileged launch", true, launch(boxendpoint.ProtocolVersion, false), true},
		{"running launch on an older protocol", true, launch("0", true), true},
		{"running current launch", true, launch(boxendpoint.ProtocolVersion, true), false},
		{"privileged to confined, running", false, launch(boxendpoint.ProtocolVersion, true), false},
		{"privileged to confined, stopped", false, launch(boxendpoint.ProtocolVersion, false), false},
		{"confined", false, confinedDetails(), false},
	} {
		got := presentWarning("box.recreate", nil, verdictRunTarget(declared(testBoxID, tc.privileged), nil, tc.details))
		want := []string{warnContainerFiles}
		if tc.warns {
			want = append(want, warnPrivilegedStart)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", tc.name, got, want)
		}
	}
}

// The person confirmed the recreate of a confined box. When its declaration
// becomes privileged after the popup was drawn, the check under the lock
// refuses before the launch.
func TestConfirmedRecreateRefusesABoxMadePrivilegedSince(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "as confirmed", true: "privileged since"}[changed], func(t *testing.T) {
			dir := setupAgentStartFixtureFor(t, "none", "none")
			cfg, err := agentbox.Load("default", "coder")
			if err != nil {
				t.Fatal(err)
			}
			confirmed := &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: cfg.ID,
				Warning: presentWarning("box.recreate", nil, verdictRunTarget(declared(cfg.ID, false), nil, confinedDetails()))}
			if changed {
				cfg.Privileged = true
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			previousTargets, previousApplier, previousEndpoint := observeRunTargetsFn, directRecreateApplier, agentbox.InspectEndpointBinaryFn
			t.Cleanup(func() {
				observeRunTargetsFn, directRecreateApplier, agentbox.InspectEndpointBinaryFn = previousTargets, previousApplier, previousEndpoint
			})
			agentbox.InspectEndpointBinaryFn = func(context.Context, *container.Client) (agentbox.EndpointBinary, error) {
				return agentbox.EndpointBinary{SHA256: strings.Repeat("a", 64)}, nil
			}
			observeRunTargetsFn = func(_ context.Context, space string, names []string) ([]runTarget, error) {
				now, err := agentbox.Load(space, names[0])
				if err != nil {
					return nil, err
				}
				return []runTarget{verdictRunTarget(boxstate.Box{Name: now.Name, Declaration: boxstate.DeclarationDeclared, Config: now}, nil, confinedDetails())}, nil
			}
			launched := false
			directRecreateApplier = func(*container.Client, io.Writer) agentbox.Applier {
				return managedApplier{
					inner: &chatMemberEventApplier{start: func(context.Context) error {
						launched = true
						return os.WriteFile(filepath.Join(dir, "started"), nil, 0o600)
					}},
					inspect: func(context.Context, string) (*container.Details, error) { return confinedDetails(), nil },
					cleanup: func(context.Context, *agentbox.Config) (bool, error) { return true, nil },
				}
			}
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			box := &cobra.Command{Use: "box"}
			box.AddCommand(newAgentboxRecreateCmd())
			root.AddCommand(box)
			registerSpaceOperations(root)
			root.SetContext(withPresentedRequest(t.Context(), confirmed))
			out := runStartCommand(t, root, []string{"box", "recreate", "coder", "--space", "default", "--force", "--no-attach", "--no-autoupdate"})
			if launched == changed {
				t.Fatalf("launched %v: %v\n%s", launched, out.err, out.output)
			}
			if changed && (out.err == nil || !strings.Contains(out.err.Error(), "now also starting a privileged box. Nothing was run or removed")) {
				t.Fatalf("the refusal: %v", out.err)
			}
		})
	}
}

// A confirmed line runs only on the box the chip showed and only while it
// loses what the popup named.
func TestPresentedConfirmRefusal(t *testing.T) {
	confirmed := &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID,
		Warning: []string{warnContainer, warnCache, warnBoxData, warnDeclaration}}
	forced := map[string][]string{"space": {"dev"}, "force": {"true"}}
	same := runTarget{Name: "review", ID: testBoxID, Running: true}
	if err := presentedConfirmRefusal("dev", "box.destroy", forced, same, confirmed); err != nil {
		t.Fatal("an unchanged box was refused:", err)
	}
	local := same
	local.Ephemeral = true
	err := presentedConfirmRefusal("dev", "box.destroy", forced, local, confirmed)
	if err == nil || !strings.Contains(err.Error(), "VM-local /workdir") || !strings.Contains(err.Error(), "Nothing was run or removed") {
		t.Fatal("a workdir now VM-local:", err)
	}
	replaced := same
	replaced.ID = otherID
	if err := presentedConfirmRefusal("dev", "box.destroy", forced, replaced, confirmed); err == nil || !strings.Contains(err.Error(), "not the box the chip showed") {
		t.Fatal("another box:", err)
	}
	exec := &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnPrivileged}}
	for name, now := range map[string]runTarget{
		"now ordinary":    {Name: "review", ID: testBoxID, Running: true},
		"now the server":  {Name: "review", ID: testBoxID, Running: true, Server: true, Privileged: true},
		"stopped":         {Name: "review", ID: testBoxID, Privileged: true},
		"unverified":      {Name: "review", ID: testBoxID, Running: true, Unverified: true},
		"another box now": {Name: "review", ID: otherID, Running: true, Privileged: true},
	} {
		if err := presentedConfirmRefusal("dev", "box.exec", nil, now, exec); err == nil || !strings.Contains(err.Error(), "Nothing was run") {
			t.Errorf("exec %s: %v", name, err)
		}
	}
	if err := presentedConfirmRefusal("dev", "box.exec", nil, runTarget{Name: "review", ID: testBoxID, Running: true, Privileged: true}, exec); err != nil {
		t.Fatal("the confirmed privileged box:", err)
	}
}

// Manage's Start and a command card share these refusals, so the ending fits
// both: neither tells a person in Manage to click a chip.
func TestStartRefusalsFitManageAndTheCard(t *testing.T) {
	ordinary := runTarget{Name: "review", ID: testBoxID}
	privileged := runTarget{Name: "review", ID: testBoxID, Privileged: true}
	for _, tc := range []struct {
		name  string
		shown bool // the dialog said the start is privileged
		now   runTarget
		want  string
	}{
		{"privileged since", false, privileged, "dev/review now needs your confirmation first (starting a privileged box). Nothing was run; try again and confirm it"},
		{"ordinary since", true, ordinary, "dev/review changed since you confirmed: no longer starting a privileged box. Nothing was run or removed; try again to decide on what it would do now"},
	} {
		claim, err := decodePresent(strings.TrimPrefix(manageStartClaim(controllerTarget{Space: "dev", DiskID: testDisk},
			chatui.ManageStep{Kind: chatui.ManageStart, Box: "review", BoxID: testBoxID, Privileged: tc.shown}), presentEnv+"="))
		if err != nil {
			t.Fatal(err)
		}
		if claim.Class == controller.PresentConfirm {
			err = presentedConfirmRefusal("dev", "box.start", nil, tc.now, &controller.Present{Class: claim.Class, Warning: claim.Warning})
		} else {
			err = presentedRunRefusal("dev", "box.start", nil, tc.now, claim.BoxID)
		}
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v, want %s", tc.name, err, tc.want)
		}
	}
}

// The check under the lock reads the command's own flags: a forced destroy
// confirmed for a host workdir runs nothing once the workdir is VM-local.
func TestConfirmedDestroyIsCheckedUnderTheLock(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	confirmed := &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID,
		Warning: []string{warnContainer, warnCache, warnBoxData, warnDeclaration}}
	for _, tc := range []struct {
		name      string
		ephemeral bool
		ran       bool
	}{{"host workdir, as confirmed", false, true}, {"now VM-local", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			observeRunTargetsFn = func(ctx context.Context, space string, names []string) ([]runTarget, error) {
				if !spaceOperationHeld(ctx) {
					t.Error("target read outside the lock")
				}
				return []runTarget{{Name: "review", ID: testBoxID, Ephemeral: tc.ephemeral}}, nil
			}
			ran := false
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			box := &cobra.Command{Use: "box"}
			destroy := &cobra.Command{Use: "destroy", RunE: func(*cobra.Command, []string) error { ran = true; return nil }}
			destroy.Flags().String("space", "work", "")
			destroy.Flags().BoolP("force", "f", false, "")
			destroy.Flags().Bool("keep-manifest", false, "")
			box.AddCommand(destroy)
			root.AddCommand(box)
			registerSpaceOperations(root)
			root.SetArgs([]string{"box", "destroy", "--space", "work", "review", "-f"})
			err := root.ExecuteContext(withPresentedRequest(t.Context(), confirmed))
			if ran != tc.ran || !tc.ran && (err == nil || !strings.Contains(err.Error(), "Nothing was run or removed")) {
				t.Fatal("ran", ran, err)
			}
		})
	}
}

// A Confirm chip shows the box and carries its losses; a stopped privileged
// box's exec is no Confirm.
func TestConfirmChips(t *testing.T) {
	reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Running: true, Privileged: true, Reason: runPrivileged}}}
	exec := runCard(t, answeredRun(reply, nil), "box exec review --space dev -- id", testDisk)
	warning, confirm := markdownview.RunConfirm(exec.Chip.Extra)
	if exec.Label != "⚠ Confirm · dev/review · 4f2a91c0" || !confirm || warning != warnPrivileged {
		t.Fatalf("privileged exec: %+v", exec)
	}
	stopped := runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Privileged: true, Reason: runStopped}}}
	if c := runCard(t, answeredRun(stopped, nil), "box exec review --space dev -- id", testDisk); c.Chip.Kind != markdownview.IntentNone || !strings.Contains(c.Note, "not running") {
		t.Fatalf("stopped privileged exec: %+v", c)
	}
	destroyed := runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Reason: runStopped}}}
	d := runCard(t, answeredRun(destroyed, nil), "box destroy review --space dev", testDisk)
	if warning, confirm := markdownview.RunConfirm(d.Chip.Extra); d.Label != "⚠ Confirm · dev/review · 4f2a91c0" || !confirm || warning != "container,cache,box-data,declaration" {
		t.Fatalf("destroy of a stopped box: %+v", d)
	}
	dec, err := presentRunForTUI("box recreate review --space dev -f --no-attach", "dev", testDisk, testBoxID, "confirm", []string{warnContainerFiles})
	if err != nil || strings.Join(dec.Argv, " ") != "box recreate review --space dev -f --no-attach" || dec.Box != "review" || dec.AsksAgain || !strings.Contains(dec.Env, `"class":"confirm"`) {
		t.Fatal(dec, err)
	}
	// The recreate asks its own question exactly when the CLI reads it as
	// unforced.
	for line, asks := range map[string]bool{
		"box recreate review --space dev":                       true,
		"box recreate review --space dev --force=1":             false,
		"box recreate review --space dev -f --force=false":      true,
		"box recreate review --space dev --force=false --force": false,
	} {
		d, err := presentRunForTUI(line, "dev", testDisk, testBoxID, "confirm", []string{warnContainerFiles})
		if err != nil || d.AsksAgain != asks {
			t.Errorf("%q: asks %v, want %v (%v)", line, d.AsksAgain, asks, err)
		}
	}
}

// A withdrawal is bound to its click when the view sees the change, and the
// two reach the TUI in claim order however their callbacks are scheduled: a
// withdrawal never misses its own click or names the next one.
func TestConfirmWithdrawalKeepsItsClick(t *testing.T) {
	chip := markdownview.Action{Kind: markdownview.IntentRun, Value: "box destroy review --space dev",
		Extra: markdownview.ConfirmExtra("dev/review · 4f2a91c0", testDisk, testBoxID, warnContainer)}
	for _, withdrawFirst := range []bool{false, true} {
		var buf syncBuffer
		r := &presenterRun{requests: &buf}
		click := r.claim(chip)
		withdrawal := r.claimWithdraw(1)
		next := r.claim(chip) // the next click, before either callback ran
		if withdrawFirst {
			_ = withdrawal()
		}
		if err := click(); err != nil {
			t.Fatal(err)
		}
		if !withdrawFirst {
			_ = withdrawal()
		}
		_ = next()
		var got []termio.TabRequest
		if err := termio.ReadTabRequests(bytes.NewReader(buf.Bytes()), func(req termio.TabRequest) { got = append(got, req) }); err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got[0].Op != "present" || got[0].PresentGesture != 1 ||
			got[1].Op != "present-withdraw" || got[1].PresentGesture != 1 || got[2].PresentGesture != 2 {
			t.Fatalf("withdraw first %v: %+v", withdrawFirst, got)
		}
	}
}

// syncBuffer is a bytes.Buffer safe for the writer goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.buf.Bytes())
}

// Two Confirm clicks before the host draws either popup: the host keeps the
// first and refuses the second, and a withdrawal of the first names the
// first click, never the latest.
func TestConfirmWithdrawalOfAnEarlierClick(t *testing.T) {
	chip := func(cmd string) markdownview.Action {
		return markdownview.Action{Kind: markdownview.IntentRun, Value: "box exec review --space dev -- " + cmd,
			Extra: markdownview.ConfirmExtra("dev/review · 4f2a91c0", testDisk, testBoxID, warnPrivileged)}
	}
	var buf syncBuffer
	r := &presenterRun{requests: &buf}
	_ = r.claim(chip("date"))()
	_ = r.claim(chip("pwd"))()
	_ = r.claimWithdraw(1)()
	_ = r.claimWithdraw(1)() // twice: nothing more
	var got []termio.TabRequest
	if err := termio.ReadTabRequests(bytes.NewReader(buf.Bytes()), func(req termio.TabRequest) { got = append(got, req) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Op != "present-withdraw" || got[2].PresentGesture != got[0].PresentGesture {
		t.Fatalf("%+v", got)
	}
}

// No list limit drops a click: after ten Confirm clicks the first, the one
// the host may still show, is still withdrawn by its own count.
func TestConfirmWithdrawalOfTheOldestOfManyClicks(t *testing.T) {
	chip := markdownview.Action{Kind: markdownview.IntentRun, Value: "box destroy review --space dev",
		Extra: markdownview.ConfirmExtra("dev/review · 4f2a91c0", testDisk, testBoxID, warnContainer)}
	var buf syncBuffer
	r := &presenterRun{requests: &buf}
	for range 10 {
		_ = r.claim(chip)()
	}
	_ = r.claimWithdraw(1)()
	var got []termio.TabRequest
	if err := termio.ReadTabRequests(bytes.NewReader(buf.Bytes()), func(req termio.TabRequest) { got = append(got, req) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 11 || got[10].Op != "present-withdraw" || got[10].PresentGesture != got[0].PresentGesture {
		t.Fatalf("%+v", got[len(got)-1])
	}
}
