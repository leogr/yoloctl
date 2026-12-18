// Package boxskills defines the controller-owned skill and prompt binds.
package boxskills

const (
	Root         = "/opt/yoloctl/box-skills"
	Skills       = "/usr/local/share/yoloctl/skills"
	Prompt       = "/usr/local/share/yoloctl/prompt"
	PromptSet    = "prompt"
	PromptLeaf   = "AGENTS.md"
	PromptEnv    = "YOLOCTL_PROMPT_FILE"
	Role         = "/usr/local/share/yoloctl/role"
	TeamName     = "yolo-team"
	OperatorName = "yolo-space-operator"
	TeamFeature  = "yolo.team"
	BoxName      = "yolo-box"
	Sets         = "sets"
)

// PromptDir and PromptFile address the guest's publication for a validated box name.
func PromptDir(box string) string  { return Prompt + "/" + box }
func PromptFile(box string) string { return PromptDir(box) + "/" + PromptLeaf }

// Set names the exact skills visible in a box's read-only directory.
func Set(box, team, operator bool) string {
	switch {
	case team && operator:
		return "box-team-operator"
	case team:
		return "box-team"
	case box && operator:
		return "box-operator"
	case box:
		return "box"
	case operator:
		return "operator"
	default:
		return ""
	}
}
