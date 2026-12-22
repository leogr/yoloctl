package agentbox

import (
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentprofile"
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

// ValidateModelProvider checks the final saved request against the resolved
// destination profile. Structural reads and schema conversion retain old keys.
func ValidateModelProvider(adapter agentprofile.ModelAdapter, model string) error {
	if model == "" {
		return nil
	}
	var name string
	switch adapter {
	case agentprofile.ModelPi:
		name = "Pi"
	case agentprofile.ModelOpenCode:
		name = "OpenCode"
	default:
		return nil
	}
	if openCodeHash(adapter, model) {
		return errors.New("OpenCode needs a model in the form provider/model without a # sign. Use a key from the OpenCode picker.") //nolint:staticcheck // approved sentence
	}
	provider, id, _ := strings.Cut(model, "/")
	if provider == "" || id == "" {
		return fmt.Errorf("%s needs a model in the form provider/model. Include both the provider and the model name.", name) //nolint:staticcheck // approved sentence
	}
	return nil
}

// openCodeHash reports a # sign, which OpenCode's configuration accepts in no
// part of a model. In its short form it separates an effort, so passing it on
// could request something else.
func openCodeHash(adapter agentprofile.ModelAdapter, model string) bool {
	return adapter == agentprofile.ModelOpenCode && strings.Contains(model, "#")
}

// ModelNotice is the correction for a stored request. Imports and upgrades
// report it without changing the saved value.
func (c *Config) ModelNotice(adapter agentprofile.ModelAdapter) string {
	if ValidateModelProvider(adapter, c.Model) == nil {
		return ""
	}
	if openCodeHash(adapter, c.Model) {
		return fmt.Sprintf("Box %s needs an OpenCode model in the form provider/model without a # sign. Run yoloctl box set %s --space %s --model=PROVIDER/MODEL with the provider and model you want.", c.Name, c.Name, c.Space)
	}
	return fmt.Sprintf("Box %s needs a model in the form provider/model. Run yoloctl box set %s --space %s --model=PROVIDER/MODEL with the provider and model you want.", c.Name, c.Name, c.Space)
}
