// Package boxskills defines the controller-owned skill and prompt binds.
package boxskills

const (
	Root         = "/opt/yoloctl/box-skills"
	Skills       = "/usr/local/share/yoloctl/skills"
	Prompt       = "/usr/local/share/yoloctl/prompt"
	PromptFile   = Prompt + "/AGENTS.md"
	Role         = "/usr/local/share/yoloctl/role"
	RolePrompt   = Role + "/AGENTS.md"
	TeamName     = "yolo-team"
	OperatorName = "yolo-space-operator"
	TeamFeature  = "yolo.team.skill"
)

// Set names the exact skills visible in a box's read-only directory.
func Set(team, operator bool) string {
	switch {
	case team && operator:
		return "both"
	case team:
		return "team"
	case operator:
		return "operator"
	default:
		return "none"
	}
}
