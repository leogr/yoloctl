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

// DefaultPromptSpec supplies a mounted path through argv, an environment
// variable, or a JSON list in an existing non-secret required_env setting.
type DefaultPromptSpec struct {
	Args        []string `yaml:"args,omitempty"`
	Env         string   `yaml:"env,omitempty"`
	JSONEnv     string   `yaml:"json_env,omitempty"`
	JSONListKey string   `yaml:"json_list_key,omitempty"`
}

// WithDefaultPrompt returns a launch-only copy so catalog entries and the
// person's other defaults cannot change as a side effect of launching a box.
func (p *Profile) WithDefaultPrompt(box string) (*Profile, error) {
	spec := p.DefaultPrompt
	if spec == nil {
		return p, nil
	}
	dir, file := boxskills.PromptDir(box), boxskills.PromptFile(box)
	out := *p
	switch {
	case len(spec.Args) > 0 && spec.Env == "" && spec.JSONEnv == "" && spec.JSONListKey == "":
		out.DefaultArgs = slices.Clone(p.DefaultArgs)
		replace := strings.NewReplacer("{{prompt_file}}", file, "{{prompt_dir}}", dir)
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
	case len(spec.Args) == 0 && spec.Env != "" && spec.JSONEnv == "" && spec.JSONListKey == "":
		if !ValidEnvName(spec.Env) {
			return nil, fmt.Errorf("env %q is not a valid environment variable name", spec.Env)
		}
		out.RequiredEnv = maps.Clone(p.RequiredEnv)
		if out.RequiredEnv == nil {
			out.RequiredEnv = make(map[string]string)
		}
		out.RequiredEnv[spec.Env] = file
	case len(spec.Args) == 0 && spec.Env == "" && spec.JSONEnv != "" && spec.JSONListKey != "":
		var data map[string]json.RawMessage
		if err := json.Unmarshal([]byte(p.RequiredEnv[spec.JSONEnv]), &data); err != nil || data == nil {
			return nil, fmt.Errorf("required_env %s must contain a JSON object", spec.JSONEnv)
		}
		var paths []string
		if raw, ok := data[spec.JSONListKey]; ok {
			if err := json.Unmarshal(raw, &paths); err != nil {
				return nil, fmt.Errorf("required_env %s key %s must be a JSON string list", spec.JSONEnv, spec.JSONListKey)
			}
		}
		if !slices.Contains(paths, file) {
			paths = append(paths, file)
		}
		data[spec.JSONListKey], _ = json.Marshal(paths)
		settings, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		out.RequiredEnv = maps.Clone(p.RequiredEnv)
		out.RequiredEnv[spec.JSONEnv] = string(settings)
	default:
		return nil, errors.New("declare one of args, env, or json_env and json_list_key")
	}
	return &out, nil
}
