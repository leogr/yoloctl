package agentbox

import (
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"
)

// Old session names are understood solely for upgrade and diagnostics.
func ReplacementSessionDefault(value string) string {
	switch value {
	case "last":
		return AgentSessionKeep
	case "never":
		return AgentSessionNew
	case "manual":
		return AgentSessionUnmanaged
	}
	return ""
}

// RetiredSessionError contains only known setting names and values. It can
// cross the archive review boundary, unlike an arbitrary YAML diagnostic.
type RetiredSessionError struct{ message string }

func (e *RetiredSessionError) Error() string { return e.message }

func RetiredSessionSetting(fields map[string]any) error {
	old, hasOld := fields["resume"]
	value, hasDefault := fields["default"]
	if hasOld && hasDefault {
		return &RetiredSessionError{"Keep only agent_session.default and set it to keep, new or unmanaged."}
	}
	if hasOld {
		name, _ := old.(string)
		if replacement := ReplacementSessionDefault(name); replacement != "" {
			return &RetiredSessionError{fmt.Sprintf("Replace agent_session.resume set to %s with agent_session.default set to %s.", name, replacement)}
		}
		return &RetiredSessionError{"Replace agent_session.resume with agent_session.default and set it to keep, new or unmanaged."}
	}
	if name, _ := value.(string); ReplacementSessionDefault(name) != "" {
		return ValidateSessionDefault(name)
	}
	return nil
}

func ValidateSessionDefault(value string) error {
	switch value {
	case AgentSessionKeep, AgentSessionNew, AgentSessionUnmanaged:
		return nil
	}
	if replacement := ReplacementSessionDefault(value); replacement != "" {
		return &RetiredSessionError{fmt.Sprintf("Replace agent_session.default set to %s with agent_session.default set to %s.", value, replacement)}
	}
	return fmt.Errorf("Invalid agent_session.default value %q. Set agent_session.default to keep, new or unmanaged.", value) //nolint:staticcheck // user-facing sentence
}

var ErrAgentlessSession = errors.New("This box has no agent. Remove agent_session.") //nolint:staticcheck // approved sentence

var ErrSchemaOne = errors.New("Set schema_version to 2. Replace agent_session.resume with agent_session.default if present. Map last to keep, never to new and manual to unmanaged.") //nolint:staticcheck // user-facing sentence

type storedSchemaOne struct{ space string }

func (e storedSchemaOne) Error() string {
	return fmt.Sprintf("This box uses schema_version 1. Run yoloctl space upgrade %s on the host to update its declaration.", e.space)
}
func (e storedSchemaOne) Unwrap() error { return ErrSchemaOne }

func IsSchemaOne(raw []byte) bool {
	var header struct {
		Version int `yaml:"schema_version"`
	}
	return yaml.Unmarshal(raw, &header) == nil && header.Version == 1
}

// upgradeSchema converts only the two fields owned by the schema change.
// Keep strict decoding separate so projection can still report unknown fields,
// and so the old server's proof accepts no extra settings.
func upgradeSchema(raw []byte) ([]byte, error) {
	if !IsSchemaOne(raw) {
		return raw, nil
	}
	node, err := singleUpgradeDocument(raw)
	if err != nil {
		return nil, err
	}
	var old struct {
		Session yaml.Node `yaml:"agent_session"`
	}
	if err := node.Decode(&old); err != nil {
		return nil, err
	}
	replace := func(key string, value *yaml.Node) {
		for i := 0; i < len(node.Content); i += 2 {
			if node.Content[i].Value == key {
				node.Content[i+1] = value
				return
			}
		}
		// A YAML merge supplied this setting.
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	}
	replace("schema_version", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "2"})
	if old.Session.Kind != 0 {
		var fields map[string]any
		if err := old.Session.Decode(&fields); err != nil {
			return nil, err
		}
		if _, present := fields["default"]; present {
			return nil, &RetiredSessionError{"Keep only agent_session.default and set it to keep, new or unmanaged."}
		}
		name, _ := fields["resume"].(string)
		mode := ReplacementSessionDefault(name)
		if mode == "" {
			return nil, &RetiredSessionError{"Replace agent_session.resume with agent_session.default and set it to keep, new or unmanaged."}
		}
		delete(fields, "resume")
		fields["default"] = mode
		var normalized yaml.Node
		if err := normalized.Encode(fields); err != nil {
			return nil, err
		}
		replace("agent_session", &normalized)
	}
	return yaml.Marshal(node)
}

// ParseUpgradeManifest is strict except for the schema 1 conversion. It
// never changes the original bytes used as proof during server retirement.
func ParseUpgradeManifest(raw []byte) (*Config, error) {
	current, err := upgradeSchema(raw)
	if err != nil {
		return nil, err
	}
	return ParseManifest(current)
}

func checkSchema(version int) error {
	switch version {
	case SchemaVersion:
		return nil
	case 1:
		return ErrSchemaOne
	default:
		return fmt.Errorf("Unsupported box schema_version %d. Use a box declaration with schema_version 2.", version) //nolint:staticcheck // user-facing sentence
	}
}
