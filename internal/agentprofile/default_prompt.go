package agentprofile

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/boxskills"
)

// DefaultPromptSpec either supplies argv with a mounted path token or appends
// that path to a JSON list in one existing, non-secret launch_env setting.
type DefaultPromptSpec struct {
	Args        []string `yaml:"args,omitempty"`
	JSONEnv     string   `yaml:"json_env,omitempty"`
	JSONListKey string   `yaml:"json_list_key,omitempty"`
}

// WithDefaultPrompt returns a launch-only copy so catalog entries and the
// person's other defaults cannot change as a side effect of launching a box.
func (p *Profile) WithDefaultPrompt() (*Profile, error) {
	spec := p.DefaultPrompt
	if spec == nil {
		return p, nil
	}
	out := *p
	switch {
	case len(spec.Args) > 0 && spec.JSONEnv == "" && spec.JSONListKey == "":
		out.DefaultArgs = slices.Clone(p.DefaultArgs)
		replace := strings.NewReplacer("{{prompt_file}}", boxskills.PromptFile, "{{prompt_dir}}", boxskills.Prompt)
		found := false
		for _, arg := range spec.Args {
			if arg == "" || strings.ContainsRune(arg, 0) {
				return nil, errors.New("empty or invalid prompt argument")
			}
			rendered := replace.Replace(arg)
			found = found || rendered != arg
			out.DefaultArgs = append(out.DefaultArgs, rendered)
		}
		if !found {
			return nil, errors.New("prompt args need {{prompt_file}} or {{prompt_dir}}")
		}
	case len(spec.Args) == 0 && spec.JSONEnv != "" && spec.JSONListKey != "":
		var data map[string]json.RawMessage
		if err := json.Unmarshal([]byte(p.LaunchEnv[spec.JSONEnv]), &data); err != nil || data == nil {
			return nil, fmt.Errorf("launch_env %s must contain a JSON object", spec.JSONEnv)
		}
		var paths []string
		if raw, ok := data[spec.JSONListKey]; ok {
			if err := json.Unmarshal(raw, &paths); err != nil {
				return nil, fmt.Errorf("launch_env %s key %s must be a JSON string list", spec.JSONEnv, spec.JSONListKey)
			}
		}
		if !slices.Contains(paths, boxskills.PromptFile) {
			paths = append(paths, boxskills.PromptFile)
		}
		data[spec.JSONListKey], _ = json.Marshal(paths)
		settings, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		out.LaunchEnv = maps.Clone(p.LaunchEnv)
		out.LaunchEnv[spec.JSONEnv] = string(settings)
	default:
		return nil, errors.New("declare either args or json_env and json_list_key")
	}
	return &out, nil
}
