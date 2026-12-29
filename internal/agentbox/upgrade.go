package agentbox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/manifestio"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/trigger"
	"gopkg.in/yaml.v3"
)

// unsupportedSavedManifestSetting only selects a remedy; no ordinary
// declaration reader decodes or publishes an incompatible manifest.
func unsupportedSavedManifestSetting(err error) bool {
	var triggerUnknown *trigger.UnknownSettingError
	if errors.As(err, &triggerUnknown) {
		return true
	}
	var typed *yaml.TypeError
	if !errors.As(err, &typed) || len(typed.Errors) == 0 {
		return false
	}
	for _, message := range typed.Errors {
		if !strings.Contains(message, ": field ") || !strings.Contains(message, " not found in type ") {
			return false
		}
	}
	return true
}

// UpgradeProjection is the declaration's current typed view before publication.
// It carries what the explicit space upgrade would write, without doing I/O.
type UpgradeProjection struct {
	Config          *Config
	Changed         bool
	UnknownSettings bool
	AddedTeam       bool
	DroppedFeatures []string
}

// ProjectUpgradeManifest is used only by the explicit space upgrade. The
// caller supplies the successfully loaded user catalog. With addTeam, a
// declaration that is still in schema 1 and declares the chat gets yolo.team.
// Inventory passes false, so that a prospective feature cannot establish
// membership.
func ProjectUpgradeManifest(raw []byte, userFeatures map[string]features.Feature, addTeam bool) (UpgradeProjection, error) {
	current, err := upgradeSchema(raw)
	if err != nil {
		return UpgradeProjection{}, err
	}
	c, err := ParseManifest(current)
	unknown := err != nil
	if unknown {
		var retired *RetiredSessionError
		if errors.As(err, &retired) {
			return UpgradeProjection{}, err
		}

		c, err = parseManifest(current, decodeUpgradeManifest)
		if err != nil {
			return UpgradeProjection{}, err
		}
	}
	// Parsing already gives the base its current name; the file keeps the old one.
	var stored struct {
		Image string `yaml:"image"`
	}
	if err := yaml.Unmarshal(current, &stored); err != nil {
		return UpgradeProjection{}, err
	}
	p := UpgradeProjection{Config: c, Changed: unknown || !bytes.Equal(raw, current) || stored.Image != c.Image, UnknownSettings: unknown}
	eligible := addTeam && IsSchemaOne(raw) && slices.Contains(c.Features, "yolo.chat.skill") && !slices.Contains(c.Features, "yolo.team")
	kept := make([]string, 0, len(c.Features))
	for _, name := range c.Features {
		if ocifeature.IsReference(name) {
			if _, err := ocifeature.Parse(name); err != nil {
				return UpgradeProjection{}, err
			}
			kept = append(kept, name)
			continue
		}
		if err := layout.ValidateName("feature", name); err != nil {
			return UpgradeProjection{}, err
		}
		if _, ok := userFeatures[name]; ok || features.IsBuiltin(name) {
			kept = append(kept, name)
			continue
		}
		if !slices.Contains(p.DroppedFeatures, name) {
			p.DroppedFeatures = append(p.DroppedFeatures, name)
		}
		p.Changed = true
	}
	if eligible {
		kept = append(kept, "yolo.team")
		p.AddedTeam, p.Changed = true, true
	}
	if len(p.DroppedFeatures) > 0 || eligible {
		c.Features = kept
	}
	return p, nil
}

func singleUpgradeDocument(raw []byte) (*yaml.Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var trailing yaml.Node
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("unexpected trailing YAML document (expected a single document in the stream)")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("box declaration must be a YAML mapping")
	}
	return doc.Content[0], nil
}

func decodeUpgradeManifest(raw []byte, out any) error {
	node, err := singleUpgradeDocument(raw)
	if err != nil {
		return err
	}
	node = trigger.ProjectUpgradeManifestTriggers(node)
	return node.Decode(out)
}

// LoadUpgradeView parallels Load's path and identity checks. Catalog errors
// must be returned before using this loader.
func LoadUpgradeView(space, name string, userFeatures map[string]features.Feature) (*Config, error) {
	path, err := layout.BoxPath(space, name)
	if err != nil {
		return nil, err
	}
	raw, err := manifestio.Read(path)
	if err != nil {
		return nil, err
	}
	if _, err := UpgradeManifestIdentity(raw, space, name); err != nil {
		return nil, UpgradeIdentityRepair(space, name, path, err)
	}
	projection, err := ProjectUpgradeManifest(raw, userFeatures, false)
	if err != nil {
		return nil, err
	}
	c := projection.Config
	if c.Space != space || c.Name != name {
		return nil, fmt.Errorf("box manifest identity does not match %s/%s", space, name)
	}
	c.path = path
	return c, nil
}

// DeclaredTeamUpgradeDue is a diagnostic for a retained declaration that
// cannot be projected. It looks only at the original schema and explicit
// feature list; any ambiguity leaves the addition undecided.
func DeclaredTeamUpgradeDue(raw []byte) bool {
	names, err := ReadCorrectiveFeatures(raw)
	return err == nil && IsSchemaOne(raw) && slices.Contains(names, "yolo.chat.skill") && !slices.Contains(names, "yolo.team")
}

// ReadCorrectiveFeatures reads only the original declared names for the
// custom-feature collision edit. It does not interpret other settings.
func ReadCorrectiveFeatures(raw []byte) ([]string, error) {
	var current struct {
		Features []string `yaml:"features"`
	}
	if err := readCorrectiveFields(raw, []string{"features"}, &current); err != nil {
		return nil, err
	}
	return current.Features, nil
}

// ReadCorrectiveRole reads only the two current role fields of an invalid
// declaration. It cannot convert or publish a declaration. An unreadable
// selection has to be chosen from its actual source by SelectEditedRole.
func ReadCorrectiveRole(raw []byte) (*Config, error) {
	var old struct {
		Role     string  `yaml:"role"`
		RoleText *string `yaml:"role_text"`
	}
	if err := readCorrectiveFields(raw, []string{"role", "role_text"}, &old); err != nil {
		return nil, err
	}
	return &Config{Role: old.Role, RoleText: old.RoleText}, nil
}

// ReadCorrectiveWorkdir reads only the box name and workdir of an invalid
// declaration, for the notice about an ephemeral workdir's other folder and
// for an edit of the workdir.
func ReadCorrectiveWorkdir(raw []byte) (*Config, error) {
	var old struct {
		Name    string  `yaml:"name"`
		Space   string  `yaml:"space"`
		Workdir Workdir `yaml:"workdir"`
	}
	if err := readCorrectiveFields(raw, []string{"name", "space", "workdir"}, &old); err != nil {
		return nil, err
	}
	c := &Config{Name: old.Name, Space: old.Space, Workdir: old.Workdir}
	c.dropEphemeralPaths()
	return c, nil
}

// ReadCorrectiveBinds reads only the fields that say what a declaration binds,
// also when another setting makes it invalid.
func ReadCorrectiveBinds(raw []byte) (*Config, error) {
	var c struct {
		Space   string  `yaml:"space"`
		Agent   string  `yaml:"agent"`
		Account string  `yaml:"account"`
		Workdir Workdir `yaml:"workdir"`
		Mounts  []Mount `yaml:"mounts"`
	}
	if err := readCorrectiveFields(raw, []string{"space", "agent", "account", "workdir", "mounts"}, &c); err != nil {
		return nil, err
	}
	return &Config{Space: c.Space, Agent: c.Agent, Account: c.Account, Workdir: c.Workdir, Mounts: c.Mounts}, nil
}

func readCorrectiveFields(raw []byte, names []string, out any) error {
	node, err := singleUpgradeDocument(raw)
	if err != nil {
		return err
	}
	return correctiveFieldNode(node, names, map[*yaml.Node]bool{}).Decode(out)
}

// The raw editor reads only current fields. Unrelated duplicate or invalid
// settings must not prevent repair; aliases and merges at the retained
// positions are still decoded by yaml.v3.
func correctiveFieldNode(n *yaml.Node, names []string, seen map[*yaml.Node]bool) *yaml.Node {
	if n == nil || seen[n] {
		return n
	}
	seen[n] = true
	defer delete(seen, n)
	copied := *n
	switch n.Kind {
	case yaml.AliasNode:
		copied.Alias = correctiveFieldNode(n.Alias, names, seen)
	case yaml.SequenceNode:
		copied.Content = make([]*yaml.Node, len(n.Content))
		for i, node := range n.Content {
			copied.Content[i] = correctiveFieldNode(node, names, seen)
		}
	case yaml.MappingNode:
		copied.Content = nil
		for i := 0; i < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.ShortTag() == "!!merge" {
				copied.Content = append(copied.Content, key, correctiveFieldNode(value, names, seen))
				continue
			}
			var field string
			if err := key.Decode(&field); err == nil && slices.Contains(names, field) {
				copied.Content = append(copied.Content, key, value)
			}
		}
	}
	return &copied
}
