// Package modelcatalog stores installed-agent model evidence by image identity.
package modelcatalog

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

type Model struct {
	ID         string   `json:"id"`
	NativeName string   `json:"native_name,omitempty"`
	Family     string   `json:"family,omitempty"`
	Number     string   `json:"number,omitempty"`
	Base       string   `json:"base,omitempty"`
	Level      string   `json:"level,omitempty"`
	Efforts    []string `json:"efforts,omitempty"`
}

type Catalog struct {
	Version  string           `json:"version"`
	Platform string           `json:"platform"`
	Families map[string]Model `json:"families"`
	Models   map[string]Model `json:"models"`
}

var (
	codexFamily = regexp.MustCompile(`^gpt-([0-9]+(?:\.[0-9]+)*)-([a-z][a-z0-9]*(?:-[a-z0-9]+)*)$`)
	versionID   = regexp.MustCompile(`^[0-9][0-9A-Za-z.+-]*$`)
)

func InstalledVersion(raw []byte) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	if !versionID.MatchString(v.Version) {
		return "", errors.New("installed package metadata has no valid version")
	}
	return v.Version, nil
}

// NormalizeCodex keeps visible IDs and their advertised
// efforts. Only numeric GPT IDs contribute to floating families.
func NormalizeCodex(raw []byte, version, platform string) (*Catalog, error) {
	if !versionID.MatchString(version) || platform == "" {
		return nil, errors.New("catalog needs an installed Codex version and platform")
	}
	var reply struct {
		Models []struct {
			ID         string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
			Levels     []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	out := &Catalog{Version: version, Platform: platform, Families: map[string]Model{}, Models: map[string]Model{}}

	for _, row := range reply.Models {
		if row.Visibility != "list" || row.ID == "" {
			continue
		}
		model := out.Models[row.ID]
		model.ID = row.ID
		model.NativeName = row.Name
		if key := codexFamily.FindStringSubmatch(row.ID); key != nil {
			model.Family, model.Number = key[2], key[1]
		}
		for _, level := range row.Levels {
			if level.Effort != "" {
				model.Efforts = append(model.Efforts, level.Effort)
			}
		}
		slices.Sort(model.Efforts)
		model.Efforts = slices.Compact(model.Efforts)
		out.Models[row.ID] = model
		out.addFamily(model.Family, model)
	}
	if len(out.Models) == 0 {
		return nil, errors.New("bundled catalog has no visible Codex models")
	}
	return out, nil
}

// Numeric components compare by magnitude. Trailing zero components tie.
func compareVersion(left, right string) int {
	a, b := strings.Split(left, "."), strings.Split(right, ".")
	for i := 0; i < max(len(a), len(b)); i++ {
		var n, m string
		if i < len(a) {
			n = strings.TrimLeft(a[i], "0")
		}
		if i < len(b) {
			m = strings.TrimLeft(b[i], "0")
		}
		if len(n) != len(m) {
			return len(n) - len(m)
		}
		if n != m {
			return strings.Compare(n, m)
		}
	}
	return 0
}
