package agentbox

import (
	"errors"
	"strings"

	"github.com/leogr/yoloctl/internal/account"
)

// ValidateModelRequest checks the declaration independently of the installed
// adapter. The agent validates values in its own model and effort vocabulary.
func ValidateModelRequest(agent, model, effort string) error {
	if model == "" && effort == "" {
		return nil
	}
	if agent == "" || agent == account.None {
		return errors.New("model and effort require a real agent. Clear both requests (--model= --effort=)")
	}
	if strings.ContainsRune(model, 0) || strings.ContainsRune(effort, 0) {
		return errors.New("remove the NUL character from the model or effort request")
	}
	return nil
}
