package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/hostdefinitions"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"gopkg.in/yaml.v3"
)

const importCatalogArgument = "host-import-catalog-internal"
const maxImportCatalogMessage = 128 << 20

type catalogProbe struct {
	Items   []hostdefinitions.Key
	Catalog []hostdefinitions.Key
	Boxes   map[string][]byte
	Space   *spaceconfig.Config
	Resolve bool
}

type catalogItemReading struct {
	Requires []hostdefinitions.Key `json:"requires,omitempty"`
	Problem  string                `json:"problem,omitempty"`
}

type catalogBoxReading struct {
	ModelNotice string                             `json:"model_notice,omitempty"`
	Grants      []capabilities.EffectiveCapability `json:"capabilities,omitempty"`
	Policy      string                             `json:"policy,omitempty"`
	Requires    []hostdefinitions.Key              `json:"requires,omitempty"`
	Problem     string                             `json:"problem,omitempty"`
}

type catalogReading struct {
	Items    map[string]catalogItemReading
	Boxes    map[string]catalogBoxReading
	Resolved map[string][]byte
}

func runImportCatalogProbe(ctx context.Context, root string, probe catalogProbe) (catalogReading, error) {
	var result catalogReading
	exe, err := os.Executable()
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(probe)
	if err != nil {
		return result, err
	}
	if len(raw) >= maxImportCatalogMessage {
		return result, errors.New("catalog inspection input is too large")
	}
	c := exec.CommandContext(ctx, exe, importCatalogArgument)
	// Only the short-lived child's catalog/OCI lookups use this directory.
	// Host lifecycle, configuration and concurrent views keep their own root.
	c.Env = append(os.Environ(), "YOLOCTL_HOME=", "XDG_CONFIG_HOME="+root, "XDG_CACHE_HOME="+filepath.Join(root, "cache"))
	c.Stdin = bytes.NewReader(raw)
	out := &boundedBuffer{Limit: maxImportCatalogMessage}
	c.Stdout = out
	if err := c.Run(); err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, fmt.Errorf("inspect the private import catalog: %w", err)
	}
	err = hostdefinitions.Decode(out.Bytes(), &result)
	return result, err
}

// The worker reads only definitions in the private prospect. It does not open
// a controller or run installers or recipe steps. Raw definitions and box
// manifests stay on its private pipes.
func runImportCatalogWorker(ctx context.Context, in io.Reader, out io.Writer) error {
	raw, err := io.ReadAll(io.LimitReader(in, maxImportCatalogMessage))
	if err != nil {
		return err
	}
	if len(raw) >= maxImportCatalogMessage {
		return errors.New("catalog inspection input is too large")
	}
	var probe catalogProbe
	if err := hostdefinitions.Decode(raw, &probe); err != nil {
		return err
	}
	result := inspectImportCatalog(ctx, probe)
	return json.NewEncoder(out).Encode(result)
}

func inspectImportCatalog(ctx context.Context, probe catalogProbe) catalogReading {
	result := catalogReading{
		Items:    make(map[string]catalogItemReading, len(probe.Items)),
		Boxes:    make(map[string]catalogBoxReading, len(probe.Boxes)),
		Resolved: make(map[string][]byte),
	}
	local := make(map[hostdefinitions.Key]bool, len(probe.Catalog))
	for _, key := range probe.Catalog {
		local[key] = true
	}
	pending := slices.Clone(probe.Items)
	for len(pending) > 0 {
		last := len(pending) - 1
		key := pending[last]
		pending = pending[:last]
		if _, seen := result.Items[key.String()]; seen {
			continue
		}
		item := inspectImportItem(key)
		result.Items[key.String()] = item
		for _, dep := range item.Requires {
			if local[dep] {
				pending = append(pending, dep)
			}
		}
	}
	for name, raw := range probe.Boxes {
		cfg, err := agentbox.ParseManifest(raw)
		if err != nil {
			problem := "invalid box declaration"
			if errors.Is(err, agentbox.ErrSchemaOne) {
				problem = spacearchive.ErrSchemaOne.Error()
			}
			result.Boxes[name] = catalogBoxReading{Problem: problem}
			continue
		}
		reading := inspectImportBox(cfg)
		if probe.Space != nil {
			if err := validateImportedGrants(cfg, probe.Space); err != nil {
				reading.Problem = "box binds do not fit the restored space grants"
			}
		}
		if probe.Resolve && reading.Problem == "" {
			if err := requireResolvableManifestWithGrants(ctx, cfg, probe.Space); err != nil {
				reading.Problem = "box cannot resolve its policy, image, session or triggers"
				var resume *missingResumeCommand
				if errors.As(err, &resume) {
					reading.Problem = resume.Error()
				}
				var missing *recipe.MissingItem
				if errors.As(err, &missing) {
					reading.Problem = fmt.Sprintf("install named recipe or screen set %q in the destination recipe catalog before retrying", missing.Name)
				}
			} else if err := rejectAccountRootBinds(cfg); err != nil {
				reading.Problem = "box binds intersect managed storage"
			} else if data, err := strictyaml.Marshal(cfg); err == nil {
				reading.ModelNotice = storedModelNotice(cfg)
				result.Resolved[name] = data
			} else {
				reading.Problem = "cannot encode the validated box declaration"
			}
		}
		result.Boxes[name] = reading
	}
	return result
}

func inspectImportItem(key hostdefinitions.Key) catalogItemReading {
	var result catalogItemReading
	need := func(kind, name string) {
		if kind != hostdefinitions.Feature || !ocifeature.IsReference(name) {
			if err := layout.ValidateName(kind, name); err != nil {
				result.Problem = "definition has an invalid dependency name"
				return
			}
		} else if _, err := ocifeature.Parse(name); err != nil {
			result.Problem = "definition has an invalid OCI Feature reference"
			return
		}
		if !slices.Contains(result.Requires, hostdefinitions.Key{Kind: kind, Name: name}) {
			result.Requires = append(result.Requires, hostdefinitions.Key{Kind: kind, Name: name})
		}
	}
	var err error
	switch key.Kind {
	case hostdefinitions.Agent:
		var profile *agentprofile.Profile
		profile, err = agentprofile.Lookup(key.Name)
		if err == nil {
			for _, name := range profile.RequiresFeatures {
				need(hostdefinitions.Feature, name)
			}
		}
	case hostdefinitions.Feature:
		var feature features.Feature
		feature, err = features.Lookup(key.Name)
		if err == nil {
			for _, name := range feature.RequiresCapabilities {
				need(hostdefinitions.Capability, name)
			}
		}
	case hostdefinitions.Capability:
		_, err = capabilities.Lookup(key.Name)
	case hostdefinitions.Recipe:
		var item recipe.Item
		item, err = recipe.Lookup(key.Name)
		if err == nil {
			checked := checkItem(item)
			if !checked.Valid {
				err = errors.New("recipe check failed")
			}
			for _, name := range checked.Screens {
				need(hostdefinitions.Screen, name)
			}
		}
	case hostdefinitions.Screen:
		var item recipe.Item
		item, err = recipe.Lookup(recipe.ScreensPrefix + key.Name)
		if err == nil {
			var set *recipe.ScreenSet
			set, err = recipe.ParseScreenSet(item.Raw)
			if err == nil {
				err = set.Validate()
			}
		}
	case hostdefinitions.Template:
		var root string
		root, err = layout.ConfigRoot()
		if err == nil {
			var item boxtemplate.Item
			item, err = boxtemplate.ReadItem(root, boxtemplate.Key{Kind: key.Kind, Name: key.Name})
			if err == nil {
				for _, dep := range item.Dependencies {
					need(dep.Kind, dep.Name)
				}
			}
		}
	case hostdefinitions.Role:
		result.Problem = fmt.Sprintf("Skip this retired standalone role. To recover its Markdown, use diff %s during interactive review or extract role.md from the archive.", key)
	case hostdefinitions.TUI:
		path, pathErr := layout.TUIPath()
		data, readErr := os.ReadFile(path)
		err = errors.Join(pathErr, readErr)
		if err == nil {
			err = yaml.Unmarshal(data, new(config.TUI))
		}
	}
	if err != nil {
		// Parser errors can include the value of an invalid field. The plan
		// and normal command output only name the definition and the problem.
		result.Problem = "definition could not be loaded or validated"
		var retired *agentbox.RetiredSessionError
		if key.Kind == hostdefinitions.Template && errors.As(err, &retired) {
			result.Problem = retired.Error()
		}
	}
	for _, dep := range result.Requires {
		switch dep.Kind {
		case hostdefinitions.Agent:
			_, err = agentprofile.Lookup(dep.Name)
		case hostdefinitions.Feature:
			_, err = features.Lookup(dep.Name)
		case hostdefinitions.Capability:
			_, err = capabilities.Lookup(dep.Name)
		case hostdefinitions.Screen:
			_, err = recipe.Lookup(recipe.ScreensPrefix + dep.Name)
		}
		if err != nil {
			result.Problem = fmt.Sprintf("requires unavailable %s", dep)
			break
		}
	}
	slices.SortFunc(result.Requires, func(a, b hostdefinitions.Key) int { return strings.Compare(a.String(), b.String()) })
	return result
}

func inspectImportBox(cfg *agentbox.Config) catalogBoxReading {
	var result catalogBoxReading
	names, err := agentbox.EffectiveFeaturesStrict(cfg)
	if err != nil {
		result.Problem = "agent profile is unavailable"
		return result
	}
	if cfg.HasAgent() {
		result.Requires = append(result.Requires, hostdefinitions.Key{Kind: hostdefinitions.Agent, Name: cfg.Agent})
	}
	for _, name := range names {
		result.Requires = append(result.Requires, hostdefinitions.Key{Kind: hostdefinitions.Feature, Name: name})
	}
	grants, err := agentbox.EffectiveCapabilities(cfg)
	if err != nil {
		result.Problem = "a feature or capability is unavailable"
		return result
	}
	result.Grants = grants.Effective()
	for _, grant := range result.Grants {
		result.Requires = append(result.Requires, hostdefinitions.Key{Kind: hostdefinitions.Capability, Name: grant.Capability.Name})
	}
	for _, name := range names {
		if ocifeature.IsReference(name) {
			if _, err := cfg.FeaturePlan(); err != nil {
				return result // no offline policy evidence for unlocked OCI features
			}
			break
		}
	}
	if cfg.Privileged {
		result.Policy = "privileged"
		return result
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		result.Problem = "policy could not be composed"
		return result
	}
	if cfg.UnconfinedNetwork {
		result.Policy = "unconfined network\n"
	}
	result.Policy += string(policy)
	return result
}

func importCatalogKeys(items []hostdefinitions.Item) []hostdefinitions.Key {
	keys := make([]hostdefinitions.Key, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}
