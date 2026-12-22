package modelcatalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/safepath"
)

const (
	OpenCodePackage      = "@opencode/cli"
	OpenCodeArtifact     = agentnpm.Prefix + "/share/yoloctl/opencode-models.json"
	OpenCodeCatalogLabel = "io.yoloctl.agent.opencode-bundled-models"
)

// DecodeOpenCodeCapture accepts the same stream from the private build
// and the confined update. Check the directory before discarding it.
func DecodeOpenCodeCapture(raw []byte, installed, platform string) (*OpenCodeCatalog, error) {
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	var directory string
	var reply json.RawMessage
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&manifest) != nil || manifest.Name != OpenCodePackage || manifest.Version != installed ||
		dec.Decode(&directory) != nil || directory == "" || dec.Decode(&reply) != nil || !errors.Is(dec.Decode(new(json.RawMessage)), io.EOF) {
		return nil, errors.New("mismatched OpenCode installation or capture")
	}
	var scope struct {
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	}
	if json.Unmarshal(reply, &scope) != nil || scope.Location.Directory != directory {
		return nil, errors.New("OpenCode model list belongs to another location")
	}
	return NormalizeOpenCode(reply, installed, platform)
}

// A signed-out installation describes names, never account entitlements or
// the current picker's default. Do not retain provider options or headers.
type OpenCodeCatalog struct {
	Version  string          `json:"version"`
	Platform string          `json:"platform"`
	Models   []openCodeModel `json:"models"`
}

type openCodeModel struct {
	Provider string   `json:"providerID"`
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Family   string   `json:"family,omitempty"`
	Variants []string `json:"variants,omitempty"`
}

// NormalizeOpenCode projects the chat response of GET /api/model. The
// caller verifies the capture's package version against the installation.
func NormalizeOpenCode(raw []byte, version, platform string) (*OpenCodeCatalog, error) {
	var reply struct {
		Data []struct {
			Provider string `json:"providerID"`
			ID       string `json:"id"`
			Name     string `json:"name"`
			Family   string `json:"family"`
			Enabled  bool   `json:"enabled"`
			Variants []struct {
				ID string `json:"id"`
			} `json:"variants"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	c := &OpenCodeCatalog{Version: version, Platform: platform}
	for _, r := range reply.Data {
		if !r.Enabled {
			continue
		}
		m := openCodeModel{Provider: r.Provider, ID: r.ID, Name: r.Name, Family: r.Family}
		for _, v := range r.Variants {
			if v.ID != "" {
				m.Variants = append(m.Variants, v.ID)
			}
		}
		slices.Sort(m.Variants)
		m.Variants = slices.Compact(m.Variants)
		c.Models = append(c.Models, m)
	}
	if c.table() == nil {
		return nil, errors.New("no usable OpenCode catalog")
	}
	return c, nil
}

// Rebuild winners from scoped rows on read. Native families can span
// multiple series (e.g. Gemini). Only a recognized numeric series proves
// an alias. An exact native ID always wins in Catalog.Resolve.
func (c *OpenCodeCatalog) table() *Catalog {
	if c == nil || !versionID.MatchString(c.Version) || c.Platform == "" || len(c.Models) == 0 {
		return nil
	}
	table := &Catalog{Version: c.Version, Platform: c.Platform, Models: make(map[string]Model), Families: make(map[string]Model)}
	series := make(map[string]string)
	for _, r := range c.Models {
		if r.Provider == "" || strings.Contains(r.Provider, "/") || r.ID == "" || strings.Contains(r.Provider+r.ID, "#") || strings.IndexFunc(r.Provider+r.ID+r.Name+r.Family, unicode.IsControl) >= 0 {
			return nil
		}
		for _, v := range r.Variants {
			if v == "" || strings.Contains(v, "#") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
				return nil
			}
		}
		key := r.Provider + "/" + r.ID
		if _, ok := table.Models[key]; ok {
			return nil
		}
		group, family, number := piSeries(r.ID)
		m := Model{ID: key, NativeName: r.Name, Family: family, Number: number, Efforts: r.Variants}
		table.Models[key] = m
		if group != "" {
			table.addSeries(series, r.Provider+"/"+family, group+"/"+r.Family, m)
		}
	}
	return table
}

func openCodePath(kind, identity, platform string) string {
	key := sha256.Sum256([]byte(identity + "\x00" + platform))
	return filepath.Join(registryDirectory, "opencode", kind, fmt.Sprintf("%x.json", key))
}

type openCodeRecord struct {
	Identity string           `json:"identity"`
	Catalog  *OpenCodeCatalog `json:"catalog"`
}

// SaveOpenCodeUpdate with a nil catalog withdraws image evidence before
// npm can change the installation, including an interrupted update.
func (r Registry) SaveOpenCodeUpdate(container, platform string, c *OpenCodeCatalog) error {
	return r.saveOpenCode("containers", container, platform, c)
}

func (r Registry) saveOpenCode(kind, identity, platform string, c *OpenCodeCatalog) error {
	if identity == "" || platform == "" || c != nil && (c.Platform != platform || c.table() == nil) {
		return errors.New("invalid OpenCode installation identity or catalog")
	}
	raw, err := json.Marshal(openCodeRecord{identity, c})
	if err != nil {
		return err
	}
	return safepath.WriteFile(r.Root, openCodePath(kind, identity, platform), raw, 0600)
}

func (r Registry) OpenCode(image, container, platform string) (*Catalog, error) {
	c, err := r.readOpenCodeCapture(image, container, platform)
	if err != nil {
		return nil, err
	}
	return c.table(), nil
}

// OpenCodeCapture is the previous installation's evidence. An unchanged
// executable can keep it if npm or the optional refresh fails.
func (r Registry) OpenCodeCapture(image, container, platform string) (*OpenCodeCatalog, error) {
	c, err := r.readOpenCodeCapture(image, container, platform)
	if err != nil || c.table() == nil {
		return nil, err
	}
	return c, nil
}

func (r Registry) readOpenCodeCapture(image, container, platform string) (*OpenCodeCatalog, error) {
	if container == "" || platform == "" {
		return nil, nil
	}
	identity := container
	raw, err := safepath.ReadFile(r.Root, openCodePath("containers", container, platform), ImageMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) && image != "" {
		identity = image
		raw, err = safepath.ReadFile(r.Root, openCodePath("images", image, platform), ImageMetadataLimit)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record openCodeRecord
	if json.Unmarshal(raw, &record) != nil || record.Identity != identity || record.Catalog == nil || record.Catalog.Platform != platform {
		return nil, nil
	}
	return record.Catalog, nil
}
