package chatui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

var heldEnter = tea.KeyPressMsg{Code: tea.KeyEnter, IsRepeat: true}

// The person has an unfinished message in the composer and presses Enter in a
// dialog, a suggestion or on a message action a little too long. The key
// repeats never send the unfinished message; a fresh Enter sends it once.
func TestHeldEnterNeverSendsAnUnfinishedDraft(t *testing.T) {
	for name, tc := range map[string]struct {
		open  func(*testing.T, *Model)
		after func(*Model)
		text  string // "" when the draft is unchanged
	}{
		"help":   {open: func(_ *testing.T, m *Model) { m.openHelp() }},
		"filter": {open: func(_ *testing.T, m *Model) { press(m, 'f', tea.ModAlt) }},
		"reply action": {open: func(t *testing.T, m *Model) {
			press(m, tea.KeyUp, tea.ModAlt)
			if m.selectedMessage() == nil {
				t.Fatal("no message is selected")
			}
		}},
		"nickname saved": {
			open: func(_ *testing.T, m *Model) {
				m.opts.SaveNick = func(string) tea.Cmd { return nil }
				m.opts.Reconnect = func() tea.Cmd { return nil }
				m.openSettings()
				press(m, tea.KeyEnter, 0)
			},
			after: func(m *Model) {
				m.Update(NickSavedMsg{Nick: "human"})
				m.Update(ConnectionMsg{})
				m.Update(ConnectionMsg{Connected: true})
				m.Update(MembershipMsg{Channel: "#space", State: "joined"})
			},
		},
		"suggestion": {
			open: func(t *testing.T, m *Model) {
				m.Update(MembersMsg{Channel: "#space", Members: []Member{{Nick: "opus", Account: "mo"}}})
				for _, r := range " @op" {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				if m.suggest == nil {
					t.Fatal("no suggestion is offered")
				}
			},
			text: "an unfinished thought @opus ",
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, sends, _ := channelModel(t)
			m.Update(IncomingMsg{Message: Message{ID: "srv1", Channel: "#space", Account: "mo", Nick: "opus", Text: "hello"}})
			m.View()
			paste(m, "an unfinished thought")
			tc.open(t, m)
			press(m, tea.KeyEnter, 0)
			if tc.after != nil {
				tc.after(m)
			}
			if m.overlay != nil || m.suggest != nil {
				t.Fatal("Enter did not finish the dialog or the suggestion")
			}
			m.Update(heldEnter)
			m.Update(heldEnter)
			if len(*sends) != 0 {
				t.Fatalf("a held Enter sent the unfinished message %q", (*sends)[0].Text)
			}
			want := tc.text
			if want == "" {
				want = "an unfinished thought"
			}
			if m.Draft() != want {
				t.Fatalf("draft %q, want %q", m.Draft(), want)
			}
			press(m, tea.KeyEnter, 0)
			m.Update(heldEnter)
			if len(*sends) != 1 {
				t.Fatalf("a fresh Enter sent %d messages: %q", len(*sends), m.notice)
			}
		})
	}
}

// Attach on the card of a stopped box asks before it starts the box. The
// Enter that chose Attach does not also answer that question.
func TestHeldEnterDoesNotAnswerTheStartQuestion(t *testing.T) {
	m, _, _ := filterModel(t)
	attached := 0
	target := AttachTarget{Account: "mo", Box: "opus", State: "stopped"}
	m.opts.ResolveAttach = func(string) tea.Cmd { return func() tea.Msg { return AttachTargetMsg{Target: target} } }
	m.opts.Attach = func(AttachTarget) tea.Cmd { attached++; return nil }
	m.openCard("opus", "mo")
	lookup := press(m, tea.KeyEnter, 0)
	if lookup == nil {
		t.Fatal("Enter did not choose Attach")
	}
	m.Update(lookup())
	m.Update(heldEnter)
	if m.overlay == nil || m.overlay.kind != overlayConfirm || attached != 0 {
		t.Fatal("a held Enter answered whether to start the stopped box")
	}
	press(m, tea.KeyEnter, 0)
	if attached != 1 {
		t.Fatal("a fresh Enter did not start and attach the box")
	}
}

// Held keys that write text keep repeating: new lines in the composer, a
// paste, and Enter in the live screen under Act here.
func TestHeldEnterStillWritesNewLinesAndLiveInput(t *testing.T) {
	m, sends, _ := channelModel(t)
	for _, mod := range []tea.KeyMod{tea.ModShift, tea.ModAlt} {
		press(m, tea.KeyEnter, mod)
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: mod, IsRepeat: true})
	}
	m.Update(tea.PasteStartMsg{})
	m.Update(heldEnter)
	m.Update(tea.PasteEndMsg{})
	if m.Draft() != "\n\n\n\n\n" || len(*sends) != 0 {
		t.Fatalf("draft %q, %d sends", m.Draft(), len(*sends))
	}

	live, log := livePeekModel(t)
	live.yourCall.action = 0
	press(live, tea.KeyEnter, 0) // Act here
	press(live, tea.KeyEnter, 0)
	live.Update(heldEnter)
	if !live.acting || len(log.inputs) != 2 {
		t.Fatalf("the live screen got %d of 2 Enter presses", len(log.inputs))
	}
}
