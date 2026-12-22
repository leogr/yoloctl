package recipe

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// A copied profile has its own name. Only its adapter selects the screen
// set. Compare the CLI decision with what the run actually reads.
func TestNeedsScreenOnCopiedProfile(t *testing.T) {
	for _, tc := range []struct {
		condition  string
		waitThen   bool
		wantScreen bool
	}{
		{"agent: my-claude", true, true},
		{"agent: claude", false, true},
		{"agent: claude", true, false},
		{"agent: my-claude", false, false},
		{"adapter: claude", true, true},
		{"adapter: claude, agent: claude", true, false},
		{"agent: my-claude, adapter: claude", false, false},
		{"agent: my-claude, adapter: codex", false, true},
	} {
		t.Run(fmt.Sprintf("%s/then=%t", tc.condition, tc.waitThen), func(t *testing.T) {
			then, otherwise := "wait: {for: [prompt_empty]}", "stop: {outcome: ok}"
			if !tc.waitThen {
				then, otherwise = otherwise, then
			}
			r := parse(t, fmt.Sprintf(`version: 1
screens: {claude: claude}
steps:
  - if: {box: {%s}}
    then:
      - %s
    else:
      - %s
  - stop: {outcome: ok}
`, tc.condition, then, otherwise))
			if rep := Check(r); !rep.Valid() {
				t.Fatal(rep.Errors)
			}
			fields := map[string]string{"agent": "my-claude", "adapter": "claude"}
			term := newFakeAgent(t, claudeFrame("", promptLine))
			looks := 0
			term.beforeLook = func(*fakeAgent) { looks++ }
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			run := &Run{Recipe: r, Name: "test", Source: SourceCustom, Box: Box{Fields: fields, Terminal: term}}
			if result := run.Execute(ctx); result.Outcome != OutcomeOK || (looks > 0) != tc.wantScreen {
				t.Fatalf("result %+v, looks %d", result, looks)
			}
			if got := NeedsScreen(r, fields["agent"], fields["adapter"]); got != tc.wantScreen {
				t.Errorf("NeedsScreen = %v, run read the screen %d times", got, looks)
			}
		})
	}
}

func TestCheckProfileBranches(t *testing.T) {
	r := parse(t, `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [{wait: {for: [unknown_screen]}}]
    else: [{exec: {run: [pwd]}}]
`)
	report := agentReport(t, Check(r), "claude")
	if len(report.Refused) == 0 || report.Bound.Commands["pwd"] != 1 {
		t.Errorf("static check must cover both possible profiles: %+v", report)
	}
	// A copied profile takes only the valid route. No terminal is attached.
	r = parse(t, `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [{wait: {for: [unknown_screen]}}]
    else: [{stop: {outcome: ok}}]
`)
	for profile, want := range map[string]string{"my-claude": OutcomeOK, "claude": OutcomeInvalid} {
		run := &Run{Recipe: r, Name: "test", Source: SourceCustom, Box: Box{Fields: map[string]string{"agent": profile, "adapter": "claude"}}}
		if result := run.Execute(t.Context()); result.Outcome != want {
			t.Errorf("%s: %+v, want %s", profile, result, want)
		}
	}
}

// The concrete run knows its profile. The check must cover both names.
func TestProfileBranchQuestion(t *testing.T) {
	const key = "{key: {name: escape, on: question}}"
	const invalid = "{wait: {for: [unknown_screen]}}"
	for _, tc := range []struct {
		runnable, then, otherwise string
	}{{"claude", key, invalid}, {"my-claude", invalid, key}} {
		t.Run(tc.runnable, func(t *testing.T) {
			r := parse(t, fmt.Sprintf(`version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [%s]
    else: [%s]
  - stop: {outcome: ok}
`, tc.then, tc.otherwise))
			rep := Check(r)
			if !rep.Valid() {
				t.Fatal(rep.Errors)
			}
			for _, profile := range []string{"claude", "my-claude"} {
				term := newFakeAgent(t, claudeFrame(" Do you want to make this edit?", " ❯ 1. Yes", promptLine))
				run := &Run{Recipe: r, Name: "test", Source: SourceCustom, Box: Box{Fields: map[string]string{"agent": profile, "adapter": "claude"}, Terminal: term}}
				got := run.Execute(t.Context())
				if profile == tc.runnable {
					if got.Outcome != OutcomeOK || !slices.Equal(term.events, []string{"key escape"}) {
						t.Fatalf("%s: %+v, sent %q", profile, got, term.events)
					}
				} else if got.Outcome != OutcomeInvalid || len(term.events) != 0 {
					t.Fatalf("%s: %+v, sent %q", profile, got, term.events)
				}
			}
			ar := agentReport(t, rep, "claude")
			if !rep.AnswersQuestions || len(ar.Refused) == 0 || ar.Bound.KeyCount() != 1 {
				t.Errorf("preview missed a question or refusal: %+v", ar)
			}
		})
	}
}

func TestProfileBranchBounds(t *testing.T) {
	const possible = `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [{exec: {run: [pwd]}}]
  - if: {box: {agent: copy}}
    then: [{exec: {run: [hostname]}}]
`
	const refused = `  - if: {box: {agent: refused}}
    then: [{exec: {run: [hidden]}}, {wait: {for: [unknown_screen]}}]
`
	for _, tc := range []struct {
		name, extra string
		refusals    int
	}{
		{"all runnable", "", 0},
		{"one refused", refused, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := parse(t, possible+tc.extra+"  - stop: {outcome: ok}\n")
			rep := Check(r)
			if !rep.Valid() {
				t.Fatal(rep.Errors)
			}
			ar := agentReport(t, rep, "claude")
			b := ar.Bound
			if len(ar.Refused) != tc.refusals || ar.Partial != (tc.refusals != 0) || b.CommandCount() != 1 || len(b.Commands) != 2 || b.Commands["pwd"] != 1 || b.Commands["hostname"] != 1 {
				t.Errorf("expected two mutually exclusive commands: %+v", ar)
			}
		})
	}
}

// The name of the one copy that can run pwd appears only in until.
func TestCopiedProfileUntil(t *testing.T) {
	r := parse(t, `version: 1
screens: {claude: claude}
steps:
  - if: {box: {agent: claude}}
    then: [{stop: {outcome: ok}}]
  - repeat:
      max: 1
      until: {box: {agent: my-claude}}
      steps: [{wait: {for: [other_prompt]}}, {stop: {outcome: ok}}]
  - exec: {run: [pwd]}
  - stop: {outcome: ok}
`)
	for _, tc := range []struct {
		profile, outcome string
		screen           bool
		want             []string
	}{
		{"claude", OutcomeOK, false, nil},
		{"my-claude", OutcomeOK, false, []string{"pwd"}},
		{"third", OutcomeInvalid, true, nil},
	} {
		t.Run(tc.profile, func(t *testing.T) {
			if got := NeedsScreen(r, tc.profile, "claude"); got != tc.screen {
				t.Errorf("NeedsScreen = %v, want %v", got, tc.screen)
			}
			var calls []string
			box := Box{Fields: map[string]string{"agent": tc.profile, "adapter": "claude"},
				Exec: func(_ context.Context, args []string) (ExecResult, error) {
					calls = append(calls, CommandLine(args))
					return ExecResult{}, nil
				}}
			run := Run{Recipe: r, Name: "test", Source: SourceCustom, Box: box}
			if got := run.Execute(t.Context()); got.Outcome != tc.outcome || !slices.Equal(calls, tc.want) {
				t.Errorf("without a terminal: %+v, commands %q", got, calls)
			}
		})
	}
}

func TestUntilBoxPaths(t *testing.T) {
	// Only until names the adapter. A missing screen marks steps which
	// must be checked only if the recipe can reach them.
	const stop = "stop: {outcome: ok}"
	const wait = "wait: {for: [missing]}"
	const command = "exec: {run: [date]}"
	for _, tc := range []struct {
		name, condition, body, otherwise, last string
		commands                               int
		needs                                  bool
	}{
		{"skip body and else", "adapter: claude", wait, "else: [{wait: {for: [missing]}}]", stop, 1, false},
		{"body stops", "agent: claude", stop, "", wait, 0, false},
		{"no else stops", "agent: claude", command, "", wait, 2, false},
		{"else stops", "agent: claude", command, "else: [{stop: {outcome: ok}}]", wait, 2, false},
		{"else continues", "agent: claude", command, "else: [{exec: {run: [id]}}]", wait, 4, true},
		{"unknown on entry", "adapter: claude, name: demo", stop, "", wait, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := parse(t, fmt.Sprintf(`version: 1
steps:
  - repeat:
      max: 2
      until: {box: {%s}}
      steps: [{%s}]
      %s
  - exec: {run: [pwd]}
  - %s
`, tc.condition, tc.body, tc.otherwise, tc.last))
			rep := checkForProfile(r, "my-claude")
			if !rep.Valid() {
				t.Fatal(rep.Errors)
			}
			a := agentReport(t, rep, "claude")
			if a.Bound.CommandCount() != tc.commands || (len(a.Refused) != 0) != tc.needs {
				t.Errorf("report %+v, want commands %d, missing screen %v", a, tc.commands, tc.needs)
			}
			if got := NeedsScreen(r, "my-claude", "claude"); got != tc.needs {
				t.Errorf("NeedsScreen = %v, want %v", got, tc.needs)
			}
		})
	}
}
