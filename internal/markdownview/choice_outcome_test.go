package markdownview

import (
	"os"
	"strings"
	"testing"
)

// exampleRef is a valid shared reference (16 bytes, base64url).
const exampleRef = "m:PyqcHntNTg-aayyNHl96kA"

func TestParseChoiceOutcome(t *testing.T) {
	fence := func(info, body string) string { return "```" + info + "\n" + body + "\n```" }
	valid := fence("choices:ack", exampleRef)
	for _, tc := range []struct {
		name, text, kind, label string
	}{
		{name: "ack", text: valid, kind: OutcomeAck},
		{name: "done", text: fence("choices:done", exampleRef), kind: OutcomeDone},
		{name: "dismissed", text: fence("choices:dismissed", exampleRef), kind: OutcomeDismissed},
		{name: "invalid", text: fence("choices:invalid", exampleRef), kind: OutcomeInvalid},
		{name: "custom label", text: "Reason.\n\n" + fence("choices:ack", exampleRef+"\nOn it"), kind: OutcomeAck, label: "On it"},
		{name: "blank lines", text: fence("choices:ack", "\n  "+exampleRef+"\n\n On it  \n"), kind: OutcomeAck, label: "On it"},
		{name: "CRLF", text: strings.ReplaceAll(valid, "\n", "\r\n"), kind: OutcomeAck},
		{name: "tilde fence", text: "~~~choices:ack\n" + exampleRef + "\n~~~", kind: OutcomeAck},
		{name: "trailing comment", text: valid + "\n<!-- note -->", kind: OutcomeAck},
		{name: "not final", text: valid + "\n\nAnother paragraph"},
		{name: "two outcomes", text: valid + "\n\n" + valid},
		{name: "question before", text: fence("choices", "Pick one\n- A") + "\n\n" + valid},
		{name: "question after", text: valid + "\n\n" + fence("choices", "Pick one\n- A")},
		{name: "list", text: "- item\n  ```choices:ack\n  " + exampleRef + "\n  ```"},
		{name: "quote", text: "> ```choices:ack\n> " + exampleRef + "\n> ```"},
		{name: "unclosed", text: "```choices:ack\n" + exampleRef},
		{name: "legacy", text: fence("status", "done "+exampleRef)},
		{name: "unknown type", text: fence("choices:other", exampleRef)},
		{name: "extra info", text: fence("choices:ack extra", exampleRef)},
		{name: "malformed ref", text: fence("choices:ack", "m:short")},
		{name: "padded ref", text: fence("choices:ack", exampleRef+"==")},
		{name: "ref missing", text: fence("choices:ack", "On it")},
		{name: "ref and label on same line", text: fence("choices:ack", exampleRef+" On it")},
		{name: "extra label line", text: fence("choices:ack", exampleRef+"\nOn it\nAgain")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outcome, ok := ParseChoiceOutcome(tc.text)
			if ok != (tc.kind != "") || ok && (outcome.Kind != tc.kind || outcome.Ref != exampleRef || outcome.Label != tc.label) {
				t.Fatalf("outcome = %+v, recognized = %t", outcome, ok)
			}
		})
	}
}

func TestChoiceOutcomeRemainsAnOrdinaryFenceOutsideChat(t *testing.T) {
	lines := Parse("```choices:ack\n"+exampleRef+"\n```", ParseOptions{}).Lines
	if len(lines) != 3 || lines[0].Fence != FenceOpen || lines[0].Text != "choices:ack" ||
		lines[0].Block != exampleRef+"\n" || !lines[1].Code || lines[2].Fence != FenceClose {
		t.Fatalf("ordinary Markdown: %+v", lines)
	}
}

// The team skill's close example is a close mark: the skill cannot teach a
// form the chat does not recognise.
func TestTeamSkillCloseExampleIsAnOutcome(t *testing.T) {
	raw, err := os.ReadFile("../../assets/team/yolo-team/references/chat.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "## Closing a question")
	if start < 0 {
		t.Fatal("no Closing a question section")
	}
	_, block, found := strings.Cut(text[start:], "````markdown\n")
	example, _, closed := strings.Cut(block, "\n````")
	if !found || !closed {
		t.Fatal("no example block in the section")
	}
	if st, ok := ParseChoiceOutcome(example); !ok || st.Kind != OutcomeAck || st.Label != "On it" || st.Ref == "" {
		t.Fatalf("the skill's example is not a close mark with a reason: %+v %v\n%s", st, ok, example)
	}
}
