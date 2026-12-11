package features

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestTeamSkillInstallsBoardToolWithoutOperator(t *testing.T) {
	step := "ln -sfnT /opt/yoloctl/box-programs/yolo-team /usr/local/bin/yolo-team"
	if !strings.Contains(teamSkillInstallDockerfile(), step) {
		t.Fatal("the team skill did not link its board tool")
	}
	if strings.Contains(boxSkillLinks(boxskills.OperatorName), "/usr/local/bin/yolo-team") {
		t.Fatal("the operator skill alone linked the board tool")
	}
}
