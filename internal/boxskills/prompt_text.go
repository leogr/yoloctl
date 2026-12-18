package boxskills

import "path/filepath"

const PromptTextSet = "prompt-text"

// PromptSource is one box's controller-owned mount source. The containing
// directory holds the frozen inputs and ownership record and stays private.
func PromptSource(root, box string) string {
	return filepath.Join(root, PromptTextSet, box, PromptSet)
}
