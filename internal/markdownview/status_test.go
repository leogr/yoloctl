package markdownview

import (
	"strings"
	"testing"
)

func TestParseStatusRecognizesOnlyTheFinalTopLevelMark(t *testing.T) {
	const reason = "Fixed in 57446f49, the gate passed."
	done := reason + "\n\n```status\ndone\n```"
	for _, tc := range []struct {
		name    string
		text    string
		ok      bool
		outcome string
		context string
	}{
		{name: "done with a reason", text: done, ok: true, outcome: StatusDone, context: reason},
		{name: "dismissed alone", text: "```status\ndismissed\n```", ok: true, outcome: StatusDismissed},
		{name: "trailing blank lines", text: done + "\n\n", ok: true, outcome: StatusDone, context: reason},
		{name: "CRLF", text: strings.ReplaceAll(done, "\n", "\r\n"), ok: true, outcome: StatusDone, context: reason},
		{name: "indented three spaces", text: "ok\n   ```status\n   done\n   ```", ok: true, outcome: StatusDone, context: "ok"},
		{name: "blank lines and spaces inside", text: "```status\n\n  done  \n\n```", ok: true, outcome: StatusDone},
		{name: "tilde fence", text: "~~~status\ndone\n~~~", ok: true, outcome: StatusDone},
		{name: "trailing comment", text: done + "\n<!-- note -->", ok: true, outcome: StatusDone, context: reason},
		{name: "indented four spaces (code)", text: "    ```status\n    done\n    ```"},
		{name: "in a list", text: "- item\n  ```status\n  done\n  ```"},
		{name: "quoted", text: "> ```status\n> done\n> ```"},
		{name: "second status fence", text: "```status\ndone\n```\n```status\ndismissed\n```"},
		{name: "a block after it", text: done + "\n\nmore text"},
		{name: "a rule after it", text: done + "\n\n---"},
		{name: "unknown word", text: "```status\nfixed\n```"},
		{name: "capitalised", text: "```status\nDone\n```"},
		{name: "two words on a line", text: "```status\ndone now\n```"},
		{name: "two lines", text: "```status\ndone\ndismissed\n```"},
		{name: "empty fence", text: "```status\n```"},
		{name: "unclosed", text: "```status\ndone"},
		{name: "other info string", text: "```statuses\ndone\n```"},
		{name: "info string with extra words", text: "```status done\ndone\n```"},
		{name: "with a choices fence before it", text: "```choices\nPick one\n- A\n```\n\n```status\ndone\n```"},
		{name: "a choices question", text: "```choices\nstatus?\n- done\n```"},
		{name: "plain word in prose", text: "status: done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, ok := ParseStatus(tc.text)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tc.ok, st)
			}
			if ok && (st.Outcome != tc.outcome || st.Context != tc.context) {
				t.Fatalf("got %+v, want outcome %q context %q", st, tc.outcome, tc.context)
			}
		})
	}
}

// A close mark is never a quick-reply question, and a question is never a
// close mark, whatever the mix.
func TestStatusAndChoicesNeverBothMatch(t *testing.T) {
	for _, text := range []string{
		"```status\ndone\n```",
		"```choices\nPick one\n- A\n```",
		"```choices\nPick one\n- A\n```\n\n```status\ndone\n```",
		"```status\ndone\n```\n\n```choices\nPick one\n- A\n```",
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
	mark := Parse("Fixed.\n\n```status\ndone\n```", ParseOptions{}).Lines
	other := Parse("Fixed.\n\n```other\ndone\n```", ParseOptions{}).Lines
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
