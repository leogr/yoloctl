package features

import "strings"

// joinDockerfileFragments keeps each nonempty fragment on its own instruction
// line. Preserve existing line breaks, including those inside a fragment.
func joinDockerfileFragments(fragments ...string) string {
	var recipe strings.Builder
	needsNewline := false
	for _, fragment := range fragments {
		if fragment == "" {
			continue
		}
		if needsNewline && !strings.HasPrefix(fragment, "\n") {
			recipe.WriteByte('\n')
		}
		recipe.WriteString(fragment)
		needsNewline = !strings.HasSuffix(fragment, "\n")
	}
	return recipe.String()
}
