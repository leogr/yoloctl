// Package trigger defines the saved lifecycle action shared by box manifests,
// templates and the controller scheduler.
package trigger

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"gopkg.in/yaml.v3"
)

type Event string

const (
	BoxStarted          Event = "box.started"
	BoxStopped          Event = "box.stopped"
	BoxRecreated        Event = "box.recreated"
	SessionStarted      Event = "session.started"
	AgentSessionStarted Event = "agent.session_started"
)

// Allows reports whether the event can provide field. Some fields are only
// available for particular recorded launches or enrolled participants.
func (e Event) Allows(field string) bool {
	switch field {
	case "event.name", "space.name", "box.name", "box.agent", "box.account", "box.workdir", "chat.enrolled", "chat.client":
		return true
	case "box.state":
		return e == BoxStarted || e == BoxStopped || e == BoxRecreated
	case "session.generation":
		return e == SessionStarted || e == AgentSessionStarted
	case "session.mode":
		return e == SessionStarted
	case "hook.source", "hook.session_id":
		return e == AgentSessionStarted
	default:
		return false
	}
}

type List []Entry

type Entry struct {
	Name string     `yaml:"name" json:"name"`
	On   Event      `yaml:"on" json:"on"`
	When Conditions `yaml:"when,omitempty" json:"when,omitempty"`
	Run  Action     `yaml:"run" json:"run"`
}

// UnknownSettingError marks an unsupported field of a saved trigger's
// typed action or reference. Ordinary decoding still refuses the field.
type UnknownSettingError struct{ message string }

func (e *UnknownSettingError) Error() string { return e.message }

type Action struct {
	Recipe  string           `yaml:"recipe,omitempty" json:"recipe,omitempty"`
	Inputs  map[string]Input `yaml:"inputs,omitempty" json:"inputs,omitempty"`
	Command []string         `yaml:"command,omitempty" json:"command,omitempty"`
}

func (a *Action) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("trigger run must be a mapping")
	}
	fields := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !stringNode(key) || fields[key.Value] {
			return errors.New("trigger run requires unique named fields")
		}
		fields[key.Value] = true
		switch key.Value {
		case "recipe":
			if !stringNode(value) || value.Value == "" {
				return errors.New("run.recipe requires a recipe name")
			}
			a.Recipe = value.Value
		case "command":
			if value.Kind != yaml.SequenceNode {
				return errors.New("run.command requires a list of literal argv strings")
			}
			a.Command = make([]string, len(value.Content))
			for index, arg := range value.Content {
				if !stringNode(arg) {
					return errors.New("run.command requires a list of literal argv strings")
				}
				a.Command[index] = arg.Value
			}
		case "inputs":
			if value.Kind != yaml.MappingNode {
				return errors.New("run.inputs must be a mapping")
			}
			if err := value.Decode(&a.Inputs); err != nil {
				return err
			}
		default:
			return &UnknownSettingError{message: fmt.Sprintf("unknown trigger run field %q", key.Value)}
		}
	}
	if fields["recipe"] == fields["command"] {
		return errors.New("run must select one recipe or one command")
	}
	return nil
}

type Conditions map[string]string

func (c *Conditions) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("trigger when must map fields to literal strings")
	}
	values := make(Conditions, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !stringNode(key) || !stringNode(value) {
			return errors.New("trigger when must map fields to literal strings")
		}
		if _, exists := values[key.Value]; exists {
			return fmt.Errorf("duplicate trigger condition %q", key.Value)
		}
		values[key.Value] = value.Value
	}
	*c = values
	return nil
}

// Input is either a literal string, including the empty string, or exactly
// one event field reference.
type Input struct {
	Literal *string
	From    string
}

func (i *Input) UnmarshalYAML(node *yaml.Node) error {
	switch {
	case stringNode(node):
		value := node.Value
		*i = Input{Literal: &value}
	case node.Kind == yaml.MappingNode && len(node.Content) == 2 &&
		stringNode(node.Content[0]) && node.Content[0].Value == "from" &&
		stringNode(node.Content[1]) && node.Content[1].Value != "":
		*i = Input{From: node.Content[1].Value}
	default:
		const problem = "trigger input must be a literal string or a single from field"
		if node.Kind == yaml.MappingNode {
			from, unknown := false, false
			for index := 0; index < len(node.Content); index += 2 {
				key, value := node.Content[index], node.Content[index+1]
				if !stringNode(key) {
					return errors.New(problem)
				}
				if key.Value == "from" {
					if from || !stringNode(value) || value.Value == "" {
						return errors.New(problem)
					}
					from = true
				} else {
					unknown = true
				}
			}
			if from && unknown {
				return &UnknownSettingError{message: problem}
			}
		}
		return errors.New(problem)
	}
	return nil
}

func (i *Input) UnmarshalJSON(raw []byte) error {
	// YAML can reject or fold characters in a JSON string (DEL, NEL).
	// Keep the literal exactly as the worker encoded it.
	if len(raw) > 0 && raw[0] == '"' {
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		*i = Input{Literal: &value}
		return nil
	}
	var node yaml.Node
	if err := yaml.Unmarshal(raw, &node); err != nil {
		return err
	}
	if len(node.Content) != 1 {
		return errors.New("invalid trigger input")
	}
	return i.UnmarshalYAML(node.Content[0])
}

func (i Input) MarshalYAML() (any, error) {
	if i.Literal != nil && i.From == "" {
		return *i.Literal, nil
	}
	if i.Literal == nil && i.From != "" {
		return map[string]string{"from": i.From}, nil
	}
	return nil, errors.New("trigger input must have one literal or from field")
}

func (i Input) MarshalJSON() ([]byte, error) {
	value, err := i.MarshalYAML()
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func stringNode(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Tag == "!!str"
}

// Parse accepts the inline YAML or JSON list used by box create and box set.
// Only an explicit empty sequence clears a previously selected list.
func Parse(raw string) (List, error) {
	var list List
	if err := strictyaml.Decode([]byte(raw), &list); err != nil {
		return nil, err
	}
	if list == nil {
		return nil, errors.New("triggers must be a list; use [] to clear it")
	}
	return list, list.Validate()
}

func (l List) Validate() error {
	seen := make(map[string]bool, len(l))
	for _, e := range l {
		if err := layout.ValidateName("trigger", e.Name); err != nil {
			return err
		}
		if seen[e.Name] {
			return fmt.Errorf("duplicate trigger name %q", e.Name)
		}
		seen[e.Name] = true
		if err := e.validate(); err != nil {
			return fmt.Errorf("trigger %q: %w", e.Name, err)
		}
	}
	return nil
}

func (e Entry) validate() error {
	switch e.On {
	case BoxStarted, BoxStopped, BoxRecreated, SessionStarted, AgentSessionStarted:
	default:
		return fmt.Errorf("unknown event %q", e.On)
	}
	for field := range e.When {
		if !e.On.Allows(field) {
			return fmt.Errorf("when field %q is unavailable for %s", field, e.On)
		}
	}
	if e.Run.Recipe != "" {
		if e.Run.Command != nil {
			return errors.New("run must select one recipe or one command")
		}
		if err := layout.ValidateName("recipe", e.Run.Recipe); err != nil {
			return err
		}
		if e.On == BoxStopped {
			return errors.New("choose an event with a running source or use run.command with recipe run NAME RUNNING_PEER")
		}
		for name, input := range e.Run.Inputs {
			if _, err := input.MarshalYAML(); err != nil {
				return fmt.Errorf("input %q: %w", name, err)
			}
			if input.From != "" && !e.On.Allows(input.From) {
				return fmt.Errorf("input %q cannot bind %q for %s", name, input.From, e.On)
			}
		}
		return nil
	}
	if len(e.Run.Command) == 0 || e.Run.Command[0] == "" {
		return errors.New("run must select one recipe or one command")
	}
	if e.Run.Inputs != nil {
		return errors.New("run.inputs belongs to run.recipe; put literal recipe inputs in the command argv")
	}
	for _, arg := range e.Run.Command {
		if strings.ContainsRune(arg, 0) {
			return errors.New("command argv cannot contain NUL")
		}
	}
	return nil
}

// ProjectUpgradeManifestTriggers projects only the typed trigger action and
// input-reference objects during explicit space upgrade. The ordinary YAML
// decoder remains strict. Aliases and merges in the surrounding manifest and
// entry mapping are projected at their use site; other maps are untouched.
func ProjectUpgradeManifestTriggers(node *yaml.Node) *yaml.Node {
	return projectUpgradeField(node, "triggers", projectUpgradeEntries)
}

func projectUpgradeField(n *yaml.Node, name string, project func(*yaml.Node) *yaml.Node) *yaml.Node {
	return projectUpgradeNode(n, func(n *yaml.Node) *yaml.Node {
		return projectUpgradeMapping(n, true, func(key, value *yaml.Node) (*yaml.Node, bool) {
			if currentUpgradeField(key) == name {
				return project(value), true
			}
			return value, true
		})
	})
}

func currentUpgradeField(key *yaml.Node) string {
	seen := map[*yaml.Node]bool{}
	for key.Kind == yaml.AliasNode && key.Alias != nil && !seen[key] {
		seen[key] = true
		key = key.Alias
	}
	if stringNode(key) {
		return key.Value
	}
	return ""
}

func projectUpgradeEntries(n *yaml.Node) *yaml.Node {
	return projectUpgradeNode(n, func(n *yaml.Node) *yaml.Node {
		if n.Kind != yaml.SequenceNode {
			return n
		}
		copied := *n
		copied.Content = make([]*yaml.Node, len(n.Content))
		for i, entry := range n.Content {
			copied.Content[i] = projectUpgradeField(entry, "run", projectUpgradeAction)
		}
		return &copied
	})
}

func projectUpgradeAction(n *yaml.Node) *yaml.Node {
	return projectUpgradeNode(n, func(n *yaml.Node) *yaml.Node {
		return projectUpgradeMapping(n, false, func(key, value *yaml.Node) (*yaml.Node, bool) {
			if !stringNode(key) {
				return value, true
			}
			switch key.Value {
			case "recipe", "command":
				return value, true
			case "inputs":
				return projectUpgradeInputs(value), true
			default:
				return nil, false
			}
		})
	})
}

func projectUpgradeInputs(n *yaml.Node) *yaml.Node {
	return projectUpgradeNode(n, func(n *yaml.Node) *yaml.Node {
		return projectUpgradeMapping(n, true, func(_ *yaml.Node, value *yaml.Node) (*yaml.Node, bool) {
			projected := projectUpgradeNode(value, func(input *yaml.Node) *yaml.Node {
				return projectUpgradeMapping(input, false, func(key, value *yaml.Node) (*yaml.Node, bool) {
					return value, !stringNode(key) || key.Value == "from"
				})
			})
			return projected, true
		})
	})
}

// Copy the alias node and its projected target at this use site. An anchored
// value elsewhere in the manifest retains its original content. yaml.v3
// reports recursive aliases when it decodes the retained node.
func projectUpgradeNode(n *yaml.Node, project func(*yaml.Node) *yaml.Node) *yaml.Node {
	if n.Kind != yaml.AliasNode {
		return project(n)
	}
	return projectUpgradeAlias(n, project, map[*yaml.Node]bool{})
}

func projectUpgradeAlias(n *yaml.Node, project func(*yaml.Node) *yaml.Node, seen map[*yaml.Node]bool) *yaml.Node {
	if n.Kind != yaml.AliasNode {
		return project(n)
	}
	if n.Alias == nil || seen[n] {
		return n
	}
	seen[n] = true
	copied := *n
	copied.Alias = projectUpgradeAlias(n.Alias, project, seen)
	return &copied
}

func projectUpgradeMapping(n *yaml.Node, merge bool, field func(*yaml.Node, *yaml.Node) (*yaml.Node, bool)) *yaml.Node {
	return projectUpgradeMappingSeen(n, merge, field, map[*yaml.Node]bool{})
}

func projectUpgradeMappingSeen(n *yaml.Node, merge bool, field func(*yaml.Node, *yaml.Node) (*yaml.Node, bool), seen map[*yaml.Node]bool) *yaml.Node {
	if n.Kind != yaml.MappingNode || seen[n] {
		return n
	}
	seen[n] = true
	defer delete(seen, n)
	result := *n
	result.Content = make([]*yaml.Node, 0, len(n.Content))
	projectMerge := func(value *yaml.Node) *yaml.Node {
		return projectUpgradeNode(value, func(target *yaml.Node) *yaml.Node {
			return projectUpgradeMappingSeen(target, merge, field, seen)
		})
	}
	for i := 0; i < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if merge && key.ShortTag() == "!!merge" {
			if value.Kind == yaml.SequenceNode {
				seq := *value
				seq.Content = make([]*yaml.Node, len(value.Content))
				for j, item := range value.Content {
					seq.Content[j] = projectMerge(item)
				}
				value = &seq
			} else {
				value = projectMerge(value)
			}
			result.Content = append(result.Content, key, value)
		} else if projected, keep := field(key, value); keep {
			result.Content = append(result.Content, key, projected)
		}
	}
	return &result
}
