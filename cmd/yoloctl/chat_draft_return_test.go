package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatdrafts"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
)

func TestDraftReturnsBeforeItsWriteFinishes(t *testing.T) {
	for _, scope := range []string{"account", "room"} {
		for _, edit := range []string{"append", "erase"} {
			t.Run(scope+"/"+edit, func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				t.Setenv("YOLOCTL_HOME", "")
				a := chatstream.Header{RoomID: strings.Repeat("a", 32), SelfAccount: "alice", Nick: "Alice"}
				b := a
				if scope == "account" {
					b.SelfAccount = "bob"
				} else {
					b.RoomID = strings.Repeat("b", 32)
				}
				const channel = "#space"
				for i, h := range []chatstream.Header{a, b} {
					value := "A"
					if i == 1 {
						value = "B"
					}
					if err := setChatDraft(h.RoomID, h.SelfAccount, channel, chatui.Draft{Text: value}); err != nil {
						t.Fatal(err)
					}
				}
				path, err := chatdrafts.Path(a.RoomID)
				if err != nil {
					t.Fatal(err)
				}
				unlock, err := lockChatDismissed(path + ".lock")
				if err != nil {
					t.Fatal(err)
				}
				s := &chatSession{}
				finish := sync.OnceFunc(func() {
					unlock()
					var diagnostics bytes.Buffer
					s.finishDraftWrites(t.Context(), &diagnostics)
					if diagnostics.Len() != 0 {
						t.Error(diagnostics.String())
					}
				})
				defer finish()
				m := chatui.New(chatui.Options{Space: "dev", Channel: channel, RoomID: a.RoomID, Account: a.SelfAccount, Nick: a.Nick, Drafts: chatDrafts(s, a)})
				m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
				m.Update(chatui.ConnectionMsg{Connected: true})
				m.Update(chatui.MembershipMsg{Channel: channel, State: "joined"})
				if m.Draft() != "A" {
					t.Fatalf("setup returned %q", m.Draft())
				}
				want := "A!?"
				if edit == "erase" {
					want = ""
					m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
				} else {
					m.Update(tea.KeyPressMsg{Code: '!', Text: "!"})
					m.Update(tea.KeyPressMsg{Code: '?', Text: "?"})
				}
				if m.Draft() != want {
					t.Fatalf("edit returned %q; want %q", m.Draft(), want)
				}
				m.Update(s.sessionUpdate(b, nil))
				if m.Draft() != "B" {
					t.Fatalf("other scope got %q", m.Draft())
				}
				m.Update(s.sessionUpdate(a, nil))
				got := m.Draft()
				finish()
				saved, err := loadChatDrafts(a.RoomID, a.SelfAccount)
				if err != nil || saved[channel].Text != want {
					t.Fatalf("after flush: disk %q error %v, want %q", saved[channel].Text, err, want)
				}
				if got != want {
					t.Fatalf("returning composer %q; want accepted edit %q (disk after flush %q)", got, want, saved[channel].Text)
				}
				if err := setChatDraft(a.RoomID, a.SelfAccount, channel, chatui.Draft{Text: "another window"}); err != nil {
					t.Fatal(err)
				}
				m.Update(s.sessionUpdate(b, nil))
				if m.Draft() != "B" {
					t.Fatalf("other scope after flush got %q", m.Draft())
				}
				m.Update(s.sessionUpdate(a, nil))
				if m.Draft() != "another window" {
					t.Fatalf("returning composer kept a settled edit, got %q", m.Draft())
				}
			})
		}
	}
}
