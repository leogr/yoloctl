package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/spf13/cobra"
)

// box start, stop and restart are one click on a box an operator could
// manage; launching a stopped privileged box (host-only) and anything on
// the chat server ask first.
func TestLifecycleWarning(t *testing.T) {
	ordinary := runTarget{Name: "review", ID: testBoxID}
	privileged := runTarget{Name: "review", ID: testBoxID, Privileged: true}
	running := runTarget{Name: "review", ID: testBoxID, Privileged: true, Running: true, Continuable: true}
	older := runTarget{Name: "review", ID: testBoxID, Privileged: true, Running: true} // an older endpoint protocol
	server := runTarget{Name: "review", ID: testBoxID, Server: true, Running: true}
	for _, tc := range []struct {
		name, method string
		t            runTarget
		want         []string
	}{
		{"start an ordinary box", "box.start", ordinary, nil},
		{"stop an ordinary box", "box.stop", ordinary, nil},
		{"restart an ordinary box", "box.restart", ordinary, nil},
		{"start a stopped privileged box", "box.start", privileged, []string{warnPrivilegedStart}},
		{"restart a stopped privileged box (it launches it)", "box.restart", privileged, []string{warnPrivilegedStart}},
		{"restart a running privileged box (an operator may)", "box.restart", running, nil},
		{"restart a running privileged box on an older protocol (host launch)", "box.restart", older, []string{warnPrivilegedStart}},
		{"stop a running privileged box", "box.stop", running, nil},
		{"stop one on an older protocol", "box.stop", older, nil},
		{"stop a stopped privileged box", "box.stop", privileged, nil},
		{"start the chat server", "box.start", server, []string{warnServerLifecycle}},
		{"stop the chat server (an operator may)", "box.stop", server, nil},
		{"restart the chat server", "box.restart", server, []string{warnServerLifecycle}},
	} {
		got := presentWarning(tc.method, map[string][]string{"space": {"dev"}}, tc.t)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
		class := controller.PresentRun
		if len(got) > 0 {
			class = controller.PresentConfirm
		}
		if !classFits(tc.method, class, got) {
			t.Errorf("%s: class %s %v does not fit", tc.name, class, got)
		}
	}
	for _, tc := range []struct {
		method  string
		warning []string
	}{
		{"box.stop", []string{warnPrivilegedStart}}, // stop never launches
		{"box.stop", []string{warnServerLifecycle}}, // a stop is one click
		{"box.start", []string{warnContainer}},      // not a start loss
		{"box.start", []string{warnPrivileged}},     // exec's token, not start's
		{"box.restart", []string{warnServer}},       // exec's token, not restart's
		{"box.exec", []string{warnPrivilegedStart}}, // start's token, not exec's
	} {
		if classFits(tc.method, controller.PresentConfirm, tc.warning) {
			t.Errorf("%s fits a Confirm naming %v", tc.method, tc.warning)
		}
	}
}

// A stopped container launches as it was created: a privileged one still
// asks first after its declaration became ordinary, and one whose runtime
// cannot be classified is no start target.
func TestLifecycleStoppedContainerIsClassified(t *testing.T) {
	previous := classifyRuntimeFn
	t.Cleanup(func() { classifyRuntimeFn = previous })
	stopped := confinedDetails()
	stopped.Running = false
	classifyRuntimeFn = func(*container.Details) agentbox.RuntimeEvidence {
		return agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModePrivileged, AnyPrivileged: true}
	}
	got := verdictRunTarget(declared(testBoxID, false), nil, stopped)
	if !got.Privileged || got.Running {
		t.Fatalf("a stopped privileged container of an ordinary declaration: %+v", got)
	}
	if w := presentWarning("box.start", nil, got); !slices.Equal(w, []string{warnPrivilegedStart}) {
		t.Fatalf("its start: %v", w)
	}
	classifyRuntimeFn = func(*container.Details) agentbox.RuntimeEvidence { return agentbox.RuntimeEvidence{} }
	got = verdictRunTarget(declared(testBoxID, false), nil, stopped)
	if !got.Unverified {
		t.Fatalf("an unclassified stopped container: %+v", got)
	}
	run := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
	if err := presentedRunRefusal("dev", "box.start", nil, got, run.BoxID); err == nil || !strings.Contains(err.Error(), "cannot be verified") {
		t.Fatal("its start ran:", err)
	}
	if err := presentedRunRefusal("dev", "box.stop", nil, got, run.BoxID); err != nil {
		t.Fatal("its stop was refused:", err)
	}
}

// A one-click start, stop or restart runs only on the box the chip showed,
// and not once it would launch a privileged box.
func TestPresentedRunRefusal(t *testing.T) {
	same := runTarget{Name: "review", ID: testBoxID}
	if err := presentedRunRefusal("dev", "box.restart", nil, same, testBoxID); err != nil {
		t.Fatal("the shown box:", err)
	}
	for name, tc := range map[string]struct {
		t    runTarget
		want string
	}{
		"replaced by name": {runTarget{Name: "review", ID: otherID}, "not the box the chip showed"},
		"removed":          {runTarget{Name: "review", Reason: runMissing}, "no longer exists"},
		"no ID now":        {runTarget{Name: "review", Reason: runNoID}, "no declaration ID"},
		"now launches a privileged box": {runTarget{Name: "review", ID: testBoxID, Privileged: true},
			"now needs your confirmation first (starting a privileged box)"},
		"now the chat server": {runTarget{Name: "review", ID: testBoxID, Server: true}, "now needs your confirmation first (the chat server)"},
	} {
		err := presentedRunRefusal("dev", "box.restart", nil, tc.t, testBoxID)
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "Nothing was run") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A presented box stop beside a busy space stops at once, as any stop, but
// only the box the chip showed: a same-name replacement stops nothing.
func TestPresentedBusyStopChecksTheBox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousTry, previousBeside, previousObserve := trySpaceOperationLockFn, stopBoxBesideFn, observeRunTargetsFn
	t.Cleanup(func() {
		trySpaceOperationLockFn, stopBoxBesideFn, observeRunTargetsFn = previousTry, previousBeside, previousObserve
	})
	trySpaceOperationLockFn = func(context.Context, string) (func(), error) { return nil, spacelock.ErrBusy }
	for _, tc := range []struct {
		name    string
		id      string
		stopped bool
	}{{"the shown box", testBoxID, true}, {"a same-name replacement", otherID, false}} {
		t.Run(tc.name, func(t *testing.T) {
			observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) {
				return []runTarget{{Name: "review", ID: tc.id, Running: true}}, nil
			}
			stopped, ranCommand := false, false
			stopBoxBesideFn = func(*cobra.Command, string, besideSteps) (bool, error) { stopped = true; return true, nil }
			root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
			box := &cobra.Command{Use: "box"}
			stop := &cobra.Command{Use: "stop", Args: cobra.ExactArgs(1), RunE: func(*cobra.Command, []string) error { ranCommand = true; return nil }}
			stop.Flags().String("space", "work", "")
			box.AddCommand(stop)
			root.AddCommand(box)
			registerSpaceOperations(root)
			root.SetArgs([]string{"box", "stop", "review", "--space", "work"})
			run := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
			err := root.ExecuteContext(withPresentedRequest(t.Context(), run))
			if stopped != tc.stopped || ranCommand {
				t.Fatalf("stopped beside %v, ran the locked stop %v: %v", stopped, ranCommand, err)
			}
			if !tc.stopped && (err == nil || !strings.Contains(err.Error(), "not the box the chip showed")) {
				t.Fatal("the replacement's refusal:", err)
			}
		})
	}
}

// Every loss token the controller can name has a refusal's words.
func TestEveryWarningHasRefusalWords(t *testing.T) {
	for w := range knownWarnings {
		if _, ok := warningWords[w]; !ok {
			t.Errorf("%s has no refusal words", w)
		}
	}
}

// The cards: a stopped ordinary box's start is one click, a stopped
// privileged box's start asks first, an unclassified runtime's start is
// Copy only, and its stop stays one click.
func TestLifecycleChips(t *testing.T) {
	reply := func(t runTarget) runTargetReply {
		t.Name, t.ID = "review", testBoxID
		return runTargetReply{DiskID: testDisk, Boxes: []runTarget{t}}
	}
	for _, tc := range []struct {
		name, line string
		t          runTarget
		label      string
		note       string
	}{
		{"start a stopped box", "box start review", runTarget{Reason: runStopped}, "▶ Run · dev/review · 4f2a91c0", ""},
		{"stop a running box", "box stop review", runTarget{Running: true}, "▶ Run · dev/review · 4f2a91c0", ""},
		{"start a stopped privileged box", "box start review", runTarget{Reason: runStopped, Privileged: true}, "⚠ Confirm · dev/review · 4f2a91c0", ""},
		{"restart the chat server", "box restart review", runTarget{Running: true, Server: true, Reason: runServer}, "⚠ Confirm · dev/review · 4f2a91c0", ""},
		{"start an unclassified runtime", "box start review", runTarget{Reason: runStopped, Unverified: true}, "", "runtime cannot be verified"},
		{"stop an unclassified runtime", "box stop review", runTarget{Running: true, Unverified: true, Reason: runUnverified}, "▶ Run · dev/review · 4f2a91c0", ""},
	} {
		card := runCard(t, answeredRun(reply(tc.t), nil), tc.line, testDisk)
		if card.Label != tc.label || tc.note != "" && !strings.Contains(card.Note, tc.note) {
			t.Errorf("%s: label %q note %q", tc.name, card.Label, card.Note)
		}
	}
}

func TestLifecycleCardsWithoutADeclarationID(t *testing.T) {
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	for _, tc := range []struct {
		verb       string
		privileged bool
		class      string
		label      string
		warning    []string
	}{
		{verb: "start", class: controller.PresentRun, label: "▶ Run"},
		{verb: "stop", class: controller.PresentRun, label: "▶ Run"},
		{verb: "restart", class: controller.PresentRun, label: "▶ Run"},
		{verb: "start", privileged: true, class: controller.PresentConfirm, label: "⚠ Confirm", warning: []string{warnPrivilegedStart}},
	} {
		target := runTarget{Name: "review", Reason: runNoID, Privileged: tc.privileged}
		line := "box " + tc.verb + " review"
		card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{target}}, nil), line, testDisk)
		if card.Label != tc.label+" · dev/review" {
			t.Fatalf("%s: label %q, note %q", line, card.Label, card.Note)
		}
		decision, err := presentRunForTUI(card.Line, "dev", testDisk, "", tc.class, tc.warning)
		if err != nil {
			t.Fatal(line, err)
		}
		claim, err := decodePresent(strings.TrimPrefix(decision.Env, presentEnv+"="))
		if err != nil {
			t.Fatal(line, err)
		}
		p := &controller.Present{Class: claim.Class, DiskID: claim.DiskID, BoxID: claim.BoxID, Warning: claim.Warning}
		req := controller.Request{Method: "box." + tc.verb, Space: "dev", Args: []string{"review"}, Dash: -1, Present: p}
		if err := admitPresentedRequest(req, testDisk); err != nil {
			t.Fatal(line, err)
		}
		if err := admitPresentedRequest(req, otherID); err == nil || !strings.Contains(err.Error(), "not on the disk") {
			t.Fatalf("%s: another disk was accepted: %v", line, err)
		}
		observeRunTargetsFn = func(_ context.Context, space string, names []string) ([]runTarget, error) {
			if space != "dev" || !slices.Equal(names, []string{"review"}) {
				t.Fatalf("%s: wrong named target: %s %v", line, space, names)
			}
			return []runTarget{target}, nil
		}
		cmd := findByPath(newClientRootCmd(), "box", tc.verb)
		cmd.SetContext(t.Context())
		if _, err := checkPresentedBox(cmd, "dev", "review", p); err != nil {
			t.Fatal(line, err)
		}
		target.ID = testBoxID
		if _, err := checkPresentedBox(cmd, "dev", "review", p); err != nil {
			t.Fatalf("%s: resolving by name after ID assignment: %v", line, err)
		}
		if tc.verb == "start" {
			target.Privileged = !tc.privileged
			if _, err := checkPresentedBox(cmd, "dev", "review", p); err == nil {
				t.Fatalf("%s: changed launch warning was accepted", line)
			}
		}
		target.Reason = runMissing
		if _, err := checkPresentedBox(cmd, "dev", "review", p); err == nil || !strings.Contains(err.Error(), "no longer exists") {
			t.Fatalf("%s: missing box was accepted: %v", line, err)
		}
	}
}

// Beside a busy space there is no lock: the presented stop takes only the
// container its check read, never one that replaced it in between.
func TestPresentedBesideStopTakesTheCheckedContainer(t *testing.T) {
	const checked, replacement = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for _, tc := range []struct {
		name string
		read boxTarget
		ok   bool
	}{
		{"the checked container", boxTarget{ID: checked, Running: true}, true},
		{"gone meanwhile", boxTarget{Absent: true}, true},
		{"replaced meanwhile", boxTarget{ID: replacement, Running: true}, false},
	} {
		steps := besideSteps{read: func(context.Context) (boxTarget, error) { return tc.read, nil }}
		got, err := presentedBesideSteps(steps, "work", "review", checked).read(t.Context())
		if (err == nil) != tc.ok || tc.ok && got != tc.read {
			t.Errorf("%s: %+v %v", tc.name, got, err)
		}
		if !tc.ok && !strings.Contains(err.Error(), "Nothing was stopped") {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

// A tab a chip opened never offers a recreate the chip did not show.
func TestChipTabOffersNoRecreate(t *testing.T) {
	previous := presented
	t.Cleanup(func() { presented = previous })
	presented = &presentClaim{Class: controller.PresentRun, Space: "dev", DiskID: testDisk, BoxID: testBoxID}
	if recreateOfferInteractive(&cobra.Command{}) {
		t.Fatal("a chip's tab offered a recreate")
	}
}

// A one-click chip's launch is held to the operator's rules even when the
// host runs it; a confirmed one keeps the host's authority.
func TestOneClickLaunchHasOperatorAuthority(t *testing.T) {
	host := withControllerPrincipal(t.Context(), controller.Principal{})
	if !hostLaunchAuthority(host) {
		t.Fatal("the host's own request")
	}
	if hostLaunchAuthority(withPresentedRequest(host, &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID})) {
		t.Fatal("a one-click chip kept the host's launch authority")
	}
	if !hostLaunchAuthority(withPresentedRequest(host, &controller.Present{Class: controller.PresentConfirm, DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnPrivilegedStart}})) {
		t.Fatal("a confirmed launch lost the host's authority")
	}
	err := (&privilegedLaunchError{space: "dev", box: "review", reason: "its existing container is privileged", chip: true}).Error()
	if !strings.Contains(err, "one-click chip") || !strings.Contains(err, "Nothing was started") {
		t.Fatal(err)
	}
}

// A running privileged container is continuable only as a verified
// privileged launch on the current endpoint protocol.
func TestRunTargetContinuable(t *testing.T) {
	previous := classifyRuntimeFn
	t.Cleanup(func() { classifyRuntimeFn = previous })
	for _, tc := range []struct {
		name     string
		protocol string
		want     bool
	}{{"current protocol", boxendpoint.ProtocolVersion, true}, {"older protocol", "0", false}} {
		classifyRuntimeFn = func(*container.Details) agentbox.RuntimeEvidence {
			return agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModePrivileged, AnyPrivileged: true, Protocol: tc.protocol}
		}
		if got := verdictRunTarget(declared(testBoxID, true), nil, confinedDetails()); got.Continuable != tc.want {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

// Beside a busy space the check reads the box twice: a declaration paired
// with a container that replaced it between the reads stops nothing.
func TestPresentedBusyStopRefusesAMixedPair(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previousTry, previousBeside, previousObserve := trySpaceOperationLockFn, stopBoxBesideFn, observeRunTargetsFn
	t.Cleanup(func() {
		trySpaceOperationLockFn, stopBoxBesideFn, observeRunTargetsFn = previousTry, previousBeside, previousObserve
	})
	trySpaceOperationLockFn = func(context.Context, string) (func(), error) { return nil, spacelock.ErrBusy }
	reads := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	n := 0
	observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) {
		c := reads[min(n, 1)]
		n++
		return []runTarget{{Name: "review", ID: testBoxID, Running: true, container: c}}, nil
	}
	stopped := false
	stopBoxBesideFn = func(*cobra.Command, string, besideSteps) (bool, error) { stopped = true; return true, nil }
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	stop := &cobra.Command{Use: "stop", Args: cobra.ExactArgs(1), RunE: func(*cobra.Command, []string) error { return nil }}
	stop.Flags().String("space", "work", "")
	box.AddCommand(stop)
	root.AddCommand(box)
	registerSpaceOperations(root)
	root.SetArgs([]string{"box", "stop", "review", "--space", "work"})
	err := root.ExecuteContext(withPresentedRequest(t.Context(), &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}))
	if stopped || err == nil || !strings.Contains(err.Error(), "changed while it was checked") {
		t.Fatalf("stopped %v: %v", stopped, err)
	}
}

// The old server box of a room that still has to move: every card but its
// stop and named reads names the one remedy and offers nothing.
func TestOldChatServerCardsNameTheRemedy(t *testing.T) {
	remedy := legacychat.Remedy("dev")
	old := runTarget{Name: "chat", ID: testBoxID, Running: true, Server: true, Reason: runServer, ChatMove: remedy}
	reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{old}}
	for _, line := range []string{"box start chat", "box restart chat", "box recreate chat", "box exec chat -- ls", "box attach chat", "box destroy chat"} {
		card := runCard(t, answeredRun(reply, nil), line, testDisk)
		if card.Label != "" || card.Note != remedy {
			t.Errorf("%s: label %q note %q", line, card.Label, card.Note)
		}
	}
	for _, line := range []string{"box stop chat", "box logs chat", "box inspect chat"} {
		if card := runCard(t, answeredRun(reply, nil), line, testDisk); card.Label == "" || card.Note == remedy {
			t.Errorf("%s: label %q note %q", line, card.Label, card.Note)
		}
	}
}

// The remedy follows the reservation identity, never the name or argv
// alone: another ID, a moved room or no room leave the box ordinary.
func TestOldChatServerRemedyFollowsTheReservation(t *testing.T) {
	store, inventory := roomRuntimeFixture(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	server := &agentbox.Config{Name: room.Server.Name, ID: room.Server.ID, SessionCommand: agentbox.ChatServerCommand()}
	other := &agentbox.Config{Name: room.Server.Name, ID: agentbox.NewIdentity(), SessionCommand: agentbox.ChatServerCommand()}
	if got := oldChatServerRemedy("dev", store, room, server); got != "" {
		t.Fatalf("a moved room's reservation: %q", got)
	}
	legacy := rewriteLegacyRoom(t, store, room)
	if got := oldChatServerRemedy("dev", store, legacy, server); got != legacychat.Remedy("dev") {
		t.Fatalf("the old server: %q", got)
	}
	for name, cfg := range map[string]*agentbox.Config{"another identity": other, "no declaration": nil} {
		if got := oldChatServerRemedy("dev", store, legacy, cfg); got != "" {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := oldChatServerRemedy("dev", store, nil, server); got != "" {
		t.Fatalf("no room: %q", got)
	}
}
