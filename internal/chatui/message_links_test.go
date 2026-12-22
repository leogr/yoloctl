package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// linkRoom is previewRoom with the host's link actions on, as the host chat
// view always has them.
func linkRoom(t *testing.T, text string) *Model {
	t.Helper()
	m, _, _ := filterModel(t)
	m.opts.LinkActions = true
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	arrive(m, refTarget, "mq", "qa", "plan ready: tests pass and the smoke is green")
	arrive(m, "t1", "mo", "opus", text)
	m.View()
	return m
}

// fix-markdown-rendering-all §1/§4: an explicit link whose label is its own
// canonical reference shows the reference once (or its one preview), with
// exactly the author's outer parentheses; its click shows the message.
func TestMessageLinkShowsOnce(t *testing.T) {
	m := linkRoom(t, "see (["+sharedMissing+"]("+sharedMissing+")) now")
	dl := lineOf(m, "t1", 0)
	if dl.Text != "see ("+sharedMissing+") now" {
		t.Fatalf("an unloaded target shows its token once: %q", dl.Text)
	}
	if n := refTokenCount([]displayLine{dl}); n != 1 {
		t.Fatalf("%d reference targets, want 1", n)
	}
	m = linkRoom(t, "see (["+sharedTarget+"]("+sharedTarget+")) now")
	dl = lineOf(m, "t1", 0)
	label := "↗ qa: plan ready: tests pass a…"
	if dl.Text != "see ("+label+") now" {
		t.Fatalf("a loaded target shows one preview: %q", dl.Text)
	}
	cells := targetCells(m, actRef, refTarget)
	if len(cells) != 1 {
		t.Fatalf("targets %v, want one", cells)
	}
	clickCell(m, [2]int{cells[0][0] + 2, cells[0][1]})
	if msg := m.selectedMessage(); msg == nil || msg.ID != refTarget {
		t.Fatalf("the link shows its message: %+v", msg)
	}
}

// A descriptive label stays text; only the target in parentheses acts and
// previews. A label that only resembles another reference stays inert.
func TestMessageLinkDescriptiveAndAliased(t *testing.T) {
	m := linkRoom(t, "read [the plan]("+sharedTarget+") first")
	dl := lineOf(m, "t1", 0)
	if dl.Text != "read the plan (↗ qa: plan ready: tests pass a…) first" {
		t.Fatalf("descriptive: %q", dl.Text)
	}
	for _, p := range dl.Pieces {
		if p.Act.Kind != markdownview.IntentNone && strings.Contains("the plan", dl.Text[p.Start:p.End]) && p.End <= len("read the plan") {
			t.Fatalf("the label acts: %+v", p)
		}
	}
	m = linkRoom(t, "read ["+sharedMissing+"]("+sharedTarget+") first")
	dl = lineOf(m, "t1", 0)
	if dl.Text != "read "+sharedMissing+" ("+sharedTarget+") first" {
		t.Fatalf("aliased: %q", dl.Text)
	}
	for _, p := range dl.Pieces {
		if p.Act.Kind != markdownview.IntentNone || p.Act.Value != "" {
			t.Fatalf("an aliased link acts: %q %+v", dl.Text[p.Start:p.End], p.Act)
		}
	}
}

// Two adjacent uses of one reference are two previews, and copy keeps each
// token; Quote keeps the original Markdown.
func TestMessageLinkAdjacentUses(t *testing.T) {
	link := "[" + sharedTarget + "](" + sharedTarget + ")"
	m := linkRoom(t, link+link)
	dl := lineOf(m, "t1", 0)
	label := "↗ qa: plan ready: tests pass a…"
	if dl.Text != label+label {
		t.Fatalf("two previews: %q", dl.Text)
	}
	if got := dl.CopyText(0, len(dl.Text)); got != sharedTarget+sharedTarget {
		t.Fatalf("copy keeps both tokens: %q", got)
	}
	highlight(m, "t1", 0, 0, 0, len(dl.Text))
	_ = m.SetDraft("")
	m.quoteSelection()
	if m.Draft() != "> "+link+link+"\n\n" {
		t.Fatalf("Quote keeps the links: %q (%q)", m.Draft(), m.notice)
	}
}

// chat's reference action is markdownview's message intent.
func TestMessageIntentIsChatReference(t *testing.T) {
	if actRef != markdownview.IntentMessage {
		t.Fatalf("actRef %d, IntentMessage %d", actRef, markdownview.IntentMessage)
	}
}
