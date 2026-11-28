package vmapi

import (
	"slices"
	"testing"
)

func TestSpaceStartCommandRowsMarksAnIncompleteCommand(t *testing.T) {
	const stopped SpaceStoppedError = "production-eu-west-1"
	wide := stopped.StartCommandRows(40, 1)
	if !slices.Equal(wide, []string{stopped.StartCommand()}) {
		t.Fatalf("wide command: %q", wide)
	}
	wrapped := stopped.StartCommandRows(30, 2)
	if !slices.Equal(wrapped, []string{"yoloctl space start", string(stopped)}) {
		t.Fatalf("wrapped command: %q", wrapped)
	}
	narrow := stopped.StartCommandRows(20, 1)
	if !slices.Equal(narrow, []string{"yoloctl space start…"}) {
		t.Fatalf("unmarked incomplete command: %q", narrow)
	}
}
