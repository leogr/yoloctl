package agentbox

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/assets"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
)

const (
	teamTextAssetDir = "team/instructions-v1"
	teamAIRCSkill    = "/usr/local/share/airc/skill/SKILL.md"
	teamAIRCLines    = "| send or read a chat message, hand work over, share a file | `{skills}/yolo-team/references/chat.md` and the chat skill `{airc_skill}` |\n"
	teamRoleRow      = "| dispatch, follow up or close a question | `/usr/local/share/yoloctl/skills/yolo-team/references/coordinator.md` |\n"
)

var teamTextSources = [...]string{"stable.md", "roles.md", "variants.txt"}

type teamTextInputs [len(teamTextSources)][]byte

func readTeamTextInputs(readFile func(string) ([]byte, error)) (teamTextInputs, error) {
	var inputs teamTextInputs
	for index, name := range teamTextSources {
		body, err := readFile(name)
		if err != nil {
			return teamTextInputs{}, err
		}
		inputs[index] = body
	}
	return inputs, nil
}

func (inputs teamTextInputs) version() string {
	sum := sha256.Sum256(bytes.Join(inputs[:], []byte{0}))
	return fmt.Sprintf("%x", sum[:6])
}

func readEmbeddedTeamText(name string) ([]byte, error) {
	return fs.ReadFile(assets.BoxTeamSkill, path.Join(teamTextAssetDir, name))
}

var embeddedTeamText, embeddedTeamTextErr = readTeamTextInputs(readEmbeddedTeamText)

// TeamTextVersion is the fingerprint of this controller's shipped stable text.
func TeamTextVersion() string {
	if embeddedTeamTextErr != nil {
		return ""
	}
	return embeddedTeamText.version()
}

func renderTeamText(inputs teamTextInputs, role string, chat bool) ([]byte, error) {
	lines := strings.Split(string(inputs[2]), "\n")
	if len(lines) != 3 || lines[0] == "" || lines[1] == "" || lines[2] != "" {
		return nil, errors.New("invalid frozen team text variants")
	}
	canonicalRole, folder := teamTextRole(role)
	var row, section string
	if canonicalRole == "manager" || canonicalRole == "coordinator" {
		row = teamRoleRow
	}
	if role != "" {
		body := teamTextRoleBlock(string(inputs[1]), canonicalRole)
		if body == "" {
			body = strings.ReplaceAll(lines[1], "{role_file}", teamRoleCodeSpan(path.Join(folder, boxrole.FileName)))
		} else {
			if !chat {
				body = strings.ReplaceAll(body, " Your listener wakes on every message.", "")
			}
			body = strings.ReplaceAll(body, "{skills}", boxskills.Skills)
		}
		section = "\n## Your role: " + teamRoleCodeSpanIfCustom(canonicalRole, folder) + "\n" + body + "\n"
	}
	stable := string(inputs[0])
	// Replace whole lines for optional parts. Replacement text is literal
	// and is never scanned again, including paths in custom role names.
	return []byte(strings.NewReplacer(
		"\n## Your role: {role}\n{role_block}\n", section,
		"{role_rows}\n", row,
		"- The team process (roles, stages, tickets, review, merge, board) is described in the pages below and the project's team note: `{team_note}`. It changes only when the person says so.", "- "+lines[0],
		teamAIRCLines, teamChatRow(chat),
		"{sha12}", inputs.version(),
		"{skills}", boxskills.Skills,
	).Replace(stable)), nil
}

func teamChatRow(chat bool) string {
	if !chat {
		return ""
	}
	return strings.NewReplacer("{skills}", boxskills.Skills, "{airc_skill}", teamAIRCSkill).Replace(teamAIRCLines)
}

func teamTextRole(role string) (canonical, folder string) {
	folder = boxrole.Folder(role)
	if name, ok := strings.CutPrefix(folder, boxrole.BuiltinRoot+"/"); ok && slices.Contains(boxrole.Builtins(), name) {
		canonical = name
	}
	return canonical, folder
}

func teamTextRoleBlock(roles, canonical string) string {
	if canonical == "" {
		return ""
	}
	_, tail, ok := strings.Cut(roles, "\n## "+canonical+"\n")
	if !ok {
		return ""
	}
	// The first paragraph is the approved body. The next line in the
	// coordinator source is an editorial note about the reference row.
	body, _, _ := strings.Cut(tail, "\n")
	return body
}

func teamRoleCodeSpanIfCustom(canonical, folder string) string {
	if canonical != "" {
		return canonical
	}
	return teamRoleCodeSpan(folder)
}

// A delimiter longer than any run of backticks preserves a literal role path.
func teamRoleCodeSpan(value string) string {
	fence := "`"
	for strings.Contains(value, fence) {
		fence += "`"
	}
	if len(fence) != 1 {
		value = " " + value + " "
	}
	return fence + value + fence
}
