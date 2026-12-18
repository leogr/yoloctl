package markdownview

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// exampleRef is a valid shared reference (16 bytes, base64url).
const exampleRef = "m:PyqcHntNTg-aayyNHl96kA"

func TestParseChoiceOutcomes(t *testing.T) {
	fence := func(info, body string) string { return "```" + info + "\n" + body + "\n```" }
	valid := fence("choices:ack", exampleRef)
	for _, tc := range []struct {
		name, text, kind, label string
	}{
		{name: "ack", text: valid, kind: OutcomeAck},
		{name: "recorded", text: fence("choices:recorded", exampleRef), kind: OutcomeRecorded},
		{name: "done", text: fence("choices:done", exampleRef), kind: OutcomeDone},
		{name: "dismissed", text: fence("choices:dismissed", exampleRef), kind: OutcomeDismissed},
		{name: "invalid", text: fence("choices:invalid", exampleRef), kind: OutcomeInvalid},
		{name: "custom label", text: "Reason.\n\n" + fence("choices:ack", exampleRef+"\nOn it"), kind: OutcomeAck, label: "On it"},
		{name: "blank lines", text: fence("choices:ack", "\n  "+exampleRef+"\n\n On it  \n"), kind: OutcomeAck, label: "On it"},
		{name: "CRLF", text: strings.ReplaceAll(valid, "\n", "\r\n"), kind: OutcomeAck},
		{name: "tilde fence", text: "~~~choices:ack\n" + exampleRef + "\n~~~", kind: OutcomeAck},
		{name: "trailing comment", text: valid + "\n<!-- note -->", kind: OutcomeAck},
		{name: "not final", text: valid + "\n\nAnother paragraph", kind: OutcomeAck},
		{name: "question before", text: fence("choices", "Pick one\n- A") + "\n\n" + valid, kind: OutcomeAck},
		{name: "question after", text: valid + "\n\n" + fence("choices", "Pick one\n- A"), kind: OutcomeAck},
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
			outcomes := ParseChoiceOutcomes(tc.text)
			if tc.kind == "" {
				if len(outcomes) != 0 {
					t.Fatalf("outcomes = %+v, want none", outcomes)
				}
				return
			}
			want := ChoiceOutcome{Kind: tc.kind, Ref: exampleRef, Label: tc.label}
			if len(outcomes) != 1 || outcomes[0] != want {
				t.Fatalf("outcomes = %+v, want %+v", outcomes, want)
			}
		})
	}
}

func TestChoiceOutcomeOccurrences(t *testing.T) {
	second := "m:AAAAAAAAAAAAAAAAAAAAAA"
	text := strings.Join([]string{
		"- item\n  ```choices:done\n  " + exampleRef + "\n  ```",
		"```choices:ack\nm:short\n```",
		"```choices:recorded\n" + exampleRef + "\n```",
		"```go\n// Ordinary code.\n```",
		"```choices:done\n" + second + "\nFinished\n```",
		"```choices:done\n" + exampleRef,
	}, "\n\n")
	marks := ParseChoiceOutcomes(text)
	first := ChoiceOutcome{Kind: OutcomeRecorded, Ref: exampleRef, Occurrence: 2}
	last := ChoiceOutcome{Kind: OutcomeDone, Ref: second, Label: "Finished", Occurrence: 3}
	if len(marks) != 2 || marks[0] != first || marks[1] != last {
		t.Fatalf("outcomes = %+v, want %+v and %+v", marks, first, last)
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
	example := teamSkillExample(t, "### Closing a question")
	if marks := ParseChoiceOutcomes(example); len(marks) != 1 || marks[0].Kind != OutcomeAck || marks[0].Label != "On it" || marks[0].Ref == "" {
		t.Fatalf("the skill's example is not a close mark with a reason: %+v\n%s", marks, example)
	}
}

func TestTeamSkillQuestionExampleParsesChoices(t *testing.T) {
	example := teamSkillExample(t, "**A question**")
	choices, ok := ParseChoices(example)
	if !ok || choices.Prompt != "Which build should I test?" || !slices.Equal(choices.Labels, []string{"Signed build", "Nightly"}) {
		t.Fatalf("the skill's example did not parse as the expected question: %+v %v\n%s", choices, ok, example)
	}
}

func teamSkillExample(t *testing.T, heading string) string {
	t.Helper()
	raw, err := os.ReadFile("../../assets/team/yolo-team/references/chat.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(raw), "\n"+heading+"\n")
	if !found {
		t.Fatalf("no %s section", heading)
	}
	section, _, _ = strings.Cut(section, "\n### ")
	_, block, found := strings.Cut(section, "\n````markdown\n")
	example, _, closed := strings.Cut(block, "\n````\n")
	if !found || !closed {
		t.Fatalf("no example block in %s", heading)
	}
	return example
}
