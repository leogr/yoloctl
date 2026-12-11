package features

import (
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/browserbridge"
)

func boxSkillLinks(name string) string {
	var steps strings.Builder
	steps.WriteString(`RUN <<'YOLO_SKILL_LINKS'
#!/bin/sh
set -eu
install -d /etc/codex/skills /etc/claude-code/.claude/skills
install -d -o sandbox -g sandbox /home/sandbox/.agents /home/sandbox/.agents/skills
`)
	for _, dir := range []string{"/etc/codex/skills", "/etc/claude-code/.claude/skills", "/home/sandbox/.agents/skills"} {
		fmt.Fprintf(&steps, "ln -sfnT %s/%s %s/%s\n", boxskills.Skills, name, dir, name)
	}
	steps.WriteString("YOLO_SKILL_LINKS")
	return steps.String()
}

func teamSkillInstallDockerfile() string {
	return boxSkillLinks(boxskills.TeamName) + fmt.Sprintf("\nRUN install -d /usr/local/bin && ln -sfnT %s/%s /usr/local/bin/yolo-team\n", browserbridge.Mount, browserbridge.TeamToolName)
}
