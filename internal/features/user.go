package features

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/catalogsnapshot"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

// UserFileError names the custom feature file that could not be loaded. BuiltIn
// is the name it shares with a built-in feature, when that is the reason.
type UserFileError struct {
	Path    string
	BuiltIn string
	Cause   error
	step    string
}

func (e *UserFileError) Error() string {
	return e.step + layout.HostCatalogFile(e.Path) + ": " + e.Cause.Error()
}
func (e *UserFileError) Unwrap() error { return e.Cause }

// LoadUserFeatures discovers user-defined features under
// layout.FeaturesDir(). Each *.yaml file is one Feature; the
// filename (without `.yaml`) must equal the feature's `name:` field
// (so `claude.yaml` defines a feature named `claude`). Returns an
// empty map (no error) when the directory doesn't exist.
//
// Validation:
//   - filename ↔ name mismatch is an error (otherwise users would
//     get surprised by which name to pass on the CLI).
//   - unknown fields and trailing YAML documents are rejected.
//
// Errors include the offending file path so users see what to fix.
//
// Every call re-reads the directory.
func LoadUserFeatures() (map[string]Feature, error) {
	return loadUserFeatures(false)
}

func loadUserFeatures(skipEmptyMap bool) (map[string]Feature, error) {
	dir, err := layout.FeaturesDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if skipEmptyMap && len(entries) == 0 {
		return nil, nil
	}
	out := make(map[string]Feature, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		// An editor's lock or temporary file is not an item (Emacs: .#NAME.yaml).
		if strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".yaml")
		path := filepath.Join(dir, e.Name())
		// A custom feature may NOT shadow a built-in name: same-name
		// overrides are rejected loudly.
		if IsBuiltin(name) {
			return nil, &UserFileError{Path: path, BuiltIn: name, Cause: fmt.Errorf("%q is a built-in feature; custom items may not reuse a built-in name (copy it to a new name instead)", name)}
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, &UserFileError{Path: path, Cause: err, step: "read "}
		}
		var f Feature
		if err := strictyaml.Decode(raw, &f); err != nil {
			return nil, &UserFileError{Path: path, Cause: err, step: "parse "}
		}
		if f.Name == "" {
			return nil, &UserFileError{Path: path, Cause: errors.New("`name` is required")}
		}
		if f.Name != name {
			return nil, &UserFileError{Path: path, Cause: fmt.Errorf("feature name %q must equal filename %q (rename the file or update the YAML)", f.Name, name)}
		}
		if err := validateUserFeature(f); err != nil {
			return nil, &UserFileError{Path: path, Cause: err}
		}
		out[name] = f
	}
	return out, nil
}

var loadSnapshot = catalogsnapshot.Loader(func() (map[string]Feature, error) {
	return loadUserFeatures(true)
})

// validateUserFeature checks a user feature's install + capability shape.
// Network/filesystem access is no longer inline (it lives in
// internal/capabilities); a feature references capabilities by name.
func validateUserFeature(f Feature) error {
	if err := f.DataMounts.Validate(); err != nil {
		return err
	}
	if err := validateCacheDirectories(f.CacheDirectories); err != nil {
		return err
	}
	if f.Install != nil {
		switch f.Install.Kind {
		case InstallDockerfile:
			if strings.TrimSpace(f.Install.Dockerfile) == "" {
				return fmt.Errorf("install.dockerfile is required for kind %q", f.Install.Kind)
			}
		case InstallNpm:
			if f.Install.Package == "" {
				return fmt.Errorf("install.package is required for kind %q", f.Install.Kind)
			}
		default:
			return fmt.Errorf("install.kind %q is invalid (want %s|%s)",
				f.Install.Kind, InstallDockerfile, InstallNpm)
		}
	}
	for i, c := range f.RequiresCapabilities {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("requires_capabilities[%d] is empty", i)
		}
	}
	return nil
}

// SaveUser writes a custom feature YAML to layout.FeaturesDir(). Features
// are stored verbatim (no high-level translation — unlike capabilities), so the
// copy is a direct marshal of f. Refuses a built-in name (the disjoint-namespace
// invariant) and validates the result before writing. Used by `feature copy`.
func SaveUser(f Feature) error {
	if err := layout.ValidateName("feature", f.Name); err != nil {
		return err
	}
	if IsBuiltin(f.Name) {
		return fmt.Errorf("%q is a built-in feature; choose a different name for the custom copy", f.Name)
	}
	if err := validateUserFeature(f); err != nil {
		return fmt.Errorf("feature %q: %w", f.Name, err)
	}
	raw, err := strictyaml.Marshal(f)
	if err != nil {
		return err
	}
	dir, err := layout.FeaturesDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, f.Name+".yaml"), raw, 0o644)
}

// DeleteUser removes a custom feature file. Refuses a built-in name. Returns
// fs.ErrNotExist when no custom file exists for name. Used by `feature destroy`.
func DeleteUser(name string) error {
	if err := layout.ValidateName("feature", name); err != nil {
		return err
	}
	if IsBuiltin(name) {
		return fmt.Errorf("%q is a built-in feature and cannot be deleted", name)
	}
	dir, err := layout.FeaturesDir()
	if err != nil {
		return err
	}
	return os.Remove(filepath.Join(dir, name+".yaml"))
}
