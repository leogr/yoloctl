package boxtemplate

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
	"gopkg.in/yaml.v3"
)

// Settings are authorable inputs to box create. Runtime IDs, resolved mounts
// and credential values belong to the created instance or its account.
type Settings struct {
	Agent             string                         `yaml:"agent"`
	Account           string                         `yaml:"account"`
	Image             string                         `yaml:"image"`
	Model             string                         `yaml:"model"`
	Effort            string                         `yaml:"effort"`
	AgentExtraArgs    []string                       `yaml:"agent_extra_args"`
	AgentSession      *agentbox.AgentSession         `yaml:"agent_session"`
	SessionCommand    []string                       `yaml:"session_command"`
	Workdir           Workdir                        `yaml:"workdir"`
	Resources         agentbox.Resources             `yaml:"resources"`
	Features          []string                       `yaml:"features"`
	FeatureOptions    map[string]map[string]string   `yaml:"feature_options"`
	Capabilities      []string                       `yaml:"capabilities"`
	Ports             []agentbox.Port                `yaml:"ports"`
	Env               map[string]agentbox.EnvVar     `yaml:"env"`
	SecretInjection   []agentprofile.SecretInjection `yaml:"secret_injection"`
	Mounts            []agentbox.Mount               `yaml:"mounts"`
	DataMounts        boxdata.Declarations           `yaml:"data_mounts"`
	Triggers          trigger.List                   `yaml:"triggers"`
	Role              string                         `yaml:"role"`
	UnconfinedNetwork bool                           `yaml:"unconfined_network"`
	OpenShellHelper   agentbox.HelperFamily          `yaml:"openshell_helper"`
	Privileged        bool                           `yaml:"privileged"`

	fields map[string]any
}

type Workdir struct {
	Mode   string `yaml:"mode"`
	Source string `yaml:"source"`
}

// Has preserves explicit empty collections and false settings for review.
func (s Settings) Has(field string) bool {
	_, present := s.fields[field]
	return present
}

func decodeSettings(fields map[string]any) (Settings, error) {
	if _, exists := fields["read_only"]; exists {
		return Settings{}, errors.New("remove read_only from the template manifest; use the box creation flag for a read-only workdir")
	}
	if session, ok := fields["agent_session"].(map[string]any); ok {
		if err := agentbox.RetiredSessionSetting(session); err != nil {
			return Settings{}, err
		}
	}
	raw, err := yaml.Marshal(fields)
	if err != nil {
		return Settings{}, err
	}
	settings := Settings{fields: fields}
	if err := strictyaml.Decode(raw, &settings); err != nil {
		return Settings{}, err
	}
	entries, _ := fields["mounts"].([]any)
	for i, mount := range settings.Mounts {
		var keys map[string]any
		if i < len(entries) {
			keys, _ = entries[i].(map[string]any)
		}
		if err := agentbox.CheckMountFieldPresence(i, mount, func(key string) bool {
			_, present := keys[key]
			return present
		}); err != nil {
			return Settings{}, err
		}
	}
	return settings, nil
}

func (settings Settings) validate() error {
	if settings.Has("agent_session") && settings.AgentSession == nil {
		return agentbox.ValidateSessionDefault("")
	}
	if settings.AgentSession != nil {
		if err := agentbox.ValidateSessionDefault(settings.AgentSession.Default); err != nil {
			return err
		}
	}
	if settings.Agent == "none" && settings.AgentSession != nil {
		return agentbox.ErrAgentlessSession
	}
	if err := boxrole.Validate(settings.Role); err != nil {
		return err
	}
	if settings.Has("openshell_helper") && settings.OpenShellHelper == "" {
		return errors.New("openshell_helper must be go or rust")
	}
	if settings.Workdir.Mode != "" && settings.Workdir.Mode != agentbox.WorkdirModeHost && settings.Workdir.Mode != agentbox.WorkdirModeEphemeral {
		return fmt.Errorf("unknown template workdir mode %q", settings.Workdir.Mode)
	}
	if settings.Workdir.Mode == agentbox.WorkdirModeEphemeral && settings.Workdir.Source != "" {
		return errors.New("an ephemeral template workdir cannot name a source path")
	}
	if err := validateSourcePath(settings.Workdir.Source); err != nil {
		return err
	}
	if err := settings.Triggers.Validate(); err != nil {
		return err
	}
	if err := settings.DataMounts.Validate(); err != nil {
		return err
	}
	for i, mount := range settings.Mounts {
		if field, problem := mount.ValueProblem(); field != "" {
			return fmt.Errorf("mounts[%d].%s %s", i, field, problem)
		}
		if mount.IsTmpfs() {
			continue // no host source to resolve
		}
		if mount.Source == "" || mount.Target == "" {
			return errors.New("template mounts need source and target paths")
		}
		if err := validateSourcePath(mount.Source); err != nil {
			return err
		}
	}
	return nil
}

// Catalog paths use the host's granted namespace, independent of the
// controller or operator's current directory.
func validateSourcePath(path string) error {
	if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
		return errors.New("template host paths must be absolute and clean")
	}
	return nil
}
func (s Settings) HasSubfield(field, name string) bool {
	values, _ := s.fields[field].(map[string]any)
	_, present := values[name]
	return present
}

func (s Settings) dependencies() []Key {
	var keys []Key
	if s.Agent != "" && s.Agent != "none" {
		keys = append(keys, Key{Kind: "agent-profile", Name: s.Agent})
	}
	for _, name := range s.Features {
		if layout.ValidateName("feature", name) == nil {
			keys = append(keys, Key{Kind: "feature", Name: name})
		}
	}
	for _, name := range s.Capabilities {
		keys = append(keys, Key{Kind: "capability", Name: name})
	}
	slices.SortFunc(keys, compareKeys)
	return slices.Compact(keys)
}

func compareKeys(a, b Key) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
}
