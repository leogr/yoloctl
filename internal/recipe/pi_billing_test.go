package recipe

import "testing"

// Pi 1.11.0 shows "(payg)" beside the cost after a Radius reply that used
// pay-as-you-go credits. The idle composer is still an empty prompt.
func TestPiBillingLabelsKeepTheEmptyPrompt(t *testing.T) {
	screens, _, err := builtinRecipe(t, "arm-chat-listener").ScreensFor("pi")
	if err != nil {
		t.Fatal(err)
	}
	empty, ok := screens.Get("prompt_empty")
	if !ok {
		t.Fatal("no prompt_empty screen for Pi")
	}
	for _, footer := range []string{"0.0%/200k (auto)   m", "$0.012 0.0%/200k (auto)   m", "$0.000 (sub) 0.0%/200k (auto)   m", "$0.000 (payg) 0.0%/200k (auto)   m"} {
		f := Frame{Rows: 5, Cols: 80, Lines: []string{"", "────────", "", "────────", footer}, CursorRow: 2}
		if shown, err := empty.Match(f, map[string]string{}); err != nil || !shown {
			t.Errorf("%q: prompt_empty = %v, %v", footer, shown, err)
		}
	}
}
