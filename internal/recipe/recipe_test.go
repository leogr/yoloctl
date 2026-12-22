package recipe

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxuse"
)

func mustBuiltin(t *testing.T, name string) *Recipe {
	t.Helper()
	it, err := Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRecipe(it.Raw)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return r
}

func agentReport(t *testing.T, rep Report, agent string) AgentReport {
	t.Helper()
	for _, a := range rep.Agents {
		if a.Agent == agent {
			return a
		}
	}
	t.Fatalf("no report for agent %q", agent)
	return AgentReport{}
}

func frames(t *testing.T, name string) []Frame {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out, err := ReadFrames(f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func screensFor(t *testing.T, r *Recipe, agent string) *Screens {
	t.Helper()
	s, ok, err := r.ScreensFor(agent)
	if err != nil || !ok {
		t.Fatalf("screens for %s: ok=%v err=%v", agent, ok, err)
	}
	return s
}

// The built-ins are valid, and the check says what each can send per agent.
func TestBuiltinsCheckAndBound(t *testing.T) {
	for _, name := range []string{"quota", "prompt", "workdir-changes"} {
		rep := Check(mustBuiltin(t, name))
		if !rep.Valid() {
			t.Fatalf("%s: %v", name, rep.Errors)
		}
		for _, a := range rep.Agents {
			if len(a.Refused) > 0 {
				t.Errorf("%s for %q refused: %v", name, a.Agent, a.Refused)
			}
		}
	}
	quota := Check(mustBuiltin(t, "quota"))
	if got := agentReport(t, quota, "claude").Bound.Describe(); got != `at most 3 keys (escape, text "/usage", enter)` {
		t.Errorf("quota claude: %s", got)
	}
	if got := agentReport(t, quota, "codex").Bound.Describe(); got != `at most 2 keys (text "/status", enter)` {
		t.Errorf("quota codex: %s", got)
	}
	if got := agentReport(t, quota, "").Bound.Describe(); got != "nothing" {
		t.Errorf("quota other agents: %s", got)
	}
	if quota.AnswersQuestions {
		t.Error("quota stops on a person's screen: it does not answer questions")
	}
	prompt := Check(mustBuiltin(t, "prompt"))
	if got := agentReport(t, prompt, "claude").Bound.Describe(); got != `at most 2 keys (text "${input.prompt}", enter)` {
		t.Errorf("prompt claude: %s", got)
	}
	if got := agentReport(t, prompt, "").Bound.Describe(); got != "nothing" {
		t.Errorf("prompt on other agents (also agentless): %s", got)
	}
	wd := Check(mustBuiltin(t, "workdir-changes"))
	b := agentReport(t, wd, "").Bound
	if b.KeyCount() != 0 || b.CommandCount() != 1 {
		t.Errorf("workdir-changes: %s", b.Describe())
	}
	if _, ok := b.Commands["git -C ${box.workdir} status --porcelain=v2 --branch"]; !ok {
		t.Errorf("workdir-changes command lines: %v", b.Commands)
	}
}

// The saved Claude frames: the empty prompt is "❯" + U+00A0 at column 2; the
// usage panel wins over the other panel; closing returns the prompt.
func TestClaudeScreensOnSavedFrames(t *testing.T) {
	scr := screensFor(t, mustBuiltin(t, "quota"), "claude")
	want := map[string][]string{
		"claude-usage-open.jsonl":  {"prompt_empty", "usage_panel"},
		"claude-usage-close.jsonl": {"usage_panel", "prompt_empty"},
	}
	for file, names := range want {
		fs := frames(t, file)
		if len(fs) != len(names) {
			t.Fatalf("%s: %d frames", file, len(fs))
		}
		for i, f := range fs {
			got, all, err := scr.Showing(f, nil)
			if err != nil || got != names[i] {
				t.Errorf("%s rev %d: %q (all %v, err %v), want %q", file, f.Revision, got, all, err, names[i])
			}
		}
	}
	panel := frames(t, "claude-usage-open.jsonl")[1]
	_, all, _ := scr.Showing(panel, nil)
	if !slices.Equal(all, []string{"usage_panel", "other_panel"}) {
		t.Errorf("panel matches %v", all)
	}
	fields := map[string]Field{
		"session_used":   {After: `Current session`, Pattern: `(\d+)% used`},
		"session_resets": {After: `Current session`, Pattern: `Resets (.+)`},
		"week_used":      {After: `Current week \(all models\)`, Pattern: `(\d+)% used`},
		"week_resets":    {After: `Current week \(all models\)`, Pattern: `Resets (.+)`},
		"fable_used":     {After: `Current week \(Opus\)`, Pattern: `(\d+)% used`},
	}
	got, err := ReadFields(panel.Lines, fields, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantVals := map[string]string{"session_used": "26", "session_resets": "9:20pm (UTC)", "week_used": "15", "week_resets": "Nov 3, 8am (UTC)", "fable_used": Unavailable}
	for k, v := range wantVals {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

// A read stops at the next empty line: a missing session Resets line is
// unavailable, never the week's.
func TestReadStopsAtEmptyLine(t *testing.T) {
	lines := []string{"   Current session", "   ███   26% used", "", "   Current week (all models)", "   ██  15% used", "   Resets Nov 3"}
	got, _ := ReadFields(lines, map[string]Field{"r": {After: "Current session", Pattern: "Resets (.+)"}}, nil)
	if got["r"] != Unavailable {
		t.Fatalf("got %q", got["r"])
	}
}

// Codex: the placeholder (cursor at column 2) is a free prompt, also while
// Codex works; "› /status" with the cursor after it is a person's draft.
func TestCodexScreensOnSavedFrames(t *testing.T) {
	scr := screensFor(t, mustBuiltin(t, "quota"), "codex")
	fs := frames(t, "codex-status.jsonl")
	for i, want := range []string{"prompt_draft", "prompt_while_working"} {
		got, all, err := scr.Showing(fs[i], nil)
		if err != nil || got != want {
			t.Errorf("rev %d: %q (all %v, err %v), want %q", fs[i].Revision, got, all, err, want)
		}
	}
}

// The new reply is the whole block below this run's /status whose own text
// is new: 57% on the saved pair; the old 60% never counts, also when the
// screen scrolled.
func TestCodexNewReply(t *testing.T) {
	fs := frames(t, "codex-status.jsonl")
	nb := NewBlock{AfterCommand: "/status", Start: `^\s+>_ OpenAI Codex`, End: `^\s+Weekly limit:`}
	block, ok, err := NewReply(fs[0], fs[1], nb)
	if err != nil || !ok {
		t.Fatalf("no new reply: %v", err)
	}
	got, _ := ReadFields(block, map[string]Field{"context_left": {After: "Context window:", Pattern: `(\d+)% left`}, "week_left": {After: "Weekly limit:", Pattern: `(\d+)% left`}}, nil)
	if got["context_left"] != "57" || got["week_left"] != "19" {
		t.Fatalf("read %v", got)
	}
	if _, ok, _ := NewReply(fs[0], fs[0], nb); ok {
		t.Error("the same frame twice gave a new reply")
	}
	scrolled := fs[0]
	scrolled.Lines = append(append([]string{}, fs[0].Lines[10:]...), make([]string, 10)...)
	if _, ok, _ := NewReply(scrolled, fs[0], nb); ok {
		t.Error("the old reply scrolled away and back counted as new")
	}
	if _, ok, _ := NewReply(fs[0], scrolled, nb); ok {
		t.Error("the old reply scrolled counted as new")
	}
}

// An input enters a pattern as one group; an `after` screen needs exactly one
// line, so a wrapped command never matches.
func TestPatternInputsAndWrappedCommand(t *testing.T) {
	sc := Screen{After: &AfterOn{Label: "Bash command", Pattern: `^\s+${input.allow}\s*$`}}
	in := map[string]string{"allow": `go test \./internal/chatui/( -run \w+)?`}
	frame := func(lines ...string) Frame {
		return Frame{Lines: append(append([]string{"Bash command", ""}, lines...), "", " Do you want to proceed?", " ❯ 1. Yes")}
	}
	for _, c := range []struct {
		lines []string
		want  bool
	}{
		{[]string{"  go test ./internal/chatui/ -run TestStatus"}, true},
		{[]string{"  go test ./internal/chatui/ -run X; rm -rf build"}, false},
		{[]string{"  go test ./internal/chatui/", "  -run X; rm -rf build"}, false},
	} {
		got, err := sc.Match(frame(c.lines...), in)
		if err != nil || got != c.want {
			t.Errorf("%q: %v (err %v), want %v", c.lines, got, err, c.want)
		}
	}
	re, err := Pattern(`^\s+${input.allow}$`, map[string]string{"allow": "go vet|status"})
	if err != nil {
		t.Fatal(err)
	}
	if re.MatchString("  git status --short") || !re.MatchString("  status") {
		t.Errorf("input not grouped: %s", re)
	}
}

func parse(t *testing.T, src string) *Recipe {
	t.Helper()
	r, err := ParseRecipe([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func refusedFor(rep Report, agent string) string {
	for _, a := range rep.Agents {
		if a.Agent == agent {
			return strings.Join(a.Refused, "; ")
		}
	}
	return ""
}

// Enter on the prompt is submit on this run's typed text; Enter on a question
// with its option selected is an ordinary key.
func TestEnterRules(t *testing.T) {
	base := "version: 1\nscreens: {claude: claude}\nextra_screens:\n  claude:\n    allowed_yes: {line: ['Do you want to proceed\\?', '^\\s*❯ 1\\. Yes'], kind: person}\nsteps:\n"
	for _, c := range []struct {
		steps, refused string
	}{
		{"  - key: {name: enter, on: allowed_yes}\n", ""},
		{"  - key: {name: enter, on: prompt_empty}\n", "Enter on the prompt is submit"},
		{"  - key: {name: enter, on: prompt_draft}\n", "Enter on the prompt is submit"},
		{"  - submit: {}\n", "submit with no type before it"},
		{"  - type: {text: hi, on: prompt_empty}\n  - submit: {}\n  - submit: {}\n", "submit with no type before it"},
		// A later round starts with what the round before left.
		{"  - type: {text: hi, on: prompt_empty}\n  - repeat:\n      max: 2\n      steps:\n        - submit: {}\n", "submit with no type before it"},
		{"  - type: {text: hi, on: prompt_empty}\n  - repeat:\n      max: 1\n      steps:\n        - submit: {}\n", ""},
		{"  - repeat:\n      max: 3\n      steps:\n        - type: {text: hi, on: prompt_empty}\n        - submit: {}\n", ""},
		// An else runs only after a round that went on, with what it left.
		{"  - type: {text: hi, on: prompt_empty}\n  - repeat:\n      max: 1\n      until: {box: {name: elsewhere}}\n      steps: [{submit: {}}]\n      else: [{submit: {}}]\n", "submit with no type before it"},
		{"  - repeat:\n      max: 1\n      until: {box: {name: elsewhere}}\n      steps: [{stop: {outcome: ok}}]\n      else: [{submit: {}}]\n", ""},
		// A key ends the run's draft, as the run does.
		{"  - type: {text: hi, on: prompt_empty}\n  - key: {name: tab, on: prompt_draft}\n  - submit: {}\n", "submit with no type before it"},
		{"  - type: {text: hi, on: prompt_draft}\n", "type needs a free prompt"},
		{"  - wait: {for: [nope]}\n", `screen "nope" is not defined for claude`},
	} {
		rep := Check(parse(t, base+c.steps))
		if !rep.Valid() {
			t.Fatalf("%q: %v", c.steps, rep.Errors)
		}
		got := refusedFor(rep, "claude")
		if c.refused == "" && got != "" || c.refused != "" && !strings.Contains(got, c.refused) {
			t.Errorf("%q: refused %q, want %q", c.steps, got, c.refused)
		}
	}
}

// Mistakes in a file are reported before anything runs.
func TestInvalidFiles(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"version: 1\nsteps:\n  - wiat: {for: [x]}\n", "field wiat not found"},
		{"version: 2\nsteps:\n  - stop: {outcome: ok}\n", "version must be 1"},
		{"version: 1\nsteps:\n  - repeat: {max: 0, steps: [{stop: {outcome: ok}}]}\n", "repeat max must be a number of at least 1"},
		{"version: 1\nsteps:\n  - key: {name: return, on: x}\n", `key "return" is not a key name`},
		{"version: 1\nsteps:\n  - stop: {outcome: done}\n", `stop outcome "done"`},
		{"version: 1\nsteps:\n  - set: {a: \"=${b}*2\"}\n", "allows whole numbers"},
		{"version: 1\nsteps:\n  - type: {input: prompt, on: x}\n", `input "prompt", which is not declared`},
		{"version: 1\nsteps:\n  - read: {from: exec, fields: {v: {pattern: 'x'}}}\n", "needs a group"},
		{"version: 1\nsteps:\n  - wait: {gone: x, within: 3s}\n", "wait gone has no within"},
		{"version: 1\nguards:\n  - if: {input: {a: b}}\n    stop: {outcome: ok}\nsteps:\n  - stop: {outcome: ok}\n", "a guard tests the screen or peer input only"},
	} {
		r, err := ParseRecipe([]byte(c.src))
		if err != nil {
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("%q: %v, want %q", c.src, err, c.want)
			}
			continue
		}
		rep := Check(r)
		if !strings.Contains(strings.Join(rep.Errors, "; "), c.want) {
			t.Errorf("%q: %v, want %q", c.src, rep.Errors, c.want)
		}
	}
}

// A recipe without a guard on a person's screen says it answers questions.
func TestAnswersQuestions(t *testing.T) {
	src := "version: 1\nscreens: {claude: claude}\nsteps:\n  - key: {name: escape, on: question}\n"
	if !Check(parse(t, src)).AnswersQuestions {
		t.Error("a recipe sending keys with no person guard must say it answers questions")
	}
}

// Steps after a branch that always stops are not reached; repeats multiply.
func TestBoundBranchesAndRepeats(t *testing.T) {
	src := `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: none}}
    then: [{stop: {outcome: unsupported}}]
  - repeat:
      max: 3
      steps:
        - repeat: {max: 2, steps: [{key: {name: escape, on: other_panel}}]}
  - stop: {outcome: ok}
`
	rep := Check(parse(t, src))
	if got := agentReport(t, rep, "claude").Bound.Keys["escape"]; got != 6 {
		t.Errorf("escape bound %d, want 6", got)
	}
	// A static adapter of "none" can also mean a custom profile with
	// no adapter. The agentless box itself always takes the stop.
	if got := agentReport(t, checkForProfile(parse(t, src), "none"), "none"); got.Bound.KeyCount() != 0 || len(got.Refused) != 0 {
		t.Errorf("agentless: %+v", got)
	}
	if got := agentReport(t, rep, "none"); len(got.Refused) == 0 {
		t.Errorf("missed the path for a profile without an adapter: %+v", got)
	}
	if got := refusedFor(rep, ""); !strings.Contains(got, "no screens for any other agent") {
		t.Errorf("other agents: %q", got)
	}
}

// The catalog: built-ins are read-only; custom items live in the config dir
// and may not reuse a built-in name.
func TestCatalog(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("YOLOCTL_HOME", "")
	for _, n := range []string{"quota", "prompt", "workdir-changes", "screens/claude", "screens/codex"} {
		if !IsBuiltin(n) {
			t.Errorf("%s is not a built-in", n)
		}
	}
	p, err := CustomPath("screens/my-claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("version: 1\nscreens:\n  prompt_empty: {cursor_row: '^❯', kind: free}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := CustomNames()
	if err != nil || !slices.Equal(names, []string{"screens/my-claude"}) {
		t.Fatalf("custom names %v, %v", names, err)
	}
	r := parse(t, "version: 1\nscreens: {claude: my-claude}\nsteps:\n  - wait: {for: [prompt_empty]}\n")
	if refused := refusedFor(Check(r), "claude"); refused != "" {
		t.Errorf("custom screen set: %s", refused)
	}
	shadow, _ := CustomPath("quota")
	if err := os.WriteFile(shadow, []byte("version: 1\nsteps: [{stop: {outcome: ok}}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CustomNames(); err == nil || !strings.Contains(err.Error(), "may not reuse a built-in name") {
		t.Errorf("shadowing a built-in: %v", err)
	}
}

// archyAstra's slice-1 controls: a command of uncertain extent (cut by the
// frame's end, or truncated) never matches; the cursor row is absolute.
func TestFrameTruncationAndStartRow(t *testing.T) {
	sc := Screen{After: &AfterOn{Label: "Bash command", Pattern: `^\s+pwd\s*$`}}
	ended := Frame{Lines: []string{"Bash command", "", "  pwd"}}
	if ok, _ := sc.Match(ended, nil); ok {
		t.Error("a command ending at the frame's last line matched")
	}
	truncated := Frame{Lines: []string{"Bash command", "", "  pwd", ""}, Truncated: true}
	if ok, _ := sc.Match(truncated, nil); ok {
		t.Error("a command whose ending line is the truncated last line matched")
	}
	whole := Frame{Lines: []string{"Bash command", "", "  pwd", "", " ❯ 1. Yes"}, Truncated: true}
	if ok, _ := sc.Match(whole, nil); !ok {
		t.Error("a whole command on a truncated frame did not match")
	}
	prompt := Screen{CursorRow: `^❯\x{00A0}?$`, CursorCol: &Column{Exact: 2}}
	lines := make([]string, 200)
	lines[199] = "❯\u00a0"
	if ok, _ := prompt.Match(Frame{Lines: lines, StartRow: 1, CursorRow: 200, CursorCol: 2}, nil); !ok {
		t.Error("cursor row 200 on a frame starting at row 1 was not found")
	}
	if ok, _ := (Screen{NotLine: Names{"x"}, Line: Names{"y"}}).Match(Frame{Lines: []string{"y"}, Truncated: true}, nil); ok {
		t.Error("not_line held on a truncated frame")
	}
}

// Alternatives count once, a multi-field box test keeps both branches, and a
// type on a stopped path never validates another path's submit.
func TestCheckAlternativesAndPaths(t *testing.T) {
	approve := `version: 1
inputs: {answer: {default: "yes"}}
screens: {claude: claude}
steps:
  - if: {input: {answer: "yes"}}
    then: [{key: {name: enter, on: question}}]
    else: [{key: {name: escape, on: question}}]
`
	if got := agentReport(t, Check(parse(t, approve)), "claude").Bound.Describe(); got != "at most 1 key (enter or escape)" {
		t.Errorf("approve-like: %s", got)
	}
	named := `version: 1
steps:
  - if: {box: {agent: claude, name: review}}
    then: [{exec: {run: [pwd]}}]
    else: [{exec: {run: [hostname]}}]
`
	nb := agentReport(t, Check(parse(t, named)), "claude").Bound
	if _, ok := nb.Commands["hostname"]; !ok || nb.Commands["pwd"] != 1 || nb.CommandCount() != 1 {
		t.Errorf("claude commands %v (at most %d), want pwd and hostname, at most 1", nb.Commands, nb.CommandCount())
	}
	stopped := `version: 1
inputs: {x: {default: "a"}}
screens: {claude: claude}
steps:
  - if: {input: {x: "a"}}
    then:
      - type: {text: hi, on: prompt_empty}
      - stop: {outcome: ok}
  - submit: {}
`
	if got := refusedFor(Check(parse(t, stopped)), "claude"); !strings.Contains(got, "submit with no type before it") {
		t.Errorf("submit after a stopped type: refused %q", got)
	}
}

// A person guard only during waits does not stop a key: answers questions.
func TestWaitOnlyGuardAnswersQuestions(t *testing.T) {
	base := "version: 1\nscreens: {claude: claude}\nguards:\n  - if: {any_kind: person%s}\n    stop: {outcome: needs_human}\nsteps:\n  - key: {name: escape, on: question}\n"
	if !Check(parse(t, fmt.Sprintf(base, ", while: wait"))).AnswersQuestions {
		t.Error("a wait-only person guard must leave answers questions: yes")
	}
	if Check(parse(t, fmt.Sprintf(base, ""))).AnswersQuestions {
		t.Error("a person guard before keys must give answers questions: no")
	}
}

// archyFable's slice-1 controls: an input that is not a pattern by itself is
// refused (it could close its group); a recipe's own screen may not reuse a
// name from its set.
func TestInputMustBeAPatternAndNoShadowing(t *testing.T) {
	if _, err := Pattern(`^\s+${input.allow}\s*$`, map[string]string{"allow": `x)|(?:.*`}); err == nil || !strings.Contains(err.Error(), "not a pattern by itself") {
		t.Errorf("escaping input: %v", err)
	}
	src := "version: 1\nscreens: {claude: claude}\nextra_screens:\n  claude:\n    prompt_draft: {line: 'x', kind: person}\nsteps:\n  - key: {name: enter, on: prompt_draft}\n"
	if got := refusedFor(Check(parse(t, src)), "claude"); !strings.Contains(got, `extra screen "prompt_draft" has the name of a claude screen in set claude`) {
		t.Errorf("shadowing: refused %q", got)
	}
}

// archyAstra's slice-1 r2 controls: a top-cropped frame keeps its bottom
// prompt; a byte-cut last line never matches; a repeat whose body types and
// stops lends nothing to a later submit.
func TestCroppedFramesAndRepeatTyping(t *testing.T) {
	prompt := Screen{CursorRow: `^❯\x{00A0}?$`, CursorCol: &Column{Exact: 2}}
	lines := make([]string, 200)
	lines[199] = "❯\u00a0"
	cropped := Frame{Lines: lines, Rows: 201, StartRow: 1, Truncated: true, CursorRow: 200, CursorCol: 2}
	if ok, _ := prompt.Match(cropped, nil); !ok {
		t.Error("a complete bottom prompt on a top-cropped frame was missed")
	}
	done := Screen{Line: Names{`^Done$`}}
	big := strings.Repeat("x", 100)
	var cut []string
	n := 0
	for n+len(big)+1 < boxuseBudget() {
		cut = append(cut, big)
		n += len(big) + 1
	}
	cut = append(cut, "Done"[:min(4, boxuseBudget()-n-1)])
	if ok, _ := done.Match(Frame{Lines: cut, Rows: len(cut) + 5, Truncated: true}, nil); ok {
		t.Error(`a byte-cut "Done later" matched ^Done$`)
	}
	rep := `version: 1
screens: {claude: claude}
steps:
  - repeat:
      max: 2
      until: {screen: prompt_empty}
      steps:
        - type: {text: hi, on: prompt_empty}
        - stop: {outcome: ok}
  - submit: {}
`
	if got := refusedFor(Check(parse(t, rep)), "claude"); !strings.Contains(got, "submit with no type before it") {
		t.Errorf("submit after a stopping repeat body: refused %q", got)
	}
}

func boxuseBudget() int { return boxuse.MaxScreenTextBytes }

// archyAstra's slice-1 r3 controls: a cut at a UTF-8 boundary leaves bytes
// unused, and a path that stops counts once and reaches nothing after it.
func TestUTF8CutAndStoppedPaths(t *testing.T) {
	// 200 rows, top cropped, the encoder cut "Done✓" to "Done" one byte short
	// of the budget (it backed up to the boundary).
	lines := make([]string, 199)
	row := strings.Repeat("x", (boxuseBudget()-1)/199-1)
	used := 0
	for i := range lines {
		lines[i] = row
		used += len(row) + 1
	}
	pad := boxuseBudget() - 1 - used - len("Done") - 1
	lines[0] += strings.Repeat("x", pad)
	lines = append(lines, "Done")
	f := Frame{Lines: lines, Rows: 201, StartRow: 1, Truncated: true}
	total := 0
	for _, l := range lines {
		total += len(l) + 1
	}
	if total != boxuseBudget()-1 {
		t.Fatalf("fixture uses %d bytes", total)
	}
	if ok, _ := (Screen{Line: Names{`^Done$`}}).Match(f, nil); ok {
		t.Error(`"Done" cut from "Done✓" at a UTF-8 boundary matched ^Done$`)
	}
	src := `version: 1
screens: {claude: claude}
steps:
  - repeat:
      max: 3
      until: {screen: usage_panel}
      steps:
        - exec: {run: [pwd]}
        - stop: {outcome: ok}
  - exec: {run: [hostname]}
`
	b := agentReport(t, Check(parse(t, src)), "claude").Bound
	if b.CommandCount() != 1 || b.Commands["pwd"] != 1 || b.Commands["hostname"] != 1 {
		t.Errorf("stopped repeat body: at most %d commands %v, want 1 (pwd or hostname)", b.CommandCount(), b.Commands)
	}
	for name, want := range map[string]string{"claude": `at most 3 keys (escape, text "/usage", enter)`, "codex": `at most 2 keys (text "/status", enter)`} {
		if got := agentReport(t, Check(mustBuiltin(t, "quota")), name).Bound.Describe(); got != want {
			t.Errorf("quota %s: %s", name, got)
		}
	}
}

// archyAstra's slice-1 r4 control: counts never wrap; past the range they
// are reported as beyond it, never as nothing or a negative number.
func TestBoundSaturates(t *testing.T) {
	src := "version: 1\nsteps:\n  - repeat:\n      max: 65536\n      steps:\n        - repeat:\n            max: 65536\n            steps:\n              - repeat:\n                  max: 65536\n                  steps:\n                    - repeat: {max: 65536, steps: [{exec: {run: [pwd]}}]}\n"
	b := agentReport(t, Check(parse(t, src)), "").Bound
	if !b.Beyond() || b.CommandCount() < 65536 || !strings.Contains(b.Describe(), "the maximum commands exceeds the reporting range") {
		t.Errorf("at most %d commands, beyond %v: %s", b.CommandCount(), b.Beyond(), b.Describe())
	}
}
