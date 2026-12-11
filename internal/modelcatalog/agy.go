package modelcatalog

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// AgyCatalog contains the base slugs from one successful model listing.
type AgyCatalog []string

var (
	agyGeminiFamily = regexp.MustCompile(`^gemini-([0-9]+(?:[.-][0-9]+)*)-([a-z][a-z0-9]*)$`)
	agyClaudeFamily = regexp.MustCompile(`^claude-(opus|sonnet)-([0-9]+(?:[.-][0-9]+)*)$`)
	agySlug         = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)
)

// These base slugs come from the installed agy catalog. Native agy validates
// the separate effort flag against the selected model.
var agySeed = AgyCatalog{
	"gemini-4-neon",
	"gemini-4-carbon",
	"gemini-4-hydrogen",
	"claude-opus-5-5",
	"claude-sonnet-5-5",
}

// NormalizeAgy reads the native JSON command result. Error and logged-out
// results have no usable model table. Labels and other response data are not
// kept in the controller's catalog.
func NormalizeAgy(raw []byte) (AgyCatalog, error) {
	var reply struct {
		Command struct {
			Data struct {
				Models []struct {
					ID string `json:"id"`
				} `json:"models"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	var catalog AgyCatalog
	for _, row := range reply.Command.Data.Models {
		if !agySlug.MatchString(row.ID) {
			continue
		}
		id := row.ID
		if base, suffix, ok := splitLastDash(id); ok && agyEffort(suffix) {
			id = base
		}
		catalog = append(catalog, id)
	}
	slices.Sort(catalog)
	catalog = slices.Compact(catalog)
	if len(catalog) == 0 {
		return nil, errors.New("agy did not return a usable model catalog")
	}
	return catalog, nil
}

// ResolveAgyModel replaces a family with the newest matching base slug.
// Explicit model IDs and labels pass through. A known family absent from
// a captured table leaves native selection in effect.
func (catalog AgyCatalog) ResolveAgyModel(model string) (string, bool) {
	if model == "" {
		return model, true
	}
	if len(catalog) == 0 {
		catalog = agySeed
	}
	best, version := "", ""
	for _, id := range catalog {
		if id == model {
			return id, true
		}
		family, number := agyFamily(id)
		if family != model {
			continue
		}
		number = strings.ReplaceAll(number, "-", ".")
		cmp := compareVersion(number, version)
		if best == "" || cmp > 0 || cmp == 0 && id < best {
			best, version = id, number
		}
	}
	if best != "" {
		return best, true
	}
	for _, id := range agySeed {
		if family, _ := agyFamily(id); family == model {
			return "", false
		}
	}
	return model, true
}

func agyFamily(id string) (family, number string) {
	if match := agyGeminiFamily.FindStringSubmatch(id); match != nil {
		return match[2], match[1]
	}
	if match := agyClaudeFamily.FindStringSubmatch(id); match != nil {
		return match[1], match[2]
	}
	return "", ""
}

// AgyModelHasEffort recognizes a literal slug or display label that already
// carries its own effort. agy rejects a separate effort flag with either form.
func AgyModelHasEffort(model string) bool {
	_, suffix, _ := splitLastDash(model)
	if agyEffort(suffix) {
		return true
	}
	_, suffix, _ = strings.Cut(model, " (")
	return strings.HasSuffix(suffix, ")") && agyEffort(strings.ToLower(strings.TrimSuffix(suffix, ")")))
}

func splitLastDash(s string) (string, string, bool) {
	i := strings.LastIndexByte(s, '-')
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+1:], true
}

func agyEffort(s string) bool {
	return slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, s)
}
