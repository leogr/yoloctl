package chatui

import (
	"os"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The status message's scroll and spinner chain ticks for as long as a long
// or waiting message is shown. Tests assert the commands an update returns,
// so by default the chain schedules nothing; status-line tests step it
// through statusAfter themselves.
func TestMain(m *testing.M) {
	statusAfter = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
	os.Exit(m.Run())
}
