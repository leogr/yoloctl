package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func runningSession(name string, build boxstate.SessionBuild, holder string) boxstate.Box {
	return boxstate.Box{Name: name, Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Build: build, Holder: holder}}
}

// inSync is a box.drift fake: every named box needs no recreation.
func inSync(_ context.Context, names []string) ([]boxDriftView, error) {
	view := make([]boxDriftView, 0, len(names))
	for _, name := range names {
		view = append(view, boxDriftView{Name: name, Drift: boxstate.DriftInSync})
	}
	return view, nil
}

// sessionOfferFixture has two sessions of the previous build, one of this
// build, one that could not be asked, one of another build whose holder
// could not be identified, and boxes without a running session. Restarts
// record "name holder".
func sessionOfferFixture(t *testing.T, interactive bool, answer string) (*sessionRestartOffer, *[]string, *bytes.Buffer) {
	var restarted []string
	var errw bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &errw))
	o := &sessionRestartOffer{
		inventory: func(context.Context) ([]boxstate.Box, error) {
			return []boxstate.Box{
				runningSession("alpha", boxstate.SessionBuildOther, "11@a"),
				runningSession("beta", boxstate.SessionBuildCurrent, "12@b"),
				runningSession("gamma", boxstate.SessionBuildOther, "13@g"),
				runningSession("delta", boxstate.SessionBuildUnknown, "14@d"),
				runningSession("epsilon", boxstate.SessionBuildOther, ""),
				{Name: "idle", Session: boxstate.SessionInfo{State: boxstate.SessionNone}},
				{Name: "gone", Session: boxstate.SessionInfo{State: boxstate.SessionLost}},
			}, nil
		},
		chatServer: func(context.Context) (string, error) { return "", nil },
		drift:      inSync,
		restart: func(_ context.Context, name, holder string, startWorkload bool) error {
			if startWorkload {
				holder += " +workload"
			}
			restarted = append(restarted, name+" "+holder)
			return nil
		},
		interactive: interactive,
		in:          strings.NewReader(answer),
		errw:        &errw,
	}
	return o, &restarted, &errw
}

// Scripts never restart: the sessions of the previous build are named with
// the exact restart command, unknown ones are named as left running, and
// nobody is asked.
func TestSessionRestartOfferWithoutTerminalOnlyPrints(t *testing.T) {
	o, restarted, errw := sessionOfferFixture(t, false, "y\n")
	if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil {
		t.Fatal(err)
	}
	out := errw.String()
	if len(*restarted) != 0 || strings.Contains(out, "[y/N]") {
		t.Fatalf("restarted %v without a terminal:\n%s", *restarted, out)
	}
	for _, want := range []string{
		"previous build, which this build cannot attach to: alpha, gamma.",
		"ends its agent's current process",
		"alpha: its conversation is not known here; resume it yourself after the restart\n",
		"Nothing was restarted",
		"  yoloctl box restart alpha --space work --no-attach\n",
		"  yoloctl box restart gamma --space work --no-attach\n",
		"Could not check or identify the agent sessions of delta, epsilon; they are left running.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, name := range []string{"beta", "idle", "gone"} {
		if strings.Contains(out, name) {
			t.Errorf("%s is not a session of another build:\n%s", name, out)
		}
	}
}

// At a terminal the one prompt defaults to No: only an explicit yes restarts,
// in listed order; anything else leaves the sessions and prints the commands.
func TestSessionRestartPromptDefaultsToNo(t *testing.T) {
	for _, answer := range []string{"", "\n", "n\n", "maybe\n"} {
		o, restarted, errw := sessionOfferFixture(t, true, answer)
		if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil {
			t.Fatal(err)
		}
		if len(*restarted) != 0 || !strings.Contains(errw.String(), "Restart 2 boxes now? [y/N]: ") || !strings.Contains(errw.String(), "Left running") {
			t.Fatalf("answer %q restarted %v:\n%s", answer, *restarted, errw)
		}
	}
	// Ctrl+C at the question ends the command, with the same way to go on.
	ctx, cancel := context.WithCancel(t.Context())
	o, restarted, errw := sessionOfferFixture(t, true, "")
	silent, answer := io.Pipe()
	defer func() { _ = answer.Close() }()
	o.in = readerFunc(func(p []byte) (int, error) { cancel(); return silent.Read(p) })
	if err := offerSessionRestarts(ctx, "work", *o, false); !errors.Is(err, context.Canceled) || len(*restarted) != 0 || !strings.Contains(errw.String(), "Left running") {
		t.Fatalf("Ctrl+C restarted %v, %v:\n%s", *restarted, err, errw)
	}
	o, restarted, errw = sessionOfferFixture(t, true, "yes\n")
	if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*restarted, []string{"alpha 11@a", "gamma 13@g"}) || !strings.Contains(errw.String(), "Restarted 2 boxes on this build.") {
		t.Fatalf("yes restarted %v:\n%s", *restarted, errw)
	}
}

// --restart-sessions is the explicit opt-in: no prompt, terminal or not.
func TestSessionRestartFlagRestartsWithoutAsking(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		o, restarted, errw := sessionOfferFixture(t, interactive, "")
		if err := offerSessionRestarts(context.Background(), "work", *o, true); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(*restarted, []string{"alpha 11@a", "gamma 13@g"}) || strings.Contains(errw.String(), "[y/N]") {
			t.Fatalf("interactive=%v restarted %v:\n%s", interactive, *restarted, errw)
		}
	}
}

// A failed restart stops the sequence and is never retried: the error names
// the boxes not attempted and keeps an unknown outcome inspectable.
func TestSessionRestartStopsAtTheFirstFailure(t *testing.T) {
	o, _, _ := sessionOfferFixture(t, false, "")
	var calls []string
	lost := &controller.OutcomeUnknown{ID: "req1", Cause: errors.New("reply lost")}
	o.restart = func(_ context.Context, name, _ string, _ bool) error { calls = append(calls, name); return lost }
	err := offerSessionRestarts(context.Background(), "work", *o, true)
	var unknown *controller.OutcomeUnknown
	if !errors.As(err, &unknown) || !strings.Contains(err.Error(), "restart box alpha (not attempted: gamma)") || !slices.Equal(calls, []string{"alpha"}) {
		t.Fatalf("calls %v, error %v", calls, err)
	}
}

func TestSessionRestartCountsKnownSessionFailureAndContinues(t *testing.T) {
	for _, state := range []string{"", "uncertain"} {
		t.Run("state="+state, func(t *testing.T) {
			o, _, logs := sessionOfferFixture(t, false, "")
			o.inventory = func(context.Context) ([]boxstate.Box, error) {
				return []boxstate.Box{
					runningSession("alpha", boxstate.SessionBuildOther, "11@a"),
					runningSession("beta", boxstate.SessionBuildOther, "12@b"),
					runningSession("gamma", boxstate.SessionBuildOther, "13@g"),
				}, nil
			}
			var calls []string
			o.restart = func(_ context.Context, name, _ string, _ bool) error {
				calls = append(calls, name)
				if name == "beta" {
					return &controller.ExitError{Status: exitRuntime, State: state, Remedy: controller.AgentSessionRemedy, Outcome: "provider credentials expired"}
				}
				return nil
			}
			err := offerSessionRestarts(t.Context(), "work", *o, true)
			if err == nil {
				t.Fatal("the failed session returned success")
			}
			if state != "" {
				if !slices.Equal(calls, []string{"alpha", "beta"}) || !strings.Contains(err.Error(), "not attempted: gamma") {
					t.Fatalf("continued after uncertain state: %v, %v", calls, err)
				}
			} else if !slices.Equal(calls, []string{"alpha", "beta", "gamma"}) ||
				!strings.Contains(logs.String(), "Restarted 3 boxes on this build.") ||
				!strings.Contains(logs.String(), "Box beta: provider credentials expired") {
				t.Fatalf("session failure stopped or lost in restart: %v, %v\n%s", calls, err, logs)
			}
		})
	}
}

// Nothing to offer prints nothing. A failed listing restarts nothing: it is
// a warning after the successful update, and an error only when restarts
// were requested.
func TestSessionRestartOfferQuietWhenCurrentAndFailsWithoutInventory(t *testing.T) {
	o, restarted, errw := sessionOfferFixture(t, true, "y\n")
	o.inventory = func(context.Context) ([]boxstate.Box, error) {
		return []boxstate.Box{{Name: "beta", Session: boxstate.SessionInfo{State: boxstate.SessionRunning, Build: boxstate.SessionBuildCurrent}}}, nil
	}
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err != nil || errw.Len() != 0 || len(*restarted) != 0 {
		t.Fatalf("current sessions: %v %q %v", err, errw, *restarted)
	}
	o.inventory = func(context.Context) ([]boxstate.Box, error) { return nil, errors.New("controller unavailable") }
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err == nil || len(*restarted) != 0 {
		t.Fatalf("requested restarts without inventory: %v %v", err, *restarted)
	}
	if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil || len(*restarted) != 0 ||
		!strings.Contains(errw.String(), "warning: host: controller updated, but its agent sessions could not be listed (controller unavailable); check them with yoloctl box list --space work") {
		t.Fatalf("offer without inventory: %v %v %q", err, *restarted, errw)
	}
}

// Each restart is the ordinary shared `box restart NAME --no-attach` with
// its own request ID, so it keeps the command's lifecycle and receipt, bound
// to the listed holder through the hidden precondition flag.
func TestSessionRestartUsesTheSharedBoxRestart(t *testing.T) {
	a, b := sessionRestartRequest("work", "alpha", "11@a", false), sessionRestartRequest("work", "alpha", "11@a", false)
	if a.ID == "" || a.ID == b.ID || a.Method != "box.restart" || a.Space != "work" || a.View || a.Dash != -1 {
		t.Fatalf("request %+v / %+v", a, b)
	}
	argv, err := controllerCommandArgs(newRootCmd(), a)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, []string{"box", "restart", "--if-stale-session=11@a", "--no-attach=true", "--report-agent-startup=true", "alpha"}) {
		t.Fatalf("argv %q", argv)
	}
	argv, err = controllerCommandArgs(newRootCmd(), sessionRestartRequest("work", "svc", "15@s", true))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(argv, []string{"box", "restart", "--if-stale-session=15@s", "--no-attach=true", "--report-agent-startup=true", "--start-workload=true", "svc"}) {
		t.Fatalf("workload argv %q", argv)
	}
	restart, _, _ := newRootCmd().Find([]string{"box", "restart"})
	for _, name := range []string{staleSessionFlag, startWorkloadFlag, reportAgentStartupFlag} {
		if f := restart.Flags().Lookup(name); f == nil || !f.Hidden {
			t.Fatalf("the %s flag is missing or visible", name)
		}
	}
	upgrade := sessionRestartRequest("work", "no-holder", "", false)
	if len(upgrade.Flags[staleSessionFlag]) != 0 || !slices.Equal(upgrade.Flags[reportAgentStartupFlag], []string{"true"}) {
		t.Fatalf("upgrade restart without a holder lost the startup report: %+v", upgrade)
	}
	ensure, err := chatEnsureRequest("work")
	if err != nil || ensure.Method != "chat.ensure" || ensure.Space != "work" || ensure.ID == "" || len(ensure.Flags) != 0 || len(ensure.Args) != 0 ||
		string(ensure.Payload) != `{"default_human":"`+defaultChatHuman()+`"}` && defaultChatHuman() != "" {
		t.Fatalf("chat ensure request %+v %s %v", ensure, ensure.Payload, err)
	}
}

// qa B2: the answer can take a while. A box whose session another restart
// replaced during the prompt, or before its turn in the batch, is skipped
// and left running; the others still restart. Inventory read 0 is the
// listing; read n+1 precedes the n-th restart.
func TestSessionRestartSkipsSessionsReplacedAfterListing(t *testing.T) {
	for _, c := range []struct {
		name       string
		gammaFirst bool
		replaceAt  int // alpha's session is replaced from this read on
		want       []string
	}{
		{"during the prompt", false, 1, []string{"gamma 13@g"}},
		{"before its turn", true, 2, []string{"gamma 13@g"}},
		{"after it restarted", false, 2, []string{"alpha 11@a", "gamma 13@g"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, restarted, errw := sessionOfferFixture(t, true, "yes\n")
			reads := 0
			base := o.inventory
			o.inventory = func(ctx context.Context) ([]boxstate.Box, error) {
				boxes, _ := base(ctx)
				if reads >= c.replaceAt {
					boxes[0] = runningSession("alpha", boxstate.SessionBuildCurrent, "21@a")
				}
				if c.gammaFirst {
					boxes[0], boxes[2] = boxes[2], boxes[0]
				}
				reads++
				return boxes, nil
			}
			if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(*restarted, c.want) {
				t.Fatalf("restarted %v, want %v:\n%s", *restarted, c.want, errw)
			}
			skipped := strings.Contains(errw.String(), "Skipped box alpha: its session changed since it was listed; left running.")
			if skipped != (len(c.want) == 1) {
				t.Fatalf("skip report %v:\n%s", skipped, errw)
			}
		})
	}
}

// qa B2, reproduced as reported: the session becomes current while the
// person answers, so nothing is restarted.
func TestSessionRestartPromptDoesNotRestartAReplacement(t *testing.T) {
	build := boxstate.SessionBuildOther
	restarts := 0
	answer := strings.NewReader("yes\n")
	var out bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &out))
	o := sessionRestartOffer{
		inventory: func(context.Context) ([]boxstate.Box, error) {
			return []boxstate.Box{runningSession("alpha", build, "11@a")}, nil
		},
		interactive: true,
		in: readerFunc(func(p []byte) (int, error) {
			build = boxstate.SessionBuildCurrent // another managed restart finished
			return answer.Read(p)
		}),
		errw:       &out,
		restart:    func(context.Context, string, string, bool) error { restarts++; return nil },
		chatServer: func(context.Context) (string, error) { return "", nil },
		drift:      inSync,
	}
	if err := offerSessionRestarts(context.Background(), "work", o, false); err != nil {
		t.Fatal(err)
	}
	if restarts != 0 {
		t.Fatalf("restarted a now-current replacement:\n%s", out.String())
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// The controller's precondition stops only the listed holder while it still
// answers as another build; a stopped, replaced, current or unknown session
// is refused with nothing restarted.
func TestStaleSessionPreconditionRefusesAnyChange(t *testing.T) {
	if err := checkStaleSession("alpha", "11@a", true, boxstate.SessionBuildOther, "11@a"); err != nil {
		t.Fatalf("listed session refused: %v", err)
	}
	for _, c := range []struct {
		running bool
		build   boxstate.SessionBuild
		holder  string
	}{
		{false, boxstate.SessionBuildUnknown, ""},
		{true, boxstate.SessionBuildOther, "21@a"},
		{true, boxstate.SessionBuildOther, ""},
		{true, boxstate.SessionBuildCurrent, "11@a"},
		{true, boxstate.SessionBuildUnknown, "11@a"},
	} {
		err := checkStaleSession("alpha", "11@a", c.running, c.build, c.holder)
		if !errors.Is(err, errStaleSessionChanged) || !strings.Contains(err.Error(), "box alpha:") {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

// The precondition runs before anything else in box restart: refused
// outside the controller, it stops no holder, port or container.
func TestBoxRestartChecksThePreconditionBeforeTeardown(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	calls := installStopAgentboxRuntimeHooks(t, nil)
	cmd := newAgentboxRestartCmd()
	cmd.SetArgs([]string{"alpha", "--no-attach", "--" + staleSessionFlag + "=11@a"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "checked only by the space controller") || len(*calls) != 0 {
		t.Fatalf("error %v, teardown calls %v", err, *calls)
	}
}

// qa B3: /dev/null is a character device, not a terminal; it gets the
// print-only branch, never the prompt.
func TestDevNullIsNotAnInteractivePrompt(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isInteractive(f) || isTerminalWriter(f) {
		t.Fatal("/dev/null counted as a terminal")
	}
	o, restarted, out := sessionOfferFixture(t, false, "")
	o.in, o.interactive = f, isInteractive(f)
	if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil {
		t.Fatal(err)
	}
	if len(*restarted) > 0 || strings.Contains(out.String(), "[y/N]") || !strings.Contains(out.String(), "Nothing was restarted") {
		t.Fatalf("/dev/null prompted or restarted:\n%s", out.String())
	}
}

// The opt-in flag exists only beside --update-controller and is refused
// before any lifecycle lock or bootstrap read. The test runs as the host
// (no operator endpoint), also inside an operator box.
func TestRestartSessionsRequiresUpdateController(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := newClientRootCmd()
	root.SetArgs([]string{"space", "start", "nowhere", "--restart-sessions"})
	var stderr bytes.Buffer
	root.SetErr(&stderr)
	root.SetOut(&stderr)
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--restart-sessions requires --update-controller") {
		t.Fatalf("got %v", err)
	}
	start, _, _ := newClientRootCmd().Find([]string{"space", "start"})
	if start.Flags().Lookup("restart-sessions") == nil || start.Flags().Lookup("update-controller") == nil {
		t.Fatal("space start lacks the update flags")
	}
}

// workloadOfferFixture lists the managed chat server, a box running another
// session_command workload and an agent box, all on the previous build. Its
// log records each restart in order.
func workloadOfferFixture(t *testing.T, interactive bool) (*sessionRestartOffer, *[]string, *bytes.Buffer) {
	var log []string
	var errw bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &errw))
	declared := func(name, holder string, command []string) boxstate.Box {
		b := runningSession(name, boxstate.SessionBuildOther, holder)
		b.Config = &agentbox.Config{Name: name, Agent: "none", Account: "none", SessionCommand: command}
		return b
	}
	o := &sessionRestartOffer{
		inventory: func(context.Context) ([]boxstate.Box, error) {
			return []boxstate.Box{
				runningSession("alpha", boxstate.SessionBuildOther, "11@a"),
				declared("chat", "16@c", agentbox.ChatServerCommand()),
				declared("svc", "17@s", []string{"/usr/bin/svc", "--serve"}),
			}, nil
		},
		chatServer: func(context.Context) (string, error) { return "chat", nil },
		drift:      inSync,
		restart: func(_ context.Context, name, _ string, startWorkload bool) error {
			log = append(log, fmt.Sprintf("restart %s workload=%v", name, startWorkload))
			return nil
		},
		interactive: interactive,
		in:          strings.NewReader(""),
		errw:        &errw,
	}
	return o, &log, &errw
}

// r4: a restarted managed workload is running again when the offer returns.
// A session_command workload is started again by its own restart; an agent
// box keeps no session. The old server box at the room's reserved name is
// never restarted: space upgrade retires it.
func TestSessionRestartBringsManagedWorkloadsBack(t *testing.T) {
	o, log, errw := workloadOfferFixture(t, false)
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err != nil {
		t.Fatalf("%v\n%s", err, errw)
	}
	want := []string{"restart alpha workload=false", "restart svc workload=true"}
	if !slices.Equal(*log, want) {
		t.Fatalf("log %v, want %v", *log, want)
	}
	for _, line := range []string{
		"svc runs a managed workload, which is started again after its restart.",
		"Restarted 2 boxes on this build.",
	} {
		if !strings.Contains(errw.String(), line) {
			t.Errorf("missing %q in:\n%s", line, errw)
		}
	}
	if strings.Contains(errw.String(), "chat ensure") || strings.Contains(errw.String(), "box restart chat") {
		t.Fatalf("the old server box was offered a restart:\n%s", errw)
	}
}

// Someone restarting by hand learns the recovery step for each workload:
// both the print-only and the declined listings name it.
func TestSessionRestartListingsNameWorkloadRecovery(t *testing.T) {
	for _, c := range []struct {
		interactive bool
		answer      string
		lead        string
	}{{false, "", "Nothing was restarted. To restart them:"}, {true, "\n", "Left running. To restart them later:"}} {
		o, log, errw := workloadOfferFixture(t, c.interactive)
		o.in = strings.NewReader(c.answer)
		if err := offerSessionRestarts(context.Background(), "work", *o, false); err != nil || len(*log) != 0 {
			t.Fatalf("%v %v", err, *log)
		}
		want := c.lead + `
  yoloctl box restart alpha --space work --no-attach
  yoloctl box restart svc --space work --no-attach
  yoloctl box attach svc --space work   # then start its managed workload again, and detach
`
		if !strings.Contains(errw.String(), want) {
			t.Fatalf("listing:\n%s\nwant:\n%s", errw, want)
		}
	}
}

// A failed workload restart names its recovery too.
func TestSessionRestartReportsAFailedWorkloadRestart(t *testing.T) {
	o, _, errw := workloadOfferFixture(t, false)
	o.restart = func(_ context.Context, name, _ string, _ bool) error {
		if name == "svc" {
			return errors.New("holder did not open its socket")
		}
		return nil
	}
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err == nil ||
		!strings.Contains(errw.String(), "The managed workload of svc may be down. Recover it with:\n  yoloctl box attach svc --space work\n") {
		t.Fatalf("error %v:\n%s", err, errw)
	}
}

// Without the room, a declared session_command cannot be classified: such
// boxes are left running, while agent boxes are still offered.
func TestSessionRestartLeavesWorkloadsRunningWithoutTheRoom(t *testing.T) {
	o, log, errw := workloadOfferFixture(t, false)
	o.chatServer = func(context.Context) (string, error) { return "", errors.New("chat status unavailable") }
	if err := offerSessionRestarts(context.Background(), "work", *o, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*log, []string{"restart alpha workload=false"}) ||
		!strings.Contains(errw.String(), "Could not check or identify the agent sessions of chat, svc; they are left running.") ||
		!strings.Contains(errw.String(), "warning: host: the managed chat room could not be read (chat status unavailable)") {
		t.Fatalf("log %v:\n%s", *log, errw)
	}
}

// --start-workload is refused before any teardown unless the box declares a
// session_command other than the managed chat server's.
func TestStartWorkloadNeedsASessionCommand(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	save := func(name string, command []string) {
		t.Helper()
		cfg := &agentbox.Config{Image: "img:1", SchemaVersion: agentbox.SchemaVersion, Name: name, Space: "default", Agent: "none", Account: "none",
			Workdir: agentbox.NewEphemeralWorkdir(), SessionCommand: command}
		if err := cfg.Save(); err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
	}
	save("shell", nil)
	save("svc", []string{"/usr/bin/svc"})
	if err := requireRestartableWorkload("default", "svc"); err != nil {
		t.Fatalf("workload refused: %v", err)
	}
	if err := requireRestartableWorkload("default", "shell"); err == nil || !strings.Contains(err.Error(), "declares no session_command") {
		t.Fatalf("shell: %v", err)
	}
	if err := requireRestartableWorkload("default", "missing"); err == nil {
		t.Fatal("an undeclared box was accepted")
	}
	// The server argv alone is an ordinary workload; only the reservation
	// identity names the remedy (TestOldChatServerGetsTheOneRemedyAtTheBoxBoundary).
	chat := &agentbox.Config{Name: "chat", SessionCommand: agentbox.ChatServerCommand()}
	if err := restartableWorkload(chat, "default"); err != nil {
		t.Fatalf("an agentless workload with the server argv: %v", err)
	}
	calls := installStopAgentboxRuntimeHooks(t, nil)
	cmd := newAgentboxRestartCmd()
	cmd.SetArgs([]string{"shell", "--no-attach", "--" + startWorkloadFlag})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	if err := cmd.Execute(); err == nil || len(*calls) != 0 {
		t.Fatalf("refused restart tore down: %v %v", err, *calls)
	}
}

// The restarted workload starts through the shared session start (the one
// attach uses), and a failure names the manual recovery.
func TestRestartedWorkloadStartsThroughTheSharedSessionStart(t *testing.T) {
	old := startWorkloadSession
	t.Cleanup(func() { startWorkloadSession = old })
	var started []string
	startWorkloadSession = func(_ context.Context, _ *container.Client, space, name string, _ io.Writer, noAutoupdate bool, _ *bool, _ sessionStartOptions) (string, error) {
		started = append(started, space+"/"+name+fmt.Sprint(noAutoupdate))
		return "", nil
	}
	var errw bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &errw))
	if err := startRestartedWorkload(context.Background(), nil, "work", "svc", &errw); err != nil || !slices.Equal(started, []string{"work/svctrue"}) ||
		!strings.Contains(errw.String(), "Started the managed workload of box svc again on this build.") {
		t.Fatalf("%v %v %q", err, started, errw.String())
	}
	startWorkloadSession = func(context.Context, *container.Client, string, string, io.Writer, bool, *bool, sessionStartOptions) (string, error) {
		return "", errors.New("no socket")
	}
	if err := startRestartedWorkload(context.Background(), nil, "work", "svc", &errw); err == nil || !strings.Contains(err.Error(), "recover with yoloctl box attach svc --space work") {
		t.Fatalf("failure: %v", err)
	}
}

// r5 (qa R4-B1): an ensure that exits successfully is accepted only when its
// final observation shows the server ready. Otherwise its pending reasons
// become the error; pending participant changes behind a ready server are
// shown.
func TestChatEnsureOutcomeRequiresAReadyServer(t *testing.T) {
	room := &managedchat.Room{Server: managedchat.Box{Name: "chat"}}
	for _, c := range []struct {
		status managedchat.Status
		err    string
		shown  string
	}{
		{managedchat.Status{Room: room, ServerReady: true, RuntimeApplied: true}, "", ""},
		{managedchat.Status{Room: room, ServerReady: true, Pending: []string{"member coder binds"}}, "", "The chat server is ready; still pending: member coder binds"},
		{managedchat.Status{Room: room, Pending: []string{"managed server holder is not active"}}, "chat ensure reported the server not ready: managed server holder is not active", ""},
		{managedchat.Status{Room: room, RuntimeApplied: true}, "chat ensure reported the server not ready", ""},
		{managedchat.Status{ServerReady: true}, "chat ensure reported no managed room", ""},
	} {
		var errw bytes.Buffer
		t.Cleanup(bindCLITestLogger(t, &errw))
		err := chatEnsureOutcome(c.status)
		if (err == nil) != (c.err == "") || err != nil && err.Error() != c.err || !strings.Contains(errw.String(), c.shown) || c.shown == "" && errw.Len() != 0 {
			t.Errorf("%+v: error %v, shown %q", c.status, err, errw.String())
		}
	}
}

// Every line of a session restart is a log record: the per-box conversation
// note rides on that box's "Restarting box" record (or, before a decision, a
// record of its own), never a bare line on the terminal, and the resume
// policy reads without nested parentheses.
func TestSessionRestartNotesAreLogRecords(t *testing.T) {
	for _, explicit := range []bool{true, false} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			o, _, logs := sessionOfferFixture(t, false, "")
			var raw bytes.Buffer
			o.errw = &raw
			inventory := o.inventory
			o.inventory = func(ctx context.Context) ([]boxstate.Box, error) {
				boxes, err := inventory(ctx)
				for i := range boxes {
					if boxes[i].Name == "alpha" {
						boxes[i].Conversation = &agentsession.Status{Tracked: true, ID: "019a", Policy: "last (default)"}
					}
				}
				return boxes, err
			}
			if err := offerSessionRestarts(t.Context(), "work", *o, explicit); err != nil {
				t.Fatal(err)
			}
			if raw.Len() != 0 {
				t.Fatalf("written raw to the terminal:\n%s", raw.String())
			}
			out := logs.String()
			note := "the session requests conversation 019a again (resume policy: last, the default)"
			want := "notice: host: Box alpha: " + note
			if explicit {
				want = "notice: host: Restarting box alpha: " + note
			}
			if !strings.Contains(out, want) || strings.Contains(out, "(default))") {
				t.Fatalf("want %q in:\n%s", want, out)
			}
			if explicit && strings.Contains(out, "Box alpha:") {
				t.Fatalf("note repeated before the restart:\n%s", out)
			}
		})
	}
}

func TestRestartConversationNoteKeepsAllocatedLaunchUnderNever(t *testing.T) {
	for _, policy := range []string{"last", "never", "never (default)"} {
		for _, switched := range []bool{false, true} {
			for _, allocated := range []bool{false, true} {
				c := &agentsession.Status{Tracked: true, ID: "assigned", Policy: policy}
				if switched {
					c.Current = &agentsession.CurrentView{ID: "switched"}
				}
				if allocated {
					c.Launch = &agentsession.LaunchView{State: agentsession.StateAllocated, Kind: agentsession.KindResume}
				}
				note := restartConversationNote(c)
				want := "the session requests conversation assigned again"
				switch {
				case policy != "last" && !allocated:
					want = "the box chooses a fresh conversation for each new launch"
				case switched:
					want = "the session requests conversation switched, the one the agent last reported"
				}
				if !strings.Contains(note, want+" (resume policy: "+policyPhrase(policy)+")") {
					t.Errorf("policy %q, switched=%v, allocated=%v: %q, want %q", policy, switched, allocated, note, want)
				}
			}
		}
	}
}
