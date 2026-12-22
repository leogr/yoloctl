package recipe

import (
	"os"
	"slices"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func openCodeMeasuredFrames(t *testing.T) []Frame {
	t.Helper()
	f, err := os.Open("testdata/opencode-2.6.7-frames.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	frames, err := ReadFrames(f)
	if err != nil || len(frames) != 14 {
		t.Fatalf("OpenCode frames = %d, error = %v", len(frames), err)
	}
	return frames
}

func TestOpenCodeMeasuredScreenFamily(t *testing.T) {
	frames := openCodeMeasuredFrames(t)
	want := []string{"home_empty", "dialog", "prompt_draft",
		"working", "prompt_empty", "prompt_draft", "prompt_draft"}
	for _, name := range []string{"new-session", "arm-chat-listener", "compact"} {
		screens, found, err := builtinRecipe(t, name).ScreensFor("opencode")
		if err != nil || !found {
			t.Fatalf("%s screen family: %v, found = %t", name, err, found)
		}
		for i, frame := range frames {
			// One match only: a second one of kind person would stop a guard.
			if _, matches, err := screens.Showing(frame, nil); err != nil || !slices.Equal(matches, want[i%7:i%7+1]) {
				t.Errorf("%s frame %d (%dx%d): matches %v, want %q, err %v",
					name, i, frame.Cols, frame.Rows, matches, want[i%7], err)
			}
		}
	}
}

// Someone can type the placeholder's own text. With the cursor behind it the
// row is a draft: a recipe must not append its text to it and send both.
func TestOpenCodeTypedPlaceholderIsNoEmptyHome(t *testing.T) {
	screens, _, err := builtinRecipe(t, "new-session").ScreensFor("opencode")
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 7} {
		frame := openCodeMeasuredFrames(t)[i]
		for col := frame.CursorCol + 1; col <= ansi.StringWidth(cursorLine(frame)); col++ {
			typed := frame
			typed.CursorCol = col
			if _, matches, err := screens.Showing(typed, nil); err != nil || len(matches) != 0 {
				t.Fatalf("frame %d, cursor at %d: matches %v, err %v", i, col, matches, err)
			}
		}
	}
}
