package recipe

import (
	"bytes"
	"fmt"

	"github.com/leogr/yoloctl/internal/strictyaml"
	"gopkg.in/yaml.v3"
)

// ParseRecipe strictly decodes one recipe file and records, from a second pass
// over its YAML nodes, each step's line and the file order of extra screens.
func ParseRecipe(raw []byte) (*Recipe, error) {
	var r Recipe
	if err := strictyaml.Decode(raw, &r); err != nil {
		return nil, err
	}
	root, err := document(raw)
	if err != nil {
		return nil, err
	}
	r.lines = map[*Step]int{}
	if steps := mapValue(root, "steps"); steps != nil {
		recordLines(r.Steps, steps, r.lines)
	}
	r.extraOrder = map[string][]string{}
	if extra := mapValue(root, "extra_screens"); extra != nil && extra.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(extra.Content); i += 2 {
			r.extraOrder[extra.Content[i].Value] = mapKeys(extra.Content[i+1])
		}
	}
	return &r, nil
}

// ParseScreenSet strictly decodes one screen-set file and keeps its screens'
// file order (which screen wins when several match).
func ParseScreenSet(raw []byte) (*ScreenSet, error) {
	var s ScreenSet
	if err := strictyaml.Decode(raw, &s); err != nil {
		return nil, err
	}
	root, err := document(raw)
	if err != nil {
		return nil, err
	}
	s.order = mapKeys(mapValue(root, "screens"))
	return &s, nil
}

// Line is the file line of a step, or 0.
func (r *Recipe) Line(s *Step) int { return r.lines[s] }

func document(raw []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(raw)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, errEmpty
	}
	return resolve(doc.Content[0]), nil
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	m = resolve(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return resolve(m.Content[i+1])
		}
	}
	return nil
}

func mapKeys(m *yaml.Node) []string {
	m = resolve(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	out := make([]string, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		out = append(out, m.Content[i].Value)
	}
	return out
}

// recordLines walks decoded steps and their sequence node together.
func recordLines(steps []Step, seq *yaml.Node, lines map[*Step]int) {
	seq = resolve(seq)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return
	}
	for i := range steps {
		if i >= len(seq.Content) {
			return
		}
		n := resolve(seq.Content[i])
		s := &steps[i]
		lines[s] = n.Line
		recordLines(s.Then, mapValue(n, "then"), lines)
		recordLines(s.Else, mapValue(n, "else"), lines)
		if s.Repeat != nil {
			rep := mapValue(n, "repeat")
			recordLines(s.Repeat.Steps, mapValue(rep, "steps"), lines)
			recordLines(s.Repeat.Else, mapValue(rep, "else"), lines)
		}
	}
}
