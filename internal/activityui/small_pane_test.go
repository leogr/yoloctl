package activityui

import (
	"strings"
	"testing"
	"time"
)

func TestActivityViewFitsASmallPane(t *testing.T) {
	now := func() time.Time { return base }
	t.Run("short", func(t *testing.T) {
		for _, operation := range []string{"", "op-recreate"} {
			m := New(Options{Space: "dev", Operation: operation, Host: true, Now: now})
			_, out := render(t, m, 80, 5, frame(sample(), true))
			rows := strings.Split(out, "\n")
			if len(rows) != 5 || !strings.Contains(rows[4], "q close") {
				t.Errorf("--operation %q: %d rows drawn in a window of 5:\n%s", operation, len(rows), out)
			}
		}
	})
	t.Run("narrow", func(t *testing.T) {
		m := New(Options{Space: "dev", Host: true, Now: now})
		// render fails the test when a row is wider than the window.
		render(t, m, 16, 30, frame(sample(), true))
		_, out := render(t, m, 1, 1, frame(sample(), true))
		if strings.Contains(out, "\n") {
			t.Errorf("one cell: %q", out)
		}
	})
}
