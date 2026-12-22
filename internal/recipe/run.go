package recipe

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Engine outcomes, beside the ones a recipe's own stop may give.
const (
	OutcomeOK                = "ok"
	OutcomeInvalid           = "invalid_recipe"
	OutcomeNoRunningSession  = "no_running_session"
	OutcomeUnsupported       = "unsupported"
	OutcomeCommandFailed     = "command_failed"
	OutcomeCommandNotStarted = "command_not_started"
	OutcomeDeliveryUnknown   = "delivery_unknown"
	OutcomeNeedsHuman        = "needs_human"
	OutcomeBusy              = "busy"
)

// ExecResult is a command that ran in the box and exited.
type ExecResult struct {
	Exit   int
	Stdout []byte
	Stderr []byte
}

// ErrNotStarted means the command was never allowed to start: nothing ran.
var ErrNotStarted = errors.New("the command was not started")

// ErrExecUnknown means the command may have run but its result is not known.
var ErrExecUnknown = errors.New("the command's result is not known")

// ErrExecCutOff means the caller's deadline, Ctrl+C or the fail-safe ended
// the wait: the command may still be running in the box.
var ErrExecCutOff = errors.New("the command did not finish")

// Box is what a run needs from the target: its metadata and a way to run a
// command in it. Exec returns ErrNotStarted or ErrExecUnknown (wrapped) when
// it cannot prove the command ran and exited.
type Box struct {
	Fields map[string]string // name, space, agent, account, state, session, workdir, agent_version
	Exec   func(ctx context.Context, argv []string) (ExecResult, error)
	// Terminal is the box's running session, nil when the run has none:
	// a screen step then ends the run as unsupported.
	Terminal Terminal
	// Conversation reads the foreground evidence scoped to Terminal's holder.
	Conversation func(context.Context) (ConversationEvidence, error)
	NewSession   func(context.Context, string) (NewSessionEvidence, error)
	// CheckListenerTarget runs before the final screen read for a launch-bound
	// listener's panel keys. NewSession already checks the target for text and Enter.
	CheckListenerTarget func(context.Context) error
	RestartNewSession   func(context.Context, NewSessionRestartProof) (Terminal, error)
}

// Result is what a run reports.
type Result struct {
	Outcome  string            `json:"outcome"`
	Reason   string            `json:"reason,omitempty"`
	Step     string            `json:"step,omitempty"`
	Outputs  map[string]string `json:"outputs,omitempty"`
	Commands []CommandReport   `json:"commands,omitempty"`
	// Sent is the input a run sent to the session, in order, when it ended
	// before finishing what it typed ("text", "key escape", "enter"); a
	// last entry marked (unknown) may or may not have arrived.
	Sent   []string `json:"sent,omitempty"`
	Remedy string   `json:"remedy,omitempty"`
	// LiteralStop is the author-written reason on the actual stop taken.
	// Expanded reasons and ordinary run diagnostics never populate it.
	LiteralStop  string `json:"-"`
	publicRemedy string
}

// PublicStopReason excludes expanded stop prose and runtime diagnostics.
func (r Result) PublicStopReason() string {
	if r.publicRemedy == "" {
		return r.LiteralStop
	}
	return strings.TrimSpace(r.LiteralStop + " " + r.publicRemedy)
}

// CommandReport is one command a run sent; its output is never reported.
type CommandReport struct {
	Line string `json:"line"`
	Exit *int   `json:"exit,omitempty"` // nil when it did not start or is not known
	Note string `json:"note,omitempty"`
}

// Run is one execution of a recipe against one box.
type Run struct {
	Recipe *Recipe
	Name   string // the file name used in step references
	Source Source
	Inputs map[string]string
	Box    Box
	Notice func(string) // before an intentional interruption

	// ScreenWaitFailSafe applies to each screen wait without a caller or
	// recipe deadline. Zero leaves those waits under caller cancellation alone.
	ScreenWaitFailSafe time.Duration

	vars    map[string]string
	stdout  []string
	stderr  []string
	result  Result
	stopped bool
	// failedExec is a command that exited non-zero; the next step the run
	// executes must test ${exec.exit}, or the run ends there.
	failedExec *Step
	// unmetWait is a wait whose screen did not show; the next step must be
	// an if (or a repeat's until), or the run ends there.
	unmetWait   *Step
	term        *session
	armListener *armListenerProof
}

// ResolveInputs applies defaults and checks that every required input is
// given and every given input is declared.
func (r *Recipe) ResolveInputs(given map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for name, v := range given {
		if _, ok := r.Inputs[name]; !ok {
			return nil, fmt.Errorf("input %q is not declared by this recipe", name)
		}
		out[name] = v
	}
	var missing []string
	for name, in := range r.Inputs {
		if _, ok := out[name]; ok {
			continue
		}
		switch {
		case in.Default != nil:
			out[name] = *in.Default
		case in.Required:
			missing = append(missing, name)
		default:
			out[name] = ""
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		flags := make([]string, len(missing))
		for i, name := range missing {
			flags[i] = "--input " + name + "=VALUE"
		}
		return nil, fmt.Errorf("required input not given: %s. Supply %s", strings.Join(missing, ", "), strings.Join(flags, " "))
	}
	return out, nil
}

// Execute runs the recipe. The file must have passed Check for the box's
// agent; Execute repeats the parts of that check a run depends on.
func (run *Run) Execute(ctx context.Context) Result {
	if interrupt, supplied := run.Inputs["interrupt"]; run.builtin("new-session") && supplied && !ValidNewSessionInterrupt(interrupt) {
		return Result{Outcome: OutcomeInvalid, Reason: "Use --input interrupt=yes or --input interrupt=no."}
	}
	rep := checkForProfile(run.Recipe, run.Box.Fields["agent"])
	if !rep.Valid() {
		return Result{Outcome: OutcomeInvalid, Reason: strings.Join(rep.Errors, "; ")}
	}
	if ar := reportFor(rep, run.Box.Fields["adapter"]); len(ar.Refused) > 0 {
		return Result{Outcome: OutcomeInvalid, Reason: strings.Join(ar.Refused, "; ")}
	}
	run.vars = map[string]string{}
	for k, v := range run.Inputs {
		run.vars["input."+k] = v
	}
	for k, v := range run.Box.Fields {
		run.vars["box."+k] = v
	}
	run.result = Result{Outcome: OutcomeOK}
	run.steps(ctx, run.Recipe.Steps)
	run.checkFailedExec(nil)
	run.checkUnmetWait(nil, false)
	if run.term != nil && run.result.Sent == nil {
		run.result.Sent = run.term.sent
	}
	run.result.Outputs = map[string]string{}
	for _, o := range run.Recipe.Outputs {
		v, ok := run.vars[o]
		if !ok {
			v = Unavailable
		}
		run.result.Outputs[o] = v
	}
	return run.result
}

// reportFor is the check's report for agent, or for any other agent.
func reportFor(rep Report, agent string) AgentReport {
	var other AgentReport
	for _, a := range rep.Agents {
		if a.Agent == agent {
			return a
		}
		if a.Agent == "" {
			other = a
		}
	}
	return other
}

func (run *Run) end(s *Step, outcome, reason string) {
	run.result.Outcome, run.result.Reason = outcome, reason
	if s != nil {
		run.result.Step = fmt.Sprintf("%s.yaml:%d", run.Name, run.Recipe.Line(s))
	}
	run.stopped = true
}

func (run *Run) stopAt(s *Step, stop Stop) {
	run.end(s, stop.Outcome, run.expand(stop.Reason))
	if !strings.Contains(stop.Reason, "${") {
		run.result.LiteralStop = stop.Reason
	}
	if remedy := run.stopRemedy(stop.Remedy); remedy != "" {
		run.result.Remedy = remedy
		run.result.publicRemedy = remedy
	}
}

func (run *Run) steps(ctx context.Context, steps []Step) {
	for i := 0; i < len(steps); i++ {
		if run.stopped {
			return
		}
		s := &steps[i]
		if ctx.Err() != nil {
			run.end(s, OutcomeUnconfirmed, "the caller stopped the run")
			run.setStatusWaitRemedy(s, false)
			return
		}
		if run.checkFailedExec(s); run.stopped {
			return
		}
		// A repeat's until is tested before its first round, so it follows
		// this step as an if would.
		if run.checkUnmetWait(s, s.Repeat != nil && s.Repeat.Until != nil); run.stopped {
			return
		}
		switch {
		case s.Exec != nil:
			run.exec(ctx, s)
			if run.stopped {
				return
			}
			if run.vars["exec.exit"] != "0" {
				run.failedExec = s
			}
		case s.If != nil:
			ok, done := run.cond(ctx, s, *s.If)
			if done {
				return
			}
			if ok {
				run.steps(ctx, s.Then)
			} else {
				run.steps(ctx, s.Else)
			}
		case s.Repeat != nil:
			run.repeat(ctx, s)
		case s.Read != nil && s.Read.From != "":
			run.read(s)
		case s.Read != nil && s.Read.NewSession != "":
			if run.builtin("arm-chat-listener") {
				run.readArmListener(ctx, s, s.Read.NewSession == "armed")
			} else {
				run.readNewSession(ctx, s)
			}
		case s.Read != nil && s.Read.Conversation != "":
			run.readConversation(ctx, s)
		case s.Read != nil:
			run.readScreen(ctx, s)
		case s.Wait != nil:
			run.wait(ctx, s)
		case s.Key != nil:
			run.key(ctx, s)
		case s.Type != nil && run.oneInputStatusPair(steps, i):
			run.submitStatus(ctx, s)
			i++ // the submit went with the text
		case s.Type != nil:
			run.typeText(ctx, s)
		case s.Submit != nil:
			run.submit(ctx, s)
		case s.Restart != nil:
			run.restartNewSession(ctx, s)
		case s.Set != nil:
			run.set(s)
		case s.Stop != nil && s.Stop.Outcome == OutcomeOK && run.builtin("arm-chat-listener"):
			run.stopArmSuccess(ctx, s)
			return
		case s.Stop != nil:
			run.stopAt(s, *s.Stop)
			return
		default:
			run.end(s, OutcomeInvalid, "a step with nothing to do")
			return
		}
	}
}

// checkFailedExec ends the run at a command that exited non-zero unless next,
// the next step executed on the run's path (nil at the end), tests its exit:
// an if, or a repeat whose until is tested before its first round.
func (run *Run) checkFailedExec(next *Step) {
	failed := run.failedExec
	if failed == nil || run.stopped {
		return
	}
	run.failedExec = nil
	if next != nil && (testsExit(next.If) || next.Repeat != nil && testsExit(next.Repeat.Until)) {
		return
	}
	run.end(failed, OutcomeCommandFailed, "the command exited "+run.vars["exec.exit"])
}

// testsExit reports whether a test reads the last command's exit.
func testsExit(c *Cond) bool {
	if c == nil {
		return false
	}
	if _, ok := c.Var["exec.exit"]; ok {
		return true
	}
	return c.Match != nil && c.Match.Var == "exec.exit"
}

// testUntil tests a repeat's until, the next thing the run executes after the
// step before it, before each round and after the last one. A failed exit
// counts as tested only when the until reads it; otherwise the run ends at
// the command. An unmet wait counts as tested.
func (run *Run) testUntil(ctx context.Context, s *Step) (ok, done bool) {
	if testsExit(s.Repeat.Until) {
		run.failedExec = nil
	} else if run.checkFailedExec(nil); run.stopped {
		return false, true
	}
	run.checkUnmetWait(nil, true)
	return run.cond(ctx, s, *s.Repeat.Until)
}

func (run *Run) exec(ctx context.Context, s *Step) {
	argv := make([]string, len(s.Exec.Run))
	for i, a := range s.Exec.Run {
		argv[i] = run.expand(a)
	}
	// Reported as written in the recipe: values substituted into the argv
	// (captured output, inputs) stay private to the run.
	report := CommandReport{Line: CommandLine(s.Exec.Run)}
	res, err := run.Box.Exec(ctx, argv)
	switch {
	case errors.Is(err, ErrNotStarted):
		report.Note = "not started"
		run.result.Commands = append(run.result.Commands, report)
		run.end(s, OutcomeCommandNotStarted, err.Error())
		return
	case errors.Is(err, ErrExecCutOff) || err != nil && ctx.Err() != nil:
		// The caller's deadline, Ctrl+C or the fail-safe ended the wait.
		report.Note = "did not finish"
		run.result.Commands = append(run.result.Commands, report)
		run.end(s, OutcomeUnconfirmed, "the command did not finish; it may still be running in the box")
		if run.Source == SourceBuiltin && errors.Is(err, ErrExecCutOff) {
			run.result.Remedy = err.Error()
		}
		return
	case err != nil:
		report.Note = "result not known"
		run.result.Commands = append(run.result.Commands, report)
		run.end(s, OutcomeDeliveryUnknown, err.Error())
		return
	}
	exit := res.Exit
	report.Exit = &exit
	run.result.Commands = append(run.result.Commands, report)
	run.vars["exec.exit"] = strconv.Itoa(exit)
	run.stdout = splitLines(res.Stdout)
	run.stderr = splitLines(res.Stderr)
}

func splitLines(b []byte) []string {
	s := strings.TrimRight(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// cond evaluates a test; done is true when the run ended on it. A screen
// test takes a fresh frame.
func (run *Run) cond(ctx context.Context, s *Step, c Cond) (ok, done bool) {
	switch {
	case isScreenCond(c):
		if !run.look(ctx, s, "") {
			return false, true
		}
		return run.screenCond(c), false
	case c.Box != nil:
		for k, v := range c.Box {
			if run.vars["box."+k] != v {
				return false, false
			}
		}
		return true, false
	case c.Input != nil:
		for k, v := range c.Input {
			if run.vars["input."+k] != v {
				return false, false
			}
		}
		return true, false
	case c.Var != nil:
		for k, v := range c.Var {
			if run.value(k) != v {
				return false, false
			}
		}
		return true, false
	case c.Equal != nil:
		left, right := run.value(c.Equal[0]), run.value(c.Equal[1])
		return left != Unavailable && left == right, false
	case c.Match != nil:
		re, err := Pattern(c.Match.Pattern, run.Inputs)
		if err != nil {
			run.end(s, OutcomeInvalid, err.Error())
			return false, true
		}
		return re.MatchString(run.value(c.Match.Var)), false
	}
	run.end(s, OutcomeInvalid, "a test with nothing to test")
	return false, true
}

func (run *Run) repeat(ctx context.Context, s *Step) {
	rp := s.Repeat
	for round := 0; round < rp.Max; round++ {
		if rp.Until != nil {
			ok, done := run.testUntil(ctx, s)
			if done {
				return
			}
			if ok {
				return
			}
		}
		run.steps(ctx, rp.Steps)
		if run.stopped {
			return
		}
	}
	if rp.Until != nil {
		ok, done := run.testUntil(ctx, s)
		if done || ok {
			return
		}
		if rp.Else != nil {
			run.steps(ctx, rp.Else)
			return
		}
		run.end(s, OutcomeNeedsHuman, fmt.Sprintf("still not done after %d rounds", rp.Max))
	}
}

func (run *Run) read(s *Step) {
	var lines []string
	switch s.Read.From {
	case "exec":
		lines = run.stdout
	case "exec_stderr":
		lines = run.stderr
	default:
		run.end(s, OutcomeUnsupported, "screen reads are not supported by this yoloctl yet")
		return
	}
	vals, err := ReadFields(lines, s.Read.Fields, run.Inputs)
	if err != nil {
		run.end(s, OutcomeInvalid, err.Error())
		return
	}
	for k, v := range vals {
		run.vars[k] = v
	}
}

func (run *Run) set(s *Step) {
	keys := make([]string, 0, len(s.Set))
	for k := range s.Set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vals := map[string]string{}
	for _, k := range keys {
		v := s.Set[k]
		if strings.HasPrefix(v, "=") {
			vals[k] = run.arithmetic(strings.TrimPrefix(v, "="))
		} else {
			vals[k] = run.expand(v)
		}
	}
	for k, v := range vals {
		run.vars[k] = v
	}
}

// arithmetic evaluates whole-number + and -; any unavailable or non-number
// value gives unavailable.
func (run *Run) arithmetic(expr string) string {
	total := 0
	for _, t := range signedTerms(expr) {
		v := strings.TrimSpace(t.text)
		if m := refRe.FindStringSubmatch(v); m != nil && m[0] == v {
			v = run.value(m[1])
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return Unavailable
		}
		total += t.sign * n
	}
	return strconv.Itoa(total)
}

func (run *Run) value(name string) string {
	if v, ok := run.vars[name]; ok {
		return v
	}
	return Unavailable
}

// expand replaces each ${…} in a text with its value; the text stays one
// argument whatever the value holds.
func (run *Run) expand(text string) string {
	return refRe.ReplaceAllStringFunc(text, func(m string) string {
		return run.value(refRe.FindStringSubmatch(m)[1])
	})
}
