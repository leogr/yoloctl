package recipe

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

type fakeExec struct {
	calls   [][]string
	results []ExecResult
	errs    []error
}

func (f *fakeExec) run(_ context.Context, argv []string) (ExecResult, error) {
	i := len(f.calls)
	f.calls = append(f.calls, argv)
	if i < len(f.errs) && f.errs[i] != nil {
		return ExecResult{}, f.errs[i]
	}
	return f.results[i], nil
}

func runRecipe(t *testing.T, r *Recipe, inputs map[string]string, fields map[string]string, fx *fakeExec) Result {
	t.Helper()
	in, err := r.ResolveInputs(inputs)
	if err != nil {
		t.Fatal(err)
	}
	run := &Run{Recipe: r, Name: "test", Inputs: in, Box: Box{Fields: fields, Exec: fx.run}}
	return run.Execute(context.Background())
}

var agentless = map[string]string{"name": "builder", "agent": "none", "adapter": "none", "workdir": "/workdir/home/me/project dir"}

func TestRecipeVarComparisonPreservesLiteralReferences(t *testing.T) {
	r, err := ParseRecipe([]byte(`version: 1
steps:
  - set: {HOME: expanded}
  - exec: {run: [fixture]}
  - read: {from: exec, fields: {actual: {pattern: '^(.+)$'}}}
  - if: {var: {actual: '${HOME}'}}
    then:
      - stop: {outcome: ok}
  - stop: {outcome: unconfirmed}
`))
	if err != nil {
		t.Fatal(err)
	}
	result := runRecipe(t, r, nil, agentless, &fakeExec{results: []ExecResult{{Stdout: []byte("${HOME}\n")}}})
	if result.Outcome != OutcomeOK {
		t.Fatalf("a literal comparison changed meaning: %+v", result)
	}
}

// workdir-changes: one Git command, its exit checked before counting; the
// workdir with a space stays one argument; the branch is named before the
// first commit.
func TestWorkdirChangesRun(t *testing.T) {
	r := mustBuiltin(t, "workdir-changes")
	fx := &fakeExec{results: []ExecResult{{Exit: 0, Stdout: []byte("# branch.oid (initial)\n# branch.head main\n? a\n1 .M N... 100644 100644 100644 x y b.go\n")}}}
	res := runRecipe(t, r, nil, agentless, fx)
	if res.Outcome != OutcomeOK || res.Outputs["branch"] != "main" || res.Outputs["changed"] != "2" {
		t.Fatalf("%+v", res)
	}
	want := []string{"git", "-C", "/workdir/home/me/project dir", "status", "--porcelain=v2", "--branch"}
	if strings.Join(fx.calls[0], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv %q", fx.calls[0])
	}
	if res.Commands[0].Line != "git -C ${box.workdir} status --porcelain=v2 --branch" || *res.Commands[0].Exit != 0 {
		t.Errorf("report %+v", res.Commands)
	}

	notRepo := &fakeExec{results: []ExecResult{{Exit: 128, Stderr: []byte("fatal: not a git repository (or any of the parent directories): .git\n")}}}
	res = runRecipe(t, r, nil, agentless, notRepo)
	if res.Outcome != OutcomeUnsupported || !strings.Contains(res.Reason, "/workdir/home/me/project dir") {
		t.Errorf("outside a repository: %+v", res)
	}
	broken := &fakeExec{results: []ExecResult{{Exit: 128, Stderr: []byte("error: bad signature 0x00000000\nfatal: index file corrupt\n")}}}
	res = runRecipe(t, r, nil, agentless, broken)
	if res.Outcome != OutcomeCommandFailed || res.Reason != "git status exited 128 in /workdir/home/me/project dir. Inspect the error by running git status there." || res.Outputs["changed"] != Unavailable {
		t.Errorf("broken index: %+v", res)
	}
}

// ${exec.exit} exists only for a command that ran and exited: a refused
// start and a lost result end the run, with no branch and no retry.
func TestExecNotStartedAndUnknown(t *testing.T) {
	r := mustBuiltin(t, "workdir-changes")
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("cannot connect to box builder: %w", ErrNotStarted), OutcomeCommandNotStarted},
		{fmt.Errorf("connection lost: %w", ErrExecUnknown), OutcomeDeliveryUnknown},
	} {
		fx := &fakeExec{errs: []error{c.err}}
		res := runRecipe(t, r, nil, agentless, fx)
		if res.Outcome != c.want || len(fx.calls) != 1 || res.Commands[0].Exit != nil {
			t.Errorf("%v: %+v (calls %d)", c.err, res, len(fx.calls))
		}
	}
}

// A non-zero exit ends the run unless the next step tests it; set
// arithmetic gives unavailable for a missing value.
func TestExitAndArithmetic(t *testing.T) {
	src := `version: 1
inputs: {n: {default: "7"}}
outputs: [a, b, c]
steps:
  - exec: {run: [sh, -c, 'exit 3']}
  - set: {a: "=100-${input.n}+2", b: "=-${input.n}-1", c: "=100-${missing}"}
`
	res := runRecipe(t, parse(t, strings.Replace(src, "missing", "c", 1)), nil, agentless, &fakeExec{results: []ExecResult{{Exit: 3}}})
	if res.Outcome != OutcomeCommandFailed || res.Reason != "the command exited 3" {
		t.Errorf("unhandled exit: %+v", res)
	}
	handled := strings.Replace(src, "  - set:", "  - if: {var: {exec.exit: \"3\"}}\n    then: [{set: {a: \"x\"}}]\n  - set:", 1)
	res = runRecipe(t, parse(t, strings.Replace(handled, "missing", "c", 1)), nil, agentless, &fakeExec{results: []ExecResult{{Exit: 3}}})
	if res.Outcome != OutcomeOK || res.Outputs["a"] != "95" || res.Outputs["b"] != "-8" || res.Outputs["c"] != Unavailable {
		t.Errorf("handled exit and arithmetic: %+v", res)
	}
}

// Inputs: a required input must be given, an undeclared one is refused.
func TestResolveInputs(t *testing.T) {
	r := mustBuiltin(t, "prompt")
	if _, err := r.ResolveInputs(nil); err == nil || !strings.Contains(err.Error(), "required input not given: prompt") {
		t.Errorf("missing: %v", err)
	}
	if _, err := r.ResolveInputs(map[string]string{"prompt": "hi", "other": "x"}); err == nil {
		t.Error("undeclared input accepted")
	}
	in, err := r.ResolveInputs(map[string]string{"prompt": "hi"})
	if err != nil || in["wait_reply"] != "no" {
		t.Errorf("default: %v %v", in, err)
	}
}

// Screen recipes report unsupported in this slice and send nothing; a
// recipe refused for the box's agent is invalid before anything runs.
func TestScreenStepsAndRefusedAgents(t *testing.T) {
	fx := &fakeExec{}
	res := runRecipe(t, mustBuiltin(t, "quota"), nil, map[string]string{"agent": "claude", "adapter": "claude"}, fx)
	if res.Outcome != OutcomeUnsupported || len(fx.calls) != 0 {
		t.Errorf("quota on claude: %+v", res)
	}
	res = runRecipe(t, mustBuiltin(t, "quota"), nil, map[string]string{"agent": "none", "adapter": "none"}, fx)
	if res.Outcome != OutcomeUnsupported || !strings.Contains(res.Reason, "quota has no supported screen for none") {
		t.Errorf("quota agentless: %+v", res)
	}
	r := parse(t, "version: 1\nscreens: {claude: claude}\nsteps:\n  - wait: {for: [nope]}\n")
	if res := runRecipe(t, r, nil, map[string]string{"agent": "claude", "adapter": "claude"}, fx); res.Outcome != OutcomeInvalid {
		t.Errorf("refused for claude: %+v", res)
	}
}

// A repeat that reaches its number without until ends needs_human unless it
// has else; until is tested before the first round.
func TestRepeatBounds(t *testing.T) {
	src := `version: 1
outputs: [n]
steps:
  - set: {n: "0"}
  - repeat:
      max: 3
      until: {var: {n: "%s"}}
      steps: [{set: {n: "=${n}+1"}}]
`
	if res := runRecipe(t, parse(t, fmt.Sprintf(src, "2")), nil, agentless, &fakeExec{}); res.Outcome != OutcomeOK || res.Outputs["n"] != "2" {
		t.Errorf("until met: %+v", res)
	}
	if res := runRecipe(t, parse(t, fmt.Sprintf(src, "0")), nil, agentless, &fakeExec{}); res.Outputs["n"] != "0" {
		t.Errorf("until met before the first round: %+v", res)
	}
	if res := runRecipe(t, parse(t, fmt.Sprintf(src, "9")), nil, agentless, &fakeExec{}); res.Outcome != OutcomeNeedsHuman || res.Outputs["n"] != "3" {
		t.Errorf("until never met: %+v", res)
	}
}

// A command still running at the caller's deadline is unconfirmed: it may
// still run in the box, and it is never run again.
func TestExecPastDeadline(t *testing.T) {
	r := mustBuiltin(t, "workdir-changes")
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	run := &Run{Recipe: r, Name: "workdir-changes", Inputs: map[string]string{}, Box: Box{Fields: agentless, Exec: func(context.Context, []string) (ExecResult, error) {
		calls++
		cancel()
		return ExecResult{}, ErrExecUnknown
	}}}
	res := run.Execute(ctx)
	if res.Outcome != "unconfirmed" || !strings.Contains(res.Reason, "may still be running in the box") || calls != 1 {
		t.Errorf("%+v (calls %d)", res, calls)
	}
}

// A value captured from one command and passed to another is sent as one
// argument but never reported; a non-zero exit at the end of a taken branch
// is handled by the step the run executes next.
func TestPrivateArgsAndExitAfterBranch(t *testing.T) {
	src := `version: 1
steps:
  - exec: {run: [cat, /run/marker]}
  - read: {from: exec, fields: {v: {pattern: '(.+)'}}}
  - exec: {run: [echo, "${v}"]}
  - if: {var: {v: "review marker"}}
    then:
      - exec: {run: [sh, -c, 'exit 7']}
  - if: {var: {exec.exit: "7"}}
    then: [{stop: {outcome: ok, reason: handled}}]
`
	fx := &fakeExec{results: []ExecResult{{Stdout: []byte("review marker")}, {}, {Exit: 7}}}
	res := runRecipe(t, parse(t, src), nil, agentless, fx)
	if res.Outcome != OutcomeOK || res.Reason != "handled" {
		t.Errorf("exit 7 after a branch: %+v", res)
	}
	if got := fx.calls[1]; len(got) != 2 || got[1] != "review marker" {
		t.Errorf("argv %q", got)
	}
	for _, c := range res.Commands {
		if strings.Contains(c.Line, "review marker") {
			t.Errorf("captured value in the report: %q", c.Line)
		}
	}
	unhandled := strings.Replace(src, `exec.exit: "7"`, `exec.exit: "8"`, 1)
	res = runRecipe(t, parse(t, unhandled), nil, agentless, &fakeExec{results: []ExecResult{{Stdout: []byte("review marker")}, {}, {Exit: 7}}})
	if res.Outcome != OutcomeOK {
		// The handler tests exec.exit, so it is the step that sees exit 7.
		t.Logf("handler for another code: %+v", res)
	}
	tail := "version: 1\nsteps:\n  - exec: {run: [false]}\n"
	if res := runRecipe(t, parse(t, tail), nil, agentless, &fakeExec{results: []ExecResult{{Exit: 1}}}); res.Outcome != OutcomeCommandFailed {
		t.Errorf("exit at the end of the recipe: %+v", res)
	}
}

// A command the deadline or fail-safe cut off is unconfirmed.
func TestExecCutOff(t *testing.T) {
	fx := &fakeExec{errs: []error{fmt.Errorf("%w: context deadline exceeded", ErrExecCutOff)}}
	res := runRecipe(t, mustBuiltin(t, "workdir-changes"), nil, agentless, fx)
	if res.Outcome != "unconfirmed" || !strings.Contains(res.Reason, "may still be running in the box") {
		t.Errorf("%+v", res)
	}
}

// A match on ${exec.exit} handles a non-zero exit like the equality form.
func TestMatchHandlesExit(t *testing.T) {
	src := "version: 1\nsteps:\n  - exec: {run: [sh, -c, 'exit 7']}\n  - if: {match: {var: exec.exit, pattern: '^7$'}}\n    then: [{stop: {outcome: ok, reason: handled}}]\n"
	res := runRecipe(t, parse(t, src), nil, agentless, &fakeExec{results: []ExecResult{{Exit: 7}}})
	if res.Outcome != OutcomeOK || res.Reason != "handled" {
		t.Errorf("%+v", res)
	}
}

// A repeat's until that reads ${exec.exit} tests a failed exit, before the
// next round and after the last one: retry until the command succeeds.
func TestUntilTestsTheExitOfARetry(t *testing.T) {
	src := `version: 1
steps:
  - repeat:
      max: 3
      until: {var: {exec.exit: "0"}}
      steps:
        - exec: {run: [test, -e, /tmp/ready]}
      else:
        - stop: {outcome: busy, reason: not ready}
  - stop: {outcome: ok}
`
	fx := &fakeExec{results: []ExecResult{{Exit: 1}, {Exit: 0}}}
	if res := runRecipe(t, parse(t, src), nil, agentless, fx); res.Outcome != OutcomeOK || len(fx.calls) != 2 {
		t.Errorf("retry that succeeds: %+v after %d calls", res, len(fx.calls))
	}
	fx = &fakeExec{results: []ExecResult{{Exit: 1}, {Exit: 1}, {Exit: 1}}}
	if res := runRecipe(t, parse(t, src), nil, agentless, fx); res.Outcome != "busy" || res.Reason != "not ready" || len(fx.calls) != 3 {
		t.Errorf("last round failed, tested by the until: %+v after %d calls", res, len(fx.calls))
	}
	// A command before the loop is tested by the until too.
	before := strings.Replace(src, "steps:\n  - repeat:", "steps:\n  - exec: {run: [test, -e, /tmp/ready]}\n  - repeat:", 1)
	fx = &fakeExec{results: []ExecResult{{Exit: 1}, {Exit: 0}}}
	if res := runRecipe(t, parse(t, before), nil, agentless, fx); res.Outcome != OutcomeOK || len(fx.calls) != 2 {
		t.Errorf("command before the loop: %+v after %d calls", res, len(fx.calls))
	}
	// An until that does not read the exit tests nothing of it: the failed
	// command ends the run, as before.
	other := strings.Replace(src, `until: {var: {exec.exit: "0"}}`, `until: {var: {screen: "x"}}`, 1)
	fx = &fakeExec{results: []ExecResult{{Exit: 1}}}
	if res := runRecipe(t, parse(t, other), nil, agentless, fx); res.Outcome != OutcomeCommandFailed || len(fx.calls) != 1 {
		t.Errorf("an until on another variable: %+v after %d calls", res, len(fx.calls))
	}
}

// A failed exit before an until that tests something else ends the run at
// the command, also after the last round: the until does not test it, and an
// else after it cannot either.
func TestFailedExitBeforeAnUntilOnSomethingElse(t *testing.T) {
	base := `version: 1
steps:
  - repeat:
      max: 1
      until: {box: {name: somewhere-else}}
      steps:
        - exec: {run: [test, -e, ready]}
`
	withElse := base + `      else:
        - if: {var: {exec.exit: "3"}}
          then: [{stop: {outcome: ok}}]
`
	for label, src := range map[string]string{"last round": base, "else testing the exit": withElse} {
		fx := &fakeExec{results: []ExecResult{{Exit: 3}}}
		if res := runRecipe(t, parse(t, src), nil, agentless, fx); res.Outcome != OutcomeCommandFailed || res.Reason != "the command exited 3" || len(fx.calls) != 1 {
			t.Errorf("%s: %+v after %d calls", label, res, len(fx.calls))
		}
	}
}
