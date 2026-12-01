package spaceview

import "testing"

func TestUIRulesPrimaryButtonHasDarkInkInBothThemes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		theme := NewTheme(dark, nil, nil)
		primary := DialogButtonStyle(theme, true, false)
		if primary.FG != ix(232) || primary.BG != ix(67) || !primary.Bold {
			t.Errorf("dark=%t: primary button = %+v", dark, primary)
		}
		if disabled := DialogButtonStyle(theme, true, true); disabled.FG != theme.Dim || disabled.BG != theme.Raised {
			t.Errorf("dark=%t: disabled button = %+v", dark, disabled)
		}
	}
}
