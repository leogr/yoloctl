package agentbox

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/agentboximage"
)

// PreviewCodexReplacement uses the selected image and the replacement's own
// prompt inputs. It does not publish text or claim an existing file.
func PreviewCodexReplacement(c *Config, image agentboximage.RuntimeImage) error {
	if !c.RequiresCodexRequirements() {
		return nil
	}
	if err := ValidateCodexRequirementsDeclaration(c); err != nil {
		return err
	}
	if image.ModelError != "" {
		return fmt.Errorf("prepare Codex requirements for box %s: %s", c.Name, image.ModelError)
	}
	if image.Models == nil || !image.Models.CodexRequirements {
		return ErrCodexRequirementsUnsupported
	}
	candidate := *c
	if filepath.IsAbs(c.Role) && c.RoleText == nil {
		if err := SelectRole(&candidate); err != nil {
			return err
		}
	}
	inputs, err := readPromptInputs(Mode(c), readEmbeddedPrompt)
	if err != nil {
		return err
	}
	team, err := renderPrompt(inputs, &candidate)
	if err != nil {
		return err
	}
	state := CodexProjection{Image: image.Reference, Platform: image.Models.Platform, Declaration: c.ID}
	models, _, err := codexPreparedInputs(c, state, image.Models)
	if err != nil {
		return err
	}
	storage, path, receipt, err := codexProjectionPaths(c)
	if err != nil {
		return err
	}
	if _, _, err := verifiedCodexRequirements(c, storage, path, codexRequirementsOwnerPath(receipt), false); err != nil && !errors.Is(err, errCodexUnverified) {
		return err
	}
	candidate.Model, candidate.Effort = "", ""
	_, _, err = renderCodexProjection(&candidate, state, models, nil, "", string(team))
	return err
}
