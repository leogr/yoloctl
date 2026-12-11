package hostdefinitions

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type Choice string

const (
	Add      Choice = "add"
	KeepMine Choice = "keep-mine"
	Replace  Choice = "replace"
	Skip     Choice = "skip"
)

type Decision struct {
	Key
	Choice Choice `json:"choice"`
}

// Plan contains only decisions and the digest of the review they came from.
type Plan struct {
	ReviewSHA256 string     `json:"review_sha256"`
	Decisions    []Decision `json:"decisions"`
}

type Comparison struct {
	Key
	Incoming string   `json:"incoming_sha256"`
	Local    string   `json:"local_sha256,omitempty"`
	Choices  []Choice `json:"choices"`
}

type Review struct {
	Items             []Comparison `json:"items"`
	BuiltinsMayDiffer bool         `json:"builtins_may_differ"`
	Plan              Plan         `json:"plan"`
	UninspectedSpaces []string     `json:"uninspected_spaces,omitempty"`
}

// Compare binds the inventory to the caller's archive and destination scope.
// The returned plan is a skeleton with identical items already acknowledged.
func Compare(incoming, local Library, scope string) (Review, error) {
	localByKey := indexItems(local.Items)
	folded := make(map[string]Key, len(local.Items))
	for _, item := range local.Items {
		folded[strings.ToLower(item.String())] = item.Key
	}
	out := Review{BuiltinsMayDiffer: incoming.Version != local.Version || incoming.Builtins != local.Builtins}
	items := slices.Clone(incoming.Items)
	sortItems(items)
	for _, item := range items {
		if other, ok := folded[strings.ToLower(item.String())]; ok && other != item.Key {
			return Review{}, fmt.Errorf("host definition %s conflicts by case with local %s", item.Key, other)
		}
		cmp := Comparison{Key: item.Key, Incoming: item.SHA256, Local: localByKey[item.Key].SHA256}
		decision := Decision{Key: item.Key}
		switch {
		case item.Kind == Role:
			cmp.Choices = []Choice{Skip}
		case cmp.Local == "":
			cmp.Choices = []Choice{Add, Skip}
		case cmp.Local == cmp.Incoming:
			cmp.Choices = []Choice{KeepMine}
			decision.Choice = KeepMine
		default:
			cmp.Choices = []Choice{KeepMine, Replace, Skip}
		}
		out.Items = append(out.Items, cmp)
		out.Plan.Decisions = append(out.Plan.Decisions, decision)
	}
	snapshot := struct {
		Scope    string
		Incoming Library
		Local    Library
	}{scope, incoming, local}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return Review{}, err
	}
	out.Plan.ReviewSHA256 = digest(raw)
	return out, nil
}

func indexItems(items []Item) map[Key]Item {
	out := make(map[Key]Item, len(items))
	for _, item := range items {
		out[item.Key] = item
	}
	return out
}

type Change struct {
	Before Item
	After  Item
}

// Select returns the full prospective catalog and the ordered writes. Keep
// mine and Skip leave any same-name local definition in the prospect.
func Select(review Review, plan Plan, incoming, local Library) ([]Item, []Change, error) {
	if plan.ReviewSHA256 != review.Plan.ReviewSHA256 {
		return nil, nil, errors.New("host definitions or import options changed after review")
	}
	if len(plan.Decisions) != len(review.Items) {
		return nil, nil, errors.New("select one choice for each reviewed host definition")
	}
	selected := indexItems(local.Items)
	archive := indexItems(incoming.Items)
	decisions := make(map[Key]Choice, len(plan.Decisions))
	for _, decision := range plan.Decisions {
		if _, exists := decisions[decision.Key]; exists {
			return nil, nil, fmt.Errorf("duplicate choice for %s", decision.Key)
		}
		decisions[decision.Key] = decision.Choice
	}
	var changes []Change
	for _, cmp := range review.Items {
		choice := decisions[cmp.Key]
		if !slices.Contains(cmp.Choices, choice) {
			return nil, nil, fmt.Errorf("select one of %v for %s", cmp.Choices, cmp.Key)
		}
		if choice == Add || choice == Replace {
			item := archive[cmp.Key]
			changes = append(changes, Change{Before: selected[cmp.Key], After: item})
			selected[cmp.Key] = item
		}
	}
	items := make([]Item, 0, len(selected))
	for _, item := range selected {
		items = append(items, item)
	}
	sortItems(items)
	return items, changes, nil
}
