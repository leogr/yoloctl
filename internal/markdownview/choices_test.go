package markdownview

import (
	"slices"
	"strings"
	"testing"
)

func TestParseChoicesRecognizesOnlyTheFinalTopLevelBlock(t *testing.T) {
	const ctx = "@mira The arm64 nightly failed twice. Both logs are in the release thread."
	nightly := "@mira The arm64 nightly failed twice. Both logs are in the release thread.\n```choices\nWhich build should I test?\n- Signed build\n- Nightly\n```"
	for _, tc := range []struct {
		name    string
		text    string
		ok      bool
		prompt  string
		labels  []string
		context string
	}{
		{name: "contextual two labels", text: nightly, ok: true, prompt: "Which build should I test?", labels: []string{"Signed build", "Nightly"}, context: ctx},
		{name: "trailing blank lines", text: nightly + "\n\n", ok: true, prompt: "Which build should I test?", labels: []string{"Signed build", "Nightly"}, context: ctx},
		{name: "CRLF", text: strings.ReplaceAll(nightly, "\n", "\r\n"), ok: true, prompt: "Which build should I test?", labels: []string{"Signed build", "Nightly"}, context: ctx},
		{name: "top-level indented fence", text: "@mira\n  ```choices\n  Pick one\n  - A\n  ```", ok: true, prompt: "Pick one", labels: []string{"A"}, context: "@mira"},
		{name: "trailing comment", text: nightly + "\n<!-- note -->", ok: true, prompt: "Which build should I test?", labels: []string{"Signed build", "Nightly"}, context: ctx},
		{name: "trailing visible rule", text: nightly + "\n\n---"},
		{name: "zero labels", text: "@mira\n```choices\nWhat should the release notes say?\n```", ok: true, prompt: "What should the release notes say?", context: "@mira"},
		{name: "whole message", text: "```choices\nPick one\n- A\n```", ok: true, prompt: "Pick one", labels: []string{"A"}},
		{name: "tilde fence", text: "~~~choices\nPick one\n- A\n~~~", ok: true, prompt: "Pick one", labels: []string{"A"}},
		{name: "blank lines inside", text: "```choices\n\nPick one\n\n- A\n\n- B\n```", ok: true, prompt: "Pick one", labels: []string{"A", "B"}},
		{name: "not last", text: "```choices\nPick one\n- A\n```\nmore text"},
		{name: "duplicate", text: "```choices\nFirst\n- A\n```\n```choices\nSecond\n- B\n```"},
		{name: "unclosed", text: "```choices\nPick one\n- A"},
		{name: "quoted", text: "> ```choices\n> Pick one\n> - A\n> ```"},
		{name: "indented code", text: "    ```choices\n    Pick one\n    - A\n    ```"},
		{name: "in a list", text: "- item\n  ```choices\n  Pick one\n  - A\n  ```"},
		{name: "malformed label", text: "```choices\nPick one\n* A\n```"},
		{name: "empty label", text: "```choices\nPick one\n- \n```"},
		{name: "prose line", text: "```choices\nPick one\n- A\nand more\n```"},
		{name: "no prompt", text: "```choices\n```"},
		{name: "other info string", text: "```choice\nPick one\n- A\n```"},
		{name: "info string with extra words", text: "```choices now\nPick one\n- A\n```"},
		{name: "a GFM checklist", text: "- [ ] Signed build\n- [ ] Nightly"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, ok := ParseChoices(tc.text)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tc.ok, c)
			}
			if !ok {
				return
			}
			if c.Prompt != tc.prompt || !slices.Equal(c.Labels, tc.labels) || c.Context != tc.context {
				t.Fatalf("got %+v, want prompt %q labels %q context %q", c, tc.prompt, tc.labels, tc.context)
			}
		})
	}
}

func TestChoiceQuestionAndOutcome(t *testing.T) {
	question := "```choices\nWhich?\n- A\n```"
	outcome := "```choices:ack\nm:PyqcHntNTg-aayyNHl96kA\n```"
	if choices, ok := ParseChoices(outcome + "\n\n" + question); !ok || choices.Context != outcome || choices.Prompt != "Which?" || !slices.Equal(choices.Labels, []string{"A"}) {
		t.Fatalf("final question = %+v, recognized = %t", choices, ok)
	}
	if _, ok := ParseChoices(question + "\n\n" + outcome); ok {
		t.Fatal("question followed by an outcome was recognized")
	}
}
