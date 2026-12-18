// Package agentprofile holds the registered catalog of agent definitions — the
// "how to run claude / codex / future agents" tuples that
// `yoloctl box create --agent NAME`, `yoloctl agent update
// AGENT`, and the account-state bind mount all resolve against.
//
// # Storage model
//
// Built-in agents (agy, claude, codex, opencode, pi) are embedded read-only and are loaded
// directly from the running yoloctl binary. Custom agents live as YAML files
// under ~/.config/yoloctl/agents/. A legacy on-disk file whose name collides
// with a built-in is ignored; older yoloctl versions installed built-ins there,
// and allowing such a stale file to override the embedded definition would
// make upgrades keep retired images and schema.
//
// # Extension
//
// A user adds an agent with `yoloctl agent copy <source> <new-name>` and
// `yoloctl agent edit <new-name>`. The custom filename must equal its `name`.
// Built-in names are reserved, so customization always uses a distinct name.
// There is no inheritance/extends mechanism by design.
//
// This mirrors the feature and capability catalogs: embedded built-ins plus a
// flat, host-global custom registry. Instantiated boxes live under their
// space's bundle.
package agentprofile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/nativerelease"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"gopkg.in/yaml.v3"
)

const (
	fileMode os.FileMode = 0o644
	dirMode  os.FileMode = 0o700
	ext                  = ".yaml"
)

// Profile describes one configured agent setup. Fields map 1:1 to
// the YAML schema users see on disk in
// ~/.config/yoloctl/agents/<name>.yaml.
type Profile struct {
	// Name is the profile identifier (claude, codex, my-claude, ...).
	// Must equal the filename without the .yaml extension; Load
	// rejects mismatch.
	Name string `yaml:"name"`
	// Adapter selects the built-in behaviour this profile uses: its prompt
	// route, recipes and screens, listener start and wake, resume, model and
	// effort, and reminder. Empty selects none. A copy keeps it under its own
	// name; identity, account state and authorization never come from it.
	Adapter string `yaml:"adapter,omitempty"`
	// Image is the plain base image onto which the agent's required features
	// (including its CLI) are composed. Used as the default for box create.
	Image string `yaml:"image"`
	// Command is the binary name the agent invokes (claude, codex).
	// Used for managed agent sessions and as the pgrep target for
	// `yoloctl agent update`'s pre-flight check.
	Command string `yaml:"command"`
	// DefaultArgs are appended after Command for managed agent sessions.
	// Per-box AgentExtraArgs follow; see resolveSessionArgv in session_client.go.
	DefaultArgs []string `yaml:"default_args,omitempty"`
	// DefaultPrompt adds controller-owned startup guidance to managed launches.
	// Box manifests can opt out without disabling skill discovery.
	DefaultPrompt *DefaultPromptSpec `yaml:"default_prompt,omitempty"`
	// NpmPackage is what `yoloctl agent update PROFILE` installs
	// with `npm install -g <pkg>@latest`, and what `yoloctl agent versions`
	// queries on registry.npmjs.org. Empty means the agent isn't on
	// npm; NativeRelease may supply a managed native distribution instead.
	NpmPackage string `yaml:"npm_package,omitempty"`
	// NativeRelease selects a reviewed native distribution for image installation,
	// update and version checks. Mutually exclusive with NpmPackage.
	NativeRelease string `yaml:"native_release,omitempty"`
	// StateContainerPath is the in-agentbox absolute path where the
	// agent expects its state directory (e.g. /home/sandbox/.claude).
	// yoloctl bind-mounts the guest-native account/agent leaf here per the resolution
	// chain in cmd/yoloctl/agentstate.go. Empty means the profile
	// has no managed state (no bind mount added).
	StateContainerPath string `yaml:"state_container_path,omitempty"`
	// StateArchiveExcludes lists literal paths relative to the native agent
	// leaf that space export omits as disposable process state. Directories
	// exclude their subtree. No globs, parent traversal or leaf-root exclusion.
	// It never deletes source files and is unrelated to credential import.
	StateArchiveExcludes []string `yaml:"state_archive_excludes,omitempty"`
	// RequiredEnv is non-secret environment prepended to the agent command
	// as an `env K=V … <command>` prefix at every managed session launch
	// (create/start/recreate/attach). Its main purpose is to RELOCATE the agent's whole
	// related config footprint into StateContainerPath — the primary persisted
	// bind mount — so state the agent writes OUTSIDE that dir survives
	// `box recreate`. The motivating case: claude scatters its login
	// across ~/.claude/ (mounted) AND ~/.claude.json (a sibling, lost on
	// recreate); CLAUDE_CONFIG_DIR={{state_dir}} pulls the stray file into
	// the mount. It also carries non-secret in-box tuning, e.g. claude's
	// DISABLE_AUTOUPDATER=1 (self-update cannot work under the sandbox;
	// yoloctl owns updates — rationale in builtin/claude.yaml). Each value may use the {{state_dir}} token, expanded to
	// StateContainerPath. Prefix delivery (not `nerdctl -e`) is
	// deliberate: the openshell-sandbox SSH session strips -e env, but a
	// command-prefix `env` survives. NON-SECRET ONLY — the command line is
	// visible in /proc/*/cmdline. SecretInjection and native auth files
	// provide secret delivery; never put secrets here.
	RequiredEnv map[string]string `yaml:"required_env,omitempty"`
	// Env holds non-secret workload defaults. Features, box literals and
	// private account values can replace them at container allocation.
	Env map[string]string `yaml:"env,omitempty"`
	// Auth, when set, describes where this agent's subscription / OAuth login
	// lives in an ACCOUNT's native state. It drives the account-scoped auth
	// commands (cmd/yoloctl/account.go): `account auth import ACCOUNT AGENT`
	// copies an existing host login (ImportFiles / CredentialFile) once into
	// the account's state dir, and `status` reports whether one is present. The
	// account-state dir is bind-mounted into the box, so the captured file is
	// delivered to the agent with NO create-time bridge; interactive first-run
	// login happens inside the box (the agent's own flow). Import is a one-time
	// copy; yoloctl never synchronizes the resulting native state. Nil means
	// the agent has no managed native auth file.
	Auth *AuthSpec `yaml:"auth,omitempty"`
	// SecretInjection declares ACCOUNT secrets this agent reads from its
	// ENVIRONMENT (e.g. claude → ANTHROPIC_API_KEY). Each rule maps an account
	// secret to an env var (Env defaults to the secret name); at box create the
	// resolved value is delivered to the agent through the openshell-sandbox
	// supervisor's OPENSHELL_USER_ENVIRONMENT channel — injected into the
	// agent's ENVIRONMENT, never onto its command line (so it never lands in
	// /proc/<agent>/cmdline). Agents that require native credentials instead use
	// their own login flow or a one-time `account auth import`.
	SecretInjection []SecretInjection `yaml:"secret_injection,omitempty"`
	// RequiresFeatures lists the features an agentbox hosting this agent needs,
	// including the feature that installs the agent's own CLI (e.g. claude →
	// [claude, github]). This is the single boundary in force:
	//
	//   agent (profile) → REQUIRES FEATURES → features → REQUIRE CAPABILITIES → policy
	//
	// A profile has NO agent_feature field and NO agent-level required
	// capabilities. Capabilities reach the policy ONLY through features: the
	// agent's egress is granted because RequiresFeatures pulls in its CLI
	// feature (e.g. claude), which in turn requires the network capability (e.g.
	// network.anthropic). RequiresFeatures are unioned into the box's features
	// at create time, and the composer derives capabilities from that effective
	// feature set. Declared here so profiles are self-describing.
	RequiresFeatures []string `yaml:"requires_features,omitempty"`
	// Session, when set, lets yoloctl own the agent's conversation identity:
	// a new conversation starts with an ID yoloctl chose (AssignArgs) and a
	// later start resumes the recorded one (ResumeArgv), as the box's
	// agent_session.resume policy decides. Nil means unsupported: launches
	// stay command + default_args + agent_extra_args and nothing is recorded.
	Session *SessionSpec `yaml:"session,omitempty"`
	// Usage is optional wording for the dedicated account Usage view.
	Usage *UsagePresentation `yaml:"usage,omitempty"`
	// HolderFailure classifies evidence from a built-in holder extension.
	// The snapshot is independent of the Session identity reports.
	HolderFailure *ErrorObservation `yaml:"holder_failure,omitempty"`
}

// SessionSpec is the optional `session:` block on a Profile. Its templates
// accept only {{session_id}} and {{command}}.
type SessionSpec struct {
	// IDFormat validates every conversation ID yoloctl assigns, records or
	// passes on argv.
	IDFormat string `yaml:"id_format"`
	// AssignArgs follow DefaultArgs to start a NEW conversation under a fresh
	// yoloctl-chosen ID. Without them yoloctl never assigns an ID.
	AssignArgs []string `yaml:"assign_args,omitempty"`
	// ResumeArgv replaces Command to resume a recorded conversation;
	// DefaultArgs and the box's AgentExtraArgs follow. Without it the block
	// is observe-only (see Resumes).
	ResumeArgv []string `yaml:"resume_argv,omitempty"`
	// ResumeOmitValueArgs names short or long options to omit from the box's
	// extra arguments on resume, including their separate or inline values.
	ResumeOmitValueArgs []string `yaml:"resume_omit_value_args,omitempty"`
	// ResumeFile is an optional native-leaf presence preflight before a new
	// resume allocation: fixed directories, one single-directory wildcard and
	// a filename containing {{session_id}} followed by a literal suffix.
	ResumeFile string `yaml:"resume_file,omitempty"`
	// ReservedArgs are agent arguments that take over conversation identity
	// (resume, continue, fork, a chosen ID). A box whose agent_extra_args
	// carry one is manual: yoloctl then assigns and resumes nothing.
	ReservedArgs []string `yaml:"reserved_args,omitempty"`
	// Observe declares how this agent reports its runtime values.
	Observe *ObserveSpec `yaml:"observe,omitempty"`
	// ResumeCarry declares values a resume carries over from the last
	// observation of the same conversation (opt-in; see ResumeCarry).
	ResumeCarry *ResumeCarry `yaml:"resume_carry,omitempty"`
	// LegacyDaemons is the removed session.daemons key (the agent daemon
	// reaper; stop-box slice 1: a box now stops with its session, and its
	// processes with it). Decoded only so a custom profile still carrying it
	// loads: each load warns once, the field is dropped in memory, and the
	// profile loses it at its next save. Its content is never used.
	LegacyDaemons []string `yaml:"daemons,omitempty"`
	// LegacyObserveFeature is the removed observe_feature key, decoded only
	// so a profile still carrying it fails with the rename instead of an
	// unknown-field error.
	LegacyObserveFeature string `yaml:"observe_feature,omitempty"`
}

// ResumeCarry is the optional `session.resume_carry:` block. On a resume,
// each declared value last observed for the same conversation is appended
// after agent_extra_args, so it wins over the box's own flag: Effort (only a
// value listed in its Values) and Model (only a plain model id). Nothing is
// carried to a new conversation.
type ResumeCarry struct {
	Effort *CarryArgs `yaml:"effort,omitempty"`
	Model  *CarryArgs `yaml:"model,omitempty"`
}

// CarryArgs are the arguments that carry one observed value: Args with
// {{effort}} or {{model}} replaced. Effort requires Values (the only values
// carried); Model takes none. Format applies to Model only: id (the default)
// carries a plain model id, label also a reported display label with spaces
// and parentheses, for an agent that reports only that; either way the value
// is one argument, never split or evaluated. Model may also name box options
// to omit only when carrying it.
type CarryArgs struct {
	Args          []string `yaml:"args"`
	Values        []string `yaml:"values,omitempty"`
	Format        string   `yaml:"format,omitempty"`
	OmitValueArgs []string `yaml:"omit_value_args,omitempty"`
}

// Model carry formats of CarryArgs.Format.
const (
	CarryFormatID    = "id"
	CarryFormatLabel = "label"
)

// ObserveSpec is the optional `session.observe:` block.
type ObserveSpec struct {
	// Push names the feature that installs the agent's record-only reporter
	// (its status line and hooks). It must also be one of the profile's
	// RequiresFeatures, so every box of the agent gets it; an existing box
	// gets it with its next recreate.
	Push string `yaml:"push,omitempty"`
	// Selection declares whether every in-app conversation switch emits a
	// start report: reported only with evidence that it does, otherwise
	// unknown (the default). Views word their limits from it.
	Selection string `yaml:"selection,omitempty"`
	// AccountStatusLine declares a reporter that runs as the status line of
	// the account's own settings, for an agent with no system settings
	// layer; `yoloctl account observe` sets and restores it there.
	AccountStatusLine *AccountStatusLine `yaml:"account_status_line,omitempty"`
	// Identity declares which main-session reports name the conversation:
	// start (the default) only a start report, statusline also a status
	// line, for an agent whose status line is its only report of the
	// conversation. A status line proves which conversation the agent
	// shows, never that a resume restored it.
	Identity string `yaml:"identity,omitempty"`
	// Errors classifies a supported source of final-turn outcomes.
	Errors *ErrorObservation `yaml:"errors,omitempty"`
}

// AccountStatusLine is a status line reporter set in the account's native
// state: the JSON settings file whose statusLine names it, relative to
// StateContainerPath, and the in-box command it sets.
type AccountStatusLine struct {
	Settings string `yaml:"settings"`
	Command  string `yaml:"command"`
}

// Selection values of ObserveSpec.
const (
	SelectionReported = "reported"
	SelectionUnknown  = "unknown"
)

// Identity values of ObserveSpec.
const (
	IdentityStart      = "start"
	IdentityStatusLine = "statusline"
)

// StatusLineIdentity reports whether the profile's status line reports name
// the conversation (session.observe.identity: statusline).
func (s *SessionSpec) StatusLineIdentity() bool {
	return s != nil && s.Observe != nil && s.Observe.Identity == IdentityStatusLine
}

// Resumes reports whether the agent can resume a recorded conversation. An
// observe-only block (an Observe reporter, no resume_argv or assign_args)
// tracks each launch only to read its reports: every start is a new
// conversation.
func (s *SessionSpec) Resumes() bool { return s != nil && len(s.ResumeArgv) > 0 }

// SelectionReport is the declared selection evidence, unknown by default.
func (s *SessionSpec) SelectionReport() string {
	if s == nil || s.Observe == nil || s.Observe.Selection == "" {
		return SelectionUnknown
	}
	return s.Observe.Selection
}

// PushFeature is the profile's declared push reporter feature, or "".
func (p *Profile) PushFeature() string {
	if p == nil || p.Session == nil || p.Session.Observe == nil {
		return ""
	}
	return p.Session.Observe.Push
}

// Auth formats select credential schemas, independently of profile/agent names.
const AuthFormatClaude = "claude"
const AuthFormatCodex = "codex"

// AuthSpec is the optional `auth:` block on a Profile. It makes the
// account-scoped one-time import and local credential-status flow profile-driven rather
// than hardcoded per agent, so a user who drops a profile YAML with an auth
// block gets `yoloctl account auth …` for free.
//
// CredentialFile is resolved relative to the profile's
// StateContainerPath, so an auth block only makes sense when
// StateContainerPath is set (Validate enforces this).
type AuthSpec struct {
	// Format selects bounded native material recognition; empty retains file-presence status.
	Format string `yaml:"format,omitempty"`
	// ProfilesDir is the Claude Anthropic profile tree inside the same native leaf.
	ProfilesDir string `yaml:"profiles_dir,omitempty"`

	// CredentialFile is the agent's on-disk auth file, RELATIVE to
	// StateContainerPath (e.g. "auth.json" for codex at
	// /home/sandbox/.codex/auth.json, ".credentials.json" for claude). It is
	// the target `account auth import` writes into the account-state dir, and
	// the file `status` checks there.
	CredentialFile string `yaml:"credential_file"`
	// ImportHomeDir overrides the conventional host state directory when
	// importing without --file. It is relative to the host user's home, e.g.
	// .local/share/opencode. ImportFiles and CredentialFile resolve inside it.
	// It does not affect the native destination. Custom XDG roots use --file.
	ImportHomeDir string `yaml:"import_home_dir,omitempty"`
	// ImportFiles are the PREFERRED host login filenames (relative to the
	// host state dir, ~/ImportHomeDir or ~/<base of StateContainerPath>/) that
	// `yoloctl account auth import` tries when --file is omitted — in listed
	// order, BEFORE CredentialFile, which is the last-resort fallback
	// (deduped). First existing wins. Lets one agent expose its login under
	// more than one conventional file — e.g. claude keeps it under config.json
	// on some installs and the documented .credentials.json on others, so
	// `import_files: [config.json]` tries config.json first, then
	// CredentialFile (.credentials.json). Optional; same relative/no-escape
	// rules as CredentialFile.
	ImportFiles []string `yaml:"import_files,omitempty"`
	// ImportSecret declares an API-key fallback for `account auth import` when no
	// native credential_file login exists: read a host config file, pull one JSON
	// field's value, and store it as an ACCOUNT SECRET (which the agent reads via
	// env injection). Used for agents whose host config keeps the key in a mixed
	// JSON file — e.g. claude's ~/.claude.json `primaryApiKey` — that newer in-box
	// agents ignore directly, so the key is moved to the env path. Nil means no
	// extraction fallback (import only copies the credential_file).
	ImportSecret *ImportSecret `yaml:"import_secret,omitempty"`
}

// ImportSecret is the agent-declared rule `account auth import` uses to extract
// an API key from a host config file into an account secret. The extracted
// VALUE is owned by the account; this declares only WHERE to read it.
type ImportSecret struct {
	// File is the host config file RELATIVE to the user's home dir
	// (e.g. ".claude.json" → ~/.claude.json). Must not escape home via "..".
	File string `yaml:"file"`
	// Field is the top-level JSON string field holding the key value
	// (e.g. "primaryApiKey"). Version-coupled to the agent's config format.
	Field string `yaml:"field"`
	// Secret is the account secret key to set from Field's value
	// (e.g. "ANTHROPIC_API_KEY").
	Secret string `yaml:"secret"`
}

// SecretInjection is one agent-declared rule mapping an ACCOUNT secret to an
// environment variable injected into the agent process (delivered via the
// openshell-sandbox OPENSHELL_USER_ENVIRONMENT channel, never the command line).
// The secret VALUE is owned by the box's account; this only declares the
// secret→env-var mapping.
type SecretInjection struct {
	// Secret is the account secret KEY to read (e.g. "ANTHROPIC_API_KEY").
	Secret string `yaml:"secret" json:"secret"`
	// Env is the environment variable to set in the agent. Optional; defaults to
	// Secret when empty (the common case where the names match).
	Env string `yaml:"env,omitempty" json:"env,omitempty"`
}

// EnvName returns the environment variable the secret is injected as: Env when
// set, otherwise the secret key itself.
func (s SecretInjection) EnvName() string {
	if s.Env != "" {
		return s.Env
	}
	return s.Secret
}

// Lookup returns the profile with the given name. Built-ins resolve directly
// from the embedded catalog; custom agents resolve from the on-disk registry.
// The built-in check deliberately comes first so legacy built-in files written
// by older yoloctl versions cannot shadow the current shipped definition.
//
// Returns a wrapped fs.ErrNotExist when the file doesn't exist —
// callers can errors.Is(err, fs.ErrNotExist) to surface a friendly
// "unknown agent" error.
func Lookup(name string) (*Profile, error) {
	if err := layout.ValidateName("agent-profile", name); err != nil {
		return nil, err
	}
	if IsBuiltin(name) {
		raw, err := BuiltinContent(name)
		if err != nil {
			return nil, err
		}
		return parseProfile(raw, "embedded agent "+name, name)
	}
	path, err := layout.AgentPath(name)
	if err != nil {
		return nil, err
	}
	return openFile(path, name)
}

// Names returns every known agent name (embedded built-ins plus custom
// definitions), sorted. Legacy on-disk copies of built-ins are ignored.
func Names() ([]string, error) {
	builtins, err := BuiltinNames()
	if err != nil {
		return nil, err
	}
	dir, err := layout.AgentsDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return builtins, nil
	}
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(builtins)+len(entries))
	names := make([]string, 0, len(builtins)+len(entries))
	for _, name := range builtins {
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if !strings.HasSuffix(n, ext) {
			continue
		}
		n = strings.TrimSuffix(n, ext)
		if layout.ValidateName("agent-profile", n) != nil {
			continue
		}
		if _, exists := seen[n]; exists {
			continue
		}
		seen[n] = struct{}{}
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// All loads every installed profile keyed by name. Used by
// `yoloctl agent versions` (iterate every profile with an
// NpmPackage). The map is built fresh per call; callers wanting
// repeated lookups should use Lookup.
func All() (map[string]Profile, error) {
	names, err := Names()
	if err != nil {
		return nil, err
	}
	out := make(map[string]Profile, len(names))
	for _, n := range names {
		p, err := Lookup(n)
		if err != nil {
			return nil, fmt.Errorf("load %s: %w", n, err)
		}
		out[n] = *p
	}
	return out, nil
}

// Save writes a CUSTOM agent profile YAML to the agents dir (atomic
// tmp+rename), overwriting any existing file at the profile's canonical path.
// It validates the profile first and refuses a built-in name (built-ins are
// yoloctl-owned and resolve directly from the embedded catalog). Used by
// `agent copy`.
func (p *Profile) Save() error {
	if err := p.Validate(); err != nil {
		return err
	}
	if IsBuiltin(p.Name) {
		return fmt.Errorf("%q is a built-in agent; choose a different name for the custom copy", p.Name)
	}
	raw, err := strictyaml.Marshal(p)
	if err != nil {
		return err
	}
	path, err := layout.AgentPath(p.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return err
	}
	return atomicfile.Write(path, raw, fileMode)
}

// Delete removes a CUSTOM agent profile YAML from the agents dir. Refuses a
// built-in name because built-ins resolve directly from the embedded catalog.
// Returns fs.ErrNotExist when no file exists for name. Used by `agent destroy`.
func Delete(name string) error {
	if err := layout.ValidateName("agent-profile", name); err != nil {
		return err
	}
	if IsBuiltin(name) {
		return fmt.Errorf("%q is a built-in agent and cannot be deleted", name)
	}
	path, err := layout.AgentPath(name)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Validate checks the profile's invariants. Returns nil if valid.
//
// Rules:
//   - Name matches the standard name pattern (alnum + ._-, 63 max,
//     start alnum)
//   - Image is non-empty
//   - Command is non-empty
//   - StateContainerPath, when set, is an absolute path
//   - required_env keys are valid env names; values' only template token
//     is {{state_dir}}, which requires state_container_path to be set
func (p *Profile) Validate() error {
	if err := layout.ValidateName("agent-profile", p.Name); err != nil {
		return err
	}
	if p.Image == "" {
		return fmt.Errorf("agent-profile %q: image is required", p.Name)
	}
	if p.Command == "" {
		return fmt.Errorf("agent-profile %q: command is required", p.Name)
	}
	if p.Adapter != "" && !IsAdapter(p.Adapter) {
		return fmt.Errorf("agent-profile %q: adapter %q is not one of %s; remove the adapter line or use one of them", p.Name, p.Adapter, strings.Join(Adapters(), ", "))
	}
	if p.StateContainerPath != "" && !filepath.IsAbs(p.StateContainerPath) {
		return fmt.Errorf("agent-profile %q: state_container_path %q must be absolute", p.Name, p.StateContainerPath)
	}
	if len(p.StateArchiveExcludes) > 0 && p.StateContainerPath == "" {
		return fmt.Errorf("agent-profile %q: state_archive_excludes requires state_container_path", p.Name)
	}
	for _, name := range p.StateArchiveExcludes {
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00*?[]") {
			return fmt.Errorf("agent-profile %q: state_archive_excludes entry %q must be a literal relative path below the state directory", p.Name, name)
		}
	}
	if p.NpmPackage != "" {
		// The package becomes one word of the image recipe and the update argv.
		if err := agentnpm.ValidatePackage(p.NpmPackage); err != nil {
			return fmt.Errorf("agent-profile %q: npm_package: %w", p.Name, err)
		}
	}
	if p.NativeRelease != "" {
		if p.NpmPackage != "" {
			return fmt.Errorf("agent-profile %q: npm_package and native_release are mutually exclusive", p.Name)
		}
		if _, err := nativerelease.Lookup(p.NativeRelease); err != nil {
			return err
		}
	}
	if err := p.validateRequiredEnv(); err != nil {
		return err
	}
	for key, value := range p.Env {
		if !ValidEnvName(key) || strings.ContainsRune(value, 0) {
			return fmt.Errorf("agent-profile %q: env[%q] must have a valid environment name and a literal value without NUL", p.Name, key)
		}
	}
	if p.DefaultPrompt != nil && BuiltinTeamAdapter(p.Adapter).SuppliesPrompt() {
		return fmt.Errorf("agent-profile %q: adapter %s supplies the prompt, remove default_prompt", p.Name, p.Adapter)
	}
	if _, err := p.WithDefaultPrompt("box"); err != nil {
		return fmt.Errorf("agent-profile %q: default_prompt: %w", p.Name, err)
	}
	if err := p.validateAuth(); err != nil {
		return err
	}
	if err := validateSecretInjection(p.Name, p.SecretInjection); err != nil {
		return err
	}
	if p.HolderFailure != nil {
		if BuiltinRecipeAdapter(p.Adapter) != RecipeHolderExtension {
			return fmt.Errorf("agent-profile %q: holder_failure requires adapter: pi; remove the holder_failure block or restore adapter: pi", p.Name)
		}
		if err := p.HolderFailure.validate(); err != nil {
			return fmt.Errorf("agent-profile %q: holder_failure: %w", p.Name, err)
		}
	}
	return p.validateSession()
}

// validateSession checks the optional session block: a known ID format, a
// resume argv naming {{session_id}} unless the block is observe-only, assign
// args that do, no other template token, and non-empty reserved arguments.
func (p *Profile) validateSession() error {
	s := p.Session
	if s == nil {
		return nil
	}
	switch s.IDFormat {
	case SessionIDFormatUUID:
	case SessionIDFormatOpenCode:
		if len(s.AssignArgs) != 0 {
			return fmt.Errorf("agent-profile %q: OpenCode conversation IDs must be learned", p.Name)
		}
	default:
		return fmt.Errorf("agent-profile %q: session.id_format %q is not supported", p.Name, s.IDFormat)
	}
	if len(s.ResumeArgv) == 0 && (s.Observe == nil || len(s.AssignArgs) > 0) {
		return fmt.Errorf("agent-profile %q: session.resume_argv is required unless the block is observe-only (session.observe without assign_args)", p.Name)
	}
	check := func(field string, args []string, command bool) error {
		uses := false
		for _, a := range args {
			if a == "" {
				return fmt.Errorf("agent-profile %q: session.%s has an empty argument", p.Name, field)
			}
			uses = uses || strings.Contains(a, "{{session_id}}")
			stripped := strings.ReplaceAll(a, "{{session_id}}", "")
			if command {
				stripped = strings.ReplaceAll(stripped, "{{command}}", "")
			}
			if strings.Contains(stripped, "{{") || strings.Contains(stripped, "}}") {
				return fmt.Errorf("agent-profile %q: session.%s argument %q has an unknown template token", p.Name, field, a)
			}
		}
		if len(args) > 0 && !uses {
			return fmt.Errorf("agent-profile %q: session.%s must contain {{session_id}}", p.Name, field)
		}
		return nil
	}
	if err := check("resume_argv", s.ResumeArgv, true); err != nil {
		return err
	}
	if err := check("assign_args", s.AssignArgs, false); err != nil {
		return err
	}
	if len(s.ResumeOmitValueArgs) > 0 && !s.Resumes() {
		return fmt.Errorf("agent-profile %q: session.resume_omit_value_args requires resume_argv", p.Name)
	}
	checkValueArgs := func(field string, args []string) error {
		for _, a := range args {
			if len(a) < 2 || a[0] != '-' || a == "--" || (a[1] != '-' && len(a) != 2) || strings.ContainsAny(a, "= \t\r\n") {
				return fmt.Errorf("agent-profile %q: session.%s entry %q must name a short or long option without its value", p.Name, field, a)
			}
		}
		return nil
	}
	if err := checkValueArgs("resume_omit_value_args", s.ResumeOmitValueArgs); err != nil {
		return err
	}
	if s.ResumeFile != "" {
		if p.StateContainerPath == "" || len(s.AssignArgs) == 0 || !s.Resumes() {
			return fmt.Errorf("agent-profile %q: session.resume_file requires native state, assign_args and resume_argv", p.Name)
		}
		if err := validateResumeFile(s.ResumeFile); err != nil {
			return fmt.Errorf("agent-profile %q: session.resume_file: %w", p.Name, err)
		}
	}
	for _, a := range s.ReservedArgs {
		if strings.TrimSpace(a) == "" || strings.Contains(a, "{{") {
			return fmt.Errorf("agent-profile %q: session.reserved_args entry %q must be a literal argument", p.Name, a)
		}
	}
	if c := s.ResumeCarry; c != nil {
		if c.Effort == nil && c.Model == nil {
			return fmt.Errorf("agent-profile %q: session.resume_carry declares nothing to carry", p.Name)
		}
		for _, carry := range []struct {
			name, placeholder string
			args              *CarryArgs
		}{{"effort", "{{effort}}", c.Effort}, {"model", "{{model}}", c.Model}} {
			e := carry.args
			if e == nil {
				continue
			}
			uses := false
			for _, a := range e.Args {
				if strings.TrimSpace(a) == "" || strings.Contains(strings.ReplaceAll(a, carry.placeholder, ""), "{{") {
					return fmt.Errorf("agent-profile %q: session.resume_carry.%s.args entry %q may only use %s", p.Name, carry.name, a, carry.placeholder)
				}
				uses = uses || strings.Contains(a, carry.placeholder)
			}
			if !uses {
				return fmt.Errorf("agent-profile %q: session.resume_carry.%s needs args with %s", p.Name, carry.name, carry.placeholder)
			}
			if carry.name == "effort" && len(e.Values) == 0 {
				return fmt.Errorf("agent-profile %q: session.resume_carry.effort needs args with {{effort}} and its values", p.Name)
			}
			if carry.name == "model" && len(e.Values) > 0 {
				return fmt.Errorf("agent-profile %q: session.resume_carry.model takes no values", p.Name)
			}
			switch {
			case e.Format == "", carry.name == "model" && (e.Format == CarryFormatID || e.Format == CarryFormatLabel):
			case carry.name == "model":
				return fmt.Errorf("agent-profile %q: session.resume_carry.model.format %q must be %s or %s", p.Name, e.Format, CarryFormatID, CarryFormatLabel)
			default:
				return fmt.Errorf("agent-profile %q: session.resume_carry.%s takes no format", p.Name, carry.name)
			}
			if len(e.OmitValueArgs) > 0 {
				if carry.name != "model" || !s.Resumes() {
					return fmt.Errorf("agent-profile %q: session.resume_carry.%s.omit_value_args requires model carry and resume_argv", p.Name, carry.name)
				}
				if err := checkValueArgs("resume_carry.model.omit_value_args", e.OmitValueArgs); err != nil {
					return err
				}
			}
			for _, v := range e.Values {
				if v == "" || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz") != "" {
					return fmt.Errorf("agent-profile %q: session.resume_carry.effort value %q must be a lowercase word", p.Name, v)
				}
			}
		}
	}
	if s.LegacyObserveFeature != "" {
		return fmt.Errorf("agent-profile %q: session.observe_feature was renamed: declare session.observe.push: %s and list %s in requires_features", p.Name, s.LegacyObserveFeature, s.LegacyObserveFeature)
	}
	if o := s.Observe; o != nil {
		if o.Push == "" || strings.TrimSpace(o.Push) != o.Push || strings.ContainsAny(o.Push, " ,/:@") {
			return fmt.Errorf("agent-profile %q: session.observe.push %q must be a feature name", p.Name, o.Push)
		}
		if !slices.Contains(p.RequiresFeatures, o.Push) {
			return fmt.Errorf("agent-profile %q: session.observe.push %s must also be listed in requires_features", p.Name, o.Push)
		}
		switch o.Selection {
		case "", SelectionReported, SelectionUnknown:
		default:
			return fmt.Errorf("agent-profile %q: session.observe.selection %q must be %s or %s", p.Name, o.Selection, SelectionReported, SelectionUnknown)
		}
		switch o.Identity {
		case "", IdentityStart, IdentityStatusLine:
		default:
			return fmt.Errorf("agent-profile %q: session.observe.identity %q must be %s or %s", p.Name, o.Identity, IdentityStart, IdentityStatusLine)
		}
		if o.Errors != nil {
			if err := o.Errors.validate(); err != nil {
				return fmt.Errorf("agent-profile %q: session.observe.errors: %w", p.Name, err)
			}
		}
		if a := o.AccountStatusLine; a != nil {
			if err := validateRelativeAuthFile(p.Name, "session.observe.account_status_line.settings", a.Settings); err != nil {
				return err
			}
			if path.Clean(a.Settings) != a.Settings {
				return fmt.Errorf("agent-profile %q: session.observe.account_status_line.settings %q must be a clean path", p.Name, a.Settings)
			}
			if p.StateContainerPath == "" {
				return fmt.Errorf("agent-profile %q: session.observe.account_status_line requires state_container_path", p.Name)
			}
			if !path.IsAbs(a.Command) || path.Clean(a.Command) != a.Command || strings.ContainsAny(a.Command, " \t\n'\"\\$`;&|<>") {
				return fmt.Errorf("agent-profile %q: session.observe.account_status_line.command %q must be a plain absolute path", p.Name, a.Command)
			}
		}
	}
	return nil
}

// Distribution identifies the version/update source, independently of profile names.
func (p *Profile) Distribution() string {
	if p.NativeRelease != "" {
		return "native:" + p.NativeRelease
	}
	return p.NpmPackage
}

// validateSecretInjection checks the optional secret_injection block: each rule
// needs a non-empty secret, and the env var it injects as (EnvName) must be a
// valid environment variable name. No-op when empty.
func validateSecretInjection(profileName string, rules []SecretInjection) error {
	for i, r := range rules {
		if strings.TrimSpace(r.Secret) == "" {
			return fmt.Errorf("agent-profile %q: secret_injection[%d] has an empty secret", profileName, i)
		}
		if !ValidEnvName(r.EnvName()) {
			return fmt.Errorf("agent-profile %q: secret_injection[%d] env %q is not a valid environment variable name", profileName, i, r.EnvName())
		}
	}
	return nil
}

// validateRequiredEnv checks the optional required_env block. No-op
// when empty.
//
// Rules:
//   - each key is a valid POSIX-ish environment variable name
//     ([A-Za-z_][A-Za-z0-9_]*) — it's emitted bare on a command line.
//   - the only template token a value may contain is {{state_dir}};
//     any other {{…}} is a typo we reject rather than pass through
//     literally to the agent.
//   - if any value uses {{state_dir}}, state_container_path must be set
//     (it's what the token expands to — an empty expansion would yield a
//     meaningless `KEY=`).
func (p *Profile) validateRequiredEnv() error {
	usesStateDir := false
	for k, v := range p.RequiredEnv {
		if !ValidEnvName(k) {
			return fmt.Errorf("agent-profile %q: required_env key %q is not a valid environment variable name", p.Name, k)
		}
		if strings.Contains(v, "{{state_dir}}") {
			usesStateDir = true
		}
		if stripped := strings.ReplaceAll(v, "{{state_dir}}", ""); strings.Contains(stripped, "{{") || strings.Contains(stripped, "}}") {
			return fmt.Errorf("agent-profile %q: required_env[%s] value %q has an unknown template token (only {{state_dir}} is supported)", p.Name, k, v)
		}
	}
	if usesStateDir && p.StateContainerPath == "" {
		return fmt.Errorf("agent-profile %q: required_env references {{state_dir}} but state_container_path is empty", p.Name)
	}
	return nil
}

// ValidEnvName reports whether s is a valid environment variable name:
// a non-empty string of [A-Za-z0-9_] not starting with a digit.
func ValidEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_',
			r >= 'A' && r <= 'Z',
			r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// validateAuth checks the optional auth block's invariants. No-op
// when Auth is nil.
//
// Rules (when Auth != nil):
//   - credential_file is required, must be relative (it joins onto
//     state_container_path), and must not escape via "..".
//   - state_container_path must be set, since credential_file is
//     resolved relative to it.
//
// validateRelativeAuthFile enforces that an auth file reference (joined
// onto host temp / account-state / home dirs) is relative and can't escape
// its base via a ".." component. label names the field for the error.
func validateRelativeAuthFile(profileName, label, file string) error {
	if file == "" {
		return fmt.Errorf("agent-profile %q: %s must not be empty", profileName, label)
	}
	if filepath.IsAbs(file) {
		return fmt.Errorf("agent-profile %q: %s %q must be relative to its base directory", profileName, label, file)
	}
	if cleaned := filepath.Clean(file); cleaned == ".." ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("agent-profile %q: %s %q must not escape its base directory via a parent (..) component", profileName, label, file)
	}
	return nil
}

func (p *Profile) validateAuth() error {
	if p.Auth == nil {
		return nil
	}
	a := p.Auth
	if a.Format != "" && a.Format != AuthFormatClaude && a.Format != AuthFormatCodex {
		return fmt.Errorf("agent-profile %q: unsupported auth.format", p.Name)
	}
	if a.ProfilesDir != "" {
		if a.Format != AuthFormatClaude {
			return fmt.Errorf("agent-profile %q: auth.profiles_dir requires Claude format", p.Name)
		}
		if err := validateRelativeAuthFile(p.Name, "auth.profiles_dir", a.ProfilesDir); err != nil {
			return err
		}
	}
	if a.ImportHomeDir != "" {
		if err := validateRelativeAuthFile(p.Name, "auth.import_home_dir", a.ImportHomeDir); err != nil {
			return err
		}
	}
	if a.CredentialFile == "" {
		return fmt.Errorf("agent-profile %q: auth.credential_file is required when auth is set", p.Name)
	}
	// credential_file and each import_files entry are joined onto the
	// account-state dir (status), or the user's home (account auth import), so
	// each must be relative and must not escape its base via a ".." component.
	if err := validateRelativeAuthFile(p.Name, "auth.credential_file", a.CredentialFile); err != nil {
		return err
	}
	for _, f := range a.ImportFiles {
		if err := validateRelativeAuthFile(p.Name, "auth.import_files entry", f); err != nil {
			return err
		}
	}
	if p.StateContainerPath == "" {
		return fmt.Errorf("agent-profile %q: auth requires state_container_path (credential_file is resolved relative to it)", p.Name)
	}
	if a.ImportSecret != nil {
		is := a.ImportSecret
		if err := validateRelativeAuthFile(p.Name, "auth.import_secret.file", is.File); err != nil {
			return err
		}
		if strings.TrimSpace(is.Field) == "" {
			return fmt.Errorf("agent-profile %q: auth.import_secret.field is required", p.Name)
		}
		if strings.TrimSpace(is.Secret) == "" {
			return fmt.Errorf("agent-profile %q: auth.import_secret.secret is required", p.Name)
		}
	}
	return nil
}

// openFile reads + parses + validates one profile YAML at the given
// path. Filename-vs-name check is enforced here so a mistakenly-
// renamed file surfaces a clear error rather than silently using a
// stale name.
func openFile(path, expectedName string) (*Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseProfile(raw, path, expectedName)
}

// parseProfile parses and validates one profile from either an embedded
// built-in or an on-disk custom file. source is included in diagnostics.
//
// The decode is strict: an agent definition routes credentials
// (secret_injection, auth, required_env), so a misspelled field must fail
// closed rather than silently vanish and leave the agent running with
// different injection/auth behavior than the definition's author declared.
// Trailing YAML documents are rejected for the same reason.
func parseProfile(raw []byte, source, expectedName string) (*Profile, error) {
	var decoded struct {
		Profile   `yaml:",inline"`
		LaunchEnv yaml.Node `yaml:"launch_env"`
	}
	if err := strictyaml.Decode(raw, &decoded); err != nil {
		return nil, fmt.Errorf("parse %s: %w", source, err)
	}
	if !decoded.LaunchEnv.IsZero() {
		return nil, fmt.Errorf("%s: rename launch_env to required_env in the host agent catalog file", source)
	}
	p := decoded.Profile
	if p.Name == "" {
		return nil, fmt.Errorf("%s: `name` is required", source)
	}
	if p.Name != expectedName {
		return nil, fmt.Errorf("%s: profile name %q must equal filename %q (rename the file or update the YAML)", source, p.Name, expectedName)
	}
	if err := p.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	if p.Session != nil && p.Session.LegacyDaemons != nil {
		LegacyDaemonsNotice(p.Name)
		p.Session.LegacyDaemons = nil
	}
	return &p, nil
}

// LegacyDaemonsNotice reports, on each load, a profile still declaring the
// removed session.daemons; the CLI sets it to its logger, tests replace it.
var LegacyDaemonsNotice = func(name string) {
	fmt.Fprintf(os.Stderr, "warning: agent-profile %q: session.daemons is no longer used (a box now stops with its session); the field is dropped at the next save\n", name)
}

// LookupForBox resolves the agent in a box declaration and gives a recovery
// action when the declaration still names a removed built-in.
func LookupForBox(name string) (*Profile, error) {
	profile, err := Lookup(name)
	if name == "gemini" && errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("the Gemini CLI was removed, so use yoloctl box edit to select another agent and remove its gemini feature, or use yoloctl box destroy")
	}
	return profile, err
}
