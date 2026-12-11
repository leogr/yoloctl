package agentbox

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/ocifeature"
)

// FeatureGrant is one folder a dev container Feature's containerEnv names,
// with the access the box policy gives it, or Skip when it gets none.
type FeatureGrant struct {
	Ref       string
	Source    string
	Path      string
	ReadWrite bool
	Note      string // why a would-be writable home is read-only
	Skip      string
}

// FeatureRuntime is what a box's OCI Features contribute at runtime: folders
// for the policy and declared environment for box processes.
type FeatureRuntime struct {
	Grants []FeatureGrant
	Env    []ocifeature.EnvEntry
}

func hasOCIFeature(names []string) bool {
	for _, name := range names {
		if ocifeature.IsReference(name) {
			return true
		}
	}
	return false
}

// featurePlanLenient resolves the box's locked OCI Features offline with the
// lenient feature list, so read paths keep working with a missing profile. A
// box without OCI Features never reaches the resolver.
func featurePlanLenient(c *Config) (ocifeature.Plan, bool) {
	names := effectiveFeatures(c)
	if !hasOCIFeature(names) {
		return ocifeature.Plan{}, false
	}
	plan, err := ocifeature.Resolve(context.Background(), nil, names, c.FeatureOptions, c.FeatureLocks)
	if err != nil {
		// Fail closed for access: without a resolvable plan no Feature folder
		// or variable is granted. Writes resolve strictly before persistence.
		return ocifeature.Plan{}, false
	}
	return plan, true
}

// FeatureRuntimeOf returns the folders and environment a box's OCI Features
// contribute, after the protected, mount, network-binary and profile rules.
func FeatureRuntimeOf(c *Config) (FeatureRuntime, error) {
	plan, ok := featurePlanLenient(c)
	if !ok {
		return FeatureRuntime{}, nil
	}
	eff, err := EffectiveCapabilities(c)
	if err != nil {
		return FeatureRuntime{}, err
	}
	return FeatureRuntime{Grants: featureGrants(plan, eff, c.Mounts), Env: featureEnv(plan, workloadProfile(c))}, nil
}

func featureGrants(plan ocifeature.Plan, eff *capabilities.EffectiveSet, mounts []Mount) []FeatureGrant {
	// Every network-granted executable in the catalog, not only the box's
	// current grants: a program written over one while the box lacks the grant
	// would otherwise hold it once the capability is added.
	binaries := capabilities.CatalogNetworkBinaries()
	for _, capab := range eff.Capabilities() {
		for _, g := range capab.Network {
			binaries = append(binaries, g.Binaries...)
		}
	}
	candidates := plan.PathCandidates()
	if len(candidates) == 0 {
		return nil
	}
	out := make([]FeatureGrant, 0, len(candidates))
	for _, cand := range candidates {
		g := FeatureGrant{Ref: cand.Ref, Source: cand.Source, Path: cand.Path, ReadWrite: cand.ReadWrite}
		switch {
		case ocifeature.ProtectedPath(g.Path):
			g.Skip = "protected"
		default:
			for _, m := range mounts {
				target := path.Clean(m.Target)
				if pathWithin(g.Path, target) || pathWithin(target, g.Path) {
					g.Skip = "overlaps the mount at " + target
					break
				}
			}
		}
		if g.Skip == "" && g.ReadWrite {
			for _, b := range binaries {
				// Either direction conflicts: the binary (or its pattern) inside
				// the folder, or the folder inside the pattern's literal prefix.
				if prefix := globPrefix(b); pathWithin(prefix, g.Path) || pathWithin(g.Path, prefix) {
					g.ReadWrite = false
					g.Note = "read-only: holds " + b + ", which a network grant names"
					break
				}
			}
		}
		out = append(out, g)
	}
	return out
}

// globPrefix is the literal part of a policy binary path before any glob.
func globPrefix(p string) string {
	if i := strings.IndexAny(p, "*?["); i >= 0 {
		return path.Dir(p[:i] + "x")
	}
	return p
}

func pathWithin(p, root string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/")
}

func workloadProfile(c *Config) *agentprofile.Profile {
	if !c.HasAgent() {
		return nil
	}
	p, _ := agentprofile.Lookup(c.Agent)
	return p
}

// featureEnv skips names already owned by required settings or secret injection.
func featureEnv(plan ocifeature.Plan, p *agentprofile.Profile) []ocifeature.EnvEntry {
	owned := map[string]bool{}
	if p != nil {
		for key := range p.RequiredEnv {
			owned[key] = true
		}
		for _, s := range p.SecretInjection {
			owned[s.EnvName()] = true
		}
	}
	env := plan.Environment()
	for i, e := range env {
		if e.Skip == "" && owned[e.Key] {
			env[i].Value, env[i].Skip = "", "set by the agent profile"
		}
	}
	return env
}

// FeatureEnvironment is the declared Feature environment delivered to box
// processes, below the box's own Env (which wins on conflicts).
func FeatureEnvironment(c *Config) map[string]string {
	plan, ok := featurePlanLenient(c)
	if !ok {
		return nil
	}
	out := map[string]string{}
	for _, e := range featureEnv(plan, workloadProfile(c)) {
		if e.Skip != "" {
			continue
		}
		if _, overridden := c.Env[e.Key]; overridden {
			continue
		}
		out[e.Key] = e.Value
	}
	return out
}

func profileAndFeatureLiterals(c *Config, p *agentprofile.Profile) map[string]string {
	out := make(map[string]string)
	if p != nil {
		for key, value := range p.Env {
			if !strings.HasPrefix(key, "OPENSHELL_") {
				out[key] = value
			}
		}
	}
	if plan, ok := featurePlanLenient(c); ok {
		for _, entry := range featureEnv(plan, p) {
			if entry.Skip == "" {
				out[entry.Key] = entry.Value
			}
		}
	}
	return out
}

// workloadLiterals overlays box values after profile and Feature defaults.
// The private account map is applied later by the native bootstrap.
func workloadLiterals(c *Config) map[string]string {
	out := profileAndFeatureLiterals(c, workloadProfile(c))
	for key, value := range c.Env {
		if !strings.HasPrefix(key, "OPENSHELL_") {
			out[key] = value.Literal
		}
	}
	return out
}

// The privileged endpoint applies this map below the private account map.
// Box literals are projected for profile defaults, eligible Feature keys and
// secret targets, where the literal can remain if the account has no value.
func privilegedFeatureEnvironment(c *Config) map[string]string {
	p := workloadProfile(c)
	out := profileAndFeatureLiterals(c, p)
	rules := c.SecretInjection
	if p != nil {
		rules = slices.Concat(p.SecretInjection, rules)
	}
	for _, rule := range rules {
		if value, ok := c.Env[rule.EnvName()]; ok {
			out[rule.EnvName()] = value.Literal
		}
	}
	for key := range out {
		if value, ok := c.Env[key]; ok {
			out[key] = value.Literal
		}
	}
	return out
}
