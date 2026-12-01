package markdownview

import (
	"os"
	"strings"
	"testing"
)

// exampleRef is a valid shared reference (16 bytes, base64url).
const exampleRef = "m:PyqcHntNTg-aayyNHl96kA"

func TestParseStatusRecognizesOnlyTheFinalTopLevelMark(t *testing.T) {
	const reason = "Fixed in 57446f49, the gate passed."
	const r = exampleRef
	done := reason + "\n\n```status\ndone " + r + "\n```"
	for _, tc := range []struct {
		name    string
		text    string
		ok      bool
		outcome string
		context string
	}{
		{name: "done with a reason", text: done, ok: true, outcome: StatusDone, context: reason},
		{name: "dismissed alone", text: "```status\ndismissed " + r + "\n```", ok: true, outcome: StatusDismissed},
		{name: "trailing blank lines", text: done + "\n\n", ok: true, outcome: StatusDone, context: reason},
		{name: "CRLF", text: strings.ReplaceAll(done, "\n", "\r\n"), ok: true, outcome: StatusDone, context: reason},
		{name: "indented three spaces", text: "ok\n   ```status\n   done " + r + "\n   ```", ok: true, outcome: StatusDone, context: "ok"},
		{name: "blank lines and spaces inside", text: "```status\n\n  done   " + r + "  \n\n```", ok: true, outcome: StatusDone},
		{name: "tilde fence", text: "~~~status\ndone " + r + "\n~~~", ok: true, outcome: StatusDone},
		{name: "trailing comment", text: done + "\n<!-- note -->", ok: true, outcome: StatusDone, context: reason},
		{name: "no reference", text: "```status\ndone\n```"},
		{name: "a malformed reference", text: "```status\ndone m:short\n```"},
		{name: "a reference with padding", text: "```status\ndone " + r + "==\n```"},
		{name: "a reference in another alphabet", text: "```status\ndone m:PyqcHntNTg+aayyNHl96kA\n```"},
		{name: "a msgid instead of m:", text: "```status\ndone msgid:3f2a9c1e-7b4d-4e0f-9a6b-2c8d1e5f7a90\n```"},
		{name: "reference first", text: "```status\n" + r + " done\n```"},
		{name: "two references", text: "```status\ndone " + r + " " + r + "\n```"},
		{name: "indented four spaces (code)", text: "    ```status\n    done " + r + "\n    ```"},
		{name: "in a list", text: "- item\n  ```status\n  done " + r + "\n  ```"},
		{name: "quoted", text: "> ```status\n> done " + r + "\n> ```"},
		{name: "second status fence", text: "```status\ndone " + r + "\n```\n```status\ndismissed " + r + "\n```"},
		{name: "a block after it", text: done + "\n\nmore text"},
		{name: "a rule after it", text: done + "\n\n---"},
		{name: "unknown word", text: "```status\nfixed " + r + "\n```"},
		{name: "capitalised", text: "```status\nDone " + r + "\n```"},
		{name: "two lines", text: "```status\ndone " + r + "\ndismissed " + r + "\n```"},
		{name: "empty fence", text: "```status\n```"},
		{name: "unclosed", text: "```status\ndone " + r},
		{name: "other info string", text: "```statuses\ndone " + r + "\n```"},
		{name: "info string with extra words", text: "```status done\ndone " + r + "\n```"},
		{name: "with a choices fence before it", text: "```choices\nPick one\n- A\n```\n\n```status\ndone " + r + "\n```"},
		{name: "a choices question", text: "```choices\nstatus?\n- done\n```"},
		{name: "plain word in prose", text: "status: done " + r},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, ok := ParseStatus(tc.text)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tc.ok, st)
			}
			if ok && (st.Outcome != tc.outcome || st.Context != tc.context || st.Ref != r) {
				t.Fatalf("got %+v, want outcome %q context %q ref %q", st, tc.outcome, tc.context, r)
			}
		})
	}
}

// A close mark is never a quick-reply question, and a question is never a
// close mark, whatever the mix.
func TestStatusAndChoicesNeverBothMatch(t *testing.T) {
	for _, text := range []string{
		"```status\ndone " + exampleRef + "\n```",
		"```choices\nPick one\n- A\n```",
		"```choices\nPick one\n- A\n```\n\n```status\ndone " + exampleRef + "\n```",
		"```status\ndone " + exampleRef + "\n```\n\n```choices\nPick one\n- A\n```",
	} {
		_, status := ParseStatus(text)
		_, choices := ParseChoices(text)
		if status && choices {
			t.Fatalf("both matched %q", text)
		}
	}
}

// S1 adds recognition only: a close mark still renders as an ordinary fenced
// code block, its word visible, as any other info string does.
func TestStatusMarkStillRendersAsCode(t *testing.T) {
	mark := Parse("Fixed.\n\n```status\ndone "+exampleRef+"\n```", ParseOptions{}).Lines
	other := Parse("Fixed.\n\n```other\ndone "+exampleRef+"\n```", ParseOptions{}).Lines
	if len(mark) != len(other) {
		t.Fatalf("lines %d, want %d", len(mark), len(other))
	}
	for i := range mark {
		a, b := mark[i], other[i]
		if a.Fence == FenceOpen {
			a.Text, b.Text = "", ""
		}
		a.Block, b.Block = "", ""
		if a.Text != b.Text || a.Fence != b.Fence || a.Decor != b.Decor || a.Hidden != b.Hidden {
			t.Fatalf("line %d differs: %+v vs %+v", i, mark[i], other[i])
		}
	}
}

// The team skill's close example is a close mark: the skill cannot teach a
// form the chat does not recognise.
func TestTeamSkillCloseExampleIsAMark(t *testing.T) {
	raw, err := os.ReadFile("../../assets/team/yolo-team/references/chat.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "## Closing a question")
	if start < 0 {
		t.Fatal("no Closing a question section")
	}
	section := text[start:]
	open := strings.Index(section, "````markdown\n")
	end := strings.Index(section[open+len("````markdown\n"):], "\n````")
	if open < 0 || end < 0 {
		t.Fatal("no example block in the section")
	}
	example := section[open+len("````markdown\n") : open+len("````markdown\n")+end]
	if st, ok := ParseStatus(example); !ok || st.Outcome != StatusDone || st.Context == "" || st.Ref == "" {
		t.Fatalf("the skill's example is not a close mark with a reason: %+v %v\n%s", st, ok, example)
	}
}
