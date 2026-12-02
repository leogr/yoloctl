package chatui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Work in progress shows as waiting: a spinner, not the info ›, and the
// message leaves when its work ends (fix-chat-status-progress-texts-waiting).

// requireSpinning checks both frames of the progress indicator in the view.
func requireSpinning(t *testing.T, m *Model, text string) {
	t.Helper()
	if m.notice != text || m.noticeLevel != levelWait {
		t.Fatalf("want %q waiting, got %q at level %d", text, m.notice, m.noticeLevel)
	}
	lead := " " + strings.Fields(text)[0]
	if out := view(m); !strings.Contains(out, statusSpinner[0]+lead) {
		t.Fatalf("%q is not drawn after its spinner:\n%s", text, out)
	}
	m.Update(statusTickMsg{gen: m.status.gen})
	if out := view(m); !strings.Contains(out, statusSpinner[1]+lead) {
		t.Fatalf("the spinner beside %q did not advance:\n%s", text, out)
	}
}

func requireGone(t *testing.T, m *Model, text string) {
	t.Helper()
	if m.notice == text || m.notice != "" && m.noticeLevel == levelWait || m.status.running {
		t.Fatalf("%q outlived its work: %q at level %d", text, m.notice, m.noticeLevel)
	}
}

func clickProgressAction(t *testing.T, m *Model, label string) tea.Cmd {
	t.Helper()
	x, y := screenCell(t, m, label)
	return click(m, x+1, y)
}

func TestProgressTypedJoinSpinsUntilItEnds(t *testing.T) {
	m, _, actions := channelModel(t)
	paste(m, "/join Ops")
	press(m, tea.KeyEnter, 0)
	requireSpinning(t, m, "Joining #ops…")
	m.Update(ControlMsg{ID: (*actions)[0].ID, Channel: "#ops", Kind: "join", State: "confirmed"})
	m.Update(MembershipMsg{Channel: "#ops", State: "joined", ID: (*actions)[0].ID})
	requireGone(t, m, "Joining #ops…")
	if m.name != "#ops" || m.notice != "" {
		t.Fatalf("the join ended with %q", m.notice)
	}
	// A refusal ends it too.
	paste(m, "/join Qa")
	press(m, tea.KeyEnter, 0)
	requireSpinning(t, m, "Joining #qa…")
	m.Update(ControlMsg{ID: (*actions)[1].ID, Channel: "#qa", Kind: "join", State: "refused"})
	requireGone(t, m, "Joining #qa…")
	if m.noticeLevel != levelError || !strings.HasPrefix(m.notice, "Joining #qa failed") {
		t.Fatalf("the refusal shows %q at level %d", m.notice, m.noticeLevel)
	}
}

func TestProgressPostedImageLookupSpinsUntilItEnds(t *testing.T) {
	m, _, lookups := postedPictureModel(t)
	addPictureReference(m, "![]("+pictureLocator.String()+")")
	clickPostedPicture(t, m, 0)
	requireSpinning(t, m, "Looking up posted image…")
	m.Update(ReferenceLookupMsg{ID: (*lookups)[0].ID, Channel: pictureChannel, Message: picturePublication()})
	requireGone(t, m, "Looking up posted image…")

	// An answer that shows nothing and says nothing (the picture's channel
	// was left meanwhile) still ends it.
	m2, _, lookups2 := postedPictureModel(t)
	addPictureReference(m2, "![]("+pictureLocator.String()+")")
	clickPostedPicture(t, m2, 0)
	requireSpinning(t, m2, "Looking up posted image…")
	m2.postedPictures.joined = nil // the source channel is no longer joined
	m2.Update(ReferenceLookupMsg{ID: (*lookups2)[0].ID, Channel: pictureChannel, Message: picturePublication()})
	requireGone(t, m2, "Looking up posted image…")

	// An observed leave retires the lookup before its reply arrives.
	m3, _, _ := postedPictureModel(t)
	addPictureReference(m3, "![]("+pictureLocator.String()+")")
	clickPostedPicture(t, m3, 0)
	requireSpinning(t, m3, "Looking up posted image…")
	m3.Update(MembershipMsg{Channel: pictureChannel, State: "left"})
	requireGone(t, m3, "Looking up posted image…")
}

func TestProgressReadingNewerSpinsUntilItEnds(t *testing.T) {
	m, requests := holeModel(t)
	live := m.views["#space"].win.live.messages[0]
	m.openYourCall()
	clickProgressAction(t, m, "Load newer messages")
	requireSpinning(t, m, "Reading newer messages in #space…")
	page(m, (*requests)[0], live)
	requireGone(t, m, "Reading newer messages in #space…")
	if m.notice != "Newer messages in #space read" {
		t.Fatalf("the scan ended with %q", m.notice)
	}

	// A question that left while its page was read says nothing more: the
	// spinner goes all the same.
	m2, requests2 := holeModel(t)
	m2.openYourCall()
	clickProgressAction(t, m2, "Load newer messages")
	requireSpinning(t, m2, "Reading newer messages in #space…")
	m2.views["#space"].messages = nil
	page(m2, (*requests2)[0], live)
	requireGone(t, m2, "Reading newer messages in #space…")
}

func TestProgressYourCallAttachSpinsUntilItEnds(t *testing.T) {
	m, _, attached, _ := outsideModel(t)
	cmd := clickProgressAction(t, m, "Attach to this session")
	requireSpinning(t, m, "Checking builder before attaching…")
	m.Update(cmd())
	requireSpinning(t, m, "Opening builder…")
	if len(*attached) != 1 {
		t.Fatalf("the check opened %d sessions", len(*attached))
	}
	m.Update(ActionResultMsg{Text: "Opened builder in a new tab"})
	requireGone(t, m, "Opening builder…")

	// A check that ends with no answer ends its message too.
	m2, _, _, _ := outsideModel(t)
	m2.opts.ResolveBox = func(string, string) tea.Cmd { return func() tea.Msg { return nil } }
	cmd2 := clickProgressAction(t, m2, "Attach to this session")
	requireSpinning(t, m2, "Checking builder before attaching…")
	m2.Update(cmd2())
	requireGone(t, m2, "Checking builder before attaching…")
}

func TestProgressYourCallRepeatedCheckSpinsUntilItEnds(t *testing.T) {
	m, _, _, _ := outsideModel(t)
	requests := 0
	m.opts.ResolveBox = func(string, string) tea.Cmd {
		requests++
		return func() tea.Msg { return nil }
	}
	cmd := clickProgressAction(t, m, "Attach to this session")
	clickProgressAction(t, m, "Attach to this session")
	const progress = "Still checking builder; try builder again when it finishes"
	requireSpinning(t, m, progress)
	if requests != 1 || cmd == nil {
		t.Fatalf("expected the original check only, got %d checks", requests)
	}
	m.Update(cmd())
	requireGone(t, m, progress)
}

func TestProgressParticipantRepeatedCheckEndsTheNewestWait(t *testing.T) {
	for _, tc := range []struct{ nick, account, progress string }{
		{"sol5", "msol5", "Still checking sol5…"},
		{"builder", "mbuilder", "Still checking sol5; try builder again when it finishes"},
	} {
		t.Run(tc.nick, func(t *testing.T) {
			m, _, _ := terminalModel(t)
			m.opts.Identities["mbuilder"] = Identity{Name: "builder", Nick: "builder", Box: true, Agent: "codex"}
			m.opts.ResolveAttach = func(string) tea.Cmd { return func() tea.Msg { return nil } }
			cmd := m.requestAttach("sol5", "msol5")
			if m.requestAttach(tc.nick, tc.account) != nil || cmd == nil {
				t.Fatal("expected the original check only")
			}
			m.Update(statusTickMsg{}) // settle the directly requested action
			requireSpinning(t, m, tc.progress)
			m.Update(cmd())
			requireGone(t, m, tc.progress)
		})
	}
}

// One Load newer messages for several questions says how many it reads,
// with the spinner, until the last scan ends.
func TestProgressReadingForSeveralQuestionsSpinsUntilItEnds(t *testing.T) {
	m, _ := yourCallModel(t)
	var asked []HistoryRequest
	m.opts.LoadWindow = func(r HistoryRequest) tea.Cmd { asked = append(asked, r); return nil }
	for i, prompt := range []string{"Ship it?", "Tag it?"} {
		arriveIn(m, "#space", fmt.Sprint("q", i), "sol", "sol", question("human", prompt), t0.Add(time.Duration(i)*time.Minute))
	}
	m.Update(ConnectionMsg{Connected: false})
	m.Update(ConnectionMsg{Connected: true})
	after := Message{ID: "n1", Channel: "#space", Account: "sol", Nick: "sol", Text: "after the gap", Time: t0.Add(time.Hour)}
	replay := after
	replay.Replay = true
	m.Update(IncomingMsg{Message: replay})
	m.openYourCall()
	clickProgressAction(t, m, "Load newer messages")
	requireSpinning(t, m, "Reading newer messages for 2 questions…")
	for i := 0; i < len(asked); i++ {
		page(m, asked[i], after)
	}
	requireGone(t, m, "Reading newer messages for 2 questions…")
	if len(asked) != 2 || m.notice != "Newer messages in #space read" {
		t.Fatalf("%d reads, then %q at level %d", len(asked), m.notice, m.noticeLevel)
	}
}

func TestReviewWaitOnlyForAnActiveTypedJoin(t *testing.T) {
	t.Run("local refusal keeps the reason", func(t *testing.T) {
		m, _, actions := channelModel(t)
		m.Update(MembershipMsg{Channel: "#build", State: "deleted"})
		paste(m, "/join #build")
		press(m, tea.KeyEnter, 0)
		if len(*actions) != 0 || m.pending != nil {
			t.Fatal("deleted channel started a join")
		}
		if m.noticeLevel != levelWarn || !strings.Contains(m.notice, "was deleted") || strings.Contains(view(m), "Joining #build…") {
			t.Fatalf("local refusal shows %q at level %v\n%s", m.notice, m.noticeLevel, view(m))
		}
	})

	for _, tc := range []struct {
		name, newer     string
		membershipFirst bool
	}{
		{name: "rejoin while reading the channel"},
		{name: "joined membership before receipt", membershipFirst: true},
		{name: "newer notice survives a rejoin", newer: "Copied the message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, actions := channelModel(t)
			alt(m, '2')
			m.Update(MembershipMsg{Channel: "#build", State: "left"})
			paste(m, "/join #build")
			press(m, tea.KeyEnter, 0)
			const progress = "Joining #build…"
			requireSpinning(t, m, progress)
			if len(*actions) != 1 {
				t.Fatalf("rejoin sent %v", *actions)
			}
			a := (*actions)[0]
			confirmed := ControlMsg{ID: a.ID, Channel: a.Channel, Kind: a.Kind, State: "confirmed"}
			joined := MembershipMsg{ID: a.ID, Channel: a.Channel, State: "joined"}
			if tc.membershipFirst {
				m.Update(joined)
				requireGone(t, m, progress)
				m.Update(confirmed)
			} else {
				m.Update(confirmed)
				if m.notice != progress || !m.status.running {
					t.Fatal("the receipt alone cleared progress before membership was joined")
				}
				if tc.newer != "" {
					m.Update(ActionResultMsg{Text: tc.newer})
				}
				m.Update(joined)
			}
			if m.name != "#build" || !m.canSend() || m.pending != nil || m.joinSwitch.id != "" {
				t.Fatal("confirmed join did not settle on #build")
			}
			requireGone(t, m, progress)
			if m.notice != tc.newer {
				t.Fatalf("after rejoin: got notice %q, want %q", m.notice, tc.newer)
			}
		})
	}
}
