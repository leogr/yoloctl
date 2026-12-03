package chatui

import (
	"strings"
	"testing"
	"time"
)

func TestTranscriptDatesEachMessageUnderYesterday(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	now := time.Date(2026, 12, 2, 23, 59, 0, 0, time.Local)
	m, _ := readyModel()
	m.opts.Now = func() time.Time { return now }
	for _, msg := range []Message{
		{ID: "older", Nick: "qa", Text: "older", Time: now.AddDate(0, 0, -2)},
		{ID: "one", Nick: "qa", Text: "one", Time: now.Add(-time.Minute)},
		{ID: "two", Nick: "qa", Text: "two", Time: now},
	} {
		m.Update(IncomingMsg{Message: msg})
	}
	if frame := view(m); !strings.Contains(frame, "Today") || !strings.Contains(frame, "qa  23:58") || strings.Contains(frame, "2026-12-02") {
		t.Fatalf("before midnight:\n%s", frame)
	}

	now = now.Add(2 * time.Minute)
	press(m, 'x', 0)
	frame := view(m)
	for _, want := range []string{"Mon 30 Nov", "2026-11-30 23:59", "Yesterday", "2026-12-02 23:58", "2026-12-02 23:59"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q on the first repaint after midnight:\n%s", want, frame)
		}
	}

	m.Update(IncomingMsg{Message: Message{ID: "three", Nick: "qa", Text: "three", Time: now.Add(-time.Minute)}})
	frame = view(m)
	if !strings.Contains(frame, "Today") || !strings.Contains(frame, "qa  00:00") || strings.Contains(frame, "2026-12-03 00:00") {
		t.Errorf("today's message:\n%s", frame)
	}
}
