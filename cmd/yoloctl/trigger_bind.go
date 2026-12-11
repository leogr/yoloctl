package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/trigger"
)

type triggerValue struct {
	value string
	found bool
	err   error
}

// kept by one event so all matched entries use the same observed field values.
type triggerValues struct {
	seen    map[string]triggerValue
	observe func(string) triggerValue
}

func (v *triggerValues) get(field string) triggerValue {
	if val, ok := v.seen[field]; ok {
		return val
	}
	val := v.observe(field)
	v.seen[field] = val
	return val
}

func bindTriggerAction(source string, entry trigger.Entry, values *triggerValues) ([]string, bool, error) {
	var conditionError error
	for _, field := range slices.Sorted(maps.Keys(entry.When)) {
		actual := values.get(field)
		switch {
		case actual.err != nil:
			if conditionError == nil {
				conditionError = fmt.Errorf("cannot read condition field %s: %w", field, actual.err)
			}
		case !actual.found:
			if conditionError == nil {
				conditionError = fmt.Errorf("condition field %s is unavailable", field)
			}
		case actual.value != entry.When[field]:
			return nil, false, nil
		}
	}
	if conditionError != nil {
		return nil, true, conditionError
	}
	if entry.Run.Recipe == "" {
		return slices.Clone(entry.Run.Command), true, nil
	}
	argv := []string{"recipe", "run", entry.Run.Recipe, source}
	for _, name := range slices.Sorted(maps.Keys(entry.Run.Inputs)) {
		input := entry.Run.Inputs[name]
		var value string
		if input.Literal != nil {
			value = *input.Literal
		} else {
			actual := values.get(input.From)
			if actual.err != nil {
				return nil, true, fmt.Errorf("cannot read recipe input field %s: %w", input.From, actual.err)
			}
			if !actual.found {
				return nil, true, fmt.Errorf("recipe input field %s is unavailable", input.From)
			}
			value = actual.value
		}
		if strings.ContainsRune(value, 0) {
			return nil, true, fmt.Errorf("recipe input %s cannot contain NUL", name)
		}
		argv = append(argv, "--input="+name+"="+value)
	}
	return argv, true, nil
}
