package chatui

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
)

// An image cell (U+10EEEE and its marks) set by a participant never reaches
// the frame through chrome: the topic, a nick, a gap or an action's text
// become one space each, as in message bodies. Standalone chat without
// images draws this model with no frame filter after it.
func TestChromeNeutralizesImageCells(t *testing.T) {
	cell := string(chatimage.Placeholder) + "̅̅"
	for name, f := range map[string]func(m *Model){
		"topic": func(m *Model) {
			m.Update(TopicMsg{Channel: "#space", Text: "topic " + cell + " here", By: "eve", Live: true})
		},
		"nick": func(m *Model) {
			m.Update(IncomingMsg{Message: Message{ID: "n1", Nick: "ev" + cell + "e", Channel: "#space", Text: "hi"}})
			m.selected, m.focus = len(m.messages)-1, focusMessages
		},
		"gap":    func(m *Model) { m.Update(GapMsg{Channel: "#space", Text: "lost " + cell}) },
		"action": func(m *Model) { m.Update(ActionResultMsg{Text: "done " + cell}) },
	} {
		m, _, _ := channelModel(t)
		f(m)
		out := m.View().Content
		if strings.ContainsRune(out, chatimage.Placeholder) {
			t.Errorf("%s: an image cell reached the frame", name)
		}
	}
	if got := oneLine("a" + cell + "b"); got != "a b" {
		t.Fatalf("oneLine %q", got)
	}
}
