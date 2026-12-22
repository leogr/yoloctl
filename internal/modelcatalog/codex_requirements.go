package modelcatalog

import (
	"fmt"
)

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
