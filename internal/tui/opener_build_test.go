package tui

import "testing"

// Normal and release builds are built without the smokeopener tag, so the
// real desktop opener stays in place.
func TestSmokeOpenerIsNotInANormalBuild(t *testing.T) {
	if smokeOpenerBuild {
		t.Fatal("this binary carries the smoke-only opener")
	}
}
