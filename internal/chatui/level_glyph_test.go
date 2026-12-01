package chatui

import (
	"testing"

	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Chat notices use the shared log glyphs and the same colours as the logs:
// info normal text, notice the label colour, done green, warning amber,
// error red; waiting is a dim spinner.
func TestNoticeLevelsUseSharedGlyphs(t *testing.T) {
	m, _, _ := channelModel(t)
	g := prettylog.DefaultGlyphs
	th := m.theme
	for _, c := range []struct {
		level noticeLevel
		icon  string
		fg    any
	}{
		{levelInfo, g.Info, th.Text}, {levelNotice, g.Notice, th.Label}, {levelOK, g.OK, th.OK},
		{levelWarn, g.Warn, th.Warn}, {levelError, g.Error, th.Bad}, {levelWait, statusSpinner[0], th.Dim},
	} {
		m.say(c.level, "text")
		icon, st := m.noticeLook()
		if icon != c.icon {
			t.Errorf("level %d: icon %q want %q", c.level, icon, c.icon)
		}
		if any(st.FG) != c.fg {
			t.Errorf("level %d: colour %v want %v", c.level, st.FG, c.fg)
		}
	}
}
