package modelcatalog

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// AgyCatalog keeps the original choices from one account and version.
// Derive the base and fixed level only after preserving the exact ID.
type AgyCatalog []AgyEntry
type AgyEntry struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// Older captures recorded only the base ID. They provide no evidence
// about labels or effort variants.
func (m *AgyEntry) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		*m = AgyEntry{}
		return json.Unmarshal(raw, &m.ID)
	}
	type entry AgyEntry
	return json.Unmarshal(raw, (*entry)(m))
}

var (
	agyGeminiFamily = regexp.MustCompile(`^gemini-([0-9]+(?:[.-][0-9]+)*)-([a-z][a-z0-9]*)$`)
	agyClaudeFamily = regexp.MustCompile(`^claude-(opus|sonnet)-([0-9]+(?:[.-][0-9]+)*)$`)
	agySlug         = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)
)

// These base slugs come from the installed agy catalog. Native agy validates
// the separate effort flag against the selected model.
var agySeed = AgyCatalog{
	{ID: "gemini-4-neon"},
	{ID: "gemini-4-carbon"},
	{ID: "gemini-4-hydrogen"},
	{ID: "claude-opus-5-5"},
	{ID: "claude-sonnet-5-5"},
}

// NormalizeAgy retains only model keys and their native display names.
func NormalizeAgy(raw []byte) (AgyCatalog, error) {
	var reply struct {
		Command struct {
			Data struct {
				Models AgyCatalog `json:"models"`
			} `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	var catalog AgyCatalog
	for _, m := range reply.Command.Data.Models {
		if !agySlug.MatchString(m.ID) {
			continue
		}
		if strings.IndexFunc(m.Label, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
			m.Label = ""
		}
		catalog = append(catalog, m)
	}
	if len(catalog) == 0 {
		return nil, errors.New("agy did not return a usable model catalog")
	}
	slices.SortFunc(catalog, func(a, b AgyEntry) int {
		if a.ID != b.ID {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Label, b.Label)
	})
	return slices.Compact(catalog), nil
}

func (catalog AgyCatalog) Table(version string) *Catalog {
	if len(catalog) == 0 {
		catalog = agySeed
	}
	c := &Catalog{Version: version, Models: map[string]Model{}, Families: map[string]Model{}}
	series := map[string]string{}
	for _, entry := range catalog {
		id, level := entry.ID, ""
		if base, suffix, ok := splitLastDash(id); ok && agyEffort(suffix) {
			id, level = base, suffix
		}
		family, number := agyFamily(id)
		base := c.Models[id]
		base.ID, base.Family, base.Number = id, family, strings.ReplaceAll(number, "-", ".")
		if level != "" {
			base.Efforts = append(base.Efforts, level)
			c.Models[entry.ID] = Model{ID: entry.ID, Base: id, Level: level, NativeName: entry.Label}
		} else {
			base.NativeName = entry.Label
		}
		c.Models[id] = base
		group, _, _ := strings.Cut(id, "-")
		c.addSeries(series, family, group, base)
	}
	return c
}

func (catalog AgyCatalog) Resolve(version, model, effort string) Resolution {
	source := "agy account catalog"
	if len(catalog) == 0 {
		source = "agy shipped catalog"
	}
	c := catalog.Table(version)
	r := c.Resolve(source, model, effort)
	if r.Key == "" {
		if m, ok := c.Report("", "", model); ok {
			r = c.Resolve(source, m.ID, effort)
			r.Model = model // agy accepts the label itself as a single operand
		}
	}
	if AgyModelHasEffort(model) {
		r.Effort = ""
	}
	return r
}

func (catalog AgyCatalog) ResolveAgyModel(model string) (string, bool) {
	r := catalog.Resolve("", model, "")
	return r.Model, r.Key != "" || model == ""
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
