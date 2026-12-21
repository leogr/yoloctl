package chatui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestResumedMarkdownReplyPreview(t *testing.T) {
	m, _ := yourCallModel(t)
	// The reported parent names a question we do not hold. Its reply target
	// differs from the question in its outcome fence. No verified mark.
	const raw = "```choices:recorded\nm:Fb2o_RZhRqyaVPlG9dX9iA\nNo, wait for the full re-signed plan\n```\n@dev-co Hold all five slices until leogr approves the re-signed plan."
	reply(m, "parent", "sol", "sol", "unrelated", raw, t0)
	reply(m, "child", "human", "human", "parent", "ok ma spicciati e discutiamo su #team-skill ", t0.Add(time.Minute))
	if got := view(m); !strings.Contains(got, "sol: No, wait for the full re-signed plan") {
		t.Errorf("unverified reply preview:\n%s", got)
	}
	// A confirmed outcome in this channel uses the verified transcript mark.
	arriveIn(m, "#space", "q", "sol", "sol", question("human", "Which plan?"), t0.Add(2*time.Minute))
	reply(m, "o", "sol", "sol", "q", "```choices:recorded\n"+refFor("q")+"\nNo, wait for the full re-signed plan\n```", t0.Add(3*time.Minute))
	reply(m, "r", "sol", "sol", "o", "ok", t0.Add(4*time.Minute))
	if got := view(m); !strings.Contains(got, "sol: ✓ No, wait for the full re-signed plan") {
		t.Errorf("verified reply preview:\n%s", got)
	}
	for _, tc := range []struct{ raw, want string }{
		{"see **[Team instructions](https://example.org/a)** for `#dev`", "see Team instructions for #dev"},
		{"```go\nfmt.Println(\"hello\")\n```", `fmt.Println("hello")`},
	} {
		msg := Message{ID: "parent", Account: "sol", Nick: "sol", Text: tc.raw}
		var s strings.Builder
		for _, run := range m.replyLabel(&msg, "↳ ", spaceview.Style{}, action{Kind: actReply, Value: msg.ID}) {
			s.WriteString(run.Text)
			if run.Act != (action{Kind: actReply, Value: msg.ID}) {
				t.Errorf("reply action changed: %+v", run.Act)
			}
		}
		if want := "↳ sol: " + tc.want; s.String() != want {
			t.Errorf("reply summary %q, want %q", s.String(), want)
		}
	}
}

func TestResumedMarkdownChannelLink(t *testing.T) {
	for _, tc := range []struct {
		name, membership     string
		source, joined, join bool
	}{
		{"#other", "joined", false, true, false},
		{"#build", "", false, false, true},
		{"#other", "unknown", false, false, false},
		{"#other", "joined", true, false, false},
		{"#absent", "", false, false, false},
	} {
		m, _, actions, _ := selectionModel(t)
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
		if tc.membership == "unknown" {
			m.Update(MembershipMsg{Channel: tc.name, State: "unknown"})
		}
		m.source = tc.source
		m.Update(IncomingMsg{Message: Message{ID: "c1", Account: "mo", Nick: "opus", Text: "go to " + tc.name}})
		m.View()
		x, y := cellOf(t, m, "server:c1", 0, len("go to ")+1)
		clickAt(m, x, y)
		if (m.name == tc.name) != tc.joined || (len(*actions) == 1 && (*actions)[0].Kind == "join" && (*actions)[0].Channel == tc.name) != tc.join || !tc.join && len(*actions) != 0 {
			t.Errorf("%+v: current %s, actions %+v", tc, m.name, *actions)
		}
	}
}

func TestResumedMarkdownExplicitMessageReference(t *testing.T) {
	const ref = "m:GMImYHqGQeG3tFgyArx1UA"
	id, ok := refID(ref)
	if !ok {
		t.Fatal("fixture reference is invalid")
	}
	m, _ := readyModel()
	m.opts.LinkActions = true
	raw := "leogr: hurry ([" + ref + "](" + ref + ")); all five slices wait"
	m.Update(IncomingMsg{Message: Message{ID: "r1", Nick: "opus", Text: raw}})
	m.View()
	dl := lineOf(m, "r1", 0)
	want := "leogr: hurry (" + ref + "); all five slices wait"
	if dl.Text != want {
		t.Errorf("shown %q, want %q", dl.Text, want)
	}
	var actionText strings.Builder
	for _, p := range dl.Pieces {
		if p.Act.Kind == actRef && p.Act.Value == id {
			actionText.WriteString(dl.Text[p.Start:p.End])
		}
	}
	if actionText.String() != ref {
		t.Errorf("reference action text %q, want %q; pieces %+v", actionText.String(), ref, dl.Pieces)
	}
}

func TestResumedMarkdownLinkInEmphasis(t *testing.T) {
	const label = "Team instructions: stable vs changing"
	for _, dest := range []string{"https://claude.ai/artifact/WgngYdWAZGsidDb5w2eTaR", "https://example.org/a_(b)"} {
		m, _ := readyModel()
		m.opts.LinkActions = true
		raw := "**[" + label + "](" + dest + ")**"
		m.Update(IncomingMsg{Message: Message{ID: "e1", Nick: "opus", Text: raw}})
		m.View()
		dl := lineOf(m, "e1", 0)
		if dl.Text != label {
			t.Errorf("shown %q, want %q", dl.Text, label)
		}
		var actionText strings.Builder
		for _, p := range dl.Pieces {
			if p.Act == (action{Kind: actLink, Value: dest}) && p.Style.Bold && p.Style.Underline {
				actionText.WriteString(dl.Text[p.Start:p.End])
			}
		}
		if actionText.String() != label {
			t.Errorf("bold target %q, want %q (%s)", actionText.String(), label, dest)
		}
	}
}

func TestResumedMarkdownExplicitTargetsStayIntact(t *testing.T) {
	m, _, _, _ := selectionModel(t)
	m.opts.LinkActions = true
	const dest = "https://example.org/actual"
	for _, label := range []string{"#other", "@opus", sharedTarget, "https://different.example/"} {
		raw := "**[" + label + "](" + dest + ")**"
		m.Update(IncomingMsg{Message: Message{ID: label, Nick: "opus", Text: raw}})
		m.View()
		dl := lineOf(m, label, 0)
		if dl.Text != label {
			t.Errorf("label %q shown as %q", label, dl.Text)
		}
		for _, p := range dl.Pieces {
			if p.Act.Kind != actLink || p.Act.Value != dest {
				t.Errorf("label %q took action %+v", label, p.Act)
			}
		}
	}
	// The raw source contains a control that would otherwise be stripped
	// into a valid shared reference. It must remain inert.
	bad := sharedTarget[:8] + "\x07" + sharedTarget[8:]
	m.Update(IncomingMsg{Message: Message{ID: "bad-ref", Nick: "opus", Text: "[" + sharedTarget + "](" + bad + ")"}})
	m.View()
	for _, p := range lineOf(m, "bad-ref", 0).Pieces {
		if p.Act.Kind == actRef {
			t.Fatalf("sanitized destination became a reference: %+v", p.Act)
		}
	}
	m.Update(IncomingMsg{Message: Message{ID: "bad-label", Nick: "opus", Text: "[" + bad + "](" + sharedTarget + ")"}})
	m.View()
	for _, p := range lineOf(m, "bad-label", 0).Pieces {
		if p.Act.Kind == actRef {
			t.Fatalf("sanitized label became a reference: %+v", p.Act)
		}
	}
}

// A canonical reference in Markdown is a message action even with shared-root
// search enabled. The same bytes in a literal Show operand remain a file path.
func TestResumedMarkdownReferenceAndLiteralFilePolicy(t *testing.T) {
	raw := "[" + sharedTarget + "](" + sharedTarget + ")"
	m, _, _ := chatFileSearchFixture(t, raw)
	key := messageKey(m.messages[0])
	if got := m.linkPolicy(key, raw)(sharedTarget); got.Kind != actRef || got.Value != refTarget {
		t.Fatalf("Markdown reference: %+v", got)
	}
	if got := m.showLinkPolicy(key, raw)(sharedTarget); got.Kind != markdownview.IntentNone || got.Value != sharedTarget {
		t.Fatalf("literal pending file: %+v", got)
	}
	m.fileSearches[linkCacheKey{m.name, key, raw}] = map[filelink.Input]filelink.SearchResult{
		{Value: sharedTarget, Literal: true}: {Matches: []filelink.Target{{Mode: "vm", Space: "trial", Root: "/p", Path: "/p/" + sharedTarget}}},
	}
	if got := m.showLinkPolicy(key, raw)(sharedTarget); got.Kind != markdownview.IntentLocalFile || got.Value != sharedTarget {
		t.Fatalf("literal admitted file: %+v", got)
	}
	if got := m.linkPolicy(key, raw)(sharedTarget); got.Kind != actRef || got.Value != refTarget {
		t.Fatalf("Markdown reference after literal admission: %+v", got)
	}
}

func TestResumedMarkdownReferenceLabelAndOccurrences(t *testing.T) {
	m, _ := readyModel()
	m.opts.LinkActions = true
	for _, tc := range []struct {
		raw, shown string
		count      int
	}{
		{"[" + sharedTarget + "](" + sharedTarget + ")[" + sharedTarget + "](" + sharedTarget + ")", sharedTarget + sharedTarget, 2},
		{"[review](" + sharedTarget + ")", "review (" + sharedTarget + ")", 1},
		{"[" + sharedMissing + "](" + sharedTarget + ")", sharedMissing + " (" + sharedTarget + ")", 0},
		{"[ " + sharedTarget + " ](" + sharedTarget + ")", " " + sharedTarget + "  (" + sharedTarget + ")", 0},
		{"[review](m:invalid)", "review (m:invalid)", 0},
	} {
		m.Update(IncomingMsg{Message: Message{ID: tc.raw, Nick: "opus", Text: tc.raw}})
		m.View()
		dl := lineOf(m, tc.raw, 0)
		if dl.Text != tc.shown {
			t.Errorf("%q: shown %q want %q", tc.raw, dl.Text, tc.shown)
		}
		var count int
		eachRefToken([]displayLine{dl}, func(_ int, row displayLine, p piece, lo, hi int) {
			count++
			if p.Act.Value != refTarget || row.Text[lo:hi] != sharedTarget {
				t.Errorf("%q: wrong reference target %+v %q", tc.raw, p.Act, row.Text[lo:hi])
			}
		})
		if count != tc.count {
			t.Errorf("%q: %d reference occurrences, want %d", tc.raw, count, tc.count)
		}
		for _, p := range dl.Pieces {
			if p.Act.Kind == markdownview.IntentNone && p.Act.Value != "" {
				t.Errorf("%q: message URI became a pending file: %+v", tc.raw, p.Act)
			}
		}
	}
}
