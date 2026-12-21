package chatui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// fix-markdown-rendering-all §1/§5: a reply to a confirmed recorded outcome
// previews it as its transcript line, with no fence or reference.
func TestReplyToVerifiedOutcome(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Which plan?"), t0)
	reply(m, "o", "sol", "sol", "q", "```choices:recorded\n"+refFor("q")+"\nNo, wait for the full re-signed plan\n```", t0.Add(time.Minute))
	reply(m, "r", "sol", "sol", "o", "ok", t0.Add(2*time.Minute))
	if got := m.messageSummary(&m.messages[m.indexOf("server:o")]); got != "✓ No, wait for the full re-signed plan" {
		t.Fatalf("verified summary %q", got)
	}
	frame := view(m)
	if !strings.Contains(frame, "sol: ✓ No, wait for the full re-signed plan") || strings.Contains(frame, "sol: ```") {
		t.Fatalf("reply row:\n%s", frame)
	}
}

// An outcome nobody verified shows its note alone; with no note the next
// block; a malformed one keeps its body.
func TestUnverifiedOutcomeSummaries(t *testing.T) {
	m, _ := yourCallModel(t)
	reply(m, "o1", "sol", "sol", "", "```choices:recorded\n"+refFor("absent")+"\nNo, wait for the full re-signed plan\n```", t0)
	reply(m, "o2", "sol", "sol", "", "```choices:ack\n"+refFor("absent")+"\n```\n\nthen this", t0)
	reply(m, "o3", "sol", "sol", "", "```choices:maybe\nnot an outcome\n```", t0)
	for id, want := range map[string]string{"o1": "No, wait for the full re-signed plan", "o2": "then this", "o3": "not an outcome"} {
		if got := m.messageSummary(&m.messages[m.indexOf("server:"+id)]); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// A valid question summarizes as its prompt; Markdown is projected, never
// shown as syntax.
func TestSummaryOfQuestionAndMarkdown(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Which build?"), t0)
	arriveIn(m, "#space", "md", "sol", "sol", "see [Team instructions](https://example.org/a) for `#dev`\n\n| a |", t0)
	if got := m.messageSummary(&m.messages[m.indexOf("server:q")]); got != "Which build?" {
		t.Errorf("question: %q", got)
	}
	if got := m.messageSummary(&m.messages[m.indexOf("server:md")]); got != "see Team instructions for #dev" {
		t.Errorf("markdown: %q", got)
	}
}

func TestClipRunesKeepsGraphemes(t *testing.T) {
	if got := clipRunes(ansi.GraphemeWidth, "ab👍🏽cd", 3); got != "ab…" {
		t.Fatalf("clip %q", got)
	}
	if got := clipRunes(ansi.GraphemeWidth, "abc", 3); got != "abc" {
		t.Fatalf("no clip %q", got)
	}
}

func TestLiteralQuestionInReplyAndReference(t *testing.T) {
	m, _ := yourCallModel(t)
	const prompt = "Delete __init__.py?"
	arriveIn(m, "#space", refTarget, "sol", "sol", "```choices\n"+prompt+"\n- Yes\n- No\n```", t0)
	reply(m, "r", "human", "human", refTarget, "Read "+sharedTarget, t0.Add(time.Minute))
	frame := view(m)
	for _, want := range []string{prompt, "sol: " + prompt, "Read ↗ sol: " + prompt} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q:\n%s", want, frame)
		}
	}
	if len(targetCells(m, actReply, refTarget)) == 0 || len(targetCells(m, actRef, refTarget)) == 0 {
		t.Fatal("reply or reference lost its original target")
	}
}
