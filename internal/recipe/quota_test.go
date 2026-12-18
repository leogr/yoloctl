package recipe

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func recorded(t *testing.T, name string) []Frame {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	frames, err := ReadFrames(f)
	if err != nil {
		t.Fatal(err)
	}
	return frames
}

func runQuota(t *testing.T, agent string, term Terminal) Result {
	t.Helper()
	return runQuotaAs(t, agent, agent, term)
}

// runQuotaAs runs quota on a box whose profile is named agent and declares
// adapter, as a copied profile does.
func runQuotaAs(t *testing.T, agent, adapter string, term Terminal) Result {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, ok := term.(StatusSubmitter); !ok && OneInputStatus("quota", SourceBuiltin, adapter) {
		term = &oneInput{Terminal: term, t: t}
	}
	run := newQuotaRun(t, adapter, term)
	run.Box.Fields["agent"] = agent
	return run.Execute(ctx)
}

// oneInput sends /status and Enter together, as the private recipe
// attachment does: the fake shows the typed text's frames, then Enter's.
// The run never types /status or presses Enter on its own.
type oneInput struct {
	Terminal
	t       *testing.T
	submits int
}

func (o *oneInput) SubmitStatus(ctx context.Context) error {
	o.submits++
	if err := o.Terminal.Text(ctx, "/status"); err != nil {
		return err
	}
	return o.Terminal.Key(ctx, "enter")
}

func (o *oneInput) Text(_ context.Context, text string) error {
	o.t.Errorf("text %q was typed alone", text)
	return errors.New("typed alone")
}

func (o *oneInput) Key(ctx context.Context, name string) error {
	if name == "enter" {
		o.t.Error("Enter was sent alone")
		return errors.New("Enter alone")
	}
	return o.Terminal.Key(ctx, name)
}

func newQuotaRun(t *testing.T, agent string, term Terminal) *Run {
	t.Helper()
	r := builtinRecipe(t, "quota")
	in, err := r.ResolveInputs(nil)
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{"name": "qa", "space": "dev", "agent": agent, "adapter": agent, "account": "a", "state": "running", "session": "running", "workdir": "/w", "agent_version": "2"}
	return &Run{Recipe: r, Name: "quota", Source: SourceBuiltin, Inputs: in, Box: Box{Fields: fields, Terminal: term}}
}

// typedOn is f with text typed at its cursor (the prompt row).
func typedOn(f Frame, text string) Frame {
	f.Lines = slices.Clone(f.Lines)
	row := f.CursorRow - f.StartRow
	f.Lines[row] = cellPrefix(f.Lines[row], f.CursorCol) + text
	f.CursorCol += len([]rune(text))
	return f
}

// The quota recipe on Claude's recorded screens: types /usage on the free
// prompt, reads the panel, closes it once with Escape.
func TestQuotaOnClaudeRecordedScreens(t *testing.T) {
	open, closed := recorded(t, "claude-usage-open.jsonl"), recorded(t, "claude-usage-close.jsonl")
	prompt, panel, after := open[0], open[1], closed[1]
	f := newFakeAgent(t, prompt)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(prompt, text)} }
	term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": panel, "escape": after}}
	res := runQuota(t, "claude", term)
	want := map[string]string{"session_used": "26", "session_resets": "9:20pm (UTC)", "week_used": "15", "week_resets": "Nov 3, 8am (UTC)",
		"read_from": "opened_here", "cleanup": "closed"}
	if res.Outcome != OutcomeOK {
		t.Fatalf("result %+v", res)
	}
	for k, v := range want {
		if res.Outputs[k] != v {
			t.Errorf("%s = %q, want %q", k, res.Outputs[k], v)
		}
	}
	if !slices.Equal(f.events, []string{"text /usage", "key enter", "key escape"}) {
		t.Fatalf("sent %q", f.events)
	}
}

func TestQuotaOnClaudeWeeklyOnlyPanel(t *testing.T) {
	frames := recorded(t, "claude-usage-weekly-only.jsonl")
	prompt, panel := frames[0], frames[1]
	for _, tc := range []struct {
		name, readFrom, cleanup string
		start                   Frame
		sent                    []string
	}{
		{"opened here", "opened_here", "closed", prompt, []string{"text /usage", "key enter", "key escape"}},
		{"open on entry", "open_on_entry", "closed", panel, []string{"key escape"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeAgent(t, tc.start)
				f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(prompt, text)} }
				term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": panel, "escape": prompt}}
				res := runQuota(t, "claude", term)
				if res.Outcome != OutcomeOK || !slices.Equal(f.events, tc.sent) {
					t.Fatalf("result %+v, sent %q", res, f.events)
				}
				want := map[string]string{"session_used": Unavailable, "session_resets": Unavailable,
					"week_used": "93", "week_resets": "Dec 1, 8am (UTC)", "read_from": tc.readFrom, "cleanup": tc.cleanup}
				for k, v := range want {
					if res.Outputs[k] != v {
						t.Errorf("%s = %q, want %q", k, res.Outputs[k], v)
					}
				}
			})
		})
	}
}

func TestQuotaOnClaudeCurrentWeeklyPanel(t *testing.T) {
	frames := recorded(t, "claude-usage-current.jsonl")
	prompt, panel := frames[0], frames[1]
	synctest.Test(t, func(t *testing.T) {
		f := newFakeAgent(t, prompt)
		f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(prompt, text)} }
		res := runQuota(t, "claude", &scripted{fakeAgent: f, after: map[string]Frame{"enter": panel, "escape": prompt}})
		if res.Outcome != OutcomeOK || res.Outputs["week_used"] != "43" ||
			res.Outputs["session_used"] != Unavailable || res.Outputs["cleanup"] != "closed" ||
			!slices.Equal(f.events, []string{"text /usage", "key enter", "key escape"}) {
			t.Fatalf("result %+v, sent %q", res, f.events)
		}
	})
}

func TestQuotaClaudeWaitsFollowCaller(t *testing.T) {
	frames := recorded(t, "claude-usage-weekly-only.jsonl")
	prompt, panel := frames[0], frames[1]
	for _, tc := range []struct {
		name, reason, step string
		callerDeadline     time.Duration
		after              map[string]Frame
		sent               []string
	}{
		{"opening", "the caller stopped the run. /usage was submitted. Usage was not observed. Inspect the result in that terminal.", "quota.yaml:28", 4 * time.Minute, nil, []string{"text /usage", "key enter"}},
		{"closing", "Usage was read. The panel was still visible after Escape. Check it in that terminal.", "quota.yaml:30", time.Second, map[string]Frame{"enter": panel}, []string{"text /usage", "key enter", "key escape"}},
		{"unattended", "the screen wait reached its fail-safe. /usage was submitted. Usage was not observed. Inspect the result in that terminal.", "quota.yaml:28", 0, nil, []string{"text /usage", "key enter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeAgent(t, prompt)
				f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(prompt, text)} }
				run := newQuotaRun(t, "claude", &scripted{fakeAgent: f, after: tc.after})
				run.ScreenWaitFailSafe = 2 * time.Minute
				ctx := t.Context()
				wantElapsed := run.ScreenWaitFailSafe
				if tc.callerDeadline > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.callerDeadline)
					defer cancel()
					wantElapsed = tc.callerDeadline
				}
				start := time.Now()
				res := run.Execute(ctx)
				if res.Outcome != OutcomeUnconfirmed || res.Reason != tc.reason || res.Step != tc.step ||
					!slices.Equal(f.events, tc.sent) || time.Since(start) != wantElapsed {
					t.Fatalf("result %+v, sent %q, elapsed %s (wanted %s)", res, f.events, time.Since(start), wantElapsed)
				}
			})
		})
	}
}

func TestQuotaClaudeWaitsForInitialHeldScreen(t *testing.T) {
	frames := recorded(t, "claude-usage-weekly-only.jsonl")
	synctest.Test(t, func(t *testing.T) {
		panel := frames[1]
		panel.Holding = true
		f := newFakeAgent(t, panel)
		f.releaseAt = time.Now().Add(4 * time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		res := newQuotaRun(t, "claude", f).Execute(ctx)
		if res.Outcome != OutcomeOK || res.Outputs["week_used"] != "93" || !slices.Equal(f.events, []string{"key escape"}) {
			t.Fatalf("result %+v, sent %q", res, f.events)
		}
	})
}

// An open Usage panel is read first, then closed once.
func TestQuotaReadsAndClosesAnOpenPanel(t *testing.T) {
	panel := recorded(t, "claude-usage-open.jsonl")[1]
	f := newFakeAgent(t, panel)
	res := runQuota(t, "claude", f)
	if res.Outcome != OutcomeOK || res.Outputs["read_from"] != "open_on_entry" || res.Outputs["week_used"] != "15" || !slices.Equal(f.events, []string{"key escape"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// The quota recipe on Codex's recorded screens: /status while Codex works,
// then the new reply block is read once it shows (it waits for it).
func TestQuotaOnCodexRecordedScreens(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	start := withoutReply(reply)
	f := newFakeAgent(t, start)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": reply}, slow: true}
	res := runQuota(t, "codex", term)
	if res.Outcome != OutcomeOK {
		t.Fatalf("result %+v", res)
	}
	if res.Outputs["week_used"] != "81" || res.Outputs["week_resets"] != "7:07 AM on 2 Nov" || res.Outputs["read_from"] != "new_reply" {
		t.Fatalf("outputs %+v", res.Outputs)
	}
	if !slices.Equal(f.events, []string{"text /status", "key enter"}) {
		t.Fatalf("sent %q", f.events)
	}
}

// A copied profile keeps its own name and follows its adapter's screens and
// branches: the same sends and outputs as the built-in it was copied from.
func TestQuotaOnCopiedProfilesFollowsTheAdapter(t *testing.T) {
	open, closed := recorded(t, "claude-usage-open.jsonl"), recorded(t, "claude-usage-close.jsonl")
	prompt, panel, after := open[0], open[1], closed[1]
	f := newFakeAgent(t, prompt)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(prompt, text)} }
	res := runQuotaAs(t, "my-claude", "claude", &scripted{fakeAgent: f, after: map[string]Frame{"enter": panel, "escape": after}})
	if res.Outcome != OutcomeOK || res.Outputs["week_used"] != "15" ||
		!slices.Equal(f.events, []string{"text /usage", "key enter", "key escape"}) {
		t.Fatalf("Claude copy: result %+v sent %q", res, f.events)
	}

	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	f = newFakeAgent(t, withoutReply(reply))
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	res = runQuotaAs(t, "my-codex", "codex", &scripted{fakeAgent: f, after: map[string]Frame{"enter": reply}, slow: true})
	if res.Outcome != OutcomeOK || res.Outputs["week_used"] != "81" || !slices.Equal(f.events, []string{"text /status", "key enter"}) {
		t.Fatalf("Codex copy: result %+v sent %q", res, f.events)
	}

	// A profile without an adapter gets no built-in screens or branch.
	res = runQuotaAs(t, "plain", "none", &scripted{fakeAgent: newFakeAgent(t, prompt)})
	if res.Outcome != OutcomeUnsupported || !strings.Contains(res.Reason, "plain") {
		t.Fatalf("no adapter: result %+v", res)
	}
}

func TestQuotaOnCodexClippedStatus(t *testing.T) {
	frames := recorded(t, "codex-status-clipped.jsonl")
	prompt, reply := frames[0], frames[1]
	incomplete := reply
	incomplete.Lines = slices.Clone(reply.Lines)
	for i, line := range incomplete.Lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Permissions:") {
			incomplete.Lines[i] = ""
		}
	}
	resized := reply
	resized.Rows++
	heldDraft := reply
	heldDraft.Lines = slices.Clone(reply.Lines)
	draft := typedOn(prompt, "/status")
	heldDraft.Lines[draft.CursorRow] = draft.Lines[draft.CursorRow]
	heldDraft.CursorCol = draft.CursorCol

	for _, tc := range []struct {
		name          string
		before, after Frame
		want          string
	}{
		{"new clipped status", prompt, reply, OutcomeOK},
		{"already on screen", reply, reply, OutcomeUnconfirmed},
		{"layout change", prompt, resized, OutcomeUnconfirmed},
		{"missing status fields", prompt, incomplete, OutcomeUnconfirmed},
		{"draft still present", prompt, heldDraft, OutcomeUnconfirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeAgent(t, tc.before)
				f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(tc.before, text)} }
				term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": tc.after}}
				res := runQuota(t, "codex", term)
				if res.Outcome != tc.want || !slices.Equal(f.events, []string{"text /status", "key enter"}) {
					t.Fatalf("result %+v, sent %q", res, f.events)
				}
				if tc.want == OutcomeOK && (res.Outputs["week_used"] != "12" || res.Outputs["week_resets"] != "7:44 AM on 9 Dec" ||
					res.Outputs["session_used"] != Unavailable || res.Outputs["read_from"] != "new_reply") {
					t.Fatalf("outputs %+v", res.Outputs)
				}
			})
		})
	}
}

func TestQuotaOnRepeatedClippedCodexStatus(t *testing.T) {
	frames := recorded(t, "codex-status-clipped.jsonl")
	prompt, old := frames[0], frames[1]
	replace := func(from, to string) Frame {
		f := old
		f.Lines = slices.Clone(old.Lines)
		for i, line := range f.Lines {
			f.Lines[i] = strings.Replace(line, from, to, 1)
		}
		return f
	}
	fresh := replace("88% left", "87% left")
	cropped := old
	cropped.Lines = slices.Concat(old.Lines[4:], make([]string, 4))
	cropped.CursorRow -= 4
	for _, tc := range []struct {
		name                string
		entry, typed, after Frame
		outcome, weekUsed   string
	}{
		{"old card returns after draft", old, prompt, old, OutcomeUnconfirmed, Unavailable},
		{"weekly value changes after submit", old, old, fresh, OutcomeOK, "13"},
		{"new value was already on the draft frame", old, fresh, fresh, OutcomeUnconfirmed, Unavailable},
		{"old card remains visible", old, old, old, OutcomeUnconfirmed, Unavailable},
		{"old card had its first rows cut", cropped, cropped, old, OutcomeUnconfirmed, Unavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newFakeAgent(t, tc.entry)
				f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typedOn(tc.typed, text)} }
				term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": tc.after}}
				res := runQuota(t, "codex", term)
				if res.Outcome != tc.outcome || res.Outputs["week_used"] != tc.weekUsed ||
					!slices.Equal(f.events, []string{"text /status", "key enter"}) {
					t.Fatalf("result %+v, sent %q", res, f.events)
				}
			})
		})
	}
}

// A reply that never shows ends the run unconfirmed at the caller's
// deadline, with nothing sent again.
func TestQuotaCodexReplyNotSeen(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed := frames[0]
	start := withoutReply(frames[1]) // and the reply never comes
	f := newFakeAgent(t, start)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	term := &scripted{fakeAgent: f, after: map[string]Frame{"enter": start}}
	res := runQuota(t, "codex", term)
	if res.Outcome != OutcomeUnconfirmed || !strings.Contains(res.Reason, "/status") || !slices.Equal(f.events, []string{"text /status", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// scripted is fakeAgent where a key brings a given frame; slow shows that
// frame only after one wait, as a reply arriving a moment later.
type scripted struct {
	*fakeAgent
	after map[string]Frame
	slow  bool
}

func (s *scripted) Key(ctx context.Context, name string) error {
	s.events = append(s.events, "key "+name)
	if next, ok := s.after[name]; ok {
		if s.slow {
			s.queue = append(s.queue, s.frame)
		}
		s.queue = append(s.queue, next)
	}
	return nil
}

// withoutReply is Codex's frame after /status without its new reply block:
// the screen before the command.
func withoutReply(reply Frame) Frame {
	start := reply
	start.Lines = slices.Clone(reply.Lines)
	for i, l := range start.Lines {
		if strings.TrimSpace(l) == "/status" || i > 15 && i < 35 && !strings.HasPrefix(l, "◦ Working") && !strings.HasPrefix(l, "›") {
			start.Lines[i] = "● transcript line before"
		}
	}
	return start
}

// One typed text allows one Enter: a second submit while the echo of the
// first still shows is partial, not a second Enter (archyAstra s4 1). Check
// refuses that file; the engine holds without it.
func TestOneTypeAllowsOneEnter(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	echo := &scripted{fakeAgent: f, after: map[string]Frame{}} // Enter changes nothing: the echo stays
	r := customRecipe(t, "version: 1\ninputs:\n  text: {required: true}\nscreens: {claude: claude}\nsteps:\n  - type: {input: text, on: prompt_empty}\n  - submit: {}\n  - stop: {outcome: ok}\n")
	run := &Run{Recipe: r, Name: "custom", Inputs: map[string]string{"text": "hello"}, Box: Box{Fields: map[string]string{"agent": "claude", "adapter": "claude"}, Terminal: echo}}
	run.vars = map[string]string{"input.text": "hello"}
	ctx := t.Context()
	run.typeText(ctx, &r.Steps[0])
	run.submit(ctx, &r.Steps[1])
	if run.stopped {
		t.Fatalf("first submit: %+v", run.result)
	}
	run.submit(ctx, &r.Steps[1])
	if run.result.Outcome != OutcomePartial || !slices.Equal(f.events, []string{"text hello", "key enter"}) {
		t.Fatalf("result %+v sent %q", run.result, f.events)
	}
}

// A question on the same frame as the new reply: a wait-only person guard
// stops before the reply is read (archyAstra s4 2).
func TestReplyWaitAppliesWaitGuards(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	reply.Lines = slices.Clone(reply.Lines)
	reply.Lines[36] = "  Allow command? (y/n)"
	r := customRecipe(t, `version: 1
outputs: [week_left]
screens: {codex: codex}
guards:
  - if: {any_kind: person, while: wait}
    stop: {outcome: needs_human, reason: "a question"}
steps:
  - type: {text: /status, on: [prompt_empty, prompt_while_working]}
  - submit: {}
  - read:
      new_block: {after_command: /status, start: '^\s+>_ OpenAI Codex', end: '^\s+Weekly limit:'}
      fields:
        week_left: {after: 'Weekly limit:', pattern: '(\d+)% left'}
  - stop: {outcome: ok}
`)
	f := newFakeAgent(t, withoutReply(frames[1]))
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	res := runCustom(t, r, "codex", &scripted{fakeAgent: f, after: map[string]Frame{"enter": reply}}, nil)
	if res.Outcome != OutcomeNeedsHuman || res.Outputs["week_left"] != Unavailable {
		t.Fatalf("result %+v", res)
	}
}

// A held frame moves the wait's position past it: the next wait asks from
// the held frame's revision, never again from the one before (archyAstra s4 2).
func TestHeldFrameMovesTheWaitPosition(t *testing.T) {
	f := newFakeAgent(t, claudeFrame("", promptLine))
	held := claudeFrame("", "x")
	held.Holding = true
	shown := claudeFrame("  Settings  Status  Config  Usage  Stats", "")
	f.queue = []Frame{held, shown}
	rec := &sinceRecorder{fakeAgent: f}
	r := customRecipe(t, "version: 1\nscreens: {claude: claude}\nsteps:\n  - wait: {for: [other_panel]}\n  - stop: {outcome: ok}\n")
	res := runCustom(t, r, "claude", rec, nil)
	if res.Outcome != OutcomeOK || len(rec.since) < 2 || rec.since[1] != rec.since[0]+1 {
		t.Fatalf("result %+v waits from %v", res, rec.since)
	}
}

type sinceRecorder struct {
	*fakeAgent
	since []uint64
}

func (r *sinceRecorder) Wait(ctx context.Context, since uint64, timeout time.Duration) (Frame, error) {
	r.since = append(r.since, since)
	return r.fakeAgent.Wait(ctx, since, timeout)
}

// Codex's 5h row: its reset is read when present (archyAstra s4 3).
func TestQuotaReadsTheFiveHourReset(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	reply.Lines = slices.Clone(reply.Lines)
	for i, l := range reply.Lines {
		if strings.Contains(l, "Weekly limit:") && i > 20 {
			reply.Lines[i-1] = "  5h limit:            [██████████████░░░░░░] 72% left (resets 4:30 PM)"
		}
	}
	f := newFakeAgent(t, withoutReply(frames[1]))
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	res := runQuota(t, "codex", &scripted{fakeAgent: f, after: map[string]Frame{"enter": reply}})
	if res.Outcome != OutcomeOK || res.Outputs["session_used"] != "28" || res.Outputs["session_resets"] != "4:30 PM" {
		t.Fatalf("result %+v", res)
	}
}

// codexReplyWith is the recorded reply with the 5h row set to row (none: no
// 5h row), just above the weekly row.
func codexReplyWith(t *testing.T, row string) (typed, start, reply Frame) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply = frames[0], frames[1]
	reply.Lines = slices.Clone(reply.Lines)
	for i, l := range reply.Lines {
		if strings.Contains(l, "Weekly limit:") && i > 20 {
			reply.Lines[i-1] = row
		}
	}
	return typed, withoutReply(frames[1]), reply
}

// Each Codex field is read on its own row: a 5h row without a reset, or
// with no percentage, never takes the weekly row's values (archyAstra r2 1).
func TestQuotaCodexFieldsStayOnTheirRow(t *testing.T) {
	for _, c := range []struct{ row, left, used, resets string }{
		{"  5h limit:            [██████████████░░░░░░] 72% left", "72", "28", Unavailable},
		{"  5h limit:            unavailable", Unavailable, Unavailable, Unavailable},
	} {
		typed, start, reply := codexReplyWith(t, c.row)
		f := newFakeAgent(t, start)
		f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
		res := runQuota(t, "codex", &scripted{fakeAgent: f, after: map[string]Frame{"enter": reply}})
		if res.Outcome != OutcomeOK || res.Outputs["session_used"] != c.used || res.Outputs["session_resets"] != c.resets ||
			res.Outputs["week_used"] != "81" || res.Outputs["week_resets"] != "7:07 AM on 2 Nov" {
			t.Errorf("%q: result %+v", c.row, res)
		}
	}
}

// The echo ends once a frame no longer shows it: the same text shown again
// later is someone's draft (archyAstra r2 2). An echo shown until the reply
// still passes (TestQuotaOnCodexRecordedScreens).
func TestQuotaEchoGoneThenSameTextIsAPerson(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	start := withoutReply(reply)
	again := reply // the reply, with /status in the prompt again
	again.Lines = slices.Clone(reply.Lines)
	row := typed.CursorRow - typed.StartRow
	again.Lines[row], again.CursorRow, again.CursorCol = typed.Lines[row], typed.CursorRow, typed.CursorCol
	f := newFakeAgent(t, start)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	term := &queueAfterEnter{fakeAgent: f, frames: []Frame{typed, start, again}}
	res := runQuota(t, "codex", term)
	if res.Outcome != OutcomeNeedsHuman || !slices.Equal(f.events, []string{"text /status", "key enter"}) {
		t.Fatalf("result %+v sent %q", res, f.events)
	}
}

// queueAfterEnter shows frames one by one after Enter.
type queueAfterEnter struct {
	*fakeAgent
	frames []Frame
}

func (q *queueAfterEnter) Key(ctx context.Context, name string) error {
	q.events = append(q.events, "key "+name)
	if name == "enter" {
		q.queue = append(q.queue, q.frames...)
	}
	return nil
}

// The reply's first look already applies wait guards: a question on the
// frame that also shows the reply stops the run (archyFable r2 1).
func TestReplyFirstLookAppliesWaitGuards(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	reply.Lines = slices.Clone(reply.Lines)
	reply.Lines[36] = "  Allow command? (y/n)"
	f := newFakeAgent(t, withoutReply(frames[1]))
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	term := &shownAtEnter{fakeAgent: f, frame: reply} // on screen when the read first looks
	res := runCustom(t, waitGuardRecipe(t), "codex", term, nil)
	if res.Outcome != OutcomeNeedsHuman || res.Outputs["week_left"] != Unavailable {
		t.Fatalf("result %+v", res)
	}
}

// A held frame in the reply wait moves its position too: every wait asks
// past the last frame it got (archyFable r2 2).
func TestReplyWaitMovesPastAHeldFrame(t *testing.T) {
	frames := recorded(t, "codex-status.jsonl")
	typed, reply := frames[0], frames[1]
	start := withoutReply(reply)
	held := start
	held.Holding = true
	f := newFakeAgent(t, start)
	f.onText = func(_ *fakeAgent, text string) []Frame { return []Frame{typed} }
	rec := &waitRecorder{queueAfterEnter: &queueAfterEnter{fakeAgent: f, frames: []Frame{start, held, reply}}}
	res := runQuota(t, "codex", rec)
	if res.Outcome != OutcomeOK || res.Outputs["week_used"] != "81" {
		t.Fatalf("result %+v", res)
	}
	for i := 1; i < len(rec.since); i++ {
		if rec.since[i] <= rec.since[i-1] {
			t.Fatalf("a wait asked again from %d: %v", rec.since[i], rec.since)
		}
	}
}

func waitGuardRecipe(t *testing.T) *Recipe {
	return customRecipe(t, `version: 1
outputs: [week_left]
screens: {codex: codex}
guards:
  - if: {any_kind: person, while: wait}
    stop: {outcome: needs_human, reason: "a question"}
steps:
  - type: {text: /status, on: [prompt_empty, prompt_while_working]}
  - submit: {}
  - read:
      new_block: {after_command: /status, start: '^\s+>_ OpenAI Codex', end: '^\s+Weekly limit:'}
      fields:
        week_left: {pattern: '^\s+Weekly limit:.*?(\d+)% left'}
  - stop: {outcome: ok}
`)
}

type waitRecorder struct {
	*queueAfterEnter
	since []uint64
}

func (r *waitRecorder) Wait(ctx context.Context, since uint64, timeout time.Duration) (Frame, error) {
	r.since = append(r.since, since)
	return r.queueAfterEnter.Wait(ctx, since, timeout)
}

// shownAtEnter shows frame as soon as Enter is sent: the read's first look
// already sees it.
type shownAtEnter struct {
	*fakeAgent
	frame Frame
}

func (a *shownAtEnter) Key(ctx context.Context, name string) error {
	a.events = append(a.events, "key "+name)
	if name == "enter" {
		a.set(a.frame)
	}
	return nil
}
