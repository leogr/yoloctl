package agentbox

import (
	"fmt"

	"github.com/leogr/yoloctl/internal/agentboximage"
)

// PreviewCodexReplacement uses the selected image and the replacement's own
// team inputs. It does not publish team text or claim an existing file.
func PreviewCodexReplacement(c *Config, image agentboximage.RuntimeImage) error {
	if !c.RequiresCodexRequirements() {
		return nil
	}
	if image.ModelError != "" {
		return fmt.Errorf("prepare Codex requirements for box %s: %s", c.Name, image.ModelError)
	}
	if image.Models == nil || !image.Models.CodexRequirements {
		return ErrCodexRequirementsUnsupported
	}
	if embeddedTeamTextErr != nil {
		return embeddedTeamTextErr
	}
	chat := teamTextForChat(c, c.chat != nil && !c.chat.Server && c.chat.MemberID != "")
	team, err := renderTeamText(embeddedTeamText, c.Role, chat)
	if err != nil {
		return err
	}
	state := CodexProjection{Image: image.Reference, Platform: image.Models.Platform, Declaration: c.ID}
	models, table, err := codexPreparedInputs(c, state, image.Models)
	if err != nil {
		return err
	}
	storage, path, receipt, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if _, _, err := verifiedCodexRequirements(c, storage, path, codexRequirementsOwnerPath(receipt), false); err != nil {
		return c.CodexRequirementsOccupiedError()
	}
	_, _, err = renderCodexProjection(c, state, models, table, "", string(team))
	return err
}
