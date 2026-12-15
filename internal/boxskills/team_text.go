package boxskills

import "path/filepath"

const TeamTextSet = "team-text"

// TeamPromptSource is one box's controller-owned mount source. The containing
// directory holds the frozen inputs and ownership record and stays private.
func TeamPromptSource(root, box string) string {
	return filepath.Join(root, TeamTextSet, box, PromptSet)
}
