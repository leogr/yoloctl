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
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/safepath"
)

// Pi's package lists every provider file, independently of account access.
// Keep the original map (including disabled levels) separate from the
// comparable keys. Never serialize the rest of the provider configuration.
type PiCatalog struct {
	Catalog
	Thinking map[string]PiThinking `json:"thinking"`
}

type PiThinking struct {
	Reasoning bool               `json:"reasoning"`
	Levels    map[string]*string `json:"thinkingLevelMap,omitempty"`
}

var (
	piNumberFirst = regexp.MustCompile(`^(gpt|gemini)-([0-9]+(?:\.[0-9]+)*)-([a-z][a-z0-9]*)$`)
	piNumberLast  = regexp.MustCompile(`^(claude)-([a-z][a-z0-9]*)-([0-9]+(?:\.[0-9]+)*)$`)
)

func piSeries(id string) (series, family, number string) {
	if m := piNumberFirst.FindStringSubmatch(id); m != nil {
		return m[1], m[3], m[2]
	}
	if m := piNumberLast.FindStringSubmatch(id); m != nil {
		return m[1], m[2], m[3]
	}
	return "", "", ""
}

func PiFiles(manifest []byte) ([]string, error) {
	var m struct {
		Files map[string]string `json:"files"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	var files []string
	for file := range m.Files {
		if filepath.Base(file) != file || !strings.HasSuffix(file, ".json") || strings.ContainsRune(file, 0) {
			return nil, errors.New("invalid pi-ai provider filename")
		}
		files = append(files, file)
	}
	slices.Sort(files)
	if len(files) == 0 {
		return nil, errors.New("empty pi-ai package manifest")
	}
	return files, nil
}

// NormalizePi reads a stream of installed provider files, each grouped by
// API and then by purpose. Only chat rows describe launch targets.
func NormalizePi(raw []byte, version, platform string) (*PiCatalog, error) {
	if !versionID.MatchString(version) || platform == "" {
		return nil, errors.New("pi-ai needs an installed version and platform")
	}
	c := &PiCatalog{Catalog: Catalog{Version: version, Platform: platform, Models: map[string]Model{}, Families: map[string]Model{}}, Thinking: map[string]PiThinking{}}
	type row struct {
		PiThinking
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Name     string `json:"name"`
	}
	series := map[string]string{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		var apis map[string]map[string]row
		if err := dec.Decode(&apis); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		for _, rows := range apis {
			for purpose, r := range rows {
				if !strings.HasPrefix(purpose, "chat:") || r.ID == "" || r.Provider == "" || strings.ContainsRune(r.Provider, '/') || strings.IndexFunc(r.Provider+r.ID+r.Name, unicode.IsControl) >= 0 {
					continue
				}
				id := r.Provider + "/" + r.ID
				if _, ok := c.Models[id]; ok {
					return nil, errors.New("ambiguous pi-ai provider and model")
				}
				group, family, number := piSeries(r.ID)
				m := Model{ID: id, NativeName: r.Name, Family: family, Number: number}
				for level, v := range r.Levels {
					if v != nil {
						m.Efforts = append(m.Efforts, level)
					}
				}
				slices.Sort(m.Efforts)
				c.Models[id], c.Thinking[id] = m, r.PiThinking
				c.addSeries(series, r.Provider+"/"+family, group, m)
			}
		}
	}
	if len(c.Models) == 0 {
		return nil, errors.New("no installed pi-ai chat models")
	}
	return c, nil
}

// The immutable image supplies the initial installation. An update (even
// a partial one) supersedes it only for the updated container.
func piPath(kind, identity, platform string) string {
	key := sha256.Sum256([]byte(identity + "\x00" + platform))
	return filepath.Join(registryDirectory, "pi", kind, fmt.Sprintf("%x.json", key))
}
func (r Registry) SavePiUpdate(container, platform string, table *PiCatalog) error {
	return r.savePi("containers", container, platform, table)
}
func (r Registry) savePi(kind, identity, platform string, table *PiCatalog) error {
	if identity == "" || platform == "" || table != nil && table.Platform != platform {
		return errors.New("invalid Pi installation identity")
	}
	raw, err := json.Marshal(table)
	if err != nil {
		return err
	}
	return safepath.WriteFile(r.Root, piPath(kind, identity, platform), raw, 0600)
}
func (r Registry) Pi(image, container, platform string) (*PiCatalog, error) {
	if container == "" || platform == "" {
		return nil, nil
	}
	raw, err := safepath.ReadFile(r.Root, piPath("containers", container, platform), ImageMetadataLimit)
	if errors.Is(err, fs.ErrNotExist) && image != "" {
		raw, err = safepath.ReadFile(r.Root, piPath("images", image, platform), ImageMetadataLimit)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var table *PiCatalog
	// A present update supersedes the image even if the table is unusable.
	// An I/O failure above is distinct from missing lookup evidence.
	if json.Unmarshal(raw, &table) != nil || table == nil || !table.validIndex(platform) {
		return nil, nil
	}
	return table, nil
}

// CapturePi reads the same installed files during image preparation and
// maintenance. No Pi code runs, and no signed-in list filters the results.
func CapturePi(platform string, read func(...string) ([]byte, error)) (*PiCatalog, error) {
	raw, err := read(agentnpm.PiAI + "/package.json")
	if err != nil {
		return nil, err
	}
	version, err := InstalledVersion(raw)
	if err != nil {
		return nil, err
	}
	raw, err = read(agentnpm.PiProviderData + ".manifest.json")
	if err != nil {
		return nil, err
	}
	files, err := PiFiles(raw)
	if err != nil {
		return nil, err
	}
	for i := range files {
		files[i] = agentnpm.PiProviderData + files[i]
	}
	data, err := read(files...)
	if err != nil {
		return nil, err
	}
	return NormalizePi(data, version, platform)
}

// Validate provider-sensitive keys against the captured rows. Rebuild the
// family winners with the same numeric ordering and ambiguity rules used
// at capture. Never return an unchecked ID from the redundant index.
func (c *PiCatalog) validIndex(platform string) bool {
	if c.Platform != platform || !versionID.MatchString(c.Version) || len(c.Models) == 0 {
		return false
	}
	winners := Catalog{Families: make(map[string]Model)}
	series := make(map[string]string)
	for key, m := range c.Models {
		provider, id, ok := strings.Cut(key, "/")
		if !ok || provider == "" || id == "" || m.ID != key || m.Base != "" || m.Level != "" || strings.IndexFunc(key, unicode.IsControl) >= 0 {
			return false
		}
		group, family, number := piSeries(id)
		if m.Family != family || m.Number != number {
			return false
		}
		winners.addSeries(series, provider+"/"+family, group, m)
	}
	if len(c.Families) != len(winners.Families) {
		return false
	}
	for family, winner := range winners.Families {
		if c.Families[family].ID != winner.ID {
			return false
		}
	}
	c.Families = winners.Families
	return true
}
