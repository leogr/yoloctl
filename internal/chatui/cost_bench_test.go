package chatui

import (
	"fmt"
	"os"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// BenchmarkRepliesToOneLargeParent is the plan's fifth cost input: 500
// replies to one large parent (docs/specs/tui.md as a message). first is
// the first draw, which summarizes the parent for the reply rows; again is
// a draw after nothing changed.
func BenchmarkRepliesToOneLargeParent(b *testing.B) {
	parent, err := os.ReadFile("../../docs/specs/tui.md")
	if err != nil {
		b.Fatal(err)
	}
	at := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	load := func() *Model {
		m, _ := readyModel()
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
		m.Update(IncomingMsg{Message: Message{ID: "parent", Nick: "alice", Text: string(parent), Time: at}})
		for i := range 500 {
			m.Update(IncomingMsg{Message: Message{ID: fmt.Sprintf("r%03d", i), Nick: "bob", ReplyTo: "parent",
				Text: fmt.Sprintf("reply %d with **bold** and `code`", i), Time: at.Add(time.Duration(i+1) * time.Second)}})
		}
		return m
	}
	b.Run("first", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			m := load()
			b.StartTimer()
			m.View()
		}
	})
	b.Run("again", func(b *testing.B) {
		m := load()
		m.View()
		b.ReportAllocs()
		for b.Loop() {
			m.View()
		}
	})
}
