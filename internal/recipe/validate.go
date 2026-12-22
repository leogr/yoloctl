package recipe

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxuse"
)

// Kinds a screen may have.
var kinds = []string{"free", "closable", "person", "busy"}

// Outcomes a recipe's own stop may give; the engine adds the others
// (unexpected_screen, partial, delivery_unknown, command_not_started,
// invalid_recipe, no_running_session).
var stopOutcomes = []string{"ok", "needs_human", "busy", "unsupported", "unconfirmed", "command_failed", "no_change", "cancelled"}

// Box metadata a recipe may read as ${box.NAME}.
var boxFields = []string{"name", "space", "agent", "adapter", "account", "state", "session", "workdir", "agent_version"}

// A static check knows the adapter named by an adapter test or a
// reserved profile name. A custom name alone says nothing about it.
func conditionAdapter(box map[string]string) (string, bool) {
	if a, ok := box["adapter"]; ok {
		return a, true
	}
	return profileAdapter(box["agent"])
}

func profileAdapter(name string) (string, bool) {
	switch {
	case name == "none":
		return name, true
	case name != "" && agentprofile.IsBuiltin(name):
		return agentprofile.AdapterOf(name), true
	}
	return "", false
}

// A test can match, miss, or still have both paths open. Only until
// can be absent: such a repeat never exits early on its condition.
type conditionPaths struct{ canMatch, canMiss bool }

// A run knows both names. A static check leaves the profile empty:
// even a built-in adapter may be used by a copy with another name.
func possiblePaths(test *Cond, profile, adapter string) conditionPaths {
	if test == nil {
		return conditionPaths{canMiss: true}
	}
	box := test.Box
	known := 0
	if want, ok := box["adapter"]; ok {
		if adapter != want {
			return conditionPaths{canMiss: true}
		}
		known++
	}
	if want, ok := box["agent"]; ok {
		if profile == "" {
			if required, fixed := profileAdapter(want); fixed && adapter != required {
				return conditionPaths{canMiss: true}
			}
		} else {
			if profile != want {
				return conditionPaths{canMiss: true}
			}
			known++
		}
	}
	return conditionPaths{canMatch: true, canMiss: known == 0 || known != len(box)}
}

func (p conditionPaths) reachableBranches(s *Step) [][]Step {
	if !p.canMatch {
		return [][]Step{s.Else}
	}
	if !p.canMiss {
		return [][]Step{s.Then}
	}
	return [][]Step{s.Then, s.Else}
}

// Report is the result of checking a recipe, per agent.
type Report struct {
	Errors           []string // wrong for every agent: the file is invalid
	Agents           []AgentReport
	Guards           []string
	AnswersQuestions bool
}

// Valid reports whether the file has no error for every agent.
func (r Report) Valid() bool { return len(r.Errors) == 0 }

// AgentReport is what the recipe can do on a box running Agent ("" stands for
// any other agent, including none).
type AgentReport struct {
	Agent        string
	Set          string
	Refused      []string // refusals for this adapter or particular profiles
	Partial      bool     // another profile with this adapter can run the recipe
	Bound        Bound
	MissingKinds []string
}

// Bound is the most one run can send. The totals are exact maxima over the
// paths a run can take (a sequence adds, of two branches the larger counts,
// a repeat multiplies); the maps list every key, text, Enter and command line
// any path can send, with its most per run, so two alternatives both show.
type Bound struct {
	Keys     map[string]int
	Texts    map[string]int
	Enters   int
	Commands map[string]int
	keys     int // most keys, texts and Enters in one run
	commands int // most commands in one run
}

func newBound() Bound {
	return Bound{Keys: map[string]int{}, Texts: map[string]int{}, Commands: map[string]int{}}
}

// boundRange is where counting stops: a count that reaches it is reported as
// beyond the range, never as a smaller (or wrapped) number.
const boundRange = 1 << 30

func satAdd(x, y int) int {
	if x >= boundRange-y {
		return boundRange
	}
	return x + y
}

func satMul(x, n int) int {
	if n > 0 && x > boundRange/n {
		return boundRange
	}
	return min(x*n, boundRange)
}

// Beyond reports a maximum that exceeds the reporting range.
func (b Bound) Beyond() bool { return b.keys >= boundRange || b.commands >= boundRange }

func (b Bound) combine(o Bound, f func(x, y int) int) Bound {
	out := newBound()
	for _, m := range []struct{ dst, a, c map[string]int }{{out.Keys, b.Keys, o.Keys}, {out.Texts, b.Texts, o.Texts}, {out.Commands, b.Commands, o.Commands}} {
		for k, v := range m.a {
			m.dst[k] = f(m.dst[k], v)
		}
		for k, v := range m.c {
			m.dst[k] = f(m.dst[k], v)
		}
	}
	out.Enters = f(b.Enters, o.Enters)
	out.keys = f(b.keys, o.keys)
	out.commands = f(b.commands, o.commands)
	return out
}

func (b Bound) add(o Bound) Bound { return b.combine(o, satAdd) }

// either is the most of two alternatives: they never both run.
func (b Bound) either(o Bound) Bound { return b.combine(o, func(x, y int) int { return max(x, y) }) }

func (b Bound) times(n int) Bound {
	out := newBound()
	for _, m := range []struct{ dst, a map[string]int }{{out.Keys, b.Keys}, {out.Texts, b.Texts}, {out.Commands, b.Commands}} {
		for k, v := range m.a {
			m.dst[k] = satMul(v, n)
		}
	}
	out.Enters, out.keys, out.commands = satMul(b.Enters, n), satMul(b.keys, n), satMul(b.commands, n)
	return out
}

// KeyCount is the most keys one run can send: keys, texts and Enters.
func (b Bound) KeyCount() int { return b.keys }

// CommandCount is the most commands one run can run.
func (b Bound) CommandCount() int { return b.commands }

// Validate checks a screen set on its own.
func (s *ScreenSet) Validate() error {
	if s.Version != 1 {
		return fmt.Errorf("version must be 1, got %d", s.Version)
	}
	if len(s.Screens) == 0 {
		return fmt.Errorf("screens is empty")
	}
	if err := s.CursorHint.validate(); err != nil {
		return err
	}
	for _, name := range s.order {
		if err := checkScreen(name, s.Screens[name]); err != nil {
			return err
		}
	}
	return nil
}

func checkScreen(name string, sc Screen) error {
	if !validIdent(name) {
		return fmt.Errorf("screen name %q: use letters, digits and _", name)
	}
	if sc.Scope == nil && len(sc.Line) == 0 && len(sc.NotLine) == 0 && sc.CursorRow == "" && sc.CursorCol == nil && sc.CursorPrefix == "" && sc.After == nil {
		return fmt.Errorf("screen %s has no condition", name)
	}
	if sc.Kind != "" && !slices.Contains(kinds, sc.Kind) {
		return fmt.Errorf("screen %s: kind %q is not one of %s", name, sc.Kind, strings.Join(kinds, ", "))
	}
	if sc.CloseKey != "" {
		if sc.Kind != "closable" {
			return fmt.Errorf("screen %s: close_key needs kind closable", name)
		}
		if !slices.Contains(boxuse.KeyNames(), sc.CloseKey) {
			return fmt.Errorf("screen %s: close_key %q is not a key name", name, sc.CloseKey)
		}
	}
	pats := append(append([]string{}, sc.Line...), sc.NotLine...)
	if scope := sc.Scope; scope != nil {
		if scope.Start == "" || scope.End == "" {
			return fmt.Errorf("screen %s: scope needs start and end", name)
		}
		pats = append(pats, scope.Start, scope.End)
	}
	if sc.CursorRow != "" {
		pats = append(pats, sc.CursorRow)
	}
	if sc.CursorPrefix != "" {
		pats = append(pats, sc.CursorPrefix)
	}
	if sc.CursorBorder != "" {
		if !sc.Prompt || sc.CursorRow == "" {
			return fmt.Errorf("screen %s: cursor_border needs a prompt with cursor_row", name)
		}
		pats = append(pats, sc.CursorBorder)
	}
	if sc.After != nil {
		pats = append(pats, sc.After.Label, sc.After.Pattern)
	}
	for _, p := range pats {
		if _, err := Pattern(p, nil); err != nil {
			return fmt.Errorf("screen %s: %w", name, err)
		}
	}
	return nil
}

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validIdent(s string) bool { return identRe.MatchString(s) }

// checker walks a recipe for the file, then per adapter and, when needed, per profile.
type checker struct {
	r        *Recipe
	errs     map[string]bool
	vars     map[string]bool // variables the recipe reads or sets
	refused  map[string]bool
	scr      *Screens        // nil for an agent without screens
	agent    string          // adapter used for screen sets
	profile  string          // empty during a static check
	profiles map[string]bool // possible names encountered at profile branches
}

func (c *checker) fail(line int, format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if line > 0 {
		msg = fmt.Sprintf("line %d: %s", line, msg)
	}
	c.errs[msg] = true
}

func (c *checker) refuse(line int, format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	if line > 0 {
		msg = fmt.Sprintf("line %d: %s", line, msg)
	}
	c.refused[msg] = true
}

// Check validates a recipe and works out, per agent, what it can send.
// Screen sets it names are loaded from the catalog.
func Check(r *Recipe) Report {
	return checkForProfile(r, "")
}

func checkForProfile(r *Recipe, profile string) Report {
	c := &checker{r: r, profile: profile, errs: map[string]bool{}, vars: map[string]bool{}}
	if r.Version != 1 {
		c.fail(0, "version must be 1, got %d", r.Version)
	}
	if len(r.Steps) == 0 {
		c.fail(0, "steps is empty")
	}
	for name, in := range r.Inputs {
		if !validIdent(name) {
			c.fail(0, "input name %q: use letters, digits and _", name)
		}
		if in.Required && in.Default != nil {
			c.fail(0, "input %s: required and default together", name)
		}
	}
	for _, o := range r.Outputs {
		if !validIdent(o) {
			c.fail(0, "output name %q: use letters, digits and _", o)
		}
		c.vars[o] = true
	}
	collectVars(r.Steps, c.vars)
	for agent, extra := range r.ExtraScreens {
		for _, name := range r.extraOrder[agent] {
			if err := checkScreen(name, extra[name]); err != nil {
				c.fail(0, "extra_screens %s: %v", agent, err)
			}
		}
	}
	var guards []string
	for _, g := range r.Guards {
		c.checkCond(0, g.If, true)
		c.checkStop(0, g.Stop)
		guards = append(guards, describeGuard(g))
	}
	c.staticSteps(r.Steps)

	rep := Report{Guards: guards}
	agents := map[string]bool{"": true}
	for a := range r.Screens {
		agents[a] = true
	}
	for a := range r.ExtraScreens {
		agents[a] = true
	}
	collectAgents(r.Steps, agents)
	names := make([]string, 0, len(agents))
	for a := range agents {
		names = append(names, a)
	}
	sort.Slice(names, func(i, j int) bool { // named agents first, then any other
		if (names[i] == "") != (names[j] == "") {
			return names[j] == ""
		}
		return names[i] < names[j]
	})
	sendsKeys := false
	for _, a := range names {
		ar := c.checkAgent(a)
		if ar.Bound.KeyCount() > 0 && (len(ar.Refused) == 0 || ar.Partial) {
			sendsKeys = true
		}
		rep.Agents = append(rep.Agents, ar)
	}
	rep.AnswersQuestions = sendsKeys && !guardsStopOnPerson(r.Guards)
	for e := range c.errs {
		rep.Errors = append(rep.Errors, e)
	}
	sort.Strings(rep.Errors)
	return rep
}

// guardsStopOnPerson reports a guard that stops on a person's screen before
// keys (a guard only during waits does not stop a key).
func guardsStopOnPerson(gs []Guard) bool {
	for _, g := range gs {
		if (g.If.Kind == "person" || g.If.AnyKind == "person") && g.If.While != "wait" {
			return true
		}
	}
	return false
}

func describeGuard(g Guard) string {
	var test string
	switch c := g.If; {
	case c.AnyKind != "":
		test = "any " + c.AnyKind + " screen"
	case c.Kind != "":
		test = c.Kind + " screen"
	case c.PeerInput != "":
		test = "peer input " + c.PeerInput
	case c.Screen != "":
		test = "screen " + c.Screen
	case len(c.ScreenIn) > 0:
		test = "screen in " + strings.Join(c.ScreenIn, ", ")
	default:
		test = "?"
	}
	switch g.If.While {
	case "key":
		test += " (before keys)"
	case "wait":
		test += " (during waits)"
	}
	return test + " → " + g.Stop.Outcome
}

func collectVars(steps []Step, vars map[string]bool) {
	for i := range steps {
		s := &steps[i]
		if s.Read != nil {
			if s.Read.NewSession != "" {
				for _, field := range []string{"clear_wake", "cleared", "conversation", "listener"} {
					vars[field] = true
				}
			}
			for f := range s.Read.Fields {
				vars[f] = true
			}
		}
		for k := range s.Set {
			vars[k] = true
		}
		collectVars(s.Then, vars)
		collectVars(s.Else, vars)
		if s.Repeat != nil {
			collectVars(s.Repeat.Steps, vars)
			collectVars(s.Repeat.Else, vars)
		}
	}
}

func collectAgents(steps []Step, agents map[string]bool) {
	for i := range steps {
		s := &steps[i]
		cond := s.If
		if s.Repeat != nil {
			cond = s.Repeat.Until
		}
		if cond != nil {
			if a, ok := conditionAdapter(cond.Box); ok {
				agents[a] = true
			}
		}
		collectAgents(s.Then, agents)
		collectAgents(s.Else, agents)
		if s.Repeat != nil {
			collectAgents(s.Repeat.Steps, agents)
			collectAgents(s.Repeat.Else, agents)
		}
	}
}

// staticSteps checks what does not depend on the agent.
func (c *checker) staticSteps(steps []Step) {
	for i := range steps {
		s := &steps[i]
		line := c.r.Line(s)
		n := 0
		for _, set := range []bool{s.Wait != nil, s.Restart != nil, s.If != nil, s.Repeat != nil, s.Key != nil, s.Type != nil, s.Submit != nil, s.Exec != nil, s.Read != nil, s.Set != nil, s.Stop != nil} {
			if set {
				n++
			}
		}
		if n != 1 {
			c.fail(line, "a step has exactly one of wait, if, repeat, key, type, submit, exec, read, set, stop (found %d)", n)
			continue
		}
		if s.If == nil && (s.Then != nil || s.Else != nil) {
			c.fail(line, "then/else belong to if")
		}
		switch {
		case s.Restart != nil:
			if !s.Restart.NewSession {
				c.fail(line, "restart requires new_session: true")
			}
		case s.Wait != nil:
			w := s.Wait
			if (len(w.For) == 0) == (w.Gone == "") {
				c.fail(line, "wait has exactly one of for, gone")
			}
			if w.Within != "" {
				if d, err := time.ParseDuration(w.Within); err != nil || d <= 0 {
					c.fail(line, "within %q is not a duration like 3s", w.Within)
				}
				if w.Gone != "" {
					c.fail(line, "wait gone has no within: a screen that did not go ends the run")
				}
			}
		case s.If != nil:
			c.checkCond(line, *s.If, false)
			if s.Then == nil && s.Else == nil {
				c.fail(line, "if needs then or else")
			}
			c.staticSteps(s.Then)
			c.staticSteps(s.Else)
		case s.Repeat != nil:
			if s.Repeat.Max < 1 {
				c.fail(line, "repeat max must be a number of at least 1")
			}
			if len(s.Repeat.Steps) == 0 {
				c.fail(line, "repeat steps is empty")
			}
			if s.Repeat.Until != nil {
				c.checkCond(line, *s.Repeat.Until, false)
			}
			c.staticSteps(s.Repeat.Steps)
			c.staticSteps(s.Repeat.Else)
		case s.Key != nil:
			if !slices.Contains(boxuse.KeyNames(), s.Key.Name) {
				c.fail(line, "key %q is not a key name (%s)", s.Key.Name, strings.Join(boxuse.KeyNames()[:14], ", ")+", key_a…key_z")
			}
			if len(s.Key.On) == 0 {
				c.fail(line, "key needs on: the screen it is sent on")
			}
		case s.Type != nil:
			t := s.Type
			if (t.Text == "") == (t.Input == "") {
				c.fail(line, "type has exactly one of text, input")
			}
			if t.Input != "" {
				if _, ok := c.r.Inputs[t.Input]; !ok {
					c.fail(line, "type uses input %q, which is not declared", t.Input)
				}
			}
			c.checkRefs(line, t.Text)
			if len(t.On) == 0 {
				c.fail(line, "type needs on: the free prompt it types into")
			}
		case s.Exec != nil:
			if len(s.Exec.Run) == 0 {
				c.fail(line, "exec run is empty")
			}
			for _, a := range s.Exec.Run {
				c.checkRefs(line, a)
			}
		case s.Read != nil:
			c.checkRead(line, s.Read)
		case s.Set != nil:
			for k, v := range s.Set {
				if !validIdent(k) || strings.Contains(k, ".") {
					c.fail(line, "set name %q: use letters, digits and _", k)
				}
				c.checkSetValue(line, k, v, s.Set)
			}
		case s.Stop != nil:
			c.checkStop(line, *s.Stop)
		}
	}
}

func (c *checker) checkStop(line int, st Stop) {
	if !slices.Contains(stopOutcomes, st.Outcome) {
		c.fail(line, "stop outcome %q is not one of %s", st.Outcome, strings.Join(stopOutcomes, ", "))
	}
	c.checkRefs(line, st.Reason)
	if st.Remedy != "" && (st.Remedy != newSessionAgyListenerRemedy || st.Outcome != OutcomeNeedsHuman) {
		c.fail(line, "stop remedy must be new-session-agy-listener on a needs_human outcome")
	}
}

func (c *checker) checkCond(line int, cd Cond, guard bool) {
	n := 0
	for _, set := range []bool{cd.Screen != "", len(cd.ScreenIn) > 0, cd.Kind != "", cd.AnyKind != "", cd.PeerInput != "", cd.Box != nil, cd.Input != nil, cd.Var != nil, cd.Equal != nil, cd.Match != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		c.fail(line, "a test has exactly one of screen, screen_in, kind, any_kind, peer_input, box, input, var, equal, match (found %d)", n)
	}
	if cd.While != "" && !guard {
		c.fail(line, "while is for guards only")
	}
	if guard {
		if cd.Box != nil || cd.Input != nil || cd.Var != nil || cd.Equal != nil || cd.Match != nil {
			c.fail(line, "a guard tests the screen or peer input only")
		}
		if cd.While != "" && cd.While != "key" && cd.While != "wait" {
			c.fail(line, "guard while %q must be key or wait", cd.While)
		}
	}
	for _, k := range []string{cd.Kind, cd.AnyKind} {
		if k != "" && !slices.Contains(kinds, k) {
			c.fail(line, "kind %q is not one of %s", k, strings.Join(kinds, ", "))
		}
	}
	if cd.PeerInput != "" && cd.PeerInput != "yes" && cd.PeerInput != "no" {
		c.fail(line, "peer_input must be yes or no")
	}
	for k := range cd.Box {
		if !slices.Contains(boxFields, k) {
			c.fail(line, "box %q is not one of %s", k, strings.Join(boxFields, ", "))
		}
	}
	for k := range cd.Input {
		if _, ok := c.r.Inputs[k]; !ok {
			c.fail(line, "test uses input %q, which is not declared", k)
		}
	}
	for k := range cd.Var {
		c.checkVarName(line, k)
	}
	if cd.Equal != nil {
		if len(cd.Equal) != 2 {
			c.fail(line, "equal needs exactly two variable names")
		}
		for _, name := range cd.Equal {
			c.checkVarName(line, name)
		}
	}
	if m := cd.Match; m != nil {
		c.checkVarName(line, m.Var)
		if _, err := Pattern(m.Pattern, nil); err != nil {
			c.fail(line, "%v", err)
		}
	}
}

func (c *checker) checkRead(line int, rd *Read) {
	n := 0
	for _, set := range []bool{len(rd.On) > 0, rd.NewBlock != nil || rd.Conversation != "", rd.From != "", rd.NewSession != ""} {
		if set {
			n++
		}
	}
	if n != 1 {
		c.fail(line, "read has exactly one of on, new_block, from, conversation, clear")
	}
	if rd.NewSessionID != "" && rd.NewSession == "" {
		c.fail(line, "clear_id requires a clear read")
	}
	if rd.NewSession != "" {
		if rd.NewSessionID != "" && !c.vars[rd.NewSessionID] {
			c.fail(line, "clear_id must name a captured field")
		}
		if !slices.Contains([]string{"capture", "fresh", "armed"}, rd.NewSession) || len(rd.Fields) != 0 {
			c.fail(line, "read clear takes capture, fresh or armed with no fields")
		}
		return
	}
	if rd.Conversation != "" {
		if !slices.Contains([]string{"capture", "compacted", "unchanged"}, rd.Conversation) {
			c.fail(line, "read conversation must be capture, compacted or unchanged")
		}
		if rd.NewBlock == nil {
			if len(rd.Fields) != 0 {
				c.fail(line, "read conversation takes no fields without a new_block")
			}
			return
		}
		if rd.Conversation != "compacted" || len(rd.Fields) == 0 {
			c.fail(line, "a conversation read can match a new_block only while waiting for compaction and with fields to read")
		}
	}
	if rd.From != "" && rd.From != "exec" && rd.From != "exec_stderr" {
		c.fail(line, "read from %q must be exec or exec_stderr", rd.From)
	}
	if nb := rd.NewBlock; nb != nil {
		if nb.AfterCommand == "" || nb.Start == "" {
			c.fail(line, "new_block needs after_command and start")
		}
		if nb.Standalone {
			if nb.End != "" || len(nb.ClippedPrefix) > 0 {
				c.fail(line, "a standalone new_block takes no end or clipped_prefix")
			}
		} else if nb.End == "" {
			c.fail(line, "a multiline new_block needs end")
		}
		if slices.Contains(nb.ClippedPrefix, "") {
			c.fail(line, "new_block clipped_prefix has an empty pattern")
		}
		patterns := slices.Concat([]string{nb.Start}, nb.ClippedPrefix)
		if nb.End != "" {
			patterns = append(patterns, nb.End)
		}
		for _, p := range patterns {
			if _, err := Pattern(p, nil); err != nil {
				c.fail(line, "%v", err)
			}
		}
	}
	if len(rd.Fields) == 0 && (rd.NewBlock == nil || !rd.NewBlock.Standalone) {
		c.fail(line, "read fields is empty")
	}
	for name, f := range rd.Fields {
		if !validIdent(name) {
			c.fail(line, "field name %q: use letters, digits and _", name)
		}
		if (f.Pattern == "") == (f.Count == "") {
			c.fail(line, "field %s has exactly one of pattern, count", name)
			continue
		}
		if f.Count != "" && f.After != "" {
			c.fail(line, "field %s: after is for pattern", name)
		}
		for _, p := range []string{f.Pattern, f.Count, f.After} {
			if p == "" {
				continue
			}
			re, err := Pattern(p, nil)
			if err != nil {
				c.fail(line, "field %s: %v", name, err)
				continue
			}
			if p == f.Pattern && re.NumSubexp() < 1 {
				c.fail(line, "field %s: pattern needs a group ( ) for the value", name)
			}
		}
	}
}

var refRe = regexp.MustCompile(`\$\{([^}]*)\}`)

// checkRefs checks every ${…} in a text.
func (c *checker) checkRefs(line int, text string) {
	for _, m := range refRe.FindAllStringSubmatch(text, -1) {
		c.checkVarName(line, m[1])
	}
}

func (c *checker) checkVarName(line int, ref string) {
	switch {
	case strings.HasPrefix(ref, "input."):
		if _, ok := c.r.Inputs[strings.TrimPrefix(ref, "input.")]; !ok {
			c.fail(line, "${%s}: input not declared", ref)
		}
	case strings.HasPrefix(ref, "box."):
		if !slices.Contains(boxFields, strings.TrimPrefix(ref, "box.")) {
			c.fail(line, "${%s}: box has %s", ref, strings.Join(boxFields, ", "))
		}
	case ref == "screen" || ref == "seen" || ref == "exec.exit" || ref == "peer_input":
	case validIdent(ref):
		if !c.vars[ref] {
			c.fail(line, "${%s}: no step reads or sets it and it is not an output", ref)
		}
	default:
		c.fail(line, "${%s} is not a variable", ref)
	}
}

var termRe = regexp.MustCompile(`^\s*(\$\{[^}]+\}|\d+)\s*$`)

func (c *checker) checkSetValue(line int, key, v string, same map[string]string) {
	if !strings.HasPrefix(v, "=") {
		c.checkRefs(line, v)
		return
	}
	expr := strings.TrimPrefix(v, "=")
	for _, t := range signedTerms(expr) {
		if !termRe.MatchString(t.text) {
			c.fail(line, "set %s: %q allows whole numbers and ${…} with + and - only", key, v)
			return
		}
	}
	for _, m := range refRe.FindAllStringSubmatch(expr, -1) {
		c.checkVarName(line, m[1])
		if _, ok := same[m[1]]; ok && m[1] != key {
			c.fail(line, "set %s uses %s, set in the same step: set it in an earlier step", key, m[1])
		}
	}
}

// term is one part of a set expression with its sign.
type term struct {
	sign int
	text string
}

// signedTerms splits an expression at + and - outside ${…}; a leading sign
// belongs to the first term.
func signedTerms(expr string) []term {
	var out []term
	depth, start, sign := 0, 0, 1
	for i, r := range expr {
		switch {
		case r == '{':
			depth++
		case r == '}':
			depth--
		case depth == 0 && (r == '+' || r == '-'):
			if strings.TrimSpace(expr[start:i]) == "" {
				if r == '-' {
					sign = -sign
				}
				start = i + 1
				continue
			}
			out = append(out, term{sign, expr[start:i]})
			sign = 1
			if r == '-' {
				sign = -1
			}
			start = i + 1
		}
	}
	return append(out, term{sign, expr[start:]})
}

// checkAgent walks the steps a box running agent can reach.
func (c *checker) checkAgent(agent string) AgentReport {
	ar := AgentReport{Agent: agent, Set: c.r.Screens[agent]}
	c.refused = map[string]bool{}
	c.agent = agent
	c.scr = nil
	if agent != "" {
		scr, ok, err := c.r.ScreensFor(agent)
		switch {
		case err != nil:
			c.refuse(0, "%v", err)
		case ok:
			c.scr = scr
			for _, n := range scr.shadowed {
				c.refuse(0, "extra screen %q has the name of a %s screen in set %s: give it its own name", n, agent, scr.Set)
			}
		}
	}
	for _, g := range c.r.Guards {
		c.screenNames(0, condScreens(g.If))
	}
	c.profiles = nil
	if c.profile == "" && len(c.refused) == 0 {
		c.profiles = make(map[string]bool)
	}
	_, all := c.agentSteps(c.r.Steps, false)
	ar.Bound = all.most()
	if len(c.profiles) != 0 {
		c.checkProfileBounds(&ar)
	}
	if c.scr != nil {
		have := map[string]bool{}
		for _, n := range c.scr.names {
			have[c.scr.byName[n].Kind] = true
		}
		for _, k := range kinds {
			if !have[k] {
				ar.MissingKinds = append(ar.MissingKinds, k)
			}
		}
	}
	for m := range c.refused {
		ar.Refused = append(ar.Refused, m)
	}
	sort.Strings(ar.Refused)
	return ar
}

// Keep the same profile across conditions, including when a branch stops.
// Walk each possible name and one matching none of the tests. Keep all
// reachable refusals and take bounds only from profiles that can run.
func (c *checker) checkProfileBounds(ar *AgentReport) {
	other := "*"
	for c.profiles[other] {
		other += "*"
	}
	c.profiles[other] = true
	probe := *c
	probe.profiles = nil
	refused := map[string]bool{}
	bound := newBound()
	runnable := false
	for name := range c.profiles {
		probe.profile, probe.refused = name, map[string]bool{}
		_, paths := probe.agentSteps(c.r.Steps, false)
		if len(probe.refused) != 0 {
			maps.Copy(refused, probe.refused)
			continue
		}
		bound = bound.either(paths.most())
		runnable = true
	}
	ar.Bound = bound
	ar.Partial = runnable && len(refused) != 0
	c.refused = refused
}

func condScreens(cd Cond) []string {
	var out []string
	if cd.Screen != "" {
		out = append(out, cd.Screen)
	}
	return append(out, cd.ScreenIn...)
}

// screenNames refuses screens the agent's set does not define.
func (c *checker) screenNames(line int, names []string) []Screen {
	if len(names) == 0 {
		return nil
	}
	if c.scr == nil {
		who := c.agent
		if who == "" {
			who = "any other agent"
		}
		c.refuse(0, "no screens for %s", who)
		return nil
	}
	var out []Screen
	for _, n := range names {
		sc, ok := c.scr.byName[n]
		if !ok {
			c.refuse(line, "screen %q is not defined for %s", n, c.agent)
			continue
		}
		out = append(out, sc)
	}
	return out
}

// flow is what a list of steps can send, split by how a path leaves it:
// paths that go on past its end (cont, if contOK) and paths that stopped
// inside it (done, if doneOK). A stopped path reaches nothing after it.
type flow struct {
	cont, done     Bound
	contOK, doneOK bool
}

func newFlow() flow { return flow{cont: newBound(), done: newBound(), contOK: true} }

// most is the most one run can send through these steps.
func (f flow) most() Bound {
	switch {
	case f.contOK && f.doneOK:
		return f.cont.either(f.done)
	case f.doneOK:
		return f.done
	}
	return f.cont
}

func (f *flow) addDone(b Bound) {
	if f.doneOK {
		f.done = f.done.either(b)
		return
	}
	f.done, f.doneOK = b, true
}

// then appends a step's flow to the paths that go on.
func (f *flow) then(s flow) {
	if s.doneOK {
		f.addDone(f.cont.add(s.done))
	}
	if s.contOK {
		f.cont = f.cont.add(s.cont)
	} else {
		f.contOK = false
	}
}

// agentSteps walks the steps a box running c.agent can reach. typed says
// whether text typed and not yet submitted may be in the prompt on a path
// that goes on; the flow says what the steps can send.
func (c *checker) agentSteps(steps []Step, typed bool) (bool, flow) {
	f := newFlow()
	for i := range steps {
		if !f.contOK {
			break // every path stopped: later steps are not reached
		}
		var sf flow
		typed, sf = c.agentStep(&steps[i], typed)
		f.then(sf)
	}
	return typed, f
}

func (c *checker) paths(line int, test *Cond) conditionPaths {
	p := possiblePaths(test, c.profile, c.agent)
	if test != nil {
		c.screenNames(line, condScreens(*test))
		if name := test.Box["agent"]; c.profiles != nil && p.canMatch && p.canMiss && name != "" {
			c.profiles[name] = true
		}
	}
	return p
}

func (c *checker) agentStep(s *Step, typed bool) (bool, flow) {
	line := c.r.Line(s)
	f := newFlow()
	switch {
	case s.Wait != nil:
		names := append([]string{}, s.Wait.For...)
		if s.Wait.Gone != "" {
			names = append(names, s.Wait.Gone)
		}
		c.screenNames(line, names)
	case s.If != nil:
		out := flow{cont: newBound(), done: newBound()}
		outTyped := false
		for _, branch := range c.paths(line, s.If).reachableBranches(s) {
			t, bf := c.agentSteps(branch, typed)
			if bf.contOK {
				// Text typed on a path that stopped never reaches a later submit.
				outTyped = outTyped || t
				if out.contOK {
					out.cont = out.cont.either(bf.cont)
				} else {
					out.cont, out.contOK = bf.cont, true
				}
			}
			if bf.doneOK {
				out.addDone(bf.done)
			}
		}
		return outTyped, out
	case s.Repeat != nil:
		rp := s.Repeat
		until := c.paths(line, rp.Until)
		if !until.canMiss {
			return typed, f // true before the first round: no body or else
		}
		n := max(rp.Max, 1)
		bodyTyped, bf := c.agentSteps(rp.Steps, typed)
		if n > 1 && bf.contOK && bodyTyped != typed {
			// A later round starts with what the round before left: walk the
			// body again for its refusals (a submit whose text an earlier
			// round's submit took). The body never inverts typed, so a third
			// round starts as the second did.
			c.agentSteps(rp.Steps, bodyTyped)
		}
		out := flow{cont: newBound(), done: newBound()}
		if bf.doneOK { // a round that stopped, after rounds that went on
			pre := newBound()
			if bf.contOK {
				pre = bf.cont.times(n - 1)
			}
			out.addDone(pre.add(bf.done))
		}
		// A stopping body leaves only the path past a true until on entry.
		if !bf.contOK {
			out.contOK = until.canMatch
			return until.canMatch && typed, out
		}
		after := bf.cont.times(n)
		if rp.Until == nil {
			out.cont, out.contOK = after, true
			return bodyTyped, out
		}
		// If until cannot match, only a completing else can go on.
		if until.canMatch {
			out.cont, out.contOK = after, true
		}
		afterTyped := until.canMatch && (typed || bodyTyped)
		if rp.Else == nil {
			out.addDone(after) // exhausted: the run ends needs_human
			return afterTyped, out
		}
		elseTyped, ef := c.agentSteps(rp.Else, bodyTyped)
		if ef.contOK {
			out.cont, out.contOK = after.add(ef.cont), true
		}
		if ef.doneOK {
			out.addDone(after.add(ef.done))
		}
		return afterTyped || ef.contOK && elseTyped, out
	case s.Key != nil:
		for _, sc := range c.screenNames(line, s.Key.On) {
			if s.Key.Name == "enter" && (sc.Prompt || sc.Kind == "free") {
				c.refuse(line, "Enter on the prompt is submit, on the text this run typed and saw")
			}
		}
		f.cont.Keys[s.Key.Name]++
		f.cont.keys++
		typed = false // a run's key ends its draft: the prompt may no longer show the text
	case s.Type != nil:
		for j, sc := range c.screenNames(line, s.Type.On) {
			if sc.Kind != "free" {
				c.refuse(line, "type needs a free prompt; %s is %q", s.Type.On[j], sc.Kind)
			}
		}
		text := s.Type.Text
		if s.Type.Input != "" {
			text = "${input." + s.Type.Input + "}"
		}
		f.cont.Texts[text]++
		f.cont.keys++
		typed = true
	case s.Submit != nil && s.Submit.NewSession != "" && s.Submit.NewSession != "arm":
		c.fail(line, "submit clear takes arm")
	case s.Submit != nil:
		if !typed {
			c.refuse(line, "submit with no type before it: Enter only on the text this run typed")
		}
		f.cont.Enters++
		f.cont.keys++
		typed = false
	case s.Restart != nil:
		f.cont.Commands[newSessionRestartCommand]++
		f.cont.commands++
	case s.Exec != nil:
		f.cont.Commands[CommandLine(s.Exec.Run)]++
		f.cont.commands++
	case s.Read != nil:
		c.screenNames(line, s.Read.On)
	case s.Stop != nil:
		f.contOK, f.doneOK = false, true
	}
	return typed, f
}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_./=:@%+,${}-]+$`)

// CommandLine shows an exec command as one line, quoting arguments with
// spaces or shell characters.
func CommandLine(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if plainArg.MatchString(a) {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}

// Describe renders a bound for people: "at most 6 keys (escape ×4, text
// "/usage", enter)"; when alternatives send fewer than all listed, "at most 1
// key (enter or escape)" or "at most 2 keys (from: …)".
func (b Bound) Describe() string {
	n := b.KeyCount()
	if n == 0 && b.CommandCount() == 0 {
		return "nothing"
	}
	var parts []string
	listed := b.Enters
	for _, k := range sortedKeys(b.Keys) {
		parts = append(parts, times(k, b.Keys[k]))
		listed += b.Keys[k]
	}
	for _, t := range sortedKeys(b.Texts) {
		parts = append(parts, times("text "+strconv.Quote(t), b.Texts[t]))
		listed += b.Texts[t]
	}
	if b.Enters > 0 {
		parts = append(parts, times("enter", b.Enters))
	}
	var out []string
	switch {
	case n >= boundRange:
		out = append(out, "the maximum keys exceeds the reporting range ("+strings.Join(parts, ", ")+")")
	case n > 0:
		list := strings.Join(parts, ", ")
		if listed > n { // alternatives: not all of them in one run
			list = "from: " + list
			if n == 1 {
				list = strings.Join(parts, " or ")
			}
		}
		out = append(out, fmt.Sprintf("at most %d %s (%s)", n, plural(n, "key", "keys"), list))
	default:
		out = append(out, "no keys")
	}
	switch c := b.CommandCount(); {
	case c >= boundRange:
		out = append(out, "the maximum commands exceeds the reporting range")
	case c > 0:
		out = append(out, fmt.Sprintf("at most %d %s", c, plural(c, "command", "commands")))
	}
	return strings.Join(out, ", ")
}

func times(s string, n int) string {
	if n >= boundRange {
		return s + " ×(beyond range)"
	}
	if n == 1 {
		return s
	}
	return fmt.Sprintf("%s ×%d", s, n)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
