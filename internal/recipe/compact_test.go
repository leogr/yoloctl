package recipe

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompactStandaloneEvidenceRecipeChecks(t *testing.T) {
	raw := []byte(`version: 1
screens: {codex: codex}
steps:
  - if: {box: {agent: codex}}
    then:
      - wait: {for: prompt_empty}
      - type: {text: /compact, on: prompt_empty}
      - submit: {}
      - read:
          new_block: {after_command: /compact, start: '^• Context compacted · ', standalone: true}
          fields:
            observed: {pattern: '^• (Context compacted)'}
    else:
      - stop: {outcome: unsupported}
`)
	r, err := ParseRecipe(raw)
	if err != nil {
		t.Fatal(err)
	}
	rep := Check(r)
	if !rep.Valid() || len(reportFor(rep, "codex").Refused) != 0 {
		t.Fatalf("check: %+v", rep)
	}
}

func piComposerFrame(typed bool, busy bool, result string) Frame {
	const border = "──────────────────────────────────────────────────────────"
	f := Frame{Revision: 1, Rows: 35, Cols: 120, Lines: make([]string, 35)}
	f.Lines[22] = result
	f.Lines[33], f.Lines[34] = "/workdir", "8.0%/32k    fixture"
	if result != "" {
		f.Lines[34] = "↑7.5k ↓1.2k ?/32k (auto)    fixture"
	}
	f.CursorRow = 31
	if typed {
		f.CursorRow, f.CursorCol = 30, 8
		f.Lines[30], f.Lines[32] = "/compact", "→ compact     Manually compact the session context"
	}
	f.Lines[f.CursorRow-1], f.Lines[f.CursorRow+1] = border, border
	if busy {
		f.Lines[f.CursorRow-1] = "── ⠙ Working " + border
	}
	return f
}

type compactReplyTerminal struct {
	*fakeAgent
	reply Frame
}

func (term compactReplyTerminal) Key(_ context.Context, name string) error {
	term.events = append(term.events, "key "+name)
	term.queue = append(term.queue, term.reply)
	return nil
}

func TestCompactPiComposerMovesWithSlashMenu(t *testing.T) {
	for _, tt := range []struct {
		name, line, outcome string
		edit                func(*Frame)
		alreadyVisible      bool
	}{
		{name: "completed", line: " Compacted from 2,572 tokens (ctrl+o to expand)", outcome: OutcomeOK},
		{name: "native completion with an identical visible reply", line: " Compacted from 2,572 tokens (ctrl+o to expand)", outcome: OutcomeOK, alreadyVisible: true},
		{name: "nothing to compact", line: " Error: Compaction failed: Nothing to compact (session too small)", outcome: "no_change"},
		{name: "cancelled", line: " Error: Compaction cancelled", outcome: "cancelled"},
		{name: "failed", line: " Error: Compaction failed: provider error", outcome: OutcomeCommandFailed},
		{name: "missing border", edit: func(f *Frame) { f.Lines[f.CursorRow-1] = "" }, outcome: OutcomePartial},
		{name: "peer typed", edit: func(f *Frame) { f.PeerRevision++ }, outcome: OutcomeNeedsHuman},
	} {
		t.Run(tt.name, func(t *testing.T) {
			previous := ""
			if tt.alreadyVisible {
				previous = tt.line
			}
			term := compactReplyTerminal{
				fakeAgent: newFakeAgent(t, piComposerFrame(false, true, previous)),
				reply:     piComposerFrame(false, false, tt.line),
			}
			term.queue = append(term.queue, piComposerFrame(false, false, previous))
			term.onText = func(*fakeAgent, string) []Frame {
				f := piComposerFrame(true, false, previous)
				if tt.edit != nil {
					tt.edit(&f)
				}
				return []Frame{f}
			}
			run := Run{Recipe: builtinRecipe(t, "compact"), Box: Box{
				Fields: map[string]string{"agent": "pi"}, Terminal: term,
				Conversation: func(context.Context) (ConversationEvidence, error) {
					v := ConversationEvidence{ID: "fixture"}
					if len(term.events) == 2 && tt.outcome == OutcomeOK {
						v.CompactedAt = time.Unix(1, 0)
					}
					return v, nil
				},
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			want := []string{"text /compact"}
			if tt.edit == nil {
				want = append(want, "key enter")
			}
			if got.Outcome != tt.outcome || !slices.Equal(term.events, want) {
				t.Fatalf("outcome %+v, sent %q", got, term.events)
			}
		})
	}
}

func agyCompactFrame(composer, reply string) Frame {
	const border = "──────────────────────────────────────────────────────────"
	return Frame{Revision: 1, Rows: 6, Cols: 120, CursorRow: 3, CursorCol: 2,
		Lines: []string{"", reply, border, composer, border, "? for shortcuts   Gemini 3.8 Flash"}}
}

func TestCompactAgyUsesCheckpointAndVerifiesForeground(t *testing.T) {
	for _, tt := range []struct {
		name, line, outcome string
		resumedWork         bool
	}{
		{name: "checkpoint", line: " 142 steps summarized · context 182.4k → ~31.2k (5.1k summary) · took 48s", outcome: OutcomeOK},
		{name: "nothing to compact", line: "> Nothing to compact yet.", outcome: "no_change"},
		{name: "cancelled", line: "Compaction cancelled. Conversation was not compacted.", outcome: "cancelled"},
		{name: "failed", line: "Compaction failed: fixture", outcome: OutcomeCommandFailed},
		{name: "agent resumed work before Enter", outcome: OutcomePartial, resumedWork: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			term := compactReplyTerminal{
				fakeAgent: newFakeAgent(t, agyCompactFrame(">", "")),
				reply:     agyCompactFrame(">", tt.line),
			}
			term.onText = func(*fakeAgent, string) []Frame {
				f := agyCompactFrame("> /compact", "")
				f.CursorCol = 10
				f.Lines[5] = "esc to cancel   Gemini 3.8 Flash"
				return []Frame{f}
			}
			reads := 0
			run := Run{Recipe: builtinRecipe(t, "compact"), Box: Box{
				Fields: map[string]string{"agent": "agy"}, Terminal: term,
				Conversation: func(context.Context) (ConversationEvidence, error) {
					reads++
					state := "idle"
					if reads == 1 || tt.resumedWork && len(term.events) == 1 {
						state = "working"
						term.queue = append(term.queue, term.frame)
					}
					return ConversationEvidence{ID: "fixture", State: state}, nil
				},
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			got := run.Execute(ctx)
			want := []string{"text /compact"}
			if !tt.resumedWork {
				want = append(want, "key enter")
			}
			if got.Outcome != tt.outcome || !slices.Equal(term.events, want) {
				t.Fatalf("outcome %+v, sent %q", got, term.events)
			}
		})
	}
}

type codexCompactTestTerminal struct {
	*fakeAgent
	threadIDs []string
	status    int
	decoy     string
	footer    string
	cols      int
	bordered  bool
}

func codexCompactFrame(composer, reply string) Frame {
	frame := Frame{Revision: 1, Rows: 35, Cols: 120, CursorRow: 31, CursorCol: 2, Lines: make([]string, 35)}
	frame.Lines[22], frame.Lines[31] = reply, composer
	return frame
}

func (term *codexCompactTestTerminal) emptyFrame() Frame {
	rows := 35
	if term.bordered {
		rows = 24
	}
	return Frame{Rows: rows, Cols: term.cols, Lines: make([]string, rows)}
}

func (term *codexCompactTestTerminal) idle(reply string) Frame {
	const prompt = "› Ask Codex to do anything"
	if !term.bordered {
		f := codexCompactFrame(prompt, reply)
		f.Cols = term.cols
		return f
	}
	f := term.emptyFrame()
	f.CursorRow, f.CursorCol = f.Rows-3, 2
	f.Lines[f.CursorRow-1] = strings.Repeat("─", term.cols)
	f.Lines[f.CursorRow] = prompt
	f.Lines[f.CursorRow+1] = f.Lines[f.CursorRow-1]
	f.Lines[f.CursorRow+2] = "  ? for shortcuts"
	f.Lines[f.Rows-13] = reply
	return f
}

func (term *codexCompactTestTerminal) Key(_ context.Context, name string) error {
	previous := term.events[len(term.events)-1]
	term.events = append(term.events, "key "+name)
	f := term.idle("")
	switch {
	case name == "enter" && previous == "text /compact":
		f = term.idle("• Context compacted · 37s")
	case name == "enter" || name == "arrow_left":
		f = term.emptyFrame()
		top := f.Rows - 13
		f.CursorCol, f.CursorRow = min(59, f.Cols-1), top+5
		f.Lines[top] = "  >_ Session status           v0.175.0"
		f.Lines[top+2] = "   Overview   Configuration   Session"
		if f.Cols == 38 {
			f.Lines[top+2] = "   Overview   Configuration        ›"
			if name == "arrow_left" {
				f.Lines[top+2] = "  ‹  Configuration   Session"
			}
		}
		f.Lines[f.Rows-2] = term.footer
		if term.decoy != "" {
			f.Lines[top-1] = "  Session:             " + term.decoy
		}
		if name == "arrow_left" {
			f.Lines[top+4] = "  Collaboration mode:  Default"
			if id := term.threadIDs[term.status]; id != "" {
				f.Lines[top+5] = "  Session:             " + id
			}
			term.status++
		}
	}
	term.queue = append(term.queue, f)
	return nil
}

func TestCompactCodexVerifiesTheSelectedThreadOnBothStatusPanels(t *testing.T) {
	const first = "01a26284-af51-72f3-9f53-1b01fcf299f7"
	const changed = "01a2628b-d0ec-7ab4-b4b2-0e305274b0ee"
	for _, tt := range []struct {
		name, before, after, outcome string
		reason, decoy                string
		footer                       string
		cols                         int
		compact                      bool
		manualPanel                  bool
		bordered                     bool
		draftChange                  func(*Frame)
	}{
		{name: "80-column bordered composer moves during typing", cols: 80, bordered: true, before: first, after: first, outcome: OutcomeOK, compact: true},
		{name: "peer input during bordered reflow", cols: 80, bordered: true, outcome: OutcomeNeedsHuman, reason: "a person's screen: prompt_draft",
			draftChange: func(f *Frame) { f.PeerRevision++ }},
		{name: "missing border during reflow", cols: 80, bordered: true, outcome: OutcomeNeedsHuman, reason: "a person's screen: prompt_draft",
			draftChange: func(f *Frame) { f.Lines[f.CursorRow+1] = "" }},
		{name: "same selected thread", before: first, after: first, outcome: OutcomeOK, compact: true},
		{name: "long legend without separators", footer: "  ←/→ tabs  ↑/↓/j/k select  c copy all  esc close", before: first, after: first, outcome: OutcomeOK, compact: true},
		{name: "48-column legend with clipped ID", footer: "  ←→  ↑/↓/j/k  c all  esc", cols: 48, before: "01a26284-…",
			outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread before compaction"},
		{name: "38-column legend with hidden tabs and missing ID", footer: "  ←→  ↑/↓/j/k  c all  esc", cols: 38,
			outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread before compaction"},
		{name: "compact legend with clipped ID after compaction", footer: "  ←→  ↑/↓/j/k  c all  esc", before: first, after: "01a26284-…",
			outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread after compaction", compact: true},
		{name: "compact legend with single spaces", footer: "  ←→ ↑/↓/j/k c all esc", before: first, after: first, outcome: OutcomeOK, compact: true},
		{name: "unsupported panel bindings", footer: "  h/l tabs · ↑/↓/j/k select · c copy all · q close", outcome: OutcomeNeedsHuman,
			reason: "close the open panel and widen the view if the status controls are clipped", manualPanel: true},
		{name: "missing full ID before compact", before: "01a26284-…", outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread before compaction"},
		{name: "missing before field", outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread before compaction", decoy: first},
		{name: "missing after field", before: first, outcome: OutcomeUnconfirmed, reason: "Codex did not display its live foreground thread after compaction", decoy: first, compact: true},
		{name: "switch to another thread behind transcript decoy", before: first, after: changed, outcome: OutcomeUnconfirmed,
			reason: "Codex changed the foreground thread during compaction", decoy: first, compact: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cols := tt.cols
			if cols == 0 {
				cols = 120
			}
			footer := tt.footer
			if footer == "" {
				footer = "  ←/→ tabs · ↑/↓/j/k select · c copy all · esc close"
			}
			term := &codexCompactTestTerminal{
				bordered:  tt.bordered,
				threadIDs: []string{tt.before, tt.after},
				decoy:     tt.decoy,
				footer:    footer,
				cols:      cols,
			}
			term.fakeAgent = newFakeAgent(t, term.idle(""))
			term.onText = func(f *fakeAgent, text string) []Frame {
				draft := wire(f.frame)
				if term.bordered {
					row := draft.CursorRow
					copy(draft.Lines[row:], draft.Lines[row-1:row+2])
					draft.Lines[row-1] = ""
					draft.CursorRow++
				}
				draft.Lines[draft.CursorRow] = "› " + text
				draft.CursorCol = 2 + len(text)
				if tt.draftChange != nil {
					tt.draftChange(&draft)
				}
				return []Frame{draft}
			}
			run := Run{Recipe: builtinRecipe(t, "compact"), Box: Box{
				Fields: map[string]string{"agent": "codex"}, Terminal: term,
				Conversation: func(context.Context) (ConversationEvidence, error) {
					t.Fatal("Codex used saved reports in place of its live status panel")
					return ConversationEvidence{}, nil
				},
			}}
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			status := []string{"text /status", "key enter", "key arrow_left", "key escape"}
			want := slices.Clone(status)
			if tt.draftChange != nil {
				want = want[:1]
			}
			if tt.manualPanel {
				want = want[:2]
			}
			if tt.compact {
				want = append(want, "text /compact", "key enter")
				want = append(want, status...)
			}
			if got := run.Execute(ctx); got.Outcome != tt.outcome || got.Reason != tt.reason || !slices.Equal(term.events, want) {
				t.Fatalf("outcome %+v, sent %q", got, term.events)
			}
		})
	}
}

func TestCompactStandaloneEvidenceRejectsStaleAndAmbiguousRows(t *testing.T) {
	const old = "• Context compacted · 1m 53s"
	const next = "• Context compacted · 37s"
	before := Frame{Revision: 7, Rows: 4, Cols: 201, Lines: []string{old, "", "", "› /compact"}}
	nb := NewBlock{AfterCommand: "/compact", Start: `^• Context compacted · `, Standalone: true}

	for _, tt := range []struct {
		name string
		rows []string
		peer uint64
		want bool
	}{
		{name: "recorded form", rows: []string{old, next, "", "›"}, want: true},
		{name: "new identical reply", rows: []string{old, old, "", "›"}, want: true},
		{name: "redrawn earlier result", rows: []string{"", old, "", "›"}},
		{name: "peer typed", rows: []string{old, next, "", "›"}, peer: 1},
		{name: "ambiguous markers", rows: []string{old, next, "• Context compacted · 40s", "›"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			after := before
			after.Revision++
			after.PeerRevision = tt.peer
			after.Lines = tt.rows
			rows, ok, err := NewReply(before, after, nb)
			if err != nil || ok != tt.want || ok && (len(rows) != 1 || rows[0] != tt.rows[1]) {
				t.Fatalf("reply: %q, accepted=%v, err=%v", rows, ok, err)
			}
		})
	}
}

func TestCompactReadsRecordedNegativeResults(t *testing.T) {
	r := builtinRecipe(t, "compact")
	for _, tt := range []struct{ agent, label, line string }{
		{agent: "claude", label: "claude_empty", line: "  ⎿  Not enough messages to compact."},
		{agent: "codex", label: "codex_cancelled", line: "■ Conversation interrupted - use /feedback if something went wrong"},
		{agent: "opencode", label: "opencode_cancelled", line: "  ▣  Compaction · Fixture · interrupted"},
	} {
		t.Run(tt.agent, func(t *testing.T) {
			for _, branch := range r.Steps {
				if branch.If == nil || branch.If.Box["agent"] != tt.agent {
					continue
				}
				for _, step := range branch.Then {
					if step.Read == nil || step.Read.NewBlock == nil || step.Read.NewBlock.AfterCommand != "/compact" {
						continue
					}
					before := Frame{Revision: 1, Rows: 4, Cols: 120, Lines: []string{tt.line, "", "", "/compact"}}
					after := before
					after.Revision++
					after.Lines = []string{tt.line, "", tt.line, ""}
					lines, ok, err := NewReply(before, after, *step.Read.NewBlock)
					if err != nil || !ok {
						t.Fatalf("recorded result did not match: %q, %t, %v", lines, ok, err)
					}
					fields, err := ReadFields(lines, step.Read.Fields, nil)
					if err != nil || fields[tt.label] != "1" {
						t.Fatalf("result fields: %v, %v", fields, err)
					}
					return
				}
			}
			t.Fatal("the recipe has no matching result read")
		})
	}
}

func TestCompactBuiltinTypesAndSubmitsAtMostOnce(t *testing.T) {
	report := Check(builtinRecipe(t, "compact"))
	if !report.Valid() || report.AnswersQuestions {
		t.Fatalf("check: %+v", report)
	}
	for _, agent := range []string{"claude", "codex", "opencode", "pi", "agy"} {
		support := reportFor(report, agent)
		statusReads := 0
		if agent == "codex" {
			statusReads = 2
		}
		if len(support.Refused) != 0 || support.Bound.Texts["/compact"] != 1 || support.Bound.Texts["/status"] != statusReads ||
			support.Bound.Enters != 1+statusReads || support.Bound.KeyCount() != 2+4*statusReads {
			t.Errorf("%s: %+v", agent, support)
		}
	}
}
