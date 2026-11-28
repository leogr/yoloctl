// Package windowtitle formats the titles emitted by yoloctl's terminal views.
package windowtitle

import (
	"strings"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/layout"
)

const (
	appTitle            = "yoloctl"
	legacyTitleWrapper  = appTitle + " — "
	spaceTitlePrefix    = appTitle + "⇢"
	spaceTitleSeparator = " · "
	defaultTitleWrapper = appTitle + spaceTitleSeparator
)

// trimWrapper extracts the tab text from one generated yoloctl title.
func trimWrapper(title string) (string, bool) {
	if remaining, ok := strings.CutPrefix(title, legacyTitleWrapper); ok {
		return remaining, true
	}
	if remaining, ok := strings.CutPrefix(title, defaultTitleWrapper); ok {
		return remaining, true
	}
	if remaining, ok := strings.CutPrefix(title, spaceTitlePrefix); ok {
		space, tab, _ := strings.Cut(remaining, spaceTitleSeparator)
		if layout.ValidateExistingSpaceName(space) == nil {
			return tab, true
		}
	}
	return title, false
}

// Format uses the caller's space even when the tab title comes from another view.
func Format(space, title string) string {
	for remaining, ok := trimWrapper(title); ok; remaining, ok = trimWrapper(title) {
		title = remaining
	}
	base := appTitle
	if space != "" && space != config.DefaultSpaceName {
		base = spaceTitlePrefix + space
	}
	switch title {
	case "", appTitle, strings.TrimSpace(legacyTitleWrapper):
		return base
	}
	return base + spaceTitleSeparator + title
}

// TabLabel removes one generated wrapper for the tab strip.
func TabLabel(title string) string {
	label, unwrapped := trimWrapper(title)
	if unwrapped && label == "" {
		return appTitle
	}
	return label
}
