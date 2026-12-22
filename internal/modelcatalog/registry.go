package modelcatalog

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	digest "github.com/opencontainers/go-digest"

	"github.com/leogr/yoloctl/internal/safepath"
)

// ImageModels holds the local registration for one image and platform.
type ImageModels struct {
	OpenCode     *OpenCodeCatalog `json:"-"`
	Pi           *PiCatalog       `json:"-"`
	CodexVersion string           `json:"codex_version,omitempty"`
	Codex        *Catalog         `json:"codex,omitempty"`
	AgyVersion   string           `json:"agy_version,omitempty"`
	// A non-nil value proves the image supports the managed requirements
	// projection. An empty value is an image with no original requirements.
	CodexSystemRequirements *string `json:"codex_system_requirements,omitempty"`
}

// ImageSelection summarizes the available model evidence for inspect.
type ImageSelection struct {
	Platform          string `json:"platform"`
	CodexVersion      string `json:"codex_version,omitempty"`
	CodexCatalog      bool   `json:"codex_catalog,omitempty"`
	AgyVersion        string `json:"agy_version,omitempty"`
	CodexRequirements bool   `json:"codex_requirements,omitempty"`
}

func (m *ImageModels) Selection(platform string) *ImageSelection {
	if m == nil || m.CodexVersion == "" && m.AgyVersion == "" && m.CodexSystemRequirements == nil {
		return nil
	}
	return &ImageSelection{
		Platform: platform, CodexVersion: m.CodexVersion,
		CodexCatalog: m.Codex != nil, AgyVersion: m.AgyVersion,
		CodexRequirements: m.CodexSystemRequirements != nil,
	}
}

// PreparedModels carries the normalized, read-only inputs from the controller
// to the worker owning the exact image pin. Inspect uses only ImageSelection.
type PreparedModels struct {
	ImageSelection
	CodexInputs *CodexProjectionInputs `json:"codex_inputs,omitempty"`
}

type CodexProjectionInputs struct {
	SystemRequirements string   `json:"system_requirements"`
	Catalog            *Catalog `json:"catalog,omitempty"`
}

func (m *ImageModels) Prepared(platform string) *PreparedModels {
	selection := m.Selection(platform)
	if selection == nil {
		return nil
	}
	out := &PreparedModels{ImageSelection: *selection}
	if m.CodexSystemRequirements != nil {
		out.CodexInputs = &CodexProjectionInputs{SystemRequirements: *m.CodexSystemRequirements, Catalog: m.Codex}
	}
	return out
}

// Registry survives controller restart in the owning VM's cache. An image
// registration binds the OCI target and platform to installed agent evidence.
// Identical versioned tables are shared even when multiple images use them.
type Registry struct{ Root string }

type imageRecord struct {
	Digest                  string  `json:"digest"`
	Platform                string  `json:"platform"`
	CodexVersion            string  `json:"codex_version,omitempty"`
	CodexTable              string  `json:"codex_table,omitempty"`
	AgyVersion              string  `json:"agy_version,omitempty"`
	CodexSystemRequirements *string `json:"codex_system_requirements,omitempty"`
}

// ImageMetadataLimit bounds reads of metadata files from user-provided images
// as well as cached tables. Real Codex bundled catalogs are around 1 MB.
const ImageMetadataLimit = 16 << 20

const (
	registryDirectory = "model-resolution"
	imageDirectory    = registryDirectory + "/images"
)

// These paths are private to the registry and relative to the native cache
// root supplied by layout.CacheRoot.
func imageRegistrationPath(image, platform string) string {
	key := sha256.Sum256([]byte(image + "\x00" + platform))
	return filepath.Join(imageDirectory, fmt.Sprintf("%x.json", key))
}

func codexTablePath(encoded []byte) string {
	key := sha256.Sum256(encoded)
	return filepath.Join(registryDirectory, "codex", fmt.Sprintf("%x.json", key))
}

func (r Registry) Save(image, platform string, models ImageModels) error {
	if _, err := digest.Parse(image); err != nil || platform == "" {
		return errors.New("model registration requires an exact image digest and platform")
	}
	if models.OpenCode != nil {
		if err := r.saveOpenCode("images", image, platform, models.OpenCode); err != nil {
			return err
		}
	}
	if models.Pi != nil {
		if err := r.savePi("images", image, platform, models.Pi); err != nil {
			return err
		}
	}
	entry := imageRecord{
		Digest: image, Platform: platform, CodexVersion: models.CodexVersion,
		AgyVersion: models.AgyVersion, CodexSystemRequirements: models.CodexSystemRequirements,
	}
	if models.Codex != nil {
		if models.Codex.Platform != platform || models.Codex.Version != models.CodexVersion {
			return errors.New("installed Codex table does not match the version and platform")
		}
		path, err := r.SaveCodexTable(models.Codex)
		if err != nil {
			return err
		}
		entry.CodexTable = path
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return safepath.WriteFile(r.Root, imageRegistrationPath(image, platform), data, 0o600)
}

// SaveCodexTable publishes a table shared by images and updated containers.
func (r Registry) SaveCodexTable(table *Catalog) (string, error) {
	raw, err := json.Marshal(table)
	if err != nil {
		return "", err
	}
	path := codexTablePath(raw)
	if err := safepath.WriteFile(r.Root, path, raw, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (r Registry) Load(image, platform string) (*ImageModels, error) {
	return r.load(image, platform, strictImage)
}

// Lookup returns nil without error only when the image record itself is absent.
// The tables referenced by an existing record must still be readable and valid.
func (r Registry) Lookup(image, platform string) (*ImageModels, error) {
	return r.load(image, platform, optionalImage)
}

// CodexPublication requires a matching image registration. A container
// update supersedes its bundled table but still needs the original base.
func (r Registry) CodexPublication(image, platform string, runtimeUpdate bool) (*ImageModels, error) {
	if runtimeUpdate {
		return r.load(image, platform, imageBaseOnly)
	}
	return r.load(image, platform, imageWithOptionalTable)
}

type imageRead int

const (
	strictImage imageRead = iota
	optionalImage
	imageBaseOnly
	imageWithOptionalTable
)

func (r Registry) load(image, platform string, mode imageRead) (*ImageModels, error) {
	if _, err := digest.Parse(image); err != nil || platform == "" {
		return nil, errors.New("model lookup requires an exact image digest and platform")
	}
	entry, err := r.readRecord(imageRegistrationPath(image, platform))
	if mode == optionalImage && errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if entry.Digest != image || entry.Platform != platform {
		return nil, errors.New("model registration does not match the pinned image and platform")
	}
	result := &ImageModels{
		CodexVersion: entry.CodexVersion, AgyVersion: entry.AgyVersion,
		CodexSystemRequirements: entry.CodexSystemRequirements,
	}
	if mode == imageBaseOnly || entry.CodexTable == "" {
		return result, nil
	}
	result.Codex, err = r.LoadCodexTable(entry.CodexTable)
	if mode == imageWithOptionalTable && errors.Is(err, fs.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	if !entry.matchesTable(result.Codex) {
		return nil, errors.New("registered Codex table does not match the installed version and platform")
	}
	return result, nil
}

func (r Registry) readRecord(path string) (imageRecord, error) {
	data, err := safepath.ReadFile(r.Root, path, ImageMetadataLimit)
	if err != nil {
		return imageRecord{}, err
	}
	var entry imageRecord
	err = json.Unmarshal(data, &entry)
	return entry, err
}

// LoadCodexTable reads a previously published content-addressed table.
func (r Registry) LoadCodexTable(path string) (*Catalog, error) {
	data, err := safepath.ReadFile(r.Root, path, ImageMetadataLimit)
	if err != nil {
		return nil, err
	}
	if codexTablePath(data) != path {
		return nil, errors.New("installed Codex catalog content changed")
	}
	var table Catalog
	if err := json.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	return &table, nil
}

func (entry imageRecord) matchesTable(table *Catalog) bool {
	return table != nil && table.Platform == entry.Platform && table.Version == entry.CodexVersion
}
