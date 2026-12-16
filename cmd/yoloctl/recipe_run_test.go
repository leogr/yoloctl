package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
)

// fakeRecipeController answers box.inventory, box.exec and control.status
// like the controller: an exec's exit and its receipt's effect phase.
type fakeRecipeController struct {
	runtime boxstate.RuntimeState
	reasons []boxstate.Reason
	execErr error  // what box.exec returns (nil: exit 0)
	exitRec *int   // the worker's typed exit record, if it sends one
	state   string // the exec receipt's state ("" = complete)
	phase   string // the exec receipt's effect phase
	stdout  string
	stderr  string
	calls   []controller.Request
}

func intp(n int) *int { return &n }

func (f *fakeRecipeController) install(t *testing.T) {
	t.Helper()
	prev := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = prev })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "dev", Call: f.call}, nil
	}
}

func (f *fakeRecipeController) call(_ context.Context, req controller.Request, io_ controller.ClientIO) error {
	f.calls = append(f.calls, req)
	switch req.Method {
	case "box.inventory":
		cfg := &agentbox.Config{Agent: "", Account: "none", Workdir: agentbox.Workdir{Mode: "ephemeral"}}
		views := []controllerBoxView{{State: boxstate.Box{Name: "builder", Declaration: boxstate.DeclarationDeclared, Runtime: f.runtime, Reasons: f.reasons}, Config: cfg}}
		return json.NewEncoder(io_.Out).Encode(views)
	case "box.exec":
		_, _ = io.WriteString(io_.Out, f.stdout)
		_, _ = io.WriteString(io_.Err, f.stderr)
		if f.exitRec != nil && io_.Log != nil {
			r := slog.NewRecord(time.Now(), slog.LevelDebug, "Remote command exited", 0)
			r.AddAttrs(slog.Int(ExecExitStatusKey, *f.exitRec))
			_ = io_.Log.Handle(context.Background(), r)
		}
		return f.execErr
	case "control.status":
		state := f.state
		if state == "" {
			state = "complete"
		}
		return json.NewEncoder(io_.Out).Encode(map[string]string{"method": "box.exec", "state": state, "effect_phase": f.phase})
	}
	return fmt.Errorf("unexpected %s", req.Method)
}

func (f *fakeRecipeController) methods() string {
	var out []string
	for _, c := range f.calls {
		out = append(out, c.Method)
	}
	return strings.Join(out, ",")
}

// workdir-changes on an agentless running box: one box.exec with the argv as
// arguments, outputs printed, the command's own output never.
func TestRecipeRunExecOK(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeRecipeController{runtime: boxstate.RuntimeRunning, exitRec: intp(0), phase: controller.EffectStarted, stdout: "# branch.oid abc\n# branch.head main\n1 .M N... x y z secret.txt\n"}
	f.install(t)
	out, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"outcome=ok", "branch=main", "changed=1", "ran=git -C ${box.workdir} status --porcelain=v2 --branch (exit 0)", "recipe=workdir-changes (built-in)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "secret.txt") {
		t.Errorf("command output printed:\n%s", out)
	}
	exec := f.calls[1]
	if exec.Method != "box.exec" || strings.Join(exec.Args, " ") != "builder git -C /workdir status --porcelain=v2 --branch" || exec.Dash != 1 {
		t.Errorf("exec request %+v", exec)
	}
}

func TestRecipeRunArmListenerWakeDefault(t *testing.T) {
	item, err := recipe.Lookup("arm-chat-listener")
	if err != nil {
		t.Fatal(err)
	}
	r, err := recipe.ParseRecipe(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, role, agent, client, input, want string
		explicit, custom                       bool
	}{
		{name: "leader", role: "manager", agent: "agy", client: "space", want: "messages"},
		{name: "worker", role: "dev", agent: "agy", client: "space", want: "mentions"},
		{name: "explicit all", role: "manager", agent: "agy", client: "space", explicit: true, input: "all", want: "all"},
		{name: "explicit empty stays invalid", role: "manager", agent: "agy", client: "space", explicit: true},
		{name: "other client", role: "manager", agent: "agy", client: "review", want: "mentions"},
		{name: "Codex manager", role: "manager", agent: "codex", client: "space", want: "messages"},
		{name: "Claude coordinator", role: "coordinator", agent: "claude", client: "space", want: "messages"},
		{name: "OpenCode coordinator", role: "coordinator", agent: "opencode", client: "space", want: "messages"},
		{name: "Pi coordinator", role: "coordinator", agent: "pi", client: "space", want: "messages"},
		{name: "unsupported profile", role: "manager", agent: "custom", client: "space", want: "mentions"},
		{name: "same-name user recipe", role: "manager", agent: "agy", client: "space", custom: true, want: "mentions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selected := item
			if tc.custom {
				selected.Source = recipe.SourceCustom
			}
			given := map[string]string{"client": tc.client}
			if tc.explicit {
				given["wake"] = tc.input
			}
			resolved, err := r.ResolveInputs(given)
			if err != nil {
				t.Fatal(err)
			}
			applyRecipeWakeDefault(selected, tc.agent, chatWakeForRole(tc.role), given, resolved)
			if got := resolved["wake"]; got != tc.want {
				t.Fatalf("wake = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSavedAgyRecipeKeepsWakeOmission(t *testing.T) {
	saved, err := trigger.Parse("[{name: arm-chat, on: session.started, run: {recipe: arm-chat-listener, inputs: {client: {from: chat.client}}}}]")
	if err != nil {
		t.Fatal(err)
	}
	values := &triggerValues{seen: map[string]triggerValue{"chat.client": {value: "space", found: true}}}
	argv, matched, err := bindTriggerAction("writer", saved[0], values)
	if err != nil || !matched || strings.Join(argv, " ") != "recipe run arm-chat-listener writer --input=client=space" {
		t.Fatalf("saved trigger = %v, matched = %v, err = %v", argv, matched, err)
	}
	snapshot, err := recipe.NamedSnapshot(t.TempDir(), argv[2], controller.MaxDocument)
	if err != nil {
		t.Fatal(err)
	}
	client := &triggerClient{startup: triggerClientInput{Recipe: &snapshot}}
	ctx := context.WithValue(t.Context(), triggerClientKey{}, client)
	item, parse, err := namedCommandRecipe(ctx, argv[2])
	if err != nil {
		t.Fatal(err)
	}
	r, err := parse(item.Raw)
	if err != nil {
		t.Fatal(err)
	}
	given, err := parseRecipeInputs(newRecipeRunCmd(), []string{strings.TrimPrefix(argv[4], "--input=")}, "")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := r.ResolveInputs(given)
	if err != nil {
		t.Fatal(err)
	}
	applyRecipeWakeDefault(item, "agy", chatWakeForRole("coordinator"), given, resolved)
	if got := resolved["wake"]; got != "messages" {
		t.Fatalf("built-in snapshot selected wake=%q", got)
	}
}

// An exit counts only with the worker's typed record; a refusal only with a
// finished receipt that never let the command start; anything else is unknown.
func TestRecipeRunExecProof(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, c := range []struct {
		name    string
		err     error
		exitRec *int
		state   string
		phase   string
		want    string
	}{
		{"guest exit 128", &controller.ExitError{Status: 128}, intp(128), "", controller.EffectStarted, "outcome=command_failed"},
		{"refused before start", &controller.ExitError{Status: 1}, nil, "", controller.EffectWaiting, "reason=the command was not started: box builder is not running"},
		{"setup failed after permission", &controller.ExitError{Status: 1}, nil, "", controller.EffectStarted, "outcome=delivery_unknown"},
		{"waiting but still pending", fmt.Errorf("connection lost"), nil, "pending", controller.EffectWaiting, "outcome=delivery_unknown"},
		{"lost result", &controller.ExitError{Status: 2, State: "command-uncertain"}, nil, "", controller.EffectStarted, "outcome=delivery_unknown"},
		{"status without its record", &controller.ExitError{Status: 128}, intp(1), "", controller.EffectStarted, "outcome=delivery_unknown"},
		{"success without a record", nil, nil, "", controller.EffectStarted, "outcome=delivery_unknown"},
	} {
		stderr := "Error: box builder is not running\n"
		if c.phase == controller.EffectStarted {
			stderr = "token=PRIVATE-LINE-OF-THE-COMMAND\n" // the command's own output
		}
		f := &fakeRecipeController{runtime: boxstate.RuntimeRunning, execErr: c.err, exitRec: c.exitRec, state: c.state, phase: c.phase, stderr: stderr}
		f.install(t)
		out, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder")
		if err == nil || !strings.Contains(out, c.want) {
			t.Errorf("%s: err %v\n%s", c.name, err, out)
		}
		if strings.Contains(out, "PRIVATE-LINE") {
			t.Errorf("%s: the command's output reached the report:\n%s", c.name, out)
		}
		if c.want == "reason=the command was not started: box builder is not running" && !strings.Contains(out, "outcome=command_not_started") {
			t.Errorf("%s: %s", c.name, out)
		}
		if n := strings.Count(f.methods(), "box.exec"); n != 1 {
			t.Errorf("%s: %d exec requests (never retried)", c.name, n)
		}
		if f.calls[1].Log != controller.LogDebug {
			t.Errorf("%s: exec request log level %q", c.name, f.calls[1].Log)
		}
	}
}

// A runtime that could not be read is not a stopped box: no start hint, no
// exec; a negative --timeout is refused before the box is read.
func TestRecipeRunUnreadableRuntimeAndTimeout(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeRecipeController{runtime: boxstate.RuntimeUnavailable, reasons: []boxstate.Reason{{Code: "runtime_probe_failed", Message: "container inventory unavailable during restart"}}}
	f.install(t)
	out, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder")
	if err == nil || !strings.Contains(out, "outcome=unconfirmed") || !strings.Contains(out, "container inventory unavailable during restart") || strings.Contains(out, "box start") || f.methods() != "box.inventory" {
		t.Errorf("unavailable runtime: %v\n%s (calls %s)", err, out, f.methods())
	}
	f = &fakeRecipeController{runtime: boxstate.RuntimeRunning}
	f.install(t)
	if _, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder", "--timeout", "-1s"); err == nil || len(f.calls) != 0 {
		t.Errorf("negative timeout: %v (calls %s)", err, f.methods())
	}
}

// A stopped box runs nothing and gets the start command.
func TestRecipeRunStoppedBox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeRecipeController{runtime: boxstate.RuntimeStopped}
	f.install(t)
	out, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder")
	if err == nil || !strings.Contains(out, "outcome=no_running_session") || !strings.Contains(out, "remedy=Start it with yoloctl box start builder --space dev.") {
		t.Errorf("err %v\n%s", err, out)
	}
	if f.methods() != "box.inventory" {
		t.Errorf("calls %s", f.methods())
	}
}

// Inputs come from --input and --stdin; an undeclared or missing one is
// refused before the box is read.
func TestRecipeRunInputs(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &fakeRecipeController{runtime: boxstate.RuntimeRunning}
	f.install(t)
	if _, _, err := execCmd(t, newRecipeCmd(), "", "run", "new-session", "builder", "--input", "interrupt=maybe"); err == nil ||
		!strings.Contains(err.Error(), "use --input interrupt=yes or --input interrupt=no") {
		t.Fatalf("invalid interrupt: %v", err)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "run", "prompt", "builder"); err == nil || !strings.Contains(err.Error(), "required input not given: prompt") {
		t.Errorf("missing input: %v", err)
	}
	if _, _, err := execCmd(t, newRecipeCmd(), "", "run", "workdir-changes", "builder", "--input", "x=1"); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Errorf("undeclared input: %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("box read before inputs were checked: %s", f.methods())
	}
	out, _, err := execCmd(t, newRecipeCmd(), "line one\nline two\n", "run", "prompt", "builder", "--stdin", "prompt", "--json")
	var res struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	// The real root silences usage; this bare subcommand tree prints it after.
	if jerr := json.NewDecoder(strings.NewReader(out)).Decode(&res); jerr != nil || res.Outcome != "unsupported" || err == nil {
		t.Errorf("prompt on an agentless box: %v %v\n%s", err, jerr, out)
	}
}

// recipe run's BOX completes from the selected space's controller (as box
// exec does), the recipe name locally; with --file the box comes first.
func TestRecipeRunCompletesBoxesFromTheController(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = previous })
	stubOperatorClient(t, nil)
	calls := 0
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			calls++
			var q completionRequest
			if req.Method != "control.complete" || json.Unmarshal(req.Payload, &q) != nil || q.Command != "box exec" {
				t.Fatalf("completion request %+v %s", req, req.Payload)
			}
			return json.NewEncoder(streams.Out).Encode(completionResult{Values: []string{"native-box"}, Directive: cobra.ShellCompDirectiveNoFileComp})
		}}, nil
	}
	for _, args := range [][]string{{"recipe", "run", "quota", ""}, {"recipe", "run", "--file", "local.yaml", ""}} {
		root := newClientRootCmd()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(io.Discard)
		root.SetArgs(append([]string{"__complete"}, args...))
		if err := root.ExecuteContext(t.Context()); err != nil || !strings.Contains(out.String(), "native-box") {
			t.Errorf("%v: %q %v", args, out.String(), err)
		}
	}
	if calls != 2 {
		t.Errorf("%d controller requests, want 2", calls)
	}
	root := newClientRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"__complete", "recipe", "run", ""})
	if err := root.ExecuteContext(t.Context()); err != nil || !strings.Contains(out.String(), "quota") || calls != 2 {
		t.Errorf("recipe names: %q %v (calls %d)", out.String(), err, calls)
	}
}
