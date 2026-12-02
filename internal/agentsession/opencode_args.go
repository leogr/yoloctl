package agentsession

import (
	"slices"
	"strings"
)

// yargs groups single-letter flags. Punctuation after a letter starts a
// joined value, whereas ordinary letters continue the group (e.g. -mc).
func openCodeShortSelector(name string, reserved []string) string {
	if len(name) <= 2 || !strings.HasPrefix(name, "-") || strings.HasPrefix(name, "--") || name[2] == '.' {
		return ""
	}
	for i := 1; i < len(name); i++ {
		flag := name[i]
		if flag == 's' || flag == 'c' {
			if short := "-" + string(flag); slices.Contains(reserved, short) {
				return short
			}
		}
		if i+1 < len(name) {
			next := name[i+1]
			if next != '_' && (next < '0' || next > '9') &&
				(next < 'A' || next > 'Z') && (next < 'a' || next > 'z') {
				return ""
			}
		}
	}
	return ""
}
