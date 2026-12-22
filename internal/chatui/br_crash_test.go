package chatui

import "testing"

func TestTagOnlyLineRendersInChat(t *testing.T) {
	for _, s := range []string{"<br>", "hello\n\n<br>\n\nworld", "- <br>", "> <br>", "<details><summary><b>Title</b></summary>\n\nbody\n\n</details>"} {
		t.Run(s, func(t *testing.T) {
			m, _ := copyingModel(60, 20)
			m.Update(IncomingMsg{Message: Message{ID: "a", Nick: "x", Text: s}})
			view(m)
		})
	}
}
