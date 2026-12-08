package controller

import (
	"strings"
	"testing"
)

// coverageWarning is the line a child built with coverage writes to its
// stderr when it exits without GOCOVERDIR. The test children are this test
// binary run again, and production gives them a fixed environment, so under
// -cover they always write it.
const coverageWarning = "warning: GOCOVERDIR not set, no coverage data emitted"

// withoutCoverageWarning removes that line from the end of a child's output
// (ending in "\n", or in "\r\n" on a PTY) when the tests run with coverage.
// Without coverage it returns s unchanged.
func withoutCoverageWarning(s string) string {
	if testing.CoverMode() == "" {
		return s
	}
	for _, end := range []string{"\r\n", "\n"} {
		if rest, ok := strings.CutSuffix(s, coverageWarning+end); ok {
			return rest
		}
	}
	return s
}
