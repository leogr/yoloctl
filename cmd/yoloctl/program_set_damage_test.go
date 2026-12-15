package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

var testDamageCause = browserbridge.DamagedCurrentSet{Err: errors.New("installed program set directory has missing or unexpected members")}

func testSetDamage(space string) error {
	return agentbox.ProgramSetDamage{Space: space, Cause: testDamageCause}
}

// stubProgramSetDamage makes this VM's copy of the box programs damaged, or
// healthy with damaged false, and counts how often it is asked.
func stubProgramSetDamage(t *testing.T, damaged bool) *int {
	t.Helper()
	calls := 0
	previous := damagedProgramSetFn
	damagedProgramSetFn = func(space string) error {
		calls++
		if damaged {
			return testSetDamage(space)
		}
		return nil
	}
	t.Cleanup(func() { damagedProgramSetFn = previous })
	return &calls
}

// Each controller place that would advise a box recreate names the space
// recreation on a damaged copy; its healthy control keeps today's text.
func TestProgramSetDamageReplacesTheBoxRecreateAdvice(t *testing.T) {
	sentence := testSetDamage("work").Error()
	recreate := agentbox.DiffPlan{NeedsRecreate: true, RecreateReason: "image: a -> b"}
	restart := agentbox.DiffPlan{NeedsRestart: true, RestartReason: "lacks its temporary directory"}
	healthyRecreate := managedServerPlanError(recreate, "chat", "work").Error()
	healthyRestart := managedServerPlanError(restart, "chat", "work").Error()
	stubProgramSetDamage(t, true)
	if err := managedServerPlanError(recreate, "chat", "work"); err == nil || err.Error() != sentence {
		t.Fatalf("chat server recreate = %v", err)
	}
	if err := managedServerPlanError(restart, "chat", "work"); err == nil || err.Error() != healthyRestart || !strings.Contains(healthyRecreate, "box recreate chat") {
		t.Fatalf("chat server restart = %v", err)
	}

	for export, action := range map[bool]string{false: "read this image", true: "export this attachment"} {
		damaged := missingChatRelay{box: "chat", space: "work", export: export, damage: testDamageCause}.Error()
		if want := "This VM's copy of the box programs is damaged. To " + action + ", run yoloctl space recreate work. It removes"; !strings.HasPrefix(damaged, want) || !strings.HasSuffix(damaged, "Cause: "+testDamageCause.Error()) {
			t.Fatalf("relay line = %s", damaged)
		}
		if healthy := (missingChatRelay{box: "chat", space: "work", export: export}).Error(); healthy != "To "+action+", run yoloctl box recreate chat --space work. Recreation removes files stored only in that container." {
			t.Fatalf("healthy relay line = %s", healthy)
		}
	}

	// Case 6: the restart remedy is unchanged; the recreate remedy names the
	// space recreation in place of the box recreate.
	for _, damage := range []string{"", sentence} {
		if got, want := staleSessionMessage("work", "coder", remedyRestart, "", damage, ""), staleSessionMessage("work", "coder", remedyRestart, "", "", ""); got != want {
			t.Fatalf("restart remedy with damage %q = %s", damage, got)
		}
	}
	got := staleSessionMessage("work", "coder", remedyRecreate, "image: a -> b", sentence, "")
	if !strings.Contains(got, "box \"coder\" also requires recreation (image: a -> b), which a restart refuses. "+sentence) || strings.Contains(got, "box recreate") {
		t.Fatalf("recreate remedy = %s", got)
	}

	// box inspect lists the reason and drops the helper's box recreate.
	helper := boxstate.Reason{Code: boxstate.ReasonHelperRecreate, Message: agentbox.DefaultHelperChange}
	damage := boxstate.Reason{Code: boxstate.ReasonProgramSetDamaged, Message: sentence}
	d := buildInspectDrift(boxstate.Box{Name: "coder", Space: "work", Reasons: []boxstate.Reason{helper, damage}})
	if d.ProgramSetDamage != sentence || strings.Contains(strings.Join(d.Reasons, "\n"), "Apply with") || !strings.Contains(strings.Join(d.Reasons, "\n"), "program_set_damaged: "+sentence) {
		t.Fatalf("damaged inspect drift = %+v", d)
	}
	if d := buildInspectDrift(boxstate.Box{Name: "coder", Space: "work", Reasons: []boxstate.Reason{helper}}); d.ProgramSetDamage != "" || !strings.Contains(strings.Join(d.Reasons, "\n"), "Apply with yoloctl box recreate coder --space work.") {
		t.Fatalf("healthy inspect drift = %+v", d)
	}
}

// Case 2: a chat server on an older set, or with no program mount, whose
// replacement would bind a damaged current set gets the space line; with a
// healthy replacement it keeps the box line.
func TestChatLaunchOnAnOlderSetNamesADamagedReplacement(t *testing.T) {
	room := &managedchat.Room{Server: managedchat.Box{Name: "chat"}}
	restore := chatClientLaunchAvailableFn
	t.Cleanup(func() { chatClientLaunchAvailableFn = restore })
	const boxLine = "To open chat, run yoloctl box recreate chat --space work. Recreation removes files stored only in that container."
	spaceLine := agentbox.ProgramSetDamage{Space: "work", Action: "open chat", Cause: testDamageCause}.Error()
	for name, tc := range map[string]struct {
		conn      managedChatConnection
		available func(*container.Details) (bool, error)
	}{
		"older set":         {available: func(*container.Details) (bool, error) { return false, nil }},
		"no program mount":  {conn: managedChatConnection{details: &container.Details{}}, available: restore},
		"unreadable set":    {available: func(*container.Details) (bool, error) { return false, errors.New("receipt unavailable") }},
		"server's own copy": {available: func(*container.Details) (bool, error) { return false, testDamageCause }},
	} {
		t.Run(name, func(t *testing.T) {
			chatClientLaunchAvailableFn = tc.available
			tc.conn.Room = room
			stubProgramSetDamage(t, true)
			if _, err := tc.conn.clientArgv("work", "person", true, true); err == nil || err.Error() != spaceLine {
				t.Fatalf("damaged replacement = %v\nwant %s", err, spaceLine)
			}
			if name == "server's own copy" {
				return
			}
			stubProgramSetDamage(t, false)
			if _, err := tc.conn.clientArgv("work", "person", true, true); err == nil || !strings.HasPrefix(err.Error(), boxLine) {
				t.Fatalf("healthy replacement = %v", err)
			}
		})
	}
	// A server whose launcher works is not asked.
	calls := stubProgramSetDamage(t, true)
	chatClientLaunchAvailableFn = func(*container.Details) (bool, error) { return true, nil }
	conn := managedChatConnection{Room: room}
	if _, err := conn.clientArgv("work", "person", true, true); err != nil || *calls != 0 {
		t.Fatalf("working launcher: %v, asked %d times", err, *calls)
	}
}

// The dry-run plan prints the sentence after a create or recreate line and
// asks nothing for a plan that needs no new container.
func TestDryRunPlanNamesTheSpaceRecreate(t *testing.T) {
	cfg := &agentbox.Config{Name: "coder", Space: "default", Agent: "none", Account: "none", Image: "img:desired", Workdir: agentbox.NewEphemeralWorkdir("coder")}
	image, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sentence := testSetDamage("default").Error()
	for name, actual := range map[string]agentbox.ActualState{
		"create":   {},
		"recreate": {Exists: true, Image: "img:old", ReadOnlyWD: !cfg.WorkdirWritable(), PolicyContent: preMountFixturePolicy(t, cfg)},
	} {
		stubProgramSetDamage(t, true)
		var out bytes.Buffer
		if err := printDryRun(&out, cfg, actual); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if !strings.HasPrefix(lines[0], "PLAN: "+name+" container") || len(lines) < 2 || lines[1] != sentence {
			t.Fatalf("%s plan: %s", name, out.String())
		}
		stubProgramSetDamage(t, false)
		out.Reset()
		if err := printDryRun(&out, cfg, actual); err != nil || strings.Contains(out.String(), "space recreate") {
			t.Fatalf("healthy %s plan: %s %v", name, out.String(), err)
		}
	}
	calls := stubProgramSetDamage(t, true)
	var out bytes.Buffer
	actual := agentbox.ActualState{Exists: true, Image: image, ReadOnlyWD: !cfg.WorkdirWritable(), PolicyContent: preMountFixturePolicy(t, cfg)}
	if err := printDryRun(&out, cfg, actual); err != nil || out.String() != "PLAN: no changes\n" || *calls != 0 {
		t.Fatalf("unchanged box: %q %v, asked %d times", out.String(), err, *calls)
	}
}

// Case 3: on a damaged copy the offer asks nothing, warns once with the
// sentence and goes on as after "no"; a healthy one still prompts.
func TestRecreateOfferWarnsInsteadOfPromptingOnDamage(t *testing.T) {
	previous := recreateOfferInteractive
	t.Cleanup(func() { recreateOfferInteractive = previous })
	recreateOfferInteractive = func(*cobra.Command) bool { return true }
	sentence := testSetDamage("work").Error()
	drift := `{"identity":{"runtime":"stopped"},"drift":{"strategy":"recreate","reason":"image: a -> b"%s}}`
	launcher := `{"identity":{"runtime":"stopped","agent":"codex","session":"none"},"drift":{"strategy":"none (in sync)","reasons":["launcher_recreate: old"]%s}}`
	damaged := `,"program_set_damage":"` + sentence + `"`
	for name, report := range map[string]string{"drift": drift, "launcher": launcher} {
		for _, broken := range []bool{false, true} {
			extra := ""
			if broken {
				extra = damaged
			}
			wire, logger := captureCLIRecords(t)
			var calls []offerCall
			cmd, errw := offerCmd("y\n")
			if err := offerRecreate(cmd, offerTarget(strings.Replace(report, "%s", extra, 1), &calls), "api", offerAttach, nil); err != nil {
				t.Fatal(err)
			}
			if err := logger.Close(); err != nil {
				t.Fatal(err)
			}
			warned := 0
			for _, record := range readCLIRecords(t, wire) {
				if record.Message == sentence {
					warned++
				}
			}
			prompted := strings.Contains(errw.String(), "[y/N]")
			recreated := len(calls) == 2 && calls[1].method == "box.recreate"
			if broken && (prompted || recreated || warned != 1) || !broken && (!prompted || !recreated || warned != 0) {
				t.Fatalf("%s, damaged %v: prompt %q, calls %+v, %d warnings", name, broken, errw.String(), calls, warned)
			}
		}
	}
}

// Case 5: a new session with image drift on a damaged copy is refused with the
// sentence; with no image drift it starts, as today.
func TestFreshSessionOnADamagedCopy(t *testing.T) {
	for _, tc := range []struct {
		actual string
		refuse bool
	}{{"local/recipe:old", true}, {"local/recipe:new", false}} {
		sessionImageFixture(t, tc.actual, nil)
		fixture := newBoxStateResolver
		newBoxStateResolver = func() boxstate.Resolver {
			r := fixture()
			r.ProgramSetDamage = testSetDamage
			return r
		}
		err := guardFreshSessionImage(t.Context(), "work", "coder")
		newBoxStateResolver = fixture
		if tc.refuse && (err == nil || err.Error() != testSetDamage("work").Error()) || !tc.refuse && err != nil {
			t.Fatalf("image %s: %v", tc.actual, err)
		}
	}
}

// A damaged candidate shows the space remedy without asking for box consent.
func TestSpaceUpgradeRowOnADamagedCopy(t *testing.T) {
	sentence := testSetDamage("test").Error()
	damage := boxstate.Reason{Code: boxstate.ReasonProgramSetDamaged, Message: sentence}
	for _, tc := range []struct {
		name    string
		runtime boxstate.RuntimeState
		build   boxstate.SessionBuild
		drift   boxstate.DriftState
		reason  boxstate.ReasonCode
	}{
		{"running-settings", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftNeedsRecreate, boxstate.ReasonDriftNeedsRecreate},
		{"stopped-launcher", boxstate.RuntimeStopped, "", boxstate.DriftInSync, boxstate.ReasonLauncherRecreate},
		{"running-launcher", boxstate.RuntimeRunning, boxstate.SessionBuildOther, boxstate.DriftInSync, boxstate.ReasonLauncherRecreate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := upgradeTestBox("box", tc.runtime, tc.build)
			d := upgradeTestDrift(t, b, tc.drift)
			d.Reasons = []boxstate.Reason{{Code: tc.reason, Message: agentbox.RecreateWarning(b.Name)}}
			healthy := classifySpaceUpgradeBox("test", b, d, managedchat.Status{}, nil)
			d.Reasons = append(d.Reasons, damage)
			r := classifySpaceUpgradeBox("test", b, d, managedchat.Status{}, nil)
			if r.action != upgradeManual || r.confirm || r.damage != sentence || r.command != "yoloctl space recreate test" {
				t.Fatalf("damaged row = %+v", r)
			}
			if healthy.command != upgradeRecreateCommand("test", "box") || healthy.damage != "" {
				t.Fatalf("healthy row = %+v", healthy)
			}
			var logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			reportSpaceUpgradeRow(r)
			if !strings.Contains(logs.String(), sentence) || strings.Contains(logs.String(), "box recreate") {
				t.Fatalf("damaged row advice: %s", &logs)
			}
		})
	}
}

// Automatic update of a box whose set has no native installer names the space
// recreation on a damaged copy, in place of the box recreate.
func TestNativeAutoUpdateOnADamagedCopy(t *testing.T) {
	id := strings.Repeat("f", 64)
	c, _ := maintenanceTargetFixture(t, `[{"Id":"`+id+`","Name":"old-agy","Mounts":[]}]`)
	stubProgramSetDamage(t, true)
	err := installAgentLatest(t.Context(), c, id, "old-agy", &agentprofile.Profile{NativeRelease: "antigravity"})
	if !errors.Is(err, errNativeInstallerAbsent) || !strings.Contains(err.Error(), testSetDamage(c.Env()).Error()) || strings.Contains(err.Error(), "box recreate") {
		t.Fatalf("damaged copy: %v", err)
	}
	stubProgramSetDamage(t, false)
	if err := installAgentLatest(t.Context(), c, id, "old-agy", &agentprofile.Profile{NativeRelease: "antigravity"}); !strings.Contains(fmtErr(err), "box recreate old-agy") {
		t.Fatalf("healthy copy: %v", err)
	}
}

func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// A start that needs a new container on a damaged copy is refused before any
// image work, with the sentence. A start that keeps its container installs
// nothing and is not refused, also when the box's read plan needs a recreate
// that does not block a start (changed secret mappings, an older program
// mount).
func TestEarlyRefusalOnADamagedCopy(t *testing.T) {
	cfg := savedNoneBox(t, "api")
	const desired = "yoloctl/agentbox-composed:new"
	for _, tc := range []struct {
		name, actual string
		edit         func(*agentbox.ActualState)
		noContainer  bool
		refuse       bool
		reason       bool
	}{
		{name: "image drift", actual: "yoloctl/agentbox-composed:old", refuse: true, reason: true},
		{name: "no container", actual: desired, noContainer: true, refuse: true, reason: true},
		{name: "in sync", actual: desired},
		{name: "changed secret mappings", actual: desired, reason: true, edit: func(a *agentbox.ActualState) {
			a.Labels = map[string]string{agentbox.LabelAgent: "none", agentbox.LabelSecretInjection: "stale"}
		}},
		{name: "older program mount", actual: desired, reason: true, edit: func(a *agentbox.ActualState) {
			a.BrowserMountKnown, a.BrowserMountCurrent = true, false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeDriftResolver(t, cfg, "Exited (0)", tc.actual, desired)
			drift := newBoxStateResolver
			newBoxStateResolver = func() boxstate.Resolver {
				r := drift()
				r.ProgramSetDamage = testSetDamage
				inspect := r.InspectActual
				r.InspectActual = func(ctx context.Context, c *agentbox.Config) (agentbox.ActualState, error) {
					a, err := inspect(ctx, c)
					if tc.edit != nil {
						tc.edit(&a)
					}
					return a, err
				}
				if tc.noContainer {
					r.ListContainers = func(context.Context, string) ([]container.Container, error) { return nil, nil }
				}
				return r
			}
			t.Cleanup(func() { newBoxStateResolver = drift })
			b, err := newBoxStateResolver().ResolveOne(t.Context(), cfg.Space, cfg.Name, boxstate.FullDiff)
			if err != nil || (boxstate.ProgramSetDamageMessage(b.Reasons) != "") != tc.reason {
				t.Fatalf("resolved reasons %+v, %v; want the damage reason %v", b.Reasons, err, tc.reason)
			}
			err = refuseRecreateBeforeImageWork(t.Context(), cfg.Space, cfg)
			if tc.refuse && (err == nil || err.Error() != testSetDamage(cfg.Space).Error()) || !tc.refuse && err != nil {
				t.Fatalf("refusal = %v, want refused %v", err, tc.refuse)
			}
		})
	}
}
