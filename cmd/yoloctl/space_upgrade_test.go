package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func TestSpaceUpgradeCommandScopeAndCompletion(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveSpaceForTest(t, "alpha", "/tmp/alpha")
	saveSpaceForTest(t, "beta", "/tmp/beta")

	if cmd := findByPath(newRootCmd(), "space", "upgrade"); cmd != nil {
		t.Fatal("space upgrade registered on the worker command tree")
	}
	cmd := findByPath(newClientRootCmd(), "space", "upgrade")
	if cmd == nil || cmd.ValidArgsFunction == nil {
		t.Fatal("space upgrade or its positional completion is missing from the host command tree")
	}
	const help = "Selects this yoloctl build for the space and restarts eligible sessions from the previous build. Asks before replacing containers. Replacement discards files stored only in the container. Stopped boxes stay stopped. Answer yes for the named box. When several need replacement, the first question offers all for the listed boxes."
	if opening, _, _ := strings.Cut(cmd.Long, "\n\n"); opening != help {
		t.Fatalf("space upgrade opening help = %q", opening)
	}
	for _, args := range [][]string{nil, {"alpha"}} {
		if err := cmd.Args(cmd, args); err != nil {
			t.Fatalf("space upgrade %v: %v", args, err)
		}
	}
	if err := cmd.Args(cmd, []string{"alpha", "beta"}); err == nil {
		t.Fatal("space upgrade accepted two positional names")
	}
	got, directive := cmd.ValidArgsFunction(cmd, nil, "")
	if !slices.Equal(got, []string{"alpha", "beta"}) || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("space upgrade completion = %v, %v", got, directive)
	}
	got, directive = cmd.ValidArgsFunction(cmd, []string{"alpha"}, "")
	if len(got) != 0 || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("space upgrade completion after first argument = %v, %v", got, directive)
	}
}

func upgradeTestBox(name string, runtime boxstate.RuntimeState, build boxstate.SessionBuild) boxstate.Box {
	b := boxstate.Box{
		Name: name, Space: "test", Declaration: boxstate.DeclarationDeclared, Runtime: runtime,
		Config:  &agentbox.Config{Name: name, Space: "test"},
		Session: boxstate.SessionInfo{State: boxstate.SessionNone},
	}
	if runtime != boxstate.RuntimeMissing {
		b.Container = &container.Container{ID: strings.Repeat("a", 64)}
	}
	if build != "" {
		b.Session = boxstate.SessionInfo{State: boxstate.SessionRunning, Build: build, Holder: "77@start"}
	}
	return b
}

func upgradeTestDrift(t *testing.T, b boxstate.Box, drift boxstate.DriftState) boxDriftView {
	t.Helper()
	d := boxDriftView{Name: b.Name, Drift: drift}
	if b.Container != nil {
		hash, err := upgradeManifestHash(b.Config)
		if err != nil {
			t.Fatal(err)
		}
		d.Upgrade = &upgradeTarget{
			ManifestHash: hash, Mode: agentbox.RuntimeModeConfined, Run: container.Run{ID: b.Container.ID, StartedAt: "2026-12-18T10:00:00Z", PID: 42},
			Running: b.Runtime == boxstate.RuntimeRunning,
		}
	}
	return d
}

func TestSpaceUpgradeCountsKnownSessionFailureOnceAndContinues(t *testing.T) {
	boxes := []boxstate.Box{
		upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildOther),
		upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildOther),
		upgradeTestBox("gamma", boxstate.RuntimeRunning, boxstate.SessionBuildOther),
	}
	drift := map[string]boxDriftView{}
	for _, b := range boxes {
		b.Config.Agent = "codex"
		drift[b.Name] = upgradeTestDrift(t, b, boxstate.DriftInSync)
	}
	var logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	var calls []string
	ops := spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				var views []boxDriftView
				for _, name := range names {
					views = append(views, drift[name])
				}
				return views, nil
			},
			errw: io.Discard,
			restart: func(_ context.Context, name, _ string, _ bool) error {
				calls = append(calls, name)
				if name == "beta" {
					return &controller.ExitError{Status: exitRuntime, Remedy: controller.AgentSessionRemedy, Outcome: "provider credentials expired"}
				}
				return nil
			},
		},
		room: upgradeNoRoom,
	}
	err := runSpaceUpgrade(t.Context(), "test", ops)
	if !slices.Equal(calls, []string{"alpha", "beta", "gamma"}) || err == nil ||
		!strings.Contains(err.Error(), "2 box actions completed, 1 outstanding") ||
		!strings.Contains(logs.String(), "beta (agent session startup failed): provider credentials expired") {
		t.Fatalf("startup outcome or continuation lost: %v, %v\n%s", calls, err, &logs)
	}
}

func TestSpaceUpgradeHelperUsesNamedConsent(t *testing.T) {
	oldResolver, oldTarget := resolveStaleSessionsFn, readUpgradeTargetFn
	t.Cleanup(func() { resolveStaleSessionsFn, readUpgradeTargetFn = oldResolver, oldTarget })
	const earlier = "box runs the OpenShell helper of an earlier yoloctl build"
	const toRust = "box uses the go OpenShell helper and its declaration selects rust"
	const toGo = "box uses the rust OpenShell helper and its declaration selects go"
	for _, tt := range []struct {
		name, answer string
		runtime      boxstate.RuntimeState
		reason       string
		probeErr     error
		wantPrompt   bool
		wantRecreate bool
	}{
		{name: "default no", answer: "\n", runtime: boxstate.RuntimeRunning, reason: earlier, wantPrompt: true},
		{name: "yes", answer: "y\n", runtime: boxstate.RuntimeRunning, reason: earlier, wantPrompt: true, wantRecreate: true},
		{name: "stopped", answer: "y\n", runtime: boxstate.RuntimeStopped, reason: earlier, wantPrompt: true, wantRecreate: true},
		{name: "omitted running yes", answer: "y\n", runtime: boxstate.RuntimeRunning, reason: agentbox.DefaultHelperChange, wantPrompt: true, wantRecreate: true},
		{name: "omitted running no", answer: "\n", runtime: boxstate.RuntimeRunning, reason: agentbox.DefaultHelperChange, wantPrompt: true},
		{name: "omitted stopped", answer: "n\n", runtime: boxstate.RuntimeStopped, reason: agentbox.DefaultHelperChange, wantPrompt: true},
		{name: "choose Rust", answer: "y\n", runtime: boxstate.RuntimeRunning, reason: toRust, wantPrompt: true, wantRecreate: true},
		{name: "decline Go", answer: "\n", runtime: boxstate.RuntimeRunning, reason: toGo, wantPrompt: true},
		{name: "stopped Rust to Go", answer: "y\n", runtime: boxstate.RuntimeStopped, reason: toGo, wantPrompt: true, wantRecreate: true},
		{name: "current helper", answer: "y\n", runtime: boxstate.RuntimeRunning},
		{name: "unavailable", answer: "y\n", runtime: boxstate.RuntimeRunning, probeErr: errors.New("helper evidence unavailable")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			box := upgradeTestBox("older", tt.runtime, "")
			box.Drift = boxstate.DriftInSync
			resolveStaleSessionsFn = func(ctx context.Context, _ string, _ []string, each func(context.Context, boxstate.Box)) ([]boxstate.Box, error) {
				if each != nil {
					each(ctx, box)
				}
				return []boxstate.Box{box}, nil
			}
			readUpgradeTargetFn = func(_ context.Context, b boxstate.Box) (*upgradeTarget, string, error) {
				return upgradeTestDrift(t, b, b.Drift).Upgrade, tt.reason, tt.probeErr
			}
			checkDrift := func(ctx context.Context, names []string) ([]boxDriftView, error) {
				return collectBoxDriftView(ctx, "test", names, true)
			}
			wantDrift := boxstate.DriftInSync
			if tt.reason != "" {
				wantDrift = boxstate.DriftNeedsRecreate
			}
			rows, err := checkDrift(t.Context(), []string{box.Name})
			if err != nil || len(rows) != 1 || rows[0].Drift != wantDrift {
				t.Fatalf("upgrade drift = %+v, %v; want %s", rows, err, wantDrift)
			}
			if plain, err := collectBoxDrift(t.Context(), "test", []string{box.Name}); err != nil || len(plain) != 1 || plain[0].Drift != boxstate.DriftInSync {
				t.Fatalf("ordinary drift = %+v, %v", plain, err)
			}
			var prompts, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			recreated := false
			err = runSpaceUpgrade(t.Context(), "test", spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: true, in: strings.NewReader(tt.answer), errw: &prompts,
					inventory: func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{box}, nil },
					drift:     checkDrift,
					restart:   func(context.Context, string, string, bool) error { t.Fatal("unexpected restart"); return nil },
				},
				room: upgradeNoRoom,
				recreate: func(_ context.Context, row spaceUpgradeRow) error {
					if row.box.Name != box.Name || recreated || row.drift.Upgrade.Running != (tt.runtime == boxstate.RuntimeRunning) || row.restore {
						t.Fatalf("unexpected replacement of %q", row.box.Name)
					}
					recreated = true
					return nil
				},
			})
			reviewed := tt.reason != "" && strings.Contains(prompts.String(), "notice: host>yoloctl: "+tt.reason)
			if (err != nil) != (tt.probeErr != nil) || recreated != tt.wantRecreate ||
				strings.Contains(prompts.String(), "Recreate older to migrate it? Otherwise it might not work. [y/N]: ") != tt.wantPrompt ||
				reviewed != tt.wantPrompt ||
				tt.reason != "" && !strings.Contains(logs.String(), tt.reason) ||
				strings.Contains(logs.String(), earlier) != (tt.reason == earlier) {
				t.Fatalf("upgrade error %v, replaced %v, prompts %q, logs %q", err, recreated, prompts.String(), logs.String())
			}
		})
	}
}

func TestSpaceUpgradeBoxActions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		runtime boxstate.RuntimeState
		build   boxstate.SessionBuild
		drift   boxstate.DriftState
		legacy  bool
		action  spaceUpgradeAction
		confirm bool
	}{
		{"stale", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftInSync, false, upgradeRestart, false},
		{"current", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent, boxstate.DriftInSync, false, upgradeKeep, false},
		{"stopped", boxstate.RuntimeStopped, "", boxstate.DriftNeedsRestart, false, upgradeKeep, false},
		{"missing", boxstate.RuntimeMissing, "", boxstate.DriftNeedsCreate, false, upgradeKeep, false},
		{"stopped-recreate", boxstate.RuntimeStopped, "", boxstate.DriftNeedsRecreate, false, upgradeKeep, false},
		{"stopped-unavailable", boxstate.RuntimeStopped, "", boxstate.DriftError, false, upgradeManual, false},
		{"stale-recreate", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftNeedsRecreate, false, upgradeRecreate, true},
		{"policy", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent, boxstate.DriftNeedsRestart, false, upgradeRestart, true},
		{"ports", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent, boxstate.DriftLiveOnly, false, upgradeManual, false},
		{"stale-with-ports", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftLiveOnly, false, upgradeRestart, false},
		{"legacy-with-stale-holder", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftNeedsRecreate, true, upgradeRecreate, true},
		{"stopped-legacy", boxstate.RuntimeStopped, "", boxstate.DriftInSync, true, upgradeRecreate, true},
		{"unknown", boxstate.RuntimeRunning, boxstate.SessionBuildUnknown, boxstate.DriftInSync, false, upgradeManual, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := upgradeTestBox("box", tc.runtime, tc.build)
			d := upgradeTestDrift(t, b, tc.drift)
			d.LegacyRuntime = tc.legacy
			r := classifySpaceUpgradeBox("test", b, d, managedchat.Status{}, nil)
			if r.action != tc.action || r.confirm != tc.confirm {
				t.Fatalf("plan = %s (confirm=%v), want %s (confirm=%v)", r.action, r.confirm, tc.action, tc.confirm)
			}
		})
	}
}

// An agentless workload with the old server's argv is ordinary once the room
// is known, empty or reserving another name; only an unreadable room keeps
// its identity unavailable.
func TestSpaceUpgradeReviewsAWorkloadWithTheServerArgvByReservation(t *testing.T) {
	b := upgradeTestBox("relay", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	b.Config.Agent, b.Config.SessionCommand = "none", agentbox.ChatServerCommand()
	d := upgradeTestDrift(t, b, boxstate.DriftInSync)
	other := managedchat.Status{Room: &managedchat.Room{Server: managedchat.Box{Name: "chat", ID: agentbox.NewIdentity()}}}
	for name, status := range map[string]managedchat.Status{"no room": {}, "another reserved server": other} {
		if r := classifySpaceUpgradeBox("test", b, d, status, nil); r.action == upgradeManual {
			t.Fatalf("%s: %s (%s)", name, r.action, r.reason)
		}
	}
	if r := classifySpaceUpgradeBox("test", b, d, managedchat.Status{}, errors.New("room unreadable")); r.action != upgradeManual || r.reason != "managed workload identity unavailable" {
		t.Fatalf("unreadable room: %s (%s)", r.action, r.reason)
	}
}

func TestSpaceUpgradeUnavailableBatch(t *testing.T) {
	boxes := make([]boxstate.Box, maxDriftBoxes+2)
	for i := range boxes {
		boxes[i] = upgradeTestBox(fmt.Sprintf("box-%02d", i), boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	}
	inventory := func(context.Context) ([]boxstate.Box, error) { return boxes, nil }
	var batchSizes []int
	drift := func(_ context.Context, names []string) ([]boxDriftView, error) {
		batchSizes = append(batchSizes, len(names))
		if len(names) == maxDriftBoxes {
			return nil, context.DeadlineExceeded
		}
		return []boxDriftView{upgradeTestDrift(t, boxes[maxDriftBoxes], boxstate.DriftInSync), upgradeTestDrift(t, boxes[maxDriftBoxes+1], boxstate.DriftInSync)}, nil
	}
	ops := spaceUpgradeOps{sessionRestartOffer: sessionRestartOffer{inventory: inventory, drift: drift}, room: upgradeNoRoom}
	rows, err := readSpaceUpgradePlan(t.Context(), "test", ops)
	if err != nil || !slices.Equal(batchSizes, []int{maxDriftBoxes, 2}) || len(rows) != len(boxes) {
		t.Fatalf("plan with failed group = %d rows, %v, batches %v", len(rows), err, batchSizes)
	}
	for i, row := range rows {
		if i < maxDriftBoxes && (row.action != upgradeManual || !strings.Contains(row.reason, "deadline exceeded")) ||
			i >= maxDriftBoxes && row.action != upgradeRestart {
			t.Fatalf("row %d = %+v", i, row)
		}
	}
}

func upgradeNoRoom(context.Context) (managedchat.Status, error) {
	return managedchat.Status{}, nil
}

func TestSpaceUpgradeKeptDeclarationCount(t *testing.T) {
	for _, tc := range []struct {
		count int
		want  string
	}{
		{0, ""},
		{1, "1 declaration was kept; correct the reported settings and repeat upgrade"},
		{2, "2 declarations were kept; correct the reported settings and repeat upgrade"},
	} {
		t.Run(fmt.Sprint(tc.count), func(t *testing.T) {
			var logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			kept := make(map[string]upgradedDeclaration)
			for i := range tc.count {
				name := fmt.Sprintf("kept-%d", i)
				kept[name] = upgradedDeclaration{Name: name, Kept: "invalid settings"}
			}
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					in: strings.NewReader(""), errw: io.Discard,
					inventory: func(context.Context) ([]boxstate.Box, error) { return nil, nil },
				},
				room: upgradeNoRoom, kept: kept,
			}
			err := runSpaceUpgrade(t.Context(), "test", ops)
			if tc.want == "" {
				if err != nil || classifyError(err) != exitOK {
					t.Fatalf("zero kept: %v", err)
				}
			} else if err == nil || err.Error() != tc.want || classifyError(err) != exitRuntime {
				t.Fatalf("kept %d: %v, want %q and runtime exit", tc.count, err, tc.want)
			}
		})
	}
}

func TestSpaceUpgradeCompletedActionCount(t *testing.T) {
	const failureBox = "z-last"
	cause := errors.New("fixture restart failed")
	for _, count := range []struct {
		n      int
		phrase string
	}{
		{0, "0 box actions completed"},
		{1, "1 box action completed"},
		{2, "2 box actions completed"},
	} {
		for _, outcome := range []struct {
			name, summary string
			exit          int
		}{
			{"success", "Controller updated and " + count.phrase + ".", exitOK},
			{"declined", "Space upgraded. " + count.phrase + ". Replacements declined for 1 box.", exitOK},
			{"vm-declined", "Space upgraded. " + count.phrase + ". The VM recreate was left as you chose.", exitOK},
			{"outstanding", "controller updated; " + count.phrase + ", 1 outstanding", exitUser},
			{"failure", "controller updated; " + count.phrase + " before " + failureBox + ": " + cause.Error(), exitRuntime},
		} {
			t.Run(fmt.Sprintf("%d/%s", count.n, outcome.name), func(t *testing.T) {
				var logs bytes.Buffer
				t.Cleanup(bindCLITestLogger(t, &logs))
				var boxes []boxstate.Box
				drifts := map[string]boxDriftView{}
				addBox := func(name string, drift boxstate.DriftState) {
					b := upgradeTestBox(name, boxstate.RuntimeRunning, boxstate.SessionBuildOther)
					b.Config.Agent = "codex"
					boxes = append(boxes, b)
					drifts[name] = upgradeTestDrift(t, b, drift)
				}
				for i := range count.n {
					addBox(fmt.Sprintf("done-%d", i), boxstate.DriftInSync)
				}
				switch outcome.name {
				case "declined":
					addBox("declined", boxstate.DriftNeedsRecreate)
				case "outstanding":
					addBox("outstanding", boxstate.DriftLiveOnly)
					// A current holder with port drift requires an explicit reconcile.
					boxes[len(boxes)-1].Session.Build = boxstate.SessionBuildCurrent
				case "failure":
					addBox(failureBox, boxstate.DriftInSync)
				}
				completed := 0
				ops := spaceUpgradeOps{
					sessionRestartOffer: sessionRestartOffer{
						interactive: true, in: strings.NewReader("n\n"), errw: io.Discard,
						inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
						drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
							var views []boxDriftView
							for _, name := range names {
								views = append(views, drifts[name])
							}
							return views, nil
						},
						restart: func(_ context.Context, name, _ string, _ bool) error {
							if name == failureBox {
								return cause
							}
							if !strings.HasPrefix(name, "done-") {
								t.Fatalf("unexpected restart %s", name)
							}
							completed++
							return nil
						},
					},
					room: upgradeNoRoom,
					recreate: func(context.Context, spaceUpgradeRow) error {
						t.Fatal("declined replacement ran")
						return nil
					},
					stop: func(_ context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
						if target.Name != "declined" {
							t.Fatalf("unexpected final stop %s", target.Name)
						}
						return upgradeFinalStopResult{Stopped: true}, nil
					},
				}
				if outcome.name == "vm-declined" {
					ops.vm.declined = []string{"fixture VM replacement declined"}
				}
				err := runSpaceUpgrade(t.Context(), "test", ops)
				if completed != count.n || classifyError(err) != outcome.exit {
					t.Fatalf("completed %d, exit %d: %v, want %d/%d", completed, classifyError(err), err, count.n, outcome.exit)
				}
				if outcome.exit == exitOK {
					if !strings.Contains(logs.String(), outcome.summary) {
						t.Fatalf("missing summary %q in %s", outcome.summary, &logs)
					}
				} else if err == nil || err.Error() != outcome.summary {
					t.Fatalf("error %v, want %q", err, outcome.summary)
				}
				if outcome.name == "failure" && !errors.Is(err, cause) {
					t.Fatalf("wrapped failure lost cause: %v", err)
				}
			})
		}
	}
}

func TestSpaceUpgradeDecisionsThenEffects(t *testing.T) {
	a := upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	b := upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	c := upgradeTestBox("third", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	boxes := []boxstate.Box{a, b, c}
	for _, tc := range []struct {
		name, answers              string
		interactive, changed, lost bool
		want                       []string
		wantError                  bool
		declined                   int
	}{
		{"all-decisions-first", "y\ny\n", true, false, false, []string{"restart alpha", "recreate beta", "restart third"}, false, 0},
		{"decline-and-accept", "no\ny\n", true, false, false, []string{"recreate beta", "restart third"}, false, 1},
		{"decline-both", "N\n\n", true, false, false, []string{"restart third"}, false, 2},
		{"decline-and-eof", "no\n", true, false, false, []string{"restart third"}, true, 1},
		{"invalid-answer", "y\nperhaps\n", true, false, false, []string{"restart alpha", "restart third"}, true, 0},
		{"eof", "y\n", true, false, false, []string{"restart alpha", "restart third"}, true, 0},
		{"script", "y\ny\n", false, false, false, []string{"restart third"}, true, 0},
		{"changed-plan", "y\ny\n", true, true, false, []string{"restart alpha", "restart third"}, true, 0},
		{"lost-reply", "y\ny\n", true, false, true, []string{"restart alpha", "recreate beta"}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var prompts, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			var calls []string
			var reads int
			lost := errors.New("lost controller reply")
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: tc.interactive, in: strings.NewReader(tc.answers), errw: &prompts,
					inventory: func(context.Context) ([]boxstate.Box, error) {
						reads++
						return boxes, nil
					},
					drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
						var ds []boxDriftView
						for _, name := range names {
							switch name {
							case a.Name:
								ds = append(ds, upgradeTestDrift(t, a, boxstate.DriftNeedsRestart))
							case b.Name:
								d := upgradeTestDrift(t, b, boxstate.DriftNeedsRecreate)
								if tc.changed && reads > 1 {
									d.Upgrade.ManifestHash = "edited"
								}
								ds = append(ds, d)
							case c.Name:
								ds = append(ds, upgradeTestDrift(t, c, boxstate.DriftInSync))
							}
						}
						return ds, nil
					},
					restart: func(_ context.Context, name, holder string, _ bool) error {
						if tc.interactive && !strings.Contains(prompts.String(), "recreate box beta? [y/N]") {
							t.Fatal("restart ran before the last decision")
						}
						if name == c.Name && holder != c.Session.Holder || name == a.Name && holder != "" {
							t.Fatalf("restart %s got holder %q", name, holder)
						}
						calls = append(calls, "restart "+name)
						return nil
					},
				},
				room: upgradeNoRoom,
				recreate: func(_ context.Context, row spaceUpgradeRow) error {
					calls = append(calls, "recreate "+row.box.Name)
					if tc.lost {
						return lost
					}
					return nil
				},
			}
			err := runSpaceUpgrade(t.Context(), "test", ops)
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
			if tc.lost && !errors.Is(err, lost) {
				t.Fatalf("lost reply returned %v", err)
			}
			if (err != nil) != tc.wantError {
				t.Fatalf("upgrade returned %v, want error %v", err, tc.wantError)
			}
			if tc.wantError && !tc.lost && classifyError(err) != 1 {
				t.Fatalf("unresolved actions exit %d, want 1", classifyError(err))
			}
			out := logs.String()
			if strings.Contains(out, "Boxes left as you chose") != (tc.declined > 0) {
				t.Fatalf("wrong decline warning:\n%s", out)
			}
			if !tc.wantError && tc.declined > 0 {
				if (tc.declined == 2 && !strings.Contains(out, "Replacements declined for 1 box.")) ||
					!strings.Contains(out, sessionRestartCommand("test", a.Name)) || strings.Contains(out, "Outstanding box actions") {
					t.Fatalf("wrong successful decline summary:\n%s", out)
				}
			}
			if tc.name == "decline-and-eof" && (!strings.Contains(out, "Outstanding box actions") ||
				!strings.Contains(out, "beta (no yes or no answer received)")) {
				t.Fatalf("unanswered prompt not reported separately:\n%s", out)
			}
		})
	}
}

func TestSpaceUpgradeGroupedRecreationConsent(t *testing.T) {
	alpha := upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	beta := upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	charlie := upgradeTestBox("charlie", boxstate.RuntimeStopped, "")
	stopped := upgradeTestBox("stopped", boxstate.RuntimeStopped, "")
	boxes := []boxstate.Box{alpha, beta, charlie, stopped}
	const first = "Recreate alpha to migrate it? Otherwise it might not work. [y/N/all]: "
	const restart = "restart box beta? [y/N]"
	const last = "Recreate charlie to migrate it? Otherwise it might not work. [y/N]"
	for _, tc := range []struct {
		name, answers string
		want          []string
		lastPrompt    string
		wantError     bool
	}{
		{"all only approves recreation", " ALL \nn\n", []string{"alpha", "charlie"}, restart, false},
		{"yes approves one", "y\nn\nn\n", []string{"alpha"}, last, false},
		{"blank leaves first box declined", "\nn\ny\n", []string{"charlie"}, last, false},
		{"all at restart is unanswered", "all\nall\n", []string{"alpha", "charlie"}, restart, true},
		{"all at later recreate is unanswered", "n\nn\nall\n", nil, last, true},
		{"invalid first answer", "maybe\ny\ny\n", []string{"beta", "charlie"}, last, true},
		{"partial EOF", "all", nil, last, true},
		{"changed declaration after all", "all\nn\n", []string{"alpha"}, restart, true},
		{"changed run after all", "all\nn\n", []string{"alpha"}, restart, true},
		{"lost reply after all", "all\nn\n", []string{"alpha"}, restart, true},
		{"no terminal", "all\nn\n", nil, "", true},
		{"failed review", "all\nn\n", nil, "", true},
		{"canceled review", "all\nn\n", nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var screen, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			var calls []string
			reads := 0
			lost := errors.New("lost controller reply")
			record := func(name string) {
				t.Helper()
				if !strings.HasSuffix(screen.String(), tc.lastPrompt+": ") {
					t.Fatalf("effect %s before last consent: %s", name, &screen)
				}
				calls = append(calls, name)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out io.Writer = &screen
			reviewErr := errors.New("review write failed")
			switch tc.name {
			case "failed review":
				out = stoppedLogWriter(func([]byte) (int, error) { return 0, reviewErr })
			case "canceled review":
				out = stoppedLogWriter(func(line []byte) (int, error) {
					cancel()
					return screen.Write(line)
				})
			}
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: tc.name != "no terminal", in: strings.NewReader(tc.answers), errw: out,
					inventory: func(context.Context) ([]boxstate.Box, error) {
						reads++
						return boxes, nil
					},
					drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
						var views []boxDriftView
						for _, box := range boxes {
							if !slices.Contains(names, box.Name) {
								continue
							}
							d := upgradeTestDrift(t, box, boxstate.DriftNeedsRecreate)
							if box.Name == beta.Name {
								d.Drift = boxstate.DriftNeedsRestart
							}
							if box.Name == alpha.Name || box.Name == charlie.Name {
								d.Reasons = []boxstate.Reason{
									{Code: boxstate.ReasonDriftNeedsRecreate, Message: "saved workdir changed"},
									{Code: boxstate.ReasonAllocationRecreate},
								}
							}
							if box.Name == charlie.Name && reads > 1 {
								switch tc.name {
								case "changed declaration after all":
									d.Upgrade.ManifestHash = "changed"
								case "changed run after all":
									d.Upgrade.Run.StartedAt = "2026-12-15T13:00:00Z"
								}
							}
							views = append(views, d)
						}
						return views, nil
					},
					restart: func(_ context.Context, name, _ string, _ bool) error {
						record(name)
						return nil
					},
				},
				room: upgradeNoRoom,
				recreate: func(_ context.Context, r spaceUpgradeRow) error {
					if r.box.Name == charlie.Name && (r.drift.Upgrade.Running || r.restore) {
						t.Fatalf("stopped replacement passed a running target: %+v", r)
					}
					record(r.box.Name)
					if tc.name == "lost reply after all" {
						return lost
					}
					return nil
				},
			}
			err := runSpaceUpgrade(ctx, "test", ops)
			if (err != nil) != tc.wantError || !slices.Equal(calls, tc.want) {
				t.Fatalf("calls %v, error %v; want calls %v, error %v", calls, err, tc.want, tc.wantError)
			}
			if tc.name == "lost reply after all" && !errors.Is(err, lost) {
				t.Fatalf("lost reply returned %v", err)
			}
			switch tc.name {
			case "no terminal":
				if screen.Len() != 0 {
					t.Fatalf("nonterminal command prompted: %s", &screen)
				}
				return
			case "failed review":
				if !errors.Is(err, reviewErr) {
					t.Fatalf("failed review returned %v", err)
				}
				return
			case "canceled review":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled review returned %v", err)
				}
				return
			}
			review, after, found := strings.Cut(screen.String(), first)
			if !found || !strings.Contains(review, "alpha —") || !strings.Contains(review, "charlie —") ||
				strings.Contains(review, "beta —") || strings.Contains(review, "stopped —") ||
				!strings.Contains(after, restart) || strings.Contains(after, "/all]") {
				t.Fatalf("wrong recreation offer: %s", &screen)
			}
			if !strings.Contains(logs.String(), "yoloctl box recreate stopped --space test --no-attach") {
				t.Fatalf("missing stopped follow-up: %s", &logs)
			}
			if (tc.name == "changed declaration after all" || tc.name == "changed run after all") && (!strings.Contains(logs.String(), "charlie (box state or action changed since the plan): yoloctl space upgrade test") ||
				strings.Contains(logs.String(), "box inspect charlie")) {
				t.Fatalf("missing changed-target follow-up: %s", &logs)
			}
		})
	}
}

func TestSpaceUpgradeGroupedConsentSkipsDeclarationChangedDuringPlanning(t *testing.T) {
	alpha := upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	beta := upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	charlie := upgradeTestBox("charlie", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	editedBeta := beta
	editedConfig := *beta.Config
	editedConfig.Privileged = true
	editedBeta.Config = &editedConfig
	current := map[string]boxstate.Box{alpha.Name: alpha, beta.Name: editedBeta, charlie.Name: charlie}
	var screen, logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	var recreated []string
	readInventory := false
	ops := spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, in: strings.NewReader("all\n"), errw: &screen,
			inventory: func(context.Context) ([]boxstate.Box, error) {
				if !readInventory {
					readInventory = true
					return []boxstate.Box{alpha, beta, charlie}, nil
				}
				return []boxstate.Box{alpha, editedBeta, charlie}, nil
			},
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				var views []boxDriftView
				for _, name := range names {
					views = append(views, upgradeTestDrift(t, current[name], boxstate.DriftNeedsRecreate))
				}
				return views, nil
			},
		},
		room: upgradeNoRoom,
		recreate: func(_ context.Context, r spaceUpgradeRow) error {
			recreated = append(recreated, r.box.Name)
			return nil
		},
	}
	err := runSpaceUpgrade(t.Context(), "test", ops)
	if !slices.Equal(recreated, []string{"alpha", "charlie"}) || err == nil || !strings.Contains(err.Error(), "2 box actions completed, 1 outstanding") {
		t.Fatalf("recreated %v, error %v; want alpha and charlie recreated, beta outstanding", recreated, err)
	}
	if prompt := screen.String(); !strings.Contains(prompt, "alpha —") || !strings.Contains(prompt, "charlie —") ||
		strings.Contains(prompt, "beta —") || !strings.Contains(prompt, "recreate box alpha? [y/N/all]") {
		t.Fatalf("wrong recreation offer: %s", prompt)
	}
	if !strings.Contains(logs.String(), "beta (box declaration changed during upgrade planning): yoloctl space upgrade test") ||
		strings.Contains(logs.String(), "box inspect beta") {
		t.Fatalf("missing rerun remedy: %s", &logs)
	}
}

// A chat box whose agent did not start after its migration is left once in the
// outstanding list. The ordinary boxes are still reviewed.
func TestSpaceUpgradeListsMigratedAgentThatDidNotStart(t *testing.T) {
	coder := upgradeTestBox("coder", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	other := upgradeTestBox("other", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	const line = "coder (agent session startup failed): provider credentials expired"
	for _, tc := range []struct {
		level     prettylog.Verbosity
		planFails bool
	}{{prettylog.Normal, false}, {prettylog.Quiet, false}, {prettylog.Errors, false}, {prettylog.Normal, true}} {
		planFails := tc.planFails
		var logs bytes.Buffer
		log := prettylog.New(&logs, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: tc.level})
		restore := logging.SetLogger(log)
		t.Cleanup(func() { _ = log.Close(); restore() })
		var restarted []string
		ops := spaceUpgradeOps{
			chatHandled:    map[string]string{coder.Name: coder.Config.ID},
			chatNotStarted: []chatAgentNotStarted{{Box: coder.Name, Reason: "provider credentials expired"}},
			sessionRestartOffer: sessionRestartOffer{
				inventory: func(context.Context) ([]boxstate.Box, error) {
					if planFails {
						return nil, errors.New("inventory unavailable")
					}
					return []boxstate.Box{coder, other}, nil
				},
				drift: func(context.Context, []string) ([]boxDriftView, error) {
					return []boxDriftView{upgradeTestDrift(t, other, boxstate.DriftInSync)}, nil
				},
				errw: io.Discard,
				restart: func(_ context.Context, name, _ string, _ bool) error {
					restarted = append(restarted, name)
					return nil
				},
			},
			room: upgradeNoRoom,
		}
		err := runSpaceUpgrade(t.Context(), "test", ops)
		if err == nil {
			t.Fatal("upgrade succeeded with an agent that did not start")
		}
		if planFails {
			if strings.Count(err.Error(), line) != 1 {
				t.Fatalf("planning failure lost the agent that did not start: %v", err)
			}
			continue
		}
		if !slices.Equal(restarted, []string{"other"}) || !strings.Contains(err.Error(), "1 box action completed, 1 outstanding") || strings.Count(logs.String(), line) != 1 {
			t.Fatalf("level %v: restarted %v, error %v\n%s", tc.level, restarted, err, &logs)
		}
	}
}

func TestSpaceUpgradeSkipsChatHandledBoxes(t *testing.T) {
	moved := upgradeTestBox("moved", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	reused := upgradeTestBox("reused", boxstate.RuntimeStopped, "")
	other := upgradeTestBox("other", boxstate.RuntimeStopped, "")
	var screen bytes.Buffer
	var recreated []string
	ops := spaceUpgradeOps{
		chatHandled: map[string]string{moved.Name: moved.Config.ID, reused.Name: "retired-declaration"},
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, in: strings.NewReader("y\n"), errw: &screen,
			inventory: func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{moved, reused, other}, nil },
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				if !slices.Equal(names, []string{other.Name}) {
					t.Fatalf("ordinary review read %v", names)
				}
				d := upgradeTestDrift(t, other, boxstate.DriftInSync)
				d.LegacyRuntime = true
				return []boxDriftView{d}, nil
			},
			restart: func(context.Context, string, string, bool) error {
				t.Fatal("ordinary review restarted a box")
				return nil
			},
		},
		room: upgradeNoRoom,
		recreate: func(_ context.Context, r spaceUpgradeRow) error {
			recreated = append(recreated, r.box.Name)
			return nil
		},
	}
	if err := runSpaceUpgrade(t.Context(), "test", ops); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(recreated, []string{other.Name}) || strings.Contains(screen.String(), "/all]") ||
		!strings.HasSuffix(screen.String(), "Recreate other to migrate it? Otherwise it might not work. [y/N]: ") {
		t.Fatalf("recreated %v, review %q", recreated, &screen)
	}
}

func TestSpaceUpgradeRecreateTargetRejectsReplacement(t *testing.T) {
	unprivileged := false
	details := &container.Details{
		ID: strings.Repeat("a", 64), Running: true, StartedAt: "start", PID: 50,
		Privileged: &unprivileged, Command: []string{sandbox.BinaryDirContainerPath + "/openshell-sandbox"},
	}
	target := upgradeTarget{Run: container.RunOf(details), Mode: agentbox.RuntimeModeConfined, Running: true}
	ctx := context.WithValue(t.Context(), upgradeRecreateKey{}, target)
	if err := checkUpgradeRecreateTarget(ctx, details); err != nil {
		t.Fatal(err)
	}
	replaced := *details
	replaced.StartedAt = "next"
	for _, got := range []*container.Details{&replaced, nil} {
		if err := checkUpgradeRecreateTarget(ctx, got); err == nil {
			t.Fatal("different or missing run accepted")
		}
	}
}

// A box at the room's server name is never recreated by the upgrade: the
// old server box only goes through the room's move, and a service room
// reserves the name. Other rows go on as usual.
func TestSpaceUpgradeLeavesTheChatServerNameAndRestartsWorkload(t *testing.T) {
	roomID, serverID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	server := upgradeTestBox("actual-server", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	server.Config.ID = serverID
	server.Config.SessionCommand = agentbox.ChatServerCommand()
	workload := upgradeTestBox("workload", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	workload.Config.SessionCommand = []string{"schedule"}
	plain := upgradeTestBox("chat", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	other := upgradeTestBox("zulu", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	boxes := []boxstate.Box{server, workload, plain, other}
	drift := map[string]boxDriftView{
		other.Name:    upgradeTestDrift(t, other, boxstate.DriftNeedsRecreate),
		server.Name:   upgradeTestDrift(t, server, boxstate.DriftNeedsRecreate),
		workload.Name: upgradeTestDrift(t, workload, boxstate.DriftInSync),
		plain.Name:    upgradeTestDrift(t, plain, boxstate.DriftInSync),
	}
	var calls []string
	room := &managedchat.Room{ID: roomID, Server: managedchat.Box{Name: server.Name, ID: serverID}, Backend: managedchat.ServerBackendVM}
	ops := spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, in: strings.NewReader("y\n"), errw: io.Discard,
			inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				var view []boxDriftView
				for _, name := range names {
					view = append(view, drift[name])
				}
				return view, nil
			},
			restart: func(_ context.Context, name, holder string, startWorkload bool) error {
				if startWorkload != (name == workload.Name) || holder != "77@start" {
					t.Fatalf("wrong restart: %s %s %v", name, holder, startWorkload)
				}
				calls = append(calls, "restart "+name)
				return nil
			},
		},
		room: func(context.Context) (managedchat.Status, error) {
			return managedchat.Status{Room: room, ServerReady: true}, nil
		},
		recreate: func(_ context.Context, row spaceUpgradeRow) error {
			calls = append(calls, "recreate "+row.box.Name)
			return nil
		},
	}
	var logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	if err := runSpaceUpgrade(t.Context(), "test", ops); err == nil || err.Error() != "controller updated; 3 box actions completed, 1 outstanding" {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	want := []string{"restart chat", "restart workload", "recreate zulu"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	if !strings.Contains(logs.String(), "the chat service reserves this name") || !strings.Contains(logs.String(), "yoloctl box destroy actual-server --space test") {
		t.Fatalf("the reserved name has no action:\n%s", logs.String())
	}
}

func TestSpaceUpgradeRefusesOperator(t *testing.T) {
	stubOperatorClient(t, &controller.OperatorClient{Space: "dev"})
	root := newClientRootCmd()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"space", "upgrade", "dev"})
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "operator") {
		t.Fatalf("operator space upgrade returned %v", err)
	}
}

type upgradeDeploymentProbe struct {
	controllerDeploymentVM
	require func(string) error
}

func (p upgradeDeploymentProbe) RequireAccountDisk(_ context.Context, space, _ string) error {
	return p.require(space)
}

func TestSpaceUpgradeSelectsThisBuildWithoutStartFlags(t *testing.T) {
	shortYoloctlHome(t)
	boot := imageUpdateFixture(t)
	boot.VM.Backend, boot.VM.Image = "lima", ""
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	stubOperatorClient(t, nil)
	oldDeploy, oldCheck := newDeploymentVM, checkCommandVMCompatibility
	t.Cleanup(func() {
		newDeploymentVM, checkCommandVMCompatibility = oldDeploy, oldCheck
	})
	var checks int
	checkCommandVMCompatibility = func(_ context.Context, got *spaceconfig.Bootstrap) error {
		checks++
		if got.Name != boot.Name {
			t.Fatalf("checked space %s, want %s", got.Name, boot.Name)
		}
		return nil
	}
	probe := errors.New("stop before the fixture touches any disk or VM")
	newDeploymentVM = func() controllerDeploymentVM {
		return upgradeDeploymentProbe{require: func(got string) error {
			if got != boot.Name {
				t.Fatalf("selected space %s, want %s", got, boot.Name)
			}
			return probe
		}}
	}
	// The running space has no chat room, so the update goes on.
	oldLookup, oldInventory := controllerSpaceLookup, readRetainedChatInventory
	t.Cleanup(func() { controllerSpaceLookup, readRetainedChatInventory = oldLookup, oldInventory })
	controllerSpaceLookup = func(_ context.Context, got string) (vmhost.Instance, bool, error) {
		if got != boot.Name {
			t.Fatalf("looked up space %s, want %s", got, boot.Name)
		}
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if participants || selected.Name != boot.Name {
			t.Fatalf("wrong retained room request: %+v", selected)
		}
		return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: selected.DiskID}}, nil
	}
	t.Setenv("YOLOCTL_SPACE", boot.Name)
	root := newClientRootCmd()
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"space", "upgrade"})
	if err := root.ExecuteContext(t.Context()); !errors.Is(err, probe) || checks != 1 {
		t.Fatalf("implicit upgrade target did not attempt controller selection: %v, compatibility checks %d", err, checks)
	}
}

func TestSpaceUpgradeRepeatsLoggedEffectsAtNamedPrompt(t *testing.T) {
	b := upgradeTestBox("sandbox", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	b.Config.Privileged = true
	d := upgradeTestDrift(t, b, boxstate.DriftNeedsRecreate)
	const helperReason = "uses the OpenShell helper of an earlier yoloctl build"
	d.Reasons = []boxstate.Reason{{Code: boxstate.ReasonHelperRecreate, Message: helperReason}}
	r := spaceUpgradeRow{box: b, drift: d, action: upgradeRecreate, confirm: true, migration: true}
	var screen bytes.Buffer
	consent, err := confirmSpaceUpgrade(t.Context(), bufio.NewReader(strings.NewReader("y\n")), &screen, "test", r, nil)
	if err != nil || consent != upgradeAccepted {
		t.Fatalf("affirmative answer: %v, %v", consent, err)
	}
	out := screen.String()
	if !strings.Contains(out, "notice: host>yoloctl: "+helperReason) {
		t.Fatalf("missing prefixed review: %s", out)
	}
	for _, want := range []string{
		"Container-only files are lost", "Workdir, account state and separate cache are kept",
		"space-VM root",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt lacks %q: %s", want, out)
		}
	}
	const prompt = "Recreate sandbox to migrate it? Otherwise it might not work. [y/N]: "
	if !strings.HasSuffix(out, prompt) {
		t.Fatalf("wrong prompt: %s", out)
	}
	b.Config.Privileged = false
	screen.Reset()
	consent, err = confirmSpaceUpgrade(t.Context(), bufio.NewReader(strings.NewReader("n\n")), &screen, "test", r, nil)
	if err != nil || consent != upgradeDeclined {
		t.Fatalf("negative answer: %v, %v", consent, err)
	}
	if out = screen.String(); strings.Contains(out, "reconnect and re-arm") || strings.Contains(out, "space-VM root") {
		t.Fatalf("ordinary prompt has the wrong warnings: %s", out)
	}
}

func TestSpaceUpgradeGroupedReviewShowsEffectsBeforeConsent(t *testing.T) {
	quiet := prettylog.New(io.Discard, prettylog.Options{Verbosity: prettylog.Quiet})
	t.Cleanup(func() { _ = quiet.Close() })
	t.Cleanup(logging.SetLogger(quiet))
	enter := upgradeTestBox("enter-root", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	enter.Config.Agent = "codex"
	enter.Config.Privileged = true
	enterDrift := upgradeTestDrift(t, enter, boxstate.DriftNeedsRecreate)
	move := &enterDrift.Upgrade.ChatFolders[1]
	move.Folder, move.Saved, move.Inode = "airc", "airc-before-chat-2", 7
	leave := upgradeTestBox("leave-root", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	leaveDrift := upgradeTestDrift(t, leave, boxstate.DriftNeedsRecreate)
	leaveDrift.Upgrade.Mode = agentbox.RuntimeModePrivileged
	rows := []spaceUpgradeRow{
		{box: enter, drift: enterDrift, action: upgradeRecreate, reason: "uses the OpenShell helper of an earlier yoloctl build", migration: true},
		{box: leave, drift: leaveDrift, action: upgradeRecreate, reason: "saved mode changed"},
	}
	var screen bytes.Buffer
	consent, err := confirmSpaceUpgrade(t.Context(), bufio.NewReader(strings.NewReader("all\n")), &screen, "test", rows[0], rows)
	if err != nil || consent != upgradeAcceptedAll {
		t.Fatalf("all answer: %v, %v", consent, err)
	}
	out := screen.String()
	const prompt = "Recreate enter-root to migrate it? Otherwise it might not work. [y/N/all]: "
	if !strings.HasSuffix(out, prompt) || strings.Count(out, recreationEffects) != 1 || strings.Count(out, "space-VM root") != 2 {
		t.Fatalf("wrong grouped review: %s", out)
	}
	for _, want := range []string{
		"enter-root — uses the OpenShell helper", "leave-root — saved mode changed",
		"Current mode confined, saved mode privileged", "Current mode privileged, saved mode confined",
		"Privileged launches: enter-root",
		"Keep the existing contents of airc in airc-before-chat-2.",
		"The box will try to start its agent session without attaching.",
		"Box enter-root: the agent session default is unavailable",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in grouped review: %s", want, out)
		}
	}
	stopped := rows[0]
	stopped.box.Runtime = boxstate.RuntimeStopped
	stopped.drift = upgradeTestDrift(t, stopped.box, boxstate.DriftNeedsRecreate)
	shell := rows[0]
	shellConfig := *shell.box.Config
	shellConfig.Agent = "none"
	shell.box.Config = &shellConfig
	for _, row := range []spaceUpgradeRow{stopped, shell} {
		if strings.Contains(strings.Join(spaceUpgradeSpecificEffects(row), "\n"), "try to start its agent session") {
			t.Fatalf("unexpected agent launch effect: %+v", row)
		}
	}
}

func TestSpaceUpgradeDeclinedOrUnansweredMigrationStopsOldRun(t *testing.T) {
	box := upgradeTestBox("older", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	for _, tc := range []struct {
		name, answer        string
		interactive, legacy bool
		want                string
		wantError           bool
	}{
		{"declined", "n\n", true, false, "stop", false},
		{"blank", "\n", true, false, "stop", false},
		{"nonterminal", "", false, false, "stop", true},
		{"eof", "", true, false, "stop", true},
		{"accepted", "y\n", true, false, "recreate", false},
		{"declined-pre-native", "n\n", true, true, "stop", false},
		{"accepted-pre-native", "y\n", true, true, "recreate", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drift := upgradeTestDrift(t, box, boxstate.DriftInSync)
			if tc.legacy {
				drift.LegacyRuntime = true
			} else {
				drift.Reasons = []boxstate.Reason{{Code: boxstate.ReasonLauncherRecreate, Message: agentbox.RecreateWarning("test", box.Name)}}
			}
			var calls []string
			var logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: tc.interactive, in: strings.NewReader(tc.answer), errw: io.Discard,
					inventory: func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{box}, nil },
					drift:     func(context.Context, []string) ([]boxDriftView, error) { return []boxDriftView{drift}, nil },
					restart: func(context.Context, string, string, bool) error {
						t.Fatal("migration reached the restart path")
						return nil
					},
				},
				room: upgradeNoRoom,
				stop: func(_ context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
					if target.Name != box.Name || target.Target.Run != drift.Upgrade.Run {
						t.Fatalf("wrong stop target %+v", target)
					}
					calls = append(calls, "stop")
					return upgradeFinalStopResult{Stopped: true}, nil
				},
				recreate: func(context.Context, spaceUpgradeRow) error {
					calls = append(calls, "recreate")
					return nil
				},
			}
			err := runSpaceUpgrade(t.Context(), "test", ops)
			if got := strings.Join(calls, ","); got != tc.want || (err != nil) != tc.wantError {
				t.Fatalf("actions %v, error %v, want %s and error %v", calls, err, tc.want, tc.wantError)
			}
			if tc.want == "stop" {
				if out := logs.String(); !strings.Contains(out, upgradeStopWarning) || !strings.Contains(out, "stopped: needs recreation, run yoloctl box recreate older --space test") || (!tc.wantError && !strings.Contains(out, "Replacements declined for 1 box.")) {
					t.Fatalf("declined migration output: %s", out)
				}
			}
		})
	}
}

func TestSpaceUpgradeFailureKeepsOutstandingAndRecoveryHints(t *testing.T) {
	declined := upgradeTestBox("declined", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	manual := upgradeTestBox("ports", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)
	failing := upgradeTestBox("worker", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	failing.Config.SessionCommand = []string{"true"}
	later := upgradeTestBox("z-last", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
	boxes := []boxstate.Box{declined, failing, manual, later}
	var logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	lost := errors.New("lost restart reply")
	ops := spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, in: strings.NewReader("n\n"), errw: io.Discard,
			inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				drift := make([]boxDriftView, 0, len(names))
				for _, b := range boxes {
					if !slices.Contains(names, b.Name) {
						continue
					}
					state := boxstate.DriftInSync
					switch b.Name {
					case declined.Name:
						state = boxstate.DriftNeedsRecreate
					case manual.Name:
						state = boxstate.DriftLiveOnly
					}
					drift = append(drift, upgradeTestDrift(t, b, state))
				}
				return drift, nil
			},
			restart: func(_ context.Context, name, _ string, restore bool) error {
				if name != failing.Name || !restore {
					t.Fatalf("unexpected restart %s, restore %v", name, restore)
				}
				return lost
			},
		},
		room: upgradeNoRoom,
	}
	if err := runSpaceUpgrade(t.Context(), "test", ops); !errors.Is(err, lost) {
		t.Fatalf("lost reply returned %v", err)
	}
	for _, want := range []string{"Replacements declined for 1 box.", "yoloctl box recreate declined --space test",
		"Outstanding box actions", "yoloctl box reconcile ports --space test",
		"yoloctl box attach worker --space test", "Box actions not attempted", "z-last"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("missing %q in output:\n%s", want, logs.String())
		}
	}
}

func TestSpaceUpgradeDefersKnownStoppedDrift(t *testing.T) {
	const space = "test"
	for _, tc := range []struct {
		name  string
		drift boxstate.DriftState
		verb  string
	}{
		{"immutable", boxstate.DriftNeedsRecreate, "recreate"},
		{"policy", boxstate.DriftNeedsRestart, "start"},
		{"ports", boxstate.DriftLiveOnly, "start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			box := upgradeTestBox(tc.name, boxstate.RuntimeStopped, "")
			drift := upgradeTestDrift(t, box, tc.drift)
			var prompts, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			ops := spaceUpgradeOps{
				sessionRestartOffer: sessionRestartOffer{
					interactive: true, in: strings.NewReader("y\n"), errw: &prompts,
					inventory: func(context.Context) ([]boxstate.Box, error) { return []boxstate.Box{box}, nil },
					drift:     func(context.Context, []string) ([]boxDriftView, error) { return []boxDriftView{drift}, nil },
				},
				room: upgradeNoRoom,
			}
			if err := runSpaceUpgrade(t.Context(), space, ops); err != nil {
				t.Fatal(err)
			}
			out := logs.String()
			want := fmt.Sprintf("yoloctl box %s %s --space %s", tc.verb, box.Name, space)
			if prompts.Len() != 0 || !strings.Contains(out, want) || strings.Contains(out, "Boxes left as you chose") {
				t.Fatalf("stopped box prompted or lacked its follow-up: %q\n%s", prompts.String(), out)
			}
		})
	}
}

func TestSpaceUpgradeStoredProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, mode := range []string{"keep", "new", "unmanaged"} {
		b := upgradeTestBox("demo", boxstate.RuntimeRunning, boxstate.SessionBuildOther)
		b.Config.Agent, b.Config.Model = "pi", "bare"
		b.Config.AgentSession = &agentbox.AgentSession{Default: mode}
		b.ModelNotice = storedModelNotice(b.Config)
		if b.ModelNotice == "" {
			t.Fatal("missing model notice")
		}
		blocked := mode != "unmanaged"
		for _, drift := range []boxstate.DriftState{boxstate.DriftInSync, boxstate.DriftNeedsRestart, boxstate.DriftNeedsRecreate} {
			row := classifySpaceUpgradeBox(b.Space, b, upgradeTestDrift(t, b, drift), managedchat.Status{}, nil)
			if drift != boxstate.DriftNeedsRecreate {
				if blocked && (row.action != upgradeKeep || row.command != "" || row.confirm || row.finalStop) || !blocked && row.action != upgradeRestart {
					t.Errorf("%s/%s: %+v", mode, drift, row)
				}
				continue
			}
			if row.action != upgradeRecreate || !row.confirm || !row.finalStop {
				t.Fatalf("lost consent or stop: %+v", row)
			}
			req, err := upgradeRecreateRequest(b.Space, row)
			if err != nil || flagTrue(req.Flags, reportAgentStartupFlag) == blocked || !flagTrue(req.Flags, "no-attach") {
				t.Errorf("mode %s flags=%v error=%v", mode, req.Flags, err)
			}
			if slices.Contains(spaceUpgradeSpecificEffects(row), "The replacement box will stay stopped until you start it after correcting the model.") != blocked {
				t.Errorf("mode %s effects=%v", mode, spaceUpgradeSpecificEffects(row))
			}
		}
	}
}
