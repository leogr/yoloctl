// Package features defines the yoloctl feature set: installable components an
// agentbox image can carry, each declaring the capabilities it needs.
//
// A feature is an INSTALLER, not a policy object. Network/filesystem
// access lives in internal/capabilities; a feature names the capabilities it
// requires (RequiresCapabilities) and the composer inherits them. The old
// inline NetworkPolicy block is gone — its data moved into the capability
// registry.
//
// Features install from inputs carried directly in their definitions: a raw
// Dockerfile fragment or an npm package.
// The build itself still needs network (apt / npm / go.dev), like the base
// image build; once a composed image is cached, reuse is offline.
//
// WHERE INSTALL FRAGMENTS ARE CONSUMED: InstallPlan / GenerateDockerfile render
// a feature's install definition into a Dockerfile, driving TWO paths now that
// the on-demand builder is wired: (1) the feature-composed RUNTIME image that
// `box create` / `run` / `reconcile` build-or-select automatically
// (internal/agentboximage.EnsureComposedImage — image = base + resolved
// features), and (2) the manual `yoloctl image build --features … --tag …`
// path. So `--features` both grants a feature's required capabilities AND
// installs its tool into the box's image.
package features

import (
	"fmt"
	"sort"
	"strings"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/ocifeature"
	"github.com/leogr/yoloctl/internal/operator"
)

// Feature is a single named installable component for an agentbox.
type Feature struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	// Install describes how the component is installed into the image.
	// Nil for policy-only features whose tool already lives in the base
	// image (e.g. pypi: the base's Python and pip).
	Install *Install `yaml:"install,omitempty"`
	// RequiresCapabilities lists the capability names this feature needs
	// (e.g. "network.anthropic"). The policy composer resolves these against
	// internal/capabilities and inherits them into the effective set.
	RequiresCapabilities []string `yaml:"requires_capabilities,omitempty"`
	// CacheDirectories are relative directories needed inside the generic .cache bind.
	CacheDirectories []string `yaml:"cache_directories,omitempty"`
	// DataMounts contribute native per-box data folders to the box declaration.
	DataMounts boxdata.Declarations `yaml:"data_mounts,omitempty"`
}

// InstallKind enumerates how a feature is installed.
const (
	// InstallDockerfile splices a raw Dockerfile fragment after FROM.
	InstallDockerfile = "dockerfile"
	// InstallNpm installs a global npm package. When the package is the one
	// the box's agent profile names, it is the agent's managed install
	// (internal/agentnpm); otherwise it goes to the box user's prefix.
	InstallNpm = "npm"
)

// Install is a feature's installer definition.
type Install struct {
	Kind string `yaml:"kind"`
	// Dockerfile is the raw fragment for kind=dockerfile.
	Dockerfile string `yaml:"dockerfile,omitempty"`
	// Package / Version drive kind=npm (npm install -g package@version).
	Package string `yaml:"package,omitempty"`
	Version string `yaml:"version,omitempty"`
	// render, set by built-in recipes through recipe(), renders Dockerfile
	// with the image's agent npm package known.
	render func(*npmInstaller) string
	// withFeatures, set by a built-in recipe whose fragment depends on the
	// image's other features, renders Dockerfile knowing which it composes.
	// Dockerfile keeps the rendering on its own, which catalog views show.
	withFeatures func(has func(string) bool) string
}

// NPMGlobalPrefix is the box user's npm global prefix: every npm install except
// the agent's own program (internal/agentnpm), which yoloctl maintains. Image
// builds pass it explicitly; the optional npm development feature also
// configures it as the sandbox user's default.
const NPMGlobalPrefix = "/home/sandbox/.npm-global"

// registry maps feature names to definitions. Network grants live in
// internal/capabilities; features reference them via RequiresCapabilities.
//
// Catalog naming: lowercase kebab-case, with yolo.* for yoloctl integrations.
// Version-pinned variants MAY append
// `-<version>` (`python-3.12`), but the built-in `go` is deliberately
// UNVERSIONED: it installs latest stable Go and keeps GOTOOLCHAIN=local;
// a module requiring a newer toolchain needs an explicit image refresh/recreate. The policy-only `pypi` feature carries no install —
// its tools live in the base image.
var registry = map[string]Feature{
	"aws": {
		Name:        "aws",
		Description: "Latest AWS CLI v2 at image build (official signed archive, Linux amd64/arm64 with glibc); requires user-selected network capabilities and credentials",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: awsInstallDockerfile()},
	},
	"yolo.chat.skill": {
		Name:        "yolo.chat.skill",
		Description: "AIRC agent JSONL client, server binary and collaboration skill; endpoint access requires explicit policy",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: aircInstallDockerfile()},
		DataMounts:  boxdata.Declarations{managedchat.MemberDataFolder: boxdata.ReadOnly, managedchat.ClientDataFolder: boxdata.ReadWrite},
	},
	boxskills.TeamFeature: {
		Name:        boxskills.TeamFeature,
		Description: "Team mode: the yolo-team reference pages, the board tool and the chat tools",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: teamSkillInstallDockerfile()},
	},
	"yolo.agent.observe": {
		Name:        "yolo.agent.observe",
		Description: "Claude Code hooks and the status line report activity. A complete status line supplies the model and effort together. Tracked launches also report conversation details. The user's status line still runs.",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: agentObserveInstallDockerfile()},
	},
	"yolo.agent.observe-codex": {
		Name:        "yolo.agent.observe-codex",
		Description: "Codex system hooks report activity. A successful live thread query can supply the model and effort together. Tracked launches also report conversation details.",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: agentObserveCodexInstallDockerfile()},
	},
	OpenCodeObserveFeature: {
		Name:        OpenCodeObserveFeature,
		Description: "The OpenCode 2 interface reports the model and effort selected for the next message when available. Tracked launches also report conversation details.",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: openCodeObserveInstall()},
	},
	"yolo.agent.observe-agy": {
		Name:        "yolo.agent.observe-agy",
		Description: "The Antigravity CLI status line reports model and effort together when both are available. New accounts enable it by default. To enable it for an existing account with agy settings, stop all boxes using that account and run yoloctl account observe ACCOUNT agy --enable with the space running.",
		Install:     &Install{Kind: InstallDockerfile, Dockerfile: agentObserveAgyInstallDockerfile()},
	},
	"yolo.agent.pty-agy": {
		Name:                 "yolo.agent.pty-agy",
		Description:          "PTY allocation for Antigravity CLI daemon tasks",
		RequiresCapabilities: []string{capabilities.PTYAllocateCapability},
	},
	operator.Capability: {
		Name:                 operator.Capability,
		Description:          "yoloctl space operator: full box authority in the current space, including other accounts and delegation",
		Install:              &Install{Kind: InstallDockerfile, Dockerfile: "RUN ln -sf /opt/yoloctl/helper/yoloctl /usr/local/bin/yoloctl\n" + boxSkillLinks(boxskills.OperatorName)},
		RequiresCapabilities: []string{operator.Capability},
	},
	"go": {
		Name: "go",
		Description: "Latest stable Go at image build (official go.dev tarball at " +
			"/usr/local/go, symlinked at /usr/local/bin/go); GOTOOLCHAIN=local in its " +
			"go.env, so a go.mod that requires a newer Go fails with Go's own message " +
			"until the box is recreated",
		// Install latest stable Go from the official tarball — apt's golang-N is
		// pinned to the distro's version, which can't track "latest".
		// GOTOOLCHAIN=local keeps that Go: a downloaded toolchain would run from
		// a version-specific GOMODCACHE path that no policy can grant, so its
		// egress would be denied after the download. It is set in
		// $GOROOT/go.env, Go's installation default, not as an image ENV, so
		// every go process reads it whatever environment launched it; an
		// explicit GOTOOLCHAIN still overrides it. OpenShell attributes egress
		// to the resolved executable, so network.go-modules names
		// /usr/local/go/bin/go; the /usr/local/bin symlinks only serve PATH.
		Install: &Install{
			Kind: InstallDockerfile,
			Dockerfile: `RUN GO_VERSION="$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -n1)" \
    && GO_ARCH="$(dpkg --print-architecture)" \
    && curl -fsSL "https://go.dev/dl/${GO_VERSION}.linux-${GO_ARCH}.tar.gz" -o /tmp/go.tar.gz \
    && rm -rf /usr/local/go \
    && tar -C /usr/local -xzf /tmp/go.tar.gz \
    && rm /tmp/go.tar.gz \
    && ln -sf /usr/local/go/bin/go /usr/local/bin/go \
    && ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt \
    && sed -i 's/^GOTOOLCHAIN=.*/GOTOOLCHAIN=local/' /usr/local/go/go.env \
    && grep -qx 'GOTOOLCHAIN=local' /usr/local/go/go.env \
    && printf '%s\n' 'GOCACHE=/home/sandbox/.cache/go/build' 'GOMODCACHE=/home/sandbox/.cache/go/mod' >> /usr/local/go/go.env`,
		},
		RequiresCapabilities: []string{"network.go-modules"},
	},

	// Agent-install features. Installing the agent CLI is a feature (the
	// agent's requires_features names which one — there is no agent_feature
	// field). Built-ins install npm or verified native releases;
	// the network grant is inherited from the required
	// capability, not inline.
	"claude": {
		Name:                 "claude",
		Description:          "Claude Code CLI (Anthropic), installed from npm",
		Install:              &Install{Kind: InstallNpm, Package: "@anthropic-ai/claude-code", Version: "latest"},
		RequiresCapabilities: []string{"network.anthropic"},
	},
	"codex": {
		Name:                 "codex",
		Description:          "OpenAI Codex CLI, installed from npm with bubblewrap",
		Install:              recipe(codexInstall),
		RequiresCapabilities: []string{"network.openai"},
	},
	"agy": {
		Name:                 "agy",
		Description:          "Antigravity CLI (Google), installed from verified native releases",
		Install:              &Install{Kind: InstallDockerfile, Dockerfile: agyInstallDockerfile()},
		RequiresCapabilities: []string{"network.agy"},
	},
	"pi": {
		Name:                 "pi",
		Description:          "Pi coding agent, installed from npm with local search tools. The Pi extension reports the current model and thinking level together when available. Tracked launches also report conversation details.",
		Install:              recipe(piInstall),
		RequiresCapabilities: []string{"network.pi"},
	},

	"opencode": {
		Name:                 "opencode",
		Description:          "OpenCode native CLI, installed from npm with ripgrep",
		Install:              recipe(opencodeInstall),
		RequiresCapabilities: []string{"network.opencode"},
	},

	// Ecosystem features: egress via the required capability. git is in the
	// base image; gh comes from GitHub's signed apt repository at /usr/bin/gh,
	// the path the capability names.
	"github": {
		Name:                 "github",
		Description:          "GitHub CLI (latest gh from GitHub's signed apt repository) and GitHub egress restricted to git + gh; git is in the base image",
		Install:              &Install{Kind: InstallDockerfile, Dockerfile: githubInstallDockerfile()},
		RequiresCapabilities: []string{"network.github"},
	},
	// Policy-only: the base image's Python and pip.
	"pypi": {
		Name:                 "pypi",
		Description:          "PyPI + pythonhosted egress (opt-in)",
		RequiresCapabilities: []string{"network.pypi"},
	},

	// The base supplies Node.js/npm; this feature configures its development
	// environment as well as granting registry access.
	"npm": {
		Name:                 "npm",
		Description:          "JavaScript environment: base-image Node.js, npm and npx, user-writable global installs/cache, and npm registry access",
		Install:              &Install{Kind: InstallDockerfile, Dockerfile: npmInstallDockerfile},
		RequiresCapabilities: []string{"network.npm"},
	},

	"pip": {
		Name:                 "pip",
		Description:          "Python environment: base-image Python 3.13, venv and pip, user-writable installs/cache, and PyPI access",
		Install:              &Install{Kind: InstallDockerfile, Dockerfile: pipInstallDockerfile},
		RequiresCapabilities: []string{"network.pypi"},
	},

	// Explicit distro toolchain. This does not replace the base's default
	// Python in /usr/local/bin; use pip for that development environment.
	"python-3.12": {
		Name:        "python-3.12",
		Description: "Ubuntu Python + pip via apt (3.12 on Ubuntu 24.04); leaves the base's default Python unchanged; pair with `pypi` for egress",
		Install: &Install{
			Kind:       InstallDockerfile,
			Dockerfile: aptInstallDockerfile("python3 python3-pip"),
		},
		// No capability by design — pair with `pypi` for egress.
	},
	"cargo": {
		Name:        "cargo",
		Description: "Rust toolchain (cargo + rustc) + crates.io egress, restricted to /usr/bin/cargo",
		Install: &Install{
			Kind:       InstallDockerfile,
			Dockerfile: aptInstallDockerfile("cargo rustc") + cargoCacheLinksDockerfile,
		},
		RequiresCapabilities: []string{"network.cargo"},
		CacheDirectories:     []string{"cargo/git", "cargo/registry"},
	},
	// rustup in the image, run from the box cache so toolchains survive an
	// ordinary recreate (rust.go). Selected with cargo, cargo emits the
	// shared Cargo cache links and keeps its distro install.
	"rust": {
		Name:        "rust",
		Description: "Rust through rustup. Cargo and rustc use the project’s toolchain and download it on first use.",
		Install: &Install{
			Kind:         InstallDockerfile,
			Dockerfile:   rustInstallDockerfile(func(string) bool { return false }),
			withFeatures: rustInstallDockerfile,
		},
		RequiresCapabilities: []string{"network.rust"},
		CacheDirectories:     []string{"cargo/bin", "cargo/git", "cargo/registry", "rustup"},
	},
}

// IsBuiltin reports whether name is one of the embedded built-in features.
// Built-ins are yoloctl-owned and read-only; the catalog commands use this to
// reject editing/destroying a built-in and to reject a custom item that would
// shadow one (same-name overrides of built-ins are not allowed).
func IsBuiltin(name string) bool {
	_, ok := registry[name]
	return ok || name == PrivilegedRuntime
}

// BuiltinNames returns the sorted names of the embedded built-in features only
// (no user-defined items). Used by the catalog `ls` command to mark which items
// are built-in.
func BuiltinNames() []string {
	out := make([]string, 0, len(registry))
	for n := range registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Lookup returns the Feature for name. A custom feature under
// ~/.config/yoloctl/features/ resolves first, then the embedded registry.
// Custom features may NOT shadow a built-in name (LoadUserFeatures errors on a
// collision), so the two namespaces are disjoint.
func Lookup(name string) (Feature, error) {
	return lookup(name, LoadUserFeatures, false)
}

func lookup(name string, load func() (map[string]Feature, error), box bool) (Feature, error) {
	if ocifeature.IsReference(name) {
		if _, err := ocifeature.Parse(name); err != nil {
			return Feature{}, err
		}
		return Feature{Name: name}, nil
	}
	if name == PrivilegedRuntime {
		return privilegedRuntime, nil
	}
	userFeatures, err := load()
	if err != nil {
		return Feature{}, fmt.Errorf("load user features: %w", err)
	}
	if f, ok := userFeatures[name]; ok {
		return f, nil
	}
	if f, ok := registry[name]; ok {
		return f, nil
	}
	if box && name == "gemini" {
		return Feature{}, fmt.Errorf("the Gemini CLI was removed, so use yoloctl box edit to remove the gemini feature and replace any gemini agent setting, or use yoloctl box destroy")
	}
	if removedFeatures[name] {
		return Feature{}, fmt.Errorf("feature %q was removed with the Repartee client and its airc-box launcher: use the managed room (yoloctl chat) for chat, yolo.chat.skill for the AIRC tools, and edit this box's features and session_command", name)
	}
	return Feature{}, fmt.Errorf("unknown feature %q (known: %s)", name, strings.Join(names(load), ", "))
}

// removedFeatures are former built-ins that only get a clearer error. They
// are not aliases: a declaration naming one fails until it is edited.
var removedFeatures = map[string]bool{"yolo.chat.server": true, "yolo.chat.repartee": true}

// Names returns every known feature name (embedded + user), sorted.
func Names() []string {
	return names(LoadUserFeatures)
}

func names(load func() (map[string]Feature, error)) []string {
	userFeatures, _ := load()
	seen := make(map[string]struct{}, len(registry)+len(userFeatures))
	out := make([]string, 0, len(registry)+len(userFeatures))
	for n := range userFeatures {
		seen[n] = struct{}{}
		out = append(out, n)
	}
	for n := range registry {
		if _, dup := seen[n]; dup {
			continue
		}
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func validateOCIPlans(featureNames []string, plans []ocifeature.Plan) error {
	for _, name := range featureNames {
		if ocifeature.IsReference(name) {
			found := false
			for _, plan := range plans {
				for _, lock := range plan.Locks {
					if lock.Ref == name {
						found = true
					}
				}
			}
			if !found {
				return fmt.Errorf("OCI Feature %s requires a resolved installation plan", name)
			}
		}
	}
	return nil
}

// GenerateDockerfile renders a Dockerfile that extends base with the supplied
// features spliced in order. Each feature renders its Install: a raw
// Dockerfile fragment verbatim, or an npm global install. Policy-only features
// (no Install) contribute nothing to the image.
//
// Output is deterministic for a given input (feature order preserved).
func GenerateDockerfile(base string, featureNames []string, plans ...ocifeature.Plan) (string, error) {
	if base == "" {
		return "", fmt.Errorf("base image is required")
	}
	if err := validateOCIPlans(featureNames, plans); err != nil {
		return "", err
	}
	resolved := make([]Feature, 0, len(featureNames))
	for _, n := range featureNames {
		f, err := Lookup(n)
		if err != nil {
			return "", err
		}
		resolved = append(resolved, f)
	}

	dockerfile, _, err := renderDockerfile(base, resolved, plans)
	return dockerfile, err
}

// renderDockerfile renders resolved features in order, then the OCI plans,
// and returns the names of the features that rendered an install step. The
// agent's npm package, named by the agent runtime feature, is installed at the
// first feature that installs it, and its folder is then put first on PATH
// once more after everything else. When no feature installs it, the agent
// install comes after the OCI plans, which may supply Node.js and npm.
func renderDockerfile(base string, resolved []Feature, plans []ocifeature.Plan) (string, []string, error) {
	npm := &npmInstaller{}
	var agentRuntime *Feature
	var stateParents *Feature
	for i, f := range resolved {
		if f.Install == nil {
			continue
		}
		switch f.Install.Kind {
		case installAgentNpm:
			npm.agent = f.Install.Package
			agentRuntime = &resolved[i]
		case installAgentStateParents:
			stateParents = &resolved[i]
		}
	}
	var b strings.Builder
	b.WriteString("# Generated by yoloctl from a feature list.\n")
	b.WriteString("# DO NOT EDIT by hand — regenerate via `yoloctl image build --tag REF --features ...`.\n")
	fmt.Fprintf(&b, "FROM %s\n\n", base)
	b.WriteString("ENV DEBIAN_FRONTEND=noninteractive\n")
	if len(resolved) == 0 && len(plans) == 0 {
		return b.String(), nil, nil
	}
	b.WriteByte('\n')
	selected := make(map[string]bool, len(resolved))
	for _, f := range resolved {
		selected[f.Name] = true
	}
	has := func(name string) bool { return selected[name] }
	var installing []string
	for _, f := range resolved {
		frag, err := renderInstall(f, npm, has)
		if err != nil {
			return "", nil, err
		}
		if frag == "" {
			continue
		}
		installing = append(installing, f.Name)
		fmt.Fprintf(&b, "# Feature: %s — %s\n", f.Name, f.Description)
		if nativerelease.NeedsInstaller(frag) {
			// By content, so a copied agy feature under any name gets it too.
			b.WriteString(nativerelease.DigestLine(browserbridge.NativeReleaseInstallerDigest()))
		}
		b.WriteString(frag)
		b.WriteString("\n\n")
	}
	for _, plan := range plans {
		fragment, err := plan.Dockerfile()
		if err != nil {
			return "", nil, err
		}
		b.WriteString(fragment)
	}
	if npm.agent == agentnpm.CodexPackage {
		b.WriteString(codexRequirementsDockerfile())
	}
	switch {
	case npm.installed:
		b.WriteString(agentNpmFinalPath())
	case agentRuntime != nil:
		// The install ends with the agent folder first on PATH.
		installing = append(installing, agentRuntime.Name)
		fmt.Fprintf(&b, "\n# Feature: %s — %s\n", agentRuntime.Name, agentRuntime.Description)
		b.WriteString(npm.install(npm.agent, "latest"))
		b.WriteString("\n")
	}
	if stateParents != nil {
		installing = append(installing, stateParents.Name)
		b.WriteString("\n" + stateParents.Install.Dockerfile + "\n")
	}
	return b.String(), installing, nil
}

// InstallPlan resolves featureNames and reports how they compose onto base:
// the generated Dockerfile, the subset of features that actually contribute an
// install step (a non-empty rendered fragment), and whether ANY do. Policy-only
// features (github, pypi) render nothing, so a set containing only them
// returns hasInstall=false — the caller then runs the base image as-is instead
// of building a pointless composed image. Unknown feature names error (no
// partial result), matching GenerateDockerfile.
//
// The on-demand feature-composed image builder keys a content-addressed image
// off the returned dockerfile and gates the build on hasInstall.
func InstallPlan(base string, featureNames []string, plans ...ocifeature.Plan) (dockerfile string, installing []string, hasInstall bool, err error) {
	if err := validateOCIPlans(featureNames, plans); err != nil {
		return "", nil, false, err
	}
	resolved := make([]Feature, 0, len(featureNames))
	for _, n := range featureNames {
		f, err := lookupRuntime(n, loadSnapshot)
		if err != nil {
			return "", nil, false, err
		}
		resolved = append(resolved, f)
	}
	renderBase := base
	if renderBase == "" {
		renderBase = "base" // the result is discarded unless something installs
	}
	dockerfile, installing, err = renderDockerfile(renderBase, resolved, plans)
	if err != nil {
		return "", nil, false, err
	}
	for _, plan := range plans {
		for _, lock := range plan.Locks {
			installing = append(installing, lock.Ref)
		}
	}
	// Nothing installs → no image to compose, so don't require a base. The
	// caller runs the base as-is (which may even be empty for a degenerate
	// manifest — that is the manifest's problem to surface, not ours).
	if len(installing) == 0 {
		return "", nil, false, nil
	}
	if base == "" {
		return "", nil, false, fmt.Errorf("base image is required")
	}
	return dockerfile, installing, true, nil
}

// renderInstall renders one feature's install step into a Dockerfile fragment,
// or "" when the feature installs nothing (policy-only, or the agent's npm
// package already installed earlier in the image). has reports whether the
// image composes another named feature.
func renderInstall(f Feature, npm *npmInstaller, has func(string) bool) (string, error) {
	if f.Install == nil {
		return "", nil
	}
	switch f.Install.Kind {
	case InstallDockerfile:
		if f.Install.render != nil {
			return f.Install.render(npm), nil
		}
		if f.Install.withFeatures != nil {
			return f.Install.withFeatures(has), nil
		}
		return f.Install.Dockerfile, nil
	case InstallNpm:
		version := f.Install.Version
		if version == "" {
			version = "latest"
		}
		return npm.install(f.Install.Package, version), nil
	case installAgentNpm:
		// Rendered by renderDockerfile after the OCI plans, only when no
		// feature installs the agent's package.
		return "", nil
	case installAgentStateParents:
		// Create parents after every installer, before final home ownership.
		return "", nil
	default:
		return "", fmt.Errorf("feature %q has unknown install kind %q", f.Name, f.Install.Kind)
	}
}

// npmPackageInstallDockerfile installs pkg into the box user's prefix: every npm
// install except the agent's own program (agentNpmInstallDockerfile).
// Cache downloads separately from image layers. Revalidate registry metadata
// so the cache cannot pin @latest. The image builder refreshes built-in recipes
// with a fresh ARG: --no-cache would also reset these cache mounts.
// Set ownership in the installation layer: a later recursive chown would copy
// the installed tree into another layer. Leave already-owned packages alone
// when composing more than one npm feature. A custom base can gain its sandbox
// identity from a later feature; the composed image's final repair handles it.
// Separate writable cache subdirectories also preserve manual feature builds
// whose base selects a non-root USER. This cache is never mounted at runtime.
func npmPackageInstallDockerfile(pkg, version string) string {
	return fmt.Sprintf(`RUN --mount=type=cache,id=yoloctl-npm-v1,target=/var/cache/yoloctl/npm,sharing=locked,mode=0777 \
    npm install -g %s@%s --prefix=%s --cache="/var/cache/yoloctl/npm/$(id -u)" --prefer-online \
    && if [ "$(id -u)" = 0 ] && id -u sandbox >/dev/null 2>&1 && getent group sandbox >/dev/null; then \
        find %s -xdev \( ! -user sandbox -o ! -group sandbox \) -exec chown -h sandbox:sandbox {} +; fi`, pkg, version, NPMGlobalPrefix, NPMGlobalPrefix)
}

// LookupForBox resolves a declared feature and gives a recovery action for
// a removed built-in without exposing internal runtime features.
func LookupForBox(name string) (Feature, error) {
	return lookup(name, LoadUserFeatures, true)
}
