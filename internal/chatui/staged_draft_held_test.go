package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Enter on a draft with an image prepares the image first. A channel action
// started in another channel meanwhile holds the message: the person hears
// about it there, the draft stays, and nothing is sent later by itself.
func TestStagedDraftHeldInAnotherChannelSaysSo(t *testing.T) {
	for _, join := range []bool{false, true} {
		t.Run(map[bool]string{false: "switch only", true: "join meanwhile"}[join], func(t *testing.T) {
			m, sends, h := stagedModel(t)
			m.Update(CatalogMsg{Generation: 2, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#ops"}}, Applied: true})
			paste(m, "look ")
			pasteImg(t, m, h, "png1")
			press(m, tea.KeyEnter, 0)
			if len(h.uploads) != 1 {
				t.Fatal("setup: the image is not being prepared")
			}
			alt(m, '2')
			if join {
				paste(m, "/join #ops")
				press(m, tea.KeyEnter, 0)
				if m.pending == nil || m.pending.Kind != "join" {
					t.Fatalf("setup: join refused: %q", m.notice)
				}
			}
			stagedOK(m, h, stagedA)
			if !join {
				if len(*sends) != 1 || (*sends)[0].Channel != "#space" {
					t.Fatalf("sends = %+v", *sends)
				}
				return
			}
			if len(*sends) != 0 || !strings.HasPrefix(m.notice, "#space: ") || !strings.Contains(m.notice, "unresolved") {
				t.Fatalf("sends = %d, notice = %q", len(*sends), m.notice)
			}
			m.Update(ControlMsg{ID: m.pending.ID, Channel: "#ops", Kind: "join", State: "confirmed"})
			m.Update(MembershipMsg{Channel: "#ops", State: "joined"})
			if draft := m.views["#space"].editor.text; len(*sends) != 0 || !strings.HasPrefix(draft, "look ") {
				t.Fatalf("after the join: sends = %d, draft = %q", len(*sends), draft)
			}
			m.switchTo("#space")
			press(m, tea.KeyEnter, 0)
			if len(*sends) != 1 || len(h.uploads) != 1 {
				t.Fatalf("Enter again: sends = %d, uploads = %d", len(*sends), len(h.uploads))
			}
		})
	}
}
