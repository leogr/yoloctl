package modelcatalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var codexFamilyRequest = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// ResolveCodexModel selects a bundled family or preserves a literal model.
// Effort is checked when the installed catalog describes the selected ID.
func (c *Catalog) ResolveCodexModel(model, effort string) (string, error) {
	if model == "" && effort == "" {
		return "", nil
	}
	if c == nil {
		return "", errors.New("the installed Codex catalog is unavailable")
	}
	selected, ok := c.Models[model]
	if !ok {
		selected, ok = c.Families[model]
		if !ok && codexFamilyRequest.MatchString(model) {
			return "", fmt.Errorf("requested Codex family %q is unavailable in version %s; set a full model ID", model, c.Version)
		}
	}
	if ok {
		model = selected.ID
	}
	if effort != "" && len(selected.Efforts) != 0 && !slices.Contains(selected.Efforts, effort) {
		return "", fmt.Errorf("selected Codex model %q does not advertise effort %q; choose %s", model, effort, strings.Join(selected.Efforts, ", "))
	}
	return model, nil
}

// ApplyCodexNewThread adds the requested defaults to an already decoded
// requirements document. Leave the image's defaults alone for an empty request.
func ApplyCodexNewThread(requirements map[string]any, model, effort string) error {
	if model == "" && effort == "" {
		return nil
	}
	models, err := requirementTable(requirements, "models")
	if err != nil {
		return err
	}
	thread, err := requirementTable(models, "new_thread")
	if err != nil {
		return err
	}
	if model != "" {
		thread["model"] = model
	}
	if effort != "" {
		thread["model_reasoning_effort"] = effort
	}
	return nil
}

func requirementTable(parent map[string]any, name string) (map[string]any, error) {
	if value, ok := parent[name]; ok {
		table, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("the Codex system requirement %q is not a table", name)
		}
		return table, nil
	}
	table := make(map[string]any)
	parent[name] = table
	return table, nil
}
