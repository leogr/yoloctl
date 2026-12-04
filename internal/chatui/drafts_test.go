package chatui

import (
	"maps"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// memoryDraftStore simulates the host's private per-room draft file across
// chat view close and reopen.
type memoryDraftStore struct {
	drafts map[string]Draft
}

func newMemoryDraftStore() *memoryDraftStore {
	return &memoryDraftStore{drafts: map[string]Draft{}}
}

func (s *memoryDraftStore) options(scope string) DraftOptions {
	snap := map[string]Draft{}
	maps.Copy(snap, s.drafts)
	return DraftOptions{
		Scope:  scope,
		Drafts: snap,
		Save: func(channel string, draft Draft) tea.Cmd {
			key := strings.ToLower(channel)
			if draft.Text == "" {
				delete(s.drafts, key)
			} else {
				s.drafts[key] = draft
			}
			return nil
		},
	}
}

func typeDraftText(m *Model, s string) {
	for _, r := range s {
		_, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func openChatForDraftTest(store *memoryDraftStore, sent *[]Outgoing) *Model {
	m := New(Options{
		Space:   "dev",
		RoomID:  "room-1",
		Channel: "#space",
		Nick:    "leogr",
		Account: "acct-1",
		Drafts:  store.options("room-1\x00acct-1"),
		Send: func(o Outgoing) tea.Cmd {
			if sent != nil {
				*sent = append(*sent, o)
			}
			return nil
		},
	})
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	_, _ = m.Update(ConnectionMsg{Connected: true})
	_, _ = m.Update(CatalogMsg{
		Channels: []ChannelInfo{
			{Name: "#space"},
			{Name: "#dev"},
		},
	})
	_, _ = m.Update(MembershipMsg{Channel: "#space", State: "joined"})
	_, _ = m.Update(MembershipMsg{Channel: "#dev", State: "joined"})
	return m
}

// Closing and reopening chat restores an unsent draft in the rendered composer
// without sending anything.
func TestChatDraftRestoresAfterCloseAndReopen(t *testing.T) {
	store := newMemoryDraftStore()
	var sent []Outgoing

	m1 := openChatForDraftTest(store, &sent)
	typeDraftText(m1, "check the release notes")
	if got := m1.Draft(); got != "check the release notes" {
		t.Fatalf("draft = %q", got)
	}
	if len(sent) != 0 {
		t.Fatalf("nothing should be sent: %v", sent)
	}
	if store.drafts["#space"].Text != "check the release notes" {
		t.Fatalf("store did not persist draft: %+v", store.drafts)
	}

	// Reopen a fresh chat view from the same private store.
	m2 := openChatForDraftTest(store, &sent)
	rendered := ansi.Strip(m2.View().Content)
	if m2.Draft() != "check the release notes" || !strings.Contains(rendered, "check the release notes") {
		t.Fatalf("reopened view did not render restored draft (draft=%q):\n%s", m2.Draft(), rendered)
	}
	if len(sent) != 0 {
		t.Fatalf("restoring a draft must never send: %v", sent)
	}
}

// Emptying the composer or confirming a send clears the remembered draft so a
// reopened view starts with an empty composer.
func TestChatDraftClearsOnEmptyOrConfirmedSend(t *testing.T) {
	t.Run("emptied", func(t *testing.T) {
		store := newMemoryDraftStore()
		m1 := openChatForDraftTest(store, nil)
		typeDraftText(m1, "abc")
		if store.drafts["#space"].Text != "abc" {
			t.Fatalf("expected persisted draft, got %+v", store.drafts)
		}
		for range 3 {
			_, _ = m1.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
		}
		if len(store.drafts) != 0 {
			t.Fatalf("emptying composer should clear store, got %+v", store.drafts)
		}
		m2 := openChatForDraftTest(store, nil)
		rendered := ansi.Strip(m2.View().Content)
		if m2.Draft() != "" || strings.Contains(rendered, "abc") {
			t.Fatalf("reopened composer should be empty (draft=%q):\n%s", m2.Draft(), rendered)
		}
	})

	t.Run("confirmed_send", func(t *testing.T) {
		store := newMemoryDraftStore()
		var sent []Outgoing
		m1 := openChatForDraftTest(store, &sent)
		typeDraftText(m1, "ship it")
		_, _ = m1.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if len(sent) != 1 {
			t.Fatalf("expected 1 outgoing send, got %d", len(sent))
		}
		// Before confirmation, the draft stays saved (protects against failure/close).
		if store.drafts["#space"].Text != "ship it" {
			t.Fatalf("draft should remain until send is confirmed: %+v", store.drafts)
		}
		_, _ = m1.Update(DeliveryMsg{ID: sent[0].ID, Channel: "#space", MessageID: "m:1", State: Confirmed})
		if len(store.drafts) != 0 {
			t.Fatalf("confirmed send should clear stored draft, got %+v", store.drafts)
		}
		m2 := openChatForDraftTest(store, nil)
		rendered := ansi.Strip(m2.View().Content)
		if m2.Draft() != "" || strings.Contains(rendered, "ship it") {
			t.Fatalf("reopened composer should be empty after send (draft=%q):\n%s", m2.Draft(), rendered)
		}
	})
}

// Two channels keep separate drafts across close and reopen; sending in one
// channel clears only that channel's draft.
func TestChatDraftPreservesTwoChannelsSeparately(t *testing.T) {
	store := newMemoryDraftStore()
	var sent []Outgoing

	m1 := openChatForDraftTest(store, &sent)
	typeDraftText(m1, "space draft one")
	m1.switchTo("#dev")
	typeDraftText(m1, "dev draft two")
	if store.drafts["#space"].Text != "space draft one" || store.drafts["#dev"].Text != "dev draft two" {
		t.Fatalf("expected both channel drafts stored, got %+v", store.drafts)
	}

	// Reopen: #space shows its draft, switching to #dev shows #dev's draft.
	m2 := openChatForDraftTest(store, &sent)
	spaceView := ansi.Strip(m2.View().Content)
	if m2.Draft() != "space draft one" || !strings.Contains(spaceView, "space draft one") || strings.Contains(spaceView, "dev draft two") {
		t.Fatalf("#space did not render its own draft:\n%s", spaceView)
	}
	m2.switchTo("#dev")
	devView := ansi.Strip(m2.View().Content)
	if m2.Draft() != "dev draft two" || !strings.Contains(devView, "dev draft two") || strings.Contains(devView, "space draft one") {
		t.Fatalf("#dev did not render its own draft:\n%s", devView)
	}

	// Send #space's draft and reopen: #space is empty, #dev keeps its draft.
	m2.switchTo("#space")
	_, _ = m2.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(sent) != 1 {
		t.Fatalf("expected 1 send, got %d", len(sent))
	}
	_, _ = m2.Update(DeliveryMsg{ID: sent[0].ID, Channel: "#space", MessageID: "m:2", State: Confirmed})

	m3 := openChatForDraftTest(store, &sent)
	if m3.Draft() != "" {
		t.Fatalf("#space should be empty after send, got %q", m3.Draft())
	}
	m3.switchTo("#dev")
	if m3.Draft() != "dev draft two" {
		t.Fatalf("#dev should retain its draft, got %q", m3.Draft())
	}
}

// Staged image placeholders are in-memory only and stripped from the persisted
// text while surrounding typed text is preserved.
func TestChatDraftStripsInMemoryImageFold(t *testing.T) {
	e := &editor{limit: DefaultMessageBytes}
	e.text = "before [Image #1] after"
	e.folds = []fold{{start: 7, end: 17, n: 1, img: &draftImage{}}}
	if got := saveableDraft(e); got != "before  after" {
		t.Fatalf("saveableDraft = %q, want %q", got, "before  after")
	}
}

func TestRememberedDraftsStayWithRoomAndAccount(t *testing.T) {
	for _, tc := range []struct{ name, room, account string }{{"same room different account", "room-1", "account-2"}, {"replacement room", "room-2", "acct-1"}} {
		t.Run(tc.name, func(t *testing.T) {
			previous, next := newMemoryDraftStore(), newMemoryDraftStore()
			m := openChatForDraftTest(previous, nil)
			typeDraftText(m, "original composer")
			m.switchTo("#dev")
			typeDraftText(m, "old second channel")
			next.drafts["#dev"] = Draft{Text: "new account draft"}
			m.replyTo, m.literalFor = "old-question", "old-question"
			m.imageRead = &imageRead{}
			old := previous.options("room-1\x00acct-1")
			_, _ = m.Update(SessionMsg{RoomID: "room-1", Account: "acct-1", Drafts: &old})
			if m.Draft() != "old second channel" || m.replyTo != "old-question" {
				t.Fatal("same-scope reconnect lost composer state")
			}
			o := next.options(tc.room + "\x00" + tc.account)
			_, _ = m.Update(SessionMsg{RoomID: tc.room, Account: tc.account, Nick: "reader", Drafts: &o})
			_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			if previous.drafts["#space"].Text != "original composer" || previous.drafts["#dev"].Text != "old second channel" {
				t.Fatal("old scope lost its drafts")
			}
			if m.Draft() != "new account draft" || next.drafts["#space"] != (Draft{}) || next.drafts["#dev"].Text != "new account draft" || m.replyTo != "" || m.literalFor != "" || m.imageRead != nil {
				t.Fatalf("after reconnect composer=%q destination file=%v", m.Draft(), next.drafts)
			}
		})
	}
}

func TestRestoredDraftKeepsLiteralThreadedReply(t *testing.T) {
	for _, text := range []string{"Checking now", "/help"} {
		for _, reopen := range []bool{false, true} {
			name := text + "/same view"
			if reopen {
				name = text + "/reopen"
			}
			t.Run(name, func(t *testing.T) {
				store := newMemoryDraftStore()
				var outgoing []Outgoing
				m := openChatForDraftTest(store, &outgoing)
				msg := IncomingMsg{Message: Message{ID: "q1", Account: "sol", Nick: "sol", Text: nightlyQuestion}}
				m.Update(msg)
				clickChip(t, m, "Write a reply")
				typeDraftText(m, text)
				if store.drafts["#space"] != (Draft{Text: text, ReplyTo: "q1", Literal: true}) || m.replyTo != "q1" {
					t.Fatal("fixture did not prepare and store the reply")
				}
				if reopen {
					m = openChatForDraftTest(store, &outgoing)
					m.Update(msg)
					if m.Draft() != text || len(outgoing) != 0 {
						t.Fatal("wrong text or sent before Enter")
					}
				}
				press(m, tea.KeyEnter, 0)
				if len(outgoing) != 1 || outgoing[0].Text != text || outgoing[0].ReplyTo != "q1" {
					t.Fatalf("after Enter: outgoing=%+v help=%v", outgoing, m.overlay != nil)
				}
			})
		}
	}
}

// quits reports whether cmd, or a command batched in it, ends the program.
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	switch msg := cmd().(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		for _, c := range msg {
			if quits(c) {
				return true
			}
		}
	}
	return false
}

// A submitted /quit is a consumed command: chat exits, sends nothing and
// forgets only this channel's draft. A /quit that was never submitted is the
// person's draft and stays, like any other text.
func TestChatDraftSubmittedQuitIsConsumed(t *testing.T) {
	t.Run("submitted", func(t *testing.T) {
		store := newMemoryDraftStore()
		var sent []Outgoing
		m1 := openChatForDraftTest(store, &sent)
		m1.switchTo("#dev")
		typeDraftText(m1, "dev control")
		m1.switchTo("#space")
		typeDraftText(m1, "/quit")
		if store.drafts["#space"].Text != "/quit" {
			t.Fatalf("fixture: typed command not remembered yet: %+v", store.drafts)
		}
		_, cmd := m1.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if !quits(cmd) {
			t.Fatal("a submitted /quit did not quit")
		}
		if len(sent) != 0 {
			t.Fatalf("/quit was sent: %+v", sent)
		}
		if _, kept := store.drafts["#space"]; kept || store.drafts["#dev"].Text != "dev control" {
			t.Fatalf("stored drafts after /quit = %+v", store.drafts)
		}

		m2 := openChatForDraftTest(store, &sent)
		if got := ansi.Strip(m2.View().Content); m2.Draft() != "" || strings.Contains(got, "/quit") {
			t.Fatalf("reopened composer kept the command (draft=%q):\n%s", m2.Draft(), got)
		}
		typeDraftText(m2, "/quit")
		if m2.Draft() != "/quit" {
			t.Fatalf("typing /quit again gave %q", m2.Draft())
		}
		_, cmd = m2.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if !quits(cmd) || len(sent) != 0 {
			t.Fatalf("second /quit: quit=%v sent=%+v", quits(cmd), sent)
		}
		m3 := openChatForDraftTest(store, &sent)
		m3.switchTo("#dev")
		if m3.Draft() != "dev control" {
			t.Fatalf("other channel's draft = %q", m3.Draft())
		}
	})

	t.Run("not submitted", func(t *testing.T) {
		store := newMemoryDraftStore()
		var sent []Outgoing
		m1 := openChatForDraftTest(store, &sent)
		typeDraftText(m1, "/quit")
		m2 := openChatForDraftTest(store, &sent)
		if m2.Draft() != "/quit" || len(sent) != 0 {
			t.Fatalf("an unsubmitted /quit is a draft: draft=%q sent=%+v", m2.Draft(), sent)
		}
	})
}
