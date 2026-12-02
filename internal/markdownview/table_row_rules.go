package markdownview

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// TableRowRule builds one decorative divider per aligned table. It is a
// physical decoration only: logical lines, source offsets and copied cells
// stay unchanged. Column dividers keep their vertical line with a gap on each
// side; a table that falls back to prose has no aligned divider.
func TableRowRule(wm ansi.Method, headerRule string, width int, theme spaceview.Theme) []Run {
	if headerRule == "" || wm.StringWidth(headerRule) > width {
		return nil
	}
	parts := strings.Split(headerRule, "─┼─")
	rule := make([]Run, 0, 2*len(parts)-1)
	for i, part := range parts {
		if i > 0 {
			rule = append(rule, Deco(" │ ", spaceview.Style{FG: theme.Frame}))
		}
		if part != "" {
			rule = append(rule, Deco(part, spaceview.Style{FG: theme.Dim}))
		}
	}
	return rule
}
