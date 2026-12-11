package chatui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestYourCallRendersTranscriptMarkdown(t *testing.T) {
	for _, width := range []int{40, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			m, host, _ := postedPictureModel(t)
			m.opts.Account = "mh"
			m.opts.Identities = map[string]Identity{"mh": {Nick: "human", Human: true}}
			m.rosterOpen = false
			context := "Review **the plan** with @human.\n\n" +
				"| Step | Result |\n| --- | --- |\n| Build | Ready |\n\n" +
				"~~~go\nfmt.Println(\"ok\")\n~~~\n\n" +
				"[release notes](https://example.com/notes)\n\n" +
				"![Pipeline](" + pictureLocator.String() + ")\n\n" +
				"Hidden: A\u2066B\u2069C\n\nEnd of context."
			text := context + "\n\n~~~choices\nShip it?\n- Yes\n- No\n~~~"
			arriveIn(m, pictureChannel, pictureRef, "sol", "sol", text, t0)

			// Read the transcript at the detail's actual text width.
			left := 1
			if width >= yourCallSplitWidth {
				left += yourCallListWidth + 1
			}
			inner := width - left
			m.switchTo(pictureChannel)
			m.Update(tea.WindowSizeMsg{Width: inner + bodyIndent + 1, Height: 40})
			want := questionBodyInFrame(t, m, bodyIndent, inner)
			rendered := strings.Join(want, "\n")
			for _, s := range []string{"Review the plan", "│", copyLabel, "release notes", "Pipeline [Show]", "A⟐B⟐C"} {
				if !strings.Contains(rendered, s) {
					t.Fatalf("transcript fixture did not render %q:\n%s", s, rendered)
				}
			}

			// Your call can display this question over a different channel.
			m.switchTo("#space")
			paste(m, "Keep my draft here")
			m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			m.openYourCall()
			if !m.yourCallDetailShown() {
				press(m, tea.KeyEnter, 0)
			}
			got := questionBodyInFrame(t, m, left, inner)
			if !slices.Equal(got, want) {
				t.Fatalf("detail body differs from transcript at width %d:\nwant:\n%s\ngot:\n%s",
					width, rendered, strings.Join(got, "\n"))
			}
			frame := view(m)
			end := strings.Index(frame, "End of context.")
			if end < 0 || !strings.Contains(frame[end:], "Ship it?") ||
				!strings.Contains(frame[end:], "Yes") || !strings.Contains(frame[end:], "Write a reply") {
				t.Fatalf("missing question and buttons after the body:\n%s", frame)
			}
			if m.name != "#space" || m.Draft() != "Keep my draft here" || len(host.requests) != 0 {
				t.Fatalf("drawing the question changed the channel or draft or requested a preview")
			}
		})
	}
}

func questionBodyInFrame(t *testing.T, m *Model, left, width int) []string {
	t.Helper()
	var body []string
	for _, line := range strings.Split(view(m), "\n") {
		line = strings.TrimRight(ansi.Cut(line, left, left+width), " ")
		if len(body) != 0 || strings.HasPrefix(line, "Review ") {
			body = append(body, line)
		}
		if line == "End of context." && len(body) > 0 {
			return body
		}
	}
	t.Fatalf("question body not visible:\n%s", view(m))
	return nil
}

func TestYourCallRendersShownPictureBeforeChoices(t *testing.T) {
	m, host, lookups := postedPictureModel(t)
	m.opts.Account = "mh"
	m.opts.Identities = map[string]Identity{"mh": {Nick: "human", Human: true}}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	arriveIn(m, "#space", pictureRef, "sol", "sol",
		"Review with @human.\n\n![Pipeline]("+pictureLocator.String()+")\n\n~~~choices\nShip it?\n- Yes\n- No\n~~~", t0)
	clickPostedPicture(t, m, 0)
	if len(*lookups) != 1 {
		t.Fatalf("transcript picture lookups = %v", *lookups)
	}
	m.Update(ReferenceLookupMsg{ID: (*lookups)[0].ID, Channel: pictureChannel, Message: picturePublication()})
	if len(host.requests) != 1 {
		t.Fatalf("transcript picture requests = %v", host.requests)
	}
	req := host.requests[0]
	m.Update(PreviewReadyMsg{Request: req.Request, Generation: req.Generation, Token: "shown", ID: 9, Cols: 3, Rows: 2})
	m.openYourCall()
	frame := view(m)
	caption := strings.Index(frame, "Pipeline")
	picture := strings.Index(frame, "\U0010EEEE")
	if caption < 0 || picture <= caption || !strings.Contains(frame[picture:], "Ship it?") ||
		!strings.Contains(frame[picture:], "Write a reply") || len(host.requests) != 1 {
		t.Fatalf("the open preview should follow its caption and precede the choices:\n%s", frame)
	}
}

func TestYourCallMapsCommandCardsAfterLeadingMention(t *testing.T) {
	for _, tc := range []struct {
		name, intro string
		mermaid     DiagramRenderer
	}{
		{"leading mention", "@human, please review.\n\n", nil},
		{"mention later", "Please review with @human.\n\n", nil},
		{"cleaned prefix with diagram renderer", "\r\n\x01@human, please review.\r\n\r\n", &fakeDiagrams{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := yourCallModel(t)
			m.opts.Mermaid = tc.mermaid
			const pinned = "follow --space trial -- /p/notes.md"
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				if f.Line != "follow /p/notes.md" {
					t.Fatalf("command admitted from different source bytes: %q", f.Line)
				}
				return markdownview.CommandCard{Line: pinned}, true
			}
			text := tc.intro + "~~~yoloctl\nfollow \x07/p/notes.md\n~~~\n\nAdmitted command:\n\n" +
				"~~~yoloctl\nfollow /p/notes.md\n~~~\n\n~~~choices\nShip it?\n- Yes\n- No\n~~~"
			arriveIn(m, "#space", "q", "sol", "sol", text, t0)
			assertCard := func(surface string) {
				t.Helper()
				got := view(m)
				before, after, found := strings.Cut(got, "Admitted command:")
				if !found || strings.Contains(before, pinned) || strings.Count(after, pinned) != 1 {
					t.Fatalf("%s did not draw exactly the one admitted command:\n%s", surface, got)
				}
			}
			assertCard("transcript")
			m.openYourCall()
			assertCard("Your call")
		})
	}
}

func TestYourCallDetailResolvesOutcomeInItsChannel(t *testing.T) {
	m, _ := yourCallModel(t)
	arriveIn(m, "#build", "old", "sol", "sol", question("human", "Old build?"), t0)
	arriveIn(m, "#build", "next", "sol", "sol",
		closeMarkText("recorded", refFor("old"))+"\n\n"+question("human", "New build?"), t0.Add(time.Minute))
	m.openYourCall()
	frame := view(m)
	if m.name != "#space" || !strings.Contains(frame, "✓ Recorded · Old build?") || !strings.Contains(frame, "New build?") {
		t.Fatalf("outcome in hidden channel detail:\n%s", frame)
	}
}
