package modelcatalog

import (
	"slices"
	"strings"
)

// Resolution separates the submitted operands from evidence suitable for
// comparing a later report. An unmapped literal has no comparable key.
type Resolution struct {
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Key     string `json:"key,omitempty"`
	Level   string `json:"level,omitempty"`
	Source  string `json:"source,omitempty"`
	Version string `json:"version,omitempty"`
}

// Only versions from the same series are comparable. Remember a
// collision even if a later row belongs to the first series again.
func (c *Catalog) addSeries(series map[string]string, alias, group string, m Model) {
	if alias == "" || group == "" {
		return
	}
	if old, ok := series[alias]; ok && old != group {
		delete(c.Families, alias)
		series[alias] = ""
		return
	}
	series[alias] = group
	c.addFamily(alias, m)
}

func (c *Catalog) addFamily(name string, m Model) {
	if name == "" || m.Number == "" {
		return
	}
	old := c.Families[name]
	cmp := compareVersion(m.Number, old.Number)
	if old.ID == "" || cmp > 0 || cmp == 0 && m.ID <= old.ID {
		c.Families[name] = m
	}
}

// Resolve uses one installation's table, with scoped keys for providers.
// A missing catalog is an absence of evidence. A caller that cannot
// safely read the storage must handle that error separately.
func (c *Catalog) Resolve(source, model, effort string, independentLevels ...string) Resolution {
	r := Resolution{Model: model, Effort: effort}
	// Some adapters expose a vocabulary independent of a selected ID.
	// A model-specific table alone is insufficient to establish this.
	if slices.Contains(independentLevels, effort) {
		r.Level = effort
	}
	if c == nil {
		return r
	}
	r.Source, r.Version = source, c.Version
	m, ok := c.Models[model]
	if !ok {
		m, ok = c.Families[model]
	}
	if !ok || model == "" {
		return r
	}
	r.Model, r.Key = m.ID, m.ID
	if m.Base != "" {
		r.Key = m.Base
	}
	if m.Level != "" {
		r.Level = m.Level
		r.Effort = ""
	} else if slices.Contains(m.Efforts, effort) {
		r.Level = effort
	}
	return r
}

func (m Model) display() string {
	if m.Family == "" || m.Number == "" {
		return m.ID
	}
	return strings.ToUpper(m.Family[:1]) + m.Family[1:] + " " + m.Number
}

// Report identifies an observed key or a unique native label, never a
// floating family. The provider is empty for an unscoped agent.
func (c *Catalog) Report(provider, key, label string) (Model, bool) {
	if c == nil {
		return Model{}, false
	}
	if key != "" {
		if provider != "" && !strings.HasPrefix(key, provider+"/") {
			return Model{}, false
		}
		m, ok := c.Models[key]
		return m, ok
	}
	if label == "" {
		return Model{}, false
	}
	var match Model
	for _, m := range c.Models {
		if provider != "" && !strings.HasPrefix(m.ID, provider+"/") {
			continue
		}
		if m.NativeName != label {
			continue
		}
		if match.ID != "" && match.ID != m.ID {
			return Model{}, false
		}
		match = m
	}
	return match, match.ID != ""
}

// Display qualifies collisions with their exact key. A label supplied by
// the agent is preserved separately and may itself be ambiguous.
func (c *Catalog) Display(key string) string {
	if c == nil {
		return key
	}
	m, ok := c.Models[key]
	if !ok {
		return key
	}
	label := m.display()
	for id, other := range c.Models {
		if id != key && other.display() == label {
			return label + " (" + key + ")"
		}
	}
	return label
}
