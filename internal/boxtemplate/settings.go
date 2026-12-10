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
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
)

// Settings are authorable inputs to box create. Runtime IDs, resolved mounts
// and credential values belong to the created instance or its account.
type Settings struct {
	Agent             string                         `yaml:"agent"`
	Account           string                         `yaml:"account"`
	Image             string                         `yaml:"image"`
	AgentExtraArgs    []string                       `yaml:"agent_extra_args"`
	NoTeamSkill       bool                           `yaml:"no_team_skill"`
	NoDefaultPrompt   bool                           `yaml:"no_default_prompt"`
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
	ReadOnly          bool                           `yaml:"read_only"`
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

func parseSettings(raw []byte) (Settings, error) {
	var settings Settings
	if err := strictyaml.Decode(raw, &settings); err != nil {
		return Settings{}, err
	}
	if err := strictyaml.Decode(raw, &settings.fields); err != nil {
		return Settings{}, err
	}
	if settings.fields == nil {
		return Settings{}, errors.New("template manifest must be a mapping")
	}
	if settings.Has("openshell_helper") && settings.OpenShellHelper == "" {
		return Settings{}, errors.New("openshell_helper must be go or rust")
	}
	if settings.Workdir.Mode != "" && settings.Workdir.Mode != agentbox.WorkdirModeHost && settings.Workdir.Mode != agentbox.WorkdirModeEphemeral {
		return Settings{}, fmt.Errorf("unknown template workdir mode %q", settings.Workdir.Mode)
	}
	if settings.Workdir.Mode == agentbox.WorkdirModeEphemeral && settings.Workdir.Source != "" {
		return Settings{}, errors.New("an ephemeral template workdir cannot name a source path")
	}
	if err := validateSourcePath(settings.Workdir.Source); err != nil {
		return Settings{}, err
	}
	if err := settings.Triggers.Validate(); err != nil {
		return Settings{}, err
	}
	if err := settings.DataMounts.Validate(); err != nil {
		return Settings{}, err
	}
	for _, mount := range settings.Mounts {
		if mount.Source == "" || mount.Target == "" {
			return Settings{}, errors.New("template mounts need source and target paths")
		}
		if err := validateSourcePath(mount.Source); err != nil {
			return Settings{}, err
		}
	}
	return settings, nil
}

// Catalog paths use the host's granted namespace, independent of the
// controller or operator's current directory.
func validateSourcePath(path string) error {
	if path != "" && (!filepath.IsAbs(path) || filepath.Clean(path) != path) {
		return errors.New("template host paths must be absolute and clean")
	}
	return nil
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
	slices.SortFunc(keys, func(a, b Key) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return slices.Compact(keys)
}
