package chatui

import (
	"testing"

	"github.com/leogr/yoloctl/internal/markdownview"
)

// The Markdown intents and chat's quick-reply kind share one number space
// (chat's link, copy and table-row kinds reuse their intents on purpose):
// two intents with one number would route a click to the wrong action.
func TestActionKindsAreDistinct(t *testing.T) {
	kinds := map[string]actionKind{
		"actChoice": actChoice, "IntentNone": markdownview.IntentNone, "IntentURL": markdownview.IntentURL,
		"IntentLocalFile": markdownview.IntentLocalFile, "IntentImage": markdownview.IntentImage,
		"IntentImageUnavailable": markdownview.IntentImageUnavailable, "IntentRun": markdownview.IntentRun,
		"IntentCopyCode": markdownview.IntentCopyCode, "IntentToggleTableRow": markdownview.IntentToggleTableRow,
		"IntentFormatMark": markdownview.IntentFormatMark,
	}
	seen := map[actionKind]string{}
	for name, k := range kinds {
		if other, ok := seen[k]; ok {
			t.Errorf("%s and %s share action kind %d", name, other, k)
		}
		seen[k] = name
	}
}
