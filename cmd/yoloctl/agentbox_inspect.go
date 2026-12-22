package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/containerd/platforms"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentplan"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/port"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
)

// newAgentboxInspectCmd is `yoloctl box inspect NAME` — the read-only
// DEBUG surface for one agentbox. Where `box show` is the friendly status
// view, `inspect` dumps the resolved inputs, computed artifacts, and
// reconstructed runtime state in one place: the declared manifest, the
// resolved agent profile, the COMPUTED OpenShell policy (which users
// cannot edit in the target model), the live container substrate, and the
// reconcile/drift plan.
//
// Strictly read-only: it never starts a space, mutates a manifest, or
// touches runtime. It degrades gracefully — each section is best-effort and
// reports its own error rather than failing the whole command, so inspect
// stays useful against a stopped space, an orphaned container, or an
// invalid declaration.
//
// Secret hygiene: env VALUES never appear (manifest + runtime env are shown as
// KEYS only). `env` is non-secret literal by convention, but users may use it
// as an escape hatch, so the value is redacted anyway. The computed/active
// policy carries no secrets (hosts, paths, binaries) so it is shown in full.
func newAgentboxInspectCmd() *cobra.Command {
	var (
		spaceName string
		asJSON    bool
	)
	cmd := &cobra.Command{
		Use:   "inspect BOX",
		Short: "Read-only debug view: resolved inputs, computed policy, and reconstructed runtime",
		Long: `Prints everything yoloctl knows about one box in a single
read-only view, for debugging:

  - the declared manifest (desired state), with secrets redacted;
  - the resolved agent definition;
  - the COMPUTED openshell-sandbox policy (generated, not user-editable)
    plus its hash;
  - the live container substrate (status, image, labels, mounts, env KEYS,
    active policy hash, port forwards);
  - the reconcile/drift plan between declaration and runtime.

inspect never mutates anything and never starts a space. Use ` + "`box show`" + `
for the friendly status summary; use inspect when you need to see the
generated policy or diagnose why a box is drifted.

  yoloctl box inspect coder
  yoloctl box inspect coder --space prod-untrusted
  yoloctl box inspect coder --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &spaceName); err != nil {
				return err
			}
			name := args[0]
			if err := validateAgentboxName(name); err != nil {
				return err
			}
			resolved, err := newBoxStateResolver().ResolveOneWithSession(cmd.Context(), spaceName, name, boxstate.FullDiff)
			if err != nil {
				return err
			}
			if resolvedBoxMissing(resolved) {
				return missingBox(spaceName, name)
			}
			report := buildInspectReport(cmd.Context(), spaceName, name, resolved)
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(report)
			}
			return writeInspectHuman(cmd.OutOrStdout(), report)
		},
	}
	cmd.Flags().StringVar(&spaceName, "space", defaultSpaceName, "Space hosting the box")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON instead of the human-readable view")
	return cmd
}

// ---- report types ----------------------------------------------------------

type inspectReport struct {
	Identity           inspectIdentity         `json:"identity"`
	Manifest           *inspectManifest        `json:"manifest,omitempty"`
	ModelResolution    *inspectModelResolution `json:"model_resolution,omitempty"`
	modelReportAbsence []string
	ManifestError      string                `json:"manifest_error,omitempty"`
	Profile            *inspectProfile       `json:"resolved_profile,omitempty"`
	ProfileError       string                `json:"profile_error,omitempty"`
	Capabilities       []inspectEffectiveCap `json:"effective_capabilities,omitempty"`
	CapsError          string                `json:"effective_capabilities_error,omitempty"`
	OperatorAuthority  string                `json:"operator_authority,omitempty"`
	// PrivilegedAuthority is set for a box declared privileged; OpenShell
	// policy is then recorded, not enforced.
	PrivilegedAuthority string            `json:"privileged_authority,omitempty"`
	Policy              *inspectPolicy    `json:"computed_policy,omitempty"`
	PolicyError         string            `json:"policy_error,omitempty"`
	Runtime             *inspectRuntime   `json:"runtime,omitempty"`
	RuntimeError        string            `json:"runtime_error,omitempty"`
	Drift               inspectDrift      `json:"drift"`
	Reasons             []boxstate.Reason `json:"reasons,omitempty"`
}

type inspectModelResolution struct {
	LaunchPolicy    string                       `json:"launch_policy,omitempty"`
	OriginRequest   *agentsession.ModelInputs    `json:"origin_request,omitempty"`
	RequestedModel  string                       `json:"requested_model,omitempty"`
	RequestedEffort string                       `json:"requested_effort,omitempty"`
	Launch          *session.ModelSelection      `json:"launch,omitempty"`
	Observed        *inspectObservedModel        `json:"observed,omitempty"`
	Image           *modelcatalog.ImageSelection `json:"image,omitempty"`
	ImageReason     string                       `json:"image_reason,omitempty"`
	CodexDefaults   *inspectCodexDefaults        `json:"codex_defaults,omitempty"`
	AgyCatalog      *inspectAgyCatalog           `json:"agy_catalog,omitempty"`
}

type inspectAgyCatalog struct {
	Version string `json:"version,omitempty"`
	Source  string `json:"source"`
	Remedy  string `json:"remedy,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func inspectAgySelection(ctx context.Context, b boxstate.Box, rt *inspectRuntime) *inspectAgyCatalog {
	if b.Runtime != boxstate.RuntimeMissing && (rt == nil || rt.containerID == "") {
		// The runtime section already reports the failed inspection.
		return nil
	}
	var install modelcatalog.AgyInstall
	var catalog modelcatalog.AgyCatalog
	if rt != nil {
		install, catalog = readAgySelection(ctx, b.Config, rt.containerID, nil)
	}
	out := &inspectAgyCatalog{Version: install.Version, Source: "account catalog"}
	if len(catalog) == 0 {
		out.Source = "shipped catalog"
		if b.Runtime != boxstate.RuntimeMissing {
			update := fmt.Sprintf("yoloctl agent update agy --agentbox %s --space %s", b.Name, b.Space)
			out.Remedy = fmt.Sprintf("On the host, run %s to refresh the installed selection and catalog", update)
			if b.Runtime == boxstate.RuntimeStopped {
				out.Remedy = fmt.Sprintf("Run yoloctl box start %s --space %s, then %s to refresh the installed selection and catalog", b.Name, b.Space, update)
			}
		}
	}
	return out
}

type inspectCodexDefaults struct {
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Version string `json:"version,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type inspectObservedModel struct {
	Generation uint64                          `json:"generation,omitempty"`
	Model      *agentsession.ObservedValueView `json:"model,omitempty"`
	Effort     *agentsession.ObservedValueView `json:"effort,omitempty"`
	Version    *agentsession.ObservedValueView `json:"version,omitempty"`
	LastTurn   *agentsession.ObservedValueView `json:"last_turn,omitempty"`
	Context    *agentsession.ContextView       `json:"context,omitempty"`
	State      *agentsession.StateView         `json:"state,omitempty"`
	Plan       *agentplan.Reading              `json:"plan,omitempty"`
	Session    *agentsession.SessionView       `json:"session,omitempty"`
	Live       string                          `json:"live,omitempty"`
	Health     string                          `json:"health,omitempty"`
}

func buildInspectModelResolution(b boxstate.Box) *inspectModelResolution {
	cfg := b.Config
	if cfg == nil {
		return nil
	}
	out := &inspectModelResolution{RequestedModel: cfg.Model, RequestedEffort: cfg.Effort, Launch: b.Session.ModelSelection, LaunchPolicy: b.Session.LaunchPolicy}
	if st := b.Conversation; st != nil {
		out.OriginRequest = st.OriginRequest
		out.Observed = inspectModelObservation(st)
		if out.LaunchPolicy == "" {
			out.LaunchPolicy = st.LaunchPolicy
		}
		if out.Launch == nil && st.LaunchInputs != nil {
			v := st.LaunchInputs
			out.Launch = &session.ModelSelection{Model: v.Model, Effort: v.Effort, Provider: v.Provider, Source: v.Source}
		}
	}
	if out.LaunchPolicy == "unmanaged" && (out.RequestedModel != "" || out.RequestedEffort != "") && out.Launch == nil {
		out.Launch = &session.ModelSelection{Reason: "For this launch, --agent-session=unmanaged was in effect. yoloctl left out the saved model and effort."}
	}
	if out.RequestedModel == "" && out.RequestedEffort == "" && out.Launch == nil && out.Observed == nil && out.LaunchPolicy == "" && out.OriginRequest == nil {
		return nil
	}
	return out
}

func inspectModelObservation(state *agentsession.Status) *inspectObservedModel {
	if state == nil || state.Observed == nil {
		return nil
	}
	o := state.Observed
	if o.Model == nil && o.Effort == nil && o.Version == nil && o.LastTurn == nil && o.Context == nil && o.State == nil && o.Plan == nil && o.Session == nil && o.Health == "" && o.Live == "" {
		return nil
	}
	return &inspectObservedModel{Generation: o.Generation, Model: o.Model, Effort: o.Effort, Version: o.Version, LastTurn: o.LastTurn, Context: o.Context, State: o.State, Plan: o.Plan, Session: o.Session, Live: o.Live, Health: o.Health}
}

func inspectCodexImageModels(rt *inspectRuntime, state boxstate.RuntimeState, registry modelcatalog.Registry, platform, name, space string) (*modelcatalog.ImageSelection, string) {
	if state == boxstate.RuntimeMissing {
		return nil, "build a composed image with the bundled Codex catalog before creating the container"
	}
	if rt == nil || rt.imageDigest == "" {
		return nil, "inspect the box again when its container image can be verified"
	}
	models, err := registry.CodexPublication(rt.imageDigest, platform, false)
	if err != nil || models.Codex == nil && models.CodexSystemRequirements == nil {
		return models.Selection(platform), codexProjectionRebuild(name, space)
	}
	return models.Selection(platform), ""
}

var (
	readInspectCodexTeamProjection = agentbox.ReadCodexTeamProjection
	readInspectCodexRegistry       = agentbox.CodexImageRegistry
)

func inspectCodexProjection(cfg *agentbox.Config, rt *inspectRuntime, registry modelcatalog.Registry) *inspectCodexDefaults {
	if rt == nil {
		return nil
	}
	if rt.codexTeam != nil && agentprofile.ModelAdapterFor(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.ModelCodex {
		projection, err := readInspectCodexTeamProjection(cfg, rt.codexTeam)
		if err != nil {
			return &inspectCodexDefaults{Reason: err.Error()}
		}
		if projection != nil {
			return inspectPublishedCodexDefaults(cfg, projection, registry)
		}
	}
	if rt.codexProjection {
		projection, err := verifiedCodexProjection(cfg, rt.imageDigest, rt.containerID)
		if err != nil {
			return &inspectCodexDefaults{Reason: err.Error()}
		}
		return inspectPublishedCodexDefaults(cfg, projection, registry)
	}
	if cfg.RequiresCodexRequirements() {
		return &inspectCodexDefaults{Reason: cfg.CodexRequirementsVerificationError().Error()}
	}
	return nil
}

// A published selection is evidence of the preceding launch. Include old
// request advice only for the same request and native override. Maintenance's
// installation selection is diagnosed independently of the published bytes.
func inspectPublishedCodexDefaults(cfg *agentbox.Config, projection *agentbox.CodexProjection, registry modelcatalog.Registry) *inspectCodexDefaults {
	reason := cfg.CodexProjectionReason(*projection, registry)
	return &inspectCodexDefaults{Model: projection.Model, Effort: projection.Effort, Version: projection.Version, Reason: reason}
}

// inspectEffectiveCap is one entry in the effective capability set: the
// capability name and the origins that contributed it (explicit on the
// manifest, profile-inherited, feature-inherited). The same origin-tracked set
// the policy compiler consumes, so inspect and the generated policy agree.
type inspectEffectiveCap struct {
	Name    string   `json:"name"`
	Origins []string `json:"origins"`
}

type inspectIdentity struct {
	Space         string `json:"space"`
	Name          string `json:"name"`
	Agent         string `json:"agent,omitempty"`
	State         string `json:"state"`
	Declaration   string `json:"declaration"`
	RuntimeState  string `json:"runtime"`
	SessionState  string `json:"session"`
	DriftState    string `json:"drift_state"`
	SchemaVersion int    `json:"schema_version,omitempty"`
	ConfigPath    string `json:"config_path,omitempty"`
	ManifestHash  string `json:"manifest_hash,omitempty"`
	// LegacyRuntime: the box runs the pre-native runtime; it is never started
	// or restarted again, only recreated.
	LegacyRuntime bool `json:"legacy_runtime,omitempty"`
	// ChatMove is the one remedy when this declaration is the old server box
	// of a room that still has to move: it is never started, restarted or
	// recreated again, and no prompt offers that.
	ChatMove string `json:"chat_move,omitempty"`
}

type inspectWorkdir struct {
	Mode          string `json:"mode"`
	Source        string `json:"source,omitempty"`
	ContainerPath string `json:"container_path,omitempty"`
}

// inspectPort is the resolved full port form (host_ip + protocol defaults
// folded in) shown by box inspect.
type inspectPort struct {
	HostIP    string `json:"host_ip"`
	Published int    `json:"published"`
	Target    int    `json:"target"`
	Protocol  string `json:"protocol"`
}

// inspectMount is a bind, or a tmpfs with its type and size in bytes (absent
// when unknown) and no host source.
type inspectMount struct {
	Type        string `json:"type,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"read_only"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
}

// inspectEnv carries an env declaration with the VALUE deliberately
// stripped: env is literal (non-secret by convention) but may be used as a
// secret escape hatch, so only the key is shown.
type inspectEnv struct {
	Key string `json:"key"`
}

type inspectManifest struct {
	Role            string                       `json:"role,omitempty"`
	Template        *agentbox.TemplateProvenance `json:"template,omitempty"`
	OpenShellHelper string                       `json:"openshell_helper,omitempty"` // effective family for a new allocation
	Image           string                       `json:"image,omitempty"`
	// RuntimeImage is the image the box ACTUALLY runs: the base Image when the
	// effective feature set installs nothing, else the content-addressed
	// feature-composed ref (yoloctl/agentbox-composed:<hash>), build-or-selected
	// on demand. Composed reports which case applies. Empty if it can't be
	// resolved (e.g. a missing agent profile).
	RuntimeImage string         `json:"runtime_image,omitempty"`
	Composed     bool           `json:"composed,omitempty"`
	Workdir      inspectWorkdir `json:"workdir"`
	WorkdirWrite bool           `json:"workdir_writable"`
	// UnconfinedNetwork true means the box dropped the network confinement
	// layer (openshell --mode=process): open egress, no allow-list / L7 proxy.
	// All other layers stay on; declared Capabilities of kind network.* are moot.
	UnconfinedNetwork bool `json:"unconfined_network"`
	// Privileged is the declared privileged setting; PrivilegedAuthority
	// carries its warning.
	Privileged bool `json:"privileged"`
	// AgentExtraArgs are the box-owned args appended after the agent definition's
	// default_args when a managed agent session is started.
	AgentSession       agentbox.AgentSession `json:"agent_session"`
	AgentExtraArgs     []string              `json:"agent_extra_args,omitempty"`
	SessionCommand     []string              `json:"session_command,omitempty"`
	TracksConversation bool                  `json:"tracks_conversation,omitempty"`
	// ResumesConversation: the profile has a resume command, which keep needs.
	ResumesConversation bool `json:"resumes_conversation,omitempty"`
	// AgentState is the account-DERIVED native-state bind (not a manifest
	// field): scope (space|host) + the host source dir + the in-container
	// destination. Resolved from the box's account; absent for a generic-shell
	// box / a profile without a state path.
	AgentState     *inspectAgentState           `json:"agent_state,omitempty"`
	Features       []string                     `json:"features,omitempty"`
	FeatureOptions map[string]map[string]string `json:"feature_options,omitempty"`
	Capabilities   []string                     `json:"capabilities,omitempty"`
	Ports          []inspectPort                `json:"ports,omitempty"`
	Env            []inspectEnv                 `json:"env,omitempty"`
	// DeclaredFeatureEnv is the dev container Feature environment the
	// declaration delivers to new box processes (not observed values).
	DeclaredFeatureEnv []inspectFeatureEnv  `json:"declared_feature_env,omitempty"`
	ExtraMounts        []inspectMount       `json:"extra_mounts,omitempty"`
	DataMounts         []agentbox.DataMount `json:"data_mounts,omitempty"`
	DataMountsError    string               `json:"data_mounts_error,omitempty"`
	Triggers           trigger.List         `json:"triggers,omitempty"`
	CPUs               string               `json:"cpus,omitempty"`
	Memory             string               `json:"memory,omitempty"`
}

// inspectAgentState is the account-derived native-state bind shown by
// `box inspect`: the box's account's per-agent leaf. The state path is owned
// by the account and derived (account.StatePath) — never a box field, never
// user-overridable.
type inspectAgentState struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
}

type inspectProfile struct {
	Name                 string            `json:"name"`
	Image                string            `json:"image,omitempty"`
	Command              string            `json:"command,omitempty"`
	DefaultArgs          []string          `json:"default_args,omitempty"`
	NpmPackage           string            `json:"npm_package,omitempty"`
	NativeRelease        string            `json:"native_release,omitempty"`
	StateContainerPath   string            `json:"state_container_path,omitempty"`
	StateArchiveExcludes []string          `json:"state_archive_excludes,omitempty"`
	RequiredEnv          map[string]string `json:"required_env,omitempty"`
	Env                  map[string]string `json:"env,omitempty"`
	RequiresFeatures     []string          `json:"requires_features,omitempty"`
	AuthConfigured       bool              `json:"auth_configured"`
}

type inspectPolicy struct {
	Source string `json:"source"` // always "composed" (no user-editable policy_file)
	SHA256 string `json:"sha256"`
	YAML   string `json:"yaml"`
}

type inspectRuntime struct {
	OpenShellHelper         string                    `json:"openshell_helper,omitempty"`
	HelperSHA256            string                    `json:"openshell_helper_sha256,omitempty"`
	QualificationSHA256     string                    `json:"openshell_qualification_sha256,omitempty"`
	MemoryLimit             string                    `json:"memory_limit_bytes,omitempty"`
	WorkloadMemory          *container.WorkloadMemory `json:"workload_memory,omitempty"`
	WorkloadMemoryError     string                    `json:"workload_memory_error,omitempty"`
	Status                  string                    `json:"status,omitempty"`
	Running                 bool                      `json:"running"`
	Image                   string                    `json:"image,omitempty"`
	imageDigest             string
	containerID             string
	codexProjection         bool
	codexProjectionTooLarge bool
	codexProjectionOccupied bool
	codexTeam               *container.Details
	Labels                  map[string]string `json:"labels,omitempty"`
	Mounts                  []inspectMount    `json:"mounts,omitempty"`
	EnvKeys                 []string          `json:"env_keys,omitempty"`
	ActivePolicySHA256      string            `json:"active_policy_sha256,omitempty"`
	ActivePolicyMatches     *bool             `json:"active_policy_matches_computed,omitempty"`
	Ports                   []inspectPort     `json:"ports,omitempty"`
	// RuntimeMode is the verified launch mode (privileged or confined), empty
	// when the evidence is incomplete or inconsistent (RuntimeModeReason).
	// Launcher and LauncherSHA256 are the privileged endpoint recorded at
	// creation; a later binary replacement does not change the running one.
	RuntimeMode       string `json:"runtime_mode,omitempty"`
	RuntimeModeReason string `json:"runtime_mode_reason,omitempty"`
	Launcher          string `json:"launcher,omitempty"`
	LauncherSHA256    string `json:"launcher_sha256,omitempty"`
}

type inspectDrift struct {
	DefaultHelperChange bool     `json:"default_helper_change,omitempty"`
	State               string   `json:"state"`
	Strategy            string   `json:"strategy,omitempty"`
	Reason              string   `json:"reason,omitempty"`
	Note                string   `json:"note,omitempty"`
	Reasons             []string `json:"reasons,omitempty"`
	// ProgramSetDamage is the program_set_damaged sentence: this VM's copy of
	// the box programs is damaged, so a box recreate cannot work.
	ProgramSetDamage string `json:"program_set_damage,omitempty"`
}

// ---- report construction ---------------------------------------------------

func buildInspectReport(ctx context.Context, space, name string, b boxstate.Box) inspectReport {
	r := inspectReport{
		Identity: inspectIdentity{
			Space:         space,
			Name:          name,
			Declaration:   string(b.Declaration),
			RuntimeState:  string(b.Runtime),
			SessionState:  string(b.Session.State),
			LegacyRuntime: b.LegacyRuntime,
		},
	}
	if b.ConfigError != "" {
		r.ManifestError = b.ConfigError
	}

	if cfg := b.Config; cfg != nil {
		if err := agentbox.RequireNotOldChatServer(cfg); errors.Is(err, legacychat.ErrRoom) {
			r.Identity.ChatMove = err.Error()
		}
		r.Identity.Agent = cfg.Agent
		r.Identity.SchemaVersion = cfg.SchemaVersion
		r.Identity.ConfigPath = cfg.Path()
		if raw, err := strictyaml.Marshal(cfg); err == nil {
			r.Identity.ManifestHash = fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
		}
		r.Manifest = buildInspectManifest(cfg)
		r.ModelResolution = buildInspectModelResolution(b)
		if b.Conversation != nil && (r.ModelResolution == nil || r.ModelResolution.Observed == nil) {
			live := b.Session.State == boxstate.SessionRunning
			r.modelReportAbsence = b.Conversation.ReportLines(live)
			if !live && len(r.modelReportAbsence) == 0 && b.Conversation.Note == agentsession.ReportReadFailureNote {
				r.modelReportAbsence = []string{b.Conversation.Note}
			}
		}
		r.Profile, r.ProfileError = buildInspectProfile(cfg)
		r.Capabilities, r.CapsError = buildInspectEffectiveCaps(cfg)
		if enabled, err := agentbox.OperatorEnabled(cfg); err == nil && enabled {
			r.OperatorAuthority = operatorAuthorityNotice
		}
		if cfg.Privileged {
			r.PrivilegedAuthority = agentbox.PrivilegedAuthority
		}
		switch {
		case b.ResolvedPolicy != nil || b.Runtime == boxstate.RuntimeMissing:
			r.Policy, r.PolicyError = buildInspectPolicy(cfg, b.ResolvedPolicy)
		case b.DriftError != "":
			r.PolicyError = b.DriftError
		default:
			r.PolicyError = "container policy unavailable: inspect again when the runtime is available"
		}
	}

	// Runtime substrate: present whenever a container exists (declared or
	// orphaned). All probes are best-effort; a failure annotates
	// RuntimeError but never aborts inspect.
	if b.Container != nil {
		rt, rtErr := readInspectRuntime(ctx, space, name, r.Policy)
		r.Runtime = rt
		if rtErr != "" {
			r.RuntimeError = rtErr
		}
	}
	if cfg := b.Config; cfg != nil && agentprofile.ModelAdapterFor(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.ModelCodex && spaceenv.Native() {
		registry, err := readInspectCodexRegistry()
		if err != nil {
			registry = modelcatalog.Registry{}
		}
		if resolution := r.ModelResolution; resolution != nil {
			if err == nil {
				resolution.Image, resolution.ImageReason = inspectCodexImageModels(r.Runtime, b.Runtime,
					registry, platforms.Format(platforms.Normalize(platforms.DefaultSpec())), name, space)
			}
			resolution.CodexDefaults = inspectCodexProjection(cfg, r.Runtime, registry)
		} else if rt := r.Runtime; rt != nil && (rt.codexProjection || rt.codexProjectionOccupied || rt.codexProjectionTooLarge) {
			if defaults := inspectCodexProjection(cfg, rt, registry); defaults != nil && (defaults.Model != "" || defaults.Effort != "" || defaults.Reason != "") {
				r.ModelResolution = &inspectModelResolution{CodexDefaults: defaults}
			}
		}
	}
	if cfg := b.Config; r.ModelResolution != nil && cfg != nil && agentprofile.ModelAdapterFor(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.ModelAgy && spaceenv.Native() {
		r.ModelResolution.AgyCatalog = inspectAgySelection(ctx, b, r.Runtime)
	}
	// A replacement can finish after the drift read. Use the same verified
	// generation for the installed hashes and any advice to replace it.
	if b.Config != nil && r.Runtime != nil {
		reason, _ := b.Config.HelperFamilyChange(r.Runtime.OpenShellHelper)
		b.AddHelperChange(reason)
	}
	r.Drift = buildInspectDrift(b)
	r.Reasons = b.ViewReasons()
	if b.Drift == boxstate.DriftInSync && r.Manifest != nil && r.Manifest.OpenShellHelper != "" && r.RuntimeError != "" {
		r.Drift.State = string(boxstate.DriftUnknown)
		r.Drift.Strategy, r.Drift.Reason = "unavailable", r.RuntimeError
	}
	r.Identity.State, r.Identity.DriftState = string(b.State), r.Drift.State
	return r
}

func buildInspectDrift(b boxstate.Box) inspectDrift {
	d := inspectDrift{State: string(b.Drift), ProgramSetDamage: boxstate.ProgramSetDamageMessage(b.Reasons)}
	helperChanged := false
	for _, reason := range b.Reasons {
		if reason.Code == boxstate.ReasonModelDiffers || reason.Code == boxstate.ReasonModelDrift {
			continue
		}
		if reason.Message != "" {
			text := fmt.Sprintf("%s: %s", reason.Code, reason.Message)
			if reason.Code == boxstate.ReasonHelperRecreate {
				helperChanged = true
				d.DefaultHelperChange = reason.Message == agentbox.DefaultHelperChange
				if d.ProgramSetDamage == "" {
					text = strings.TrimSuffix(text, ".") + fmt.Sprintf(". Apply with yoloctl box recreate %s --space %s.", b.Name, b.Space)
				}
			}
			d.Reasons = append(d.Reasons, text)
		} else {
			d.Reasons = append(d.Reasons, string(reason.Code))
		}
	}
	if p := b.DiffPlan; p != nil {
		d.Note = p.PolicyNote
		switch {
		case p.NeedsCreate:
			d.Strategy, d.Reason = "create", p.CreateReason
		case p.NeedsRecreate:
			d.Strategy, d.Reason = "recreate", p.RecreateReason
		case p.NeedsRestart:
			d.Strategy, d.Reason = "restart", p.RestartReason
		case len(p.PortForwardsToAdd) > 0 || len(p.PortForwardsToRemove) > 0:
			d.Strategy = "live (port forwards)"
		case helperChanged:
			d.Strategy = "explicit recreate for helper"
		default:
			d.Strategy = "none (in sync)"
		}
	}
	return d
}

func buildInspectManifest(cfg *agentbox.Config) *inspectManifest {
	family, _ := cfg.DeclaredHelperFamily() // loaded declarations have passed validation
	m := &inspectManifest{
		Role:              cfg.Role,
		Template:          cfg.Template,
		OpenShellHelper:   family,
		Image:             cfg.Image,
		WorkdirWrite:      cfg.WorkdirWritable(),
		UnconfinedNetwork: cfg.UnconfinedNetwork,
		Privileged:        cfg.Privileged,
		AgentSession:      agentbox.AgentSession{Default: cfg.SessionDefault()},
		AgentExtraArgs:    cfg.AgentExtraArgs,
		SessionCommand:    cfg.SessionCommand,
		Features:          cfg.Features,
		FeatureOptions:    cfg.FeatureOptions,
		Capabilities:      cfg.Capabilities,
		CPUs:              cfg.Resources.CPUs,
		Memory:            cfg.Resources.Memory,
		Workdir: inspectWorkdir{
			Mode:          cfg.Workdir.Mode,
			Source:        cfg.WorkdirSource(),
			ContainerPath: cfg.Workdir.ContainerPath(),
		},
	}
	// Resolved runtime image (best-effort): the base composed with the effective
	// features. A missing agent profile just omits it — Image is still shown.
	if ref, composed, err := agentbox.ResolvedImage(cfg); err == nil {
		m.RuntimeImage = ref
		m.Composed = composed
	}
	// Account-derived native-state bind (best-effort: a missing profile /
	// invalid account just omits the block — `box show` is the friendly
	// surface, this is the debug view).
	if cfg.HasAgent() {
		if profile, err := agentprofile.Lookup(cfg.Agent); err == nil {
			// This reports capability independent of the saved mode. An
			// override can request tracking on an unmanaged box.
			m.TracksConversation = profile.Session != nil
			m.ResumesConversation = profile.Session.Resumes()
			if st, err := resolveAgentStateMount(profile, cfg); err == nil && st.Enabled {
				m.AgentState = &inspectAgentState{
					Source:      st.Source,
					Destination: st.Destination,
				}
			}
		}
	}
	for _, p := range cfg.Ports {
		m.Ports = append(m.Ports, inspectPort{
			HostIP:    p.ResolvedHostIP(),
			Published: p.Published,
			Target:    p.Target,
			Protocol:  p.ResolvedProtocol(),
		})
	}
	for _, em := range cfg.Mounts {
		if em.IsTmpfs() {
			m.ExtraMounts = append(m.ExtraMounts, inspectMount{Type: agentbox.MountTypeTmpfs, Destination: em.Target, SizeBytes: declaredTmpfsSize(em)})
			continue
		}
		m.ExtraMounts = append(m.ExtraMounts, inspectMount{Source: em.Source, Destination: em.Target, ReadOnly: em.ReadOnly})
	}
	for _, k := range sortedEnvKeys(cfg.Env) {
		m.Env = append(m.Env, inspectEnv{Key: k})
	}
	m.DeclaredFeatureEnv = featureEnvViews(cfg)
	var err error
	m.Triggers = cfg.Triggers
	m.DataMounts, err = agentbox.ResolveDataMounts(cfg)
	if err != nil {
		m.DataMountsError = err.Error()
	}
	return m
}

func buildInspectProfile(cfg *agentbox.Config) (*inspectProfile, string) {
	if !cfg.HasAgent() {
		return nil, ""
	}
	p, err := agentprofile.LookupForBox(cfg.Agent)
	if err != nil {
		return nil, err.Error()
	}
	out := &inspectProfile{
		Name:                 p.Name,
		Image:                p.Image,
		Command:              p.Command,
		DefaultArgs:          p.DefaultArgs,
		NpmPackage:           p.NpmPackage,
		NativeRelease:        p.NativeRelease,
		StateContainerPath:   p.StateContainerPath,
		StateArchiveExcludes: p.StateArchiveExcludes,
		RequiredEnv:          p.RequiredEnv,
		Env:                  p.Env,
		RequiresFeatures:     p.RequiresFeatures,
	}
	if p.Auth != nil {
		out.AuthConfigured = true
	}
	return out, ""
}

func buildInspectPolicy(cfg *agentbox.Config, raw []byte) (*inspectPolicy, string) {
	if raw == nil {
		var err error
		raw, err = agentbox.ComposePolicy(cfg)
		if err != nil {
			return nil, err.Error()
		}
	}
	// Policy is always a computed artifact now (no user-editable policy_file).
	return &inspectPolicy{
		Source: "composed",
		SHA256: fmt.Sprintf("sha256:%x", sha256.Sum256(raw)),
		YAML:   string(raw),
	}, ""
}

// buildInspectEffectiveCaps resolves the manifest's effective capability set
// with origins (explicit / profile / feature) — the positive-grant view the
// compiler turns into the openshell policy. Returns the error string when the
// set can't be resolved (e.g. an unknown feature).
func buildInspectEffectiveCaps(cfg *agentbox.Config) ([]inspectEffectiveCap, string) {
	eff, err := agentbox.EffectiveCapabilities(cfg)
	if err != nil {
		return nil, err.Error()
	}
	var out []inspectEffectiveCap
	for _, e := range eff.Effective() {
		origins := make([]string, 0, len(e.Origins))
		for _, o := range e.Origins {
			origins = append(origins, string(o))
		}
		out = append(out, inspectEffectiveCap{Name: e.Capability.Name, Origins: origins})
	}
	return out, ""
}

var readInspectRuntime = buildInspectRuntime

func buildInspectRuntime(ctx context.Context, space, name string, computed *inspectPolicy) (*inspectRuntime, string) {
	client := container.New(space)
	d, err := client.Inspect(ctx, name)
	if err != nil {
		return nil, fmt.Sprintf("inspect container: %v", err)
	}
	evidence := agentbox.ClassifyRuntime(d)
	rt := &inspectRuntime{
		MemoryLimit:             d.Memory,
		Status:                  d.Status,
		Running:                 d.Running,
		Image:                   d.Image,
		imageDigest:             d.ImageID,
		containerID:             d.ID,
		codexProjection:         slices.Contains(d.Env, agentnpm.CodexRequirementsEnv+"=1"),
		codexProjectionTooLarge: slices.Contains(d.Env, agentnpm.CodexRequirementsTooLarge),
		codexProjectionOccupied: slices.Contains(d.Env, agentnpm.CodexRequirementsOccupied),
		EnvKeys:                 envKeysOnly(d.Env),
		Labels:                  filterUserLabels(d.Labels),
		RuntimeMode:             string(evidence.Mode),
		RuntimeModeReason:       evidence.Reason,
		Launcher:                evidence.Launcher,
		LauncherSHA256:          d.Labels[agentbox.LabelLauncherSHA256],
	}
	rt.codexTeam = inspectCodexTeamDetails(d)
	if memory, err := client.WorkloadMemory(ctx); err == nil {
		rt.WorkloadMemory = memory
	} else {
		rt.WorkloadMemoryError = "VM workload memory counters unavailable"
	}
	for _, m := range d.Mounts {
		if m.Tmpfs {
			rt.Mounts = append(rt.Mounts, inspectMount{Type: agentbox.MountTypeTmpfs, Destination: m.Destination, ReadOnly: m.ReadOnly, SizeBytes: m.TmpfsSize})
			continue
		}
		rt.Mounts = append(rt.Mounts, inspectMount{Source: m.Source, Destination: m.Destination, ReadOnly: m.ReadOnly})
	}
	// Use the same selected-generation policy as reconciliation. A native
	// failure stays unavailable; its legacy mirror may describe an old policy.
	active, perr := (agentbox.LiveInspector{Client: client}).ReadRuntimePolicy(ctx, d)
	rt.OpenShellHelper, rt.HelperSHA256, rt.QualificationSHA256 = active.HelperFamily, active.HelperSHA256, active.QualificationSHA256
	var runtimeError string
	if perr == nil {
		rt.ActivePolicySHA256 = fmt.Sprintf("sha256:%x", sha256.Sum256(active.Content))
		if computed != nil {
			matches := rt.ActivePolicySHA256 == computed.SHA256
			rt.ActivePolicyMatches = &matches
		}
	} else if active.HelperUnverified(d) {
		runtimeError = "native OpenShell helper qualification unavailable"
	}
	// Active port forwards (best-effort), in the resolved full form. The socat
	// units carry only published+target, so host_ip/protocol resolve to their
	// defaults (127.0.0.1/tcp).
	if specs, perr := port.List(ctx, client, name); perr == nil {
		for _, s := range specs {
			p := agentbox.Port{Published: s.HostPort, Target: s.ContainerPort}
			rt.Ports = append(rt.Ports, inspectPort{
				HostIP:    p.ResolvedHostIP(),
				Published: p.Published,
				Target:    p.Target,
				Protocol:  p.ResolvedProtocol(),
			})
		}
		sort.Slice(rt.Ports, func(i, j int) bool { return rt.Ports[i].Published < rt.Ports[j].Published })
	}
	return rt, runtimeError
}

// ---- helpers ----------------------------------------------------------------

func sortedEnvKeys(env map[string]agentbox.EnvVar) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// envKeysOnly extracts the KEY from each "KEY=VALUE" runtime env entry,
// dropping every value. Sorted + deduped. This is the only form runtime env
// is ever exposed in (values may be injected secrets).
func envKeysOnly(env []string) []string {
	seen := make(map[string]struct{}, len(env))
	keys := make([]string, 0, len(env))
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// inspectCodexTeamDetails retains the evidence needed to verify the installed
// prompt and data binds without carrying unrelated runtime environment values.
func inspectCodexTeamDetails(d *container.Details) *container.Details {
	if d.Env == nil || d.Labels[agentbox.LabelPromptText] == "" {
		return nil
	}
	team := &container.Details{
		ID: d.ID, Name: d.Name, ImageID: d.ImageID, Mounts: d.Mounts, MountsObserved: d.MountsObserved, Env: []string{},
		Labels: map[string]string{
			agentbox.LabelPromptText: d.Labels[agentbox.LabelPromptText],
			agentbox.LabelSpace:      d.Labels[agentbox.LabelSpace],
			agentbox.LabelAgentbox:   d.Labels[agentbox.LabelAgentbox],
			agentbox.LabelAgent:      d.Labels[agentbox.LabelAgent],
			managedchat.RoleLabel:    d.Labels[managedchat.RoleLabel],
			managedchat.LayoutLabel:  d.Labels[managedchat.LayoutLabel],
		}}
	for _, entry := range d.Env {
		switch entry {
		case agentnpm.CodexRequirementsEnv + "=0", agentnpm.CodexRequirementsEnv + "=1",
			agentnpm.CodexRequirementsTooLarge, agentnpm.CodexRequirementsOccupied:
			team.Env = append(team.Env, entry)
		}
	}
	return team
}

func filterUserLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		if isInternalLabel(k) {
			continue
		}
		out[k] = v
	}
	return out
}

// ---- human rendering --------------------------------------------------------

func writeInspectHuman(w io.Writer, r inspectReport) error {
	id := r.Identity
	_, _ = fmt.Fprintf(w, "Box:      %s   (space: %s)\n", id.Name, id.Space)
	_, _ = fmt.Fprintf(w, "State:    %s   [declaration=%s runtime=%s session=%s drift=%s]\n",
		id.State, id.Declaration, id.RuntimeState, id.SessionState, id.DriftState)
	if id.Agent != "" {
		_, _ = fmt.Fprintf(w, "Agent:    %s\n", id.Agent)
	}
	if id.ConfigPath != "" {
		_, _ = fmt.Fprintf(w, "Manifest: %s (schema v%d)\n", id.ConfigPath, id.SchemaVersion)
	}
	if id.ManifestHash != "" {
		_, _ = fmt.Fprintf(w, "Hash:     %s\n", id.ManifestHash)
	}

	if r.ManifestError != "" {
		_, _ = fmt.Fprintf(w, "\nManifest: ERROR: %s\n", r.ManifestError)
	}
	if m := r.Manifest; m != nil {
		writeInspectManifest(w, m, r.Identity.Agent)
	}

	if m := r.ModelResolution; m != nil || len(r.modelReportAbsence) != 0 {
		if m == nil {
			m = &inspectModelResolution{}
		}
		_, _ = fmt.Fprintln(w, "\nModel resolution")
		writeInspectModelValues(w, "Saved", m.RequestedModel, m.RequestedEffort, "", "", "")
		if m.LaunchPolicy != "" {
			label := "Agent session at last launch"
			if r.Identity.SessionState == string(boxstate.SessionRunning) {
				label = "Agent session for this launch"
			}
			_, _ = fmt.Fprintf(w, "  %s: %s\n", label, m.LaunchPolicy)
		}
		if origin := m.OriginRequest; origin != nil {
			writeInspectModelValues(w, "Requested when this conversation started", origin.Model, origin.Effort, origin.Provider, origin.Source, "")
		}
		if image := m.Image; image != nil && image.CodexVersion != "" {
			_, _ = fmt.Fprintf(w, "  Image Codex version: %s (%s)\n", image.CodexVersion, image.Platform)
		}
		if defaults := m.CodexDefaults; defaults != nil {
			writeInspectModelValues(w, "Codex new-thread defaults", defaults.Model, defaults.Effort, "", "", defaults.Version)
			if defaults.Reason != "" {
				_, _ = fmt.Fprintf(w, "  Defaults: %s\n", defaults.Reason)
			}
		}
		if m.ImageReason != "" {
			if m.CodexDefaults == nil || !strings.Contains(m.CodexDefaults.Reason, m.ImageReason) {
				_, _ = fmt.Fprintf(w, "  Catalog: %s\n", m.ImageReason)
			}
		} else if m.Image != nil && m.Image.CodexCatalog {
			if version := m.Image.CodexVersion; version != "" {
				_, _ = fmt.Fprintln(w, "  "+agentsession.CatalogLine("bundled with the image", version))
			} else {
				_, _ = fmt.Fprintln(w, "  Catalog: bundled with the image")
			}
		}
		if catalog := m.AgyCatalog; catalog != nil {
			if catalog.Source == "account catalog" && catalog.Version != "" {
				_, _ = fmt.Fprintln(w, "  "+agentsession.CatalogLine(catalog.Source, catalog.Version))
			} else {
				writeInspectModelValues(w, "Agy catalog", "", "", "", catalog.Source, catalog.Version)
			}
			if catalog.Reason != "" && (m.Launch == nil || m.Launch.Reason != catalog.Reason) {
				_, _ = fmt.Fprintf(w, "  Catalog: %s\n", catalog.Reason)
			}
			if catalog.Remedy != "" {
				_, _ = fmt.Fprintf(w, "  Catalog: %s\n", catalog.Remedy)
			}
		}
		if launch := m.Launch; launch != nil {
			if launch.Reason != "" && (m.CodexDefaults == nil || m.CodexDefaults.Reason != launch.Reason) {
				_, _ = fmt.Fprintf(w, "  Launch: %s\n", launch.Reason)
			}
			writeInspectModelValues(w, "Passed at launch", launch.Model, launch.Effort, launch.Provider, launch.Source, launch.Version)
		}
		if o := m.Observed; o != nil {
			view := &agentsession.ObservedView{Generation: o.Generation, Model: o.Model, Effort: o.Effort, Version: o.Version, LastTurn: o.LastTurn, Context: o.Context, State: o.State, Plan: o.Plan, Session: o.Session, Live: o.Live, Health: o.Health}
			for _, line := range view.ReportLines(r.Identity.SessionState == string(boxstate.SessionRunning)) {
				_, _ = fmt.Fprintf(w, "  %s\n", line)
			}
		} else {
			for _, line := range r.modelReportAbsence {
				_, _ = fmt.Fprintf(w, "  %s\n", line)
			}
		}
		for _, reason := range r.Reasons {
			if reason.Code == boxstate.ReasonModelDiffers || reason.Code == boxstate.ReasonModelDrift {
				_, _ = fmt.Fprintf(w, "  %s\n", reason.Message)
			}
		}
	}

	if r.ProfileError != "" {
		_, _ = fmt.Fprintf(w, "\nResolved agent: ERROR: %s\n", r.ProfileError)
	} else if p := r.Profile; p != nil {
		writeInspectProfile(w, p)
	}

	if r.CapsError != "" {
		_, _ = fmt.Fprintf(w, "\nEffective capabilities: ERROR: %s\n", r.CapsError)
	} else if len(r.Capabilities) > 0 {
		_, _ = fmt.Fprintln(w, "\nEffective capabilities (origin: explicit | feature)")
		for _, c := range r.Capabilities {
			_, _ = fmt.Fprintf(w, "  %-22s %s\n", c.Name, strings.Join(c.Origins, ", "))
		}
	}

	if r.OperatorAuthority != "" {
		_, _ = fmt.Fprintf(w, "\nBox operator: %s\n", r.OperatorAuthority)
	}
	if r.PrivilegedAuthority != "" {
		_, _ = fmt.Fprintf(w, "\nPrivileged box: %s\n", r.PrivilegedAuthority)
	}
	_, _ = fmt.Fprintln(w, "\nComputed OpenShell policy")
	if r.PrivilegedAuthority != "" {
		_, _ = fmt.Fprintln(w, "  (recorded for a later confined recreate; not enforced while privileged)")
	}
	switch {
	case r.PolicyError != "":
		_, _ = fmt.Fprintf(w, "  ERROR: %s\n", r.PolicyError)
	case r.Policy != nil:
		_, _ = fmt.Fprintf(w, "  Source: %s\n", r.Policy.Source)
		_, _ = fmt.Fprintf(w, "  SHA256: %s\n", r.Policy.SHA256)
		_, _ = fmt.Fprintln(w, "  ---")
		for line := range strings.SplitSeq(strings.TrimRight(r.Policy.YAML, "\n"), "\n") {
			_, _ = fmt.Fprintf(w, "  %s\n", line)
		}
	default:
		_, _ = fmt.Fprintln(w, "  (not available)")
	}

	_, _ = fmt.Fprintln(w, "\nRuntime container")
	if r.RuntimeError != "" {
		_, _ = fmt.Fprintf(w, "  ERROR: %s\n", r.RuntimeError)
	}
	if r.Runtime != nil {
		writeInspectRuntime(w, r.Runtime)
	} else if r.RuntimeError == "" {
		_, _ = fmt.Fprintln(w, "  (no container materialized)")
	}

	_, _ = fmt.Fprintln(w, "\nDrift")
	_, _ = fmt.Fprintf(w, "  State:    %s\n", r.Drift.State)
	if r.Drift.Strategy != "" {
		_, _ = fmt.Fprintf(w, "  Strategy: %s\n", r.Drift.Strategy)
	}
	if r.Drift.Reason != "" {
		_, _ = fmt.Fprintf(w, "  Reason:   %s\n", r.Drift.Reason)
	}
	if r.Drift.Note != "" {
		_, _ = fmt.Fprintf(w, "  Note:     %s\n", r.Drift.Note)
	}
	for _, reason := range r.Drift.Reasons {
		_, _ = fmt.Fprintf(w, "  - %s\n", reason)
	}
	return nil
}

func writeInspectModelValues(w io.Writer, label, model, effort, provider, source, version string) {
	var values []string
	for _, field := range []struct{ name, value string }{
		{"model", model}, {"effort", effort}, {"provider", provider}, {"source", source}, {"version", version},
	} {
		if field.value != "" {
			value := field.value
			if !observe.ValidModel(value) || label == "Codex new-thread defaults" || label == "Agy catalog" {
				value = fmt.Sprintf("%q", value)
			}
			values = append(values, field.name+" "+value)
		}
	}
	if len(values) > 0 {
		_, _ = fmt.Fprintf(w, "  %s: %s\n", label, strings.Join(values, ", "))
	}
}

func writeInspectManifest(w io.Writer, m *inspectManifest, agent ...string) {
	_, _ = fmt.Fprintln(w, "\nManifest (declared desired state)")
	if m.TracksConversation || m.AgentSession.Default != "" || len(agent) > 0 && agent[0] != "" && agent[0] != "none" {
		value := m.AgentSession.Default
		if value == "" {
			value = "keep (not set)"
		}
		_, _ = fmt.Fprintf(w, "  Agent session default: %s\n", value)
	}
	if m.Role != "" {
		_, _ = fmt.Fprintf(w, "  Role:         %s\n", m.Role)
	}
	if m.Template != nil {
		_, _ = fmt.Fprintf(w, "  Template:     %s\n", *m.Template)
	}
	if m.Image != "" {
		_, _ = fmt.Fprintf(w, "  Image:        %s  (base)\n", m.Image)
	}
	if m.OpenShellHelper != "" {
		_, _ = fmt.Fprintf(w, "  OpenShell helper on creation: %s\n", m.OpenShellHelper)
	}
	if m.Composed {
		_, _ = fmt.Fprintf(w, "  Runtime image: %s  (base + composed features, built on demand)\n", m.RuntimeImage)
	}
	wd := m.Workdir.Mode
	if m.Workdir.Source != "" {
		wd = fmt.Sprintf("%s  %s -> %s", m.Workdir.Mode, m.Workdir.Source, m.Workdir.ContainerPath)
	}
	_, _ = fmt.Fprintf(w, "  Workdir:      %s\n", wd)
	_, _ = fmt.Fprintf(w, "  Workdir rw:   %t\n", m.WorkdirWrite)
	if m.AgentState != nil {
		_, _ = fmt.Fprintf(w, "  Account state: %s -> %s\n",
			m.AgentState.Source, m.AgentState.Destination)
	}
	if len(m.SessionCommand) > 0 {
		_, _ = fmt.Fprintf(w, "  Session command: %q\n", m.SessionCommand)
	}
	if len(m.AgentExtraArgs) > 0 {
		_, _ = fmt.Fprintf(w, "  Agent extra args: %s\n", strings.Join(m.AgentExtraArgs, " "))
	}
	if len(m.Features) > 0 {
		_, _ = fmt.Fprintf(w, "  Features:     %s\n", strings.Join(m.Features, ", "))
	}
	if len(m.Capabilities) > 0 {
		_, _ = fmt.Fprintf(w, "  Capabilities: %s\n", strings.Join(m.Capabilities, ", "))
	}
	if m.UnconfinedNetwork {
		_, _ = fmt.Fprintf(w, "  Network:      %s\n", unconfinedNetworkText)
	}
	for _, p := range m.Ports {
		_, _ = fmt.Fprintf(w, "  Port:         %s:%d -> %d/%s\n", p.HostIP, p.Published, p.Target, p.Protocol)
	}
	if m.CPUs != "" || m.Memory != "" {
		_, _ = fmt.Fprintf(w, "  Resources:    cpus=%s memory=%s\n", dash(m.CPUs), dash(m.Memory))
	}
	writeDataMountView(w, m.DataMounts)
	writeTriggerView(w, m.Triggers)
	if m.DataMountsError != "" {
		_, _ = fmt.Fprintf(w, "  Data mounts unavailable: %s\n", m.DataMountsError)
	}
	for _, em := range m.ExtraMounts {
		if em.Type == agentbox.MountTypeTmpfs {
			_, _ = fmt.Fprintf(w, "  Extra mount:  %s\n", tmpfsMountLine(em.SizeBytes, em.Destination))
			continue
		}
		mode := "rw"
		if em.ReadOnly {
			mode = "ro"
		}
		_, _ = fmt.Fprintf(w, "  Extra mount:  %s -> %s (%s)\n", em.Source, em.Destination, mode)
	}
	for _, e := range m.Env {
		_, _ = fmt.Fprintf(w, "  Env:          %s = (redacted)\n", e.Key)
	}
	for _, e := range m.DeclaredFeatureEnv {
		_, _ = fmt.Fprintf(w, "  Feature env:  %s (declared)\n", e.line())
	}
}

func writeInspectProfile(w io.Writer, p *inspectProfile) {
	_, _ = fmt.Fprintf(w, "\nResolved agent: %s\n", p.Name)
	cmdLine := p.Command
	if len(p.DefaultArgs) > 0 {
		cmdLine = p.Command + " " + strings.Join(p.DefaultArgs, " ")
	}
	if cmdLine != "" {
		_, _ = fmt.Fprintf(w, "  Command:      %s\n", cmdLine)
	}
	if p.Image != "" {
		_, _ = fmt.Fprintf(w, "  Image:        %s\n", p.Image)
	}
	if len(p.RequiresFeatures) > 0 {
		_, _ = fmt.Fprintf(w, "  Req features: %s\n", strings.Join(p.RequiresFeatures, ", "))
	}
	if p.NativeRelease != "" {
		_, _ = fmt.Fprintf(w, "Native release: %s\n", p.NativeRelease)
	}
	if p.NpmPackage != "" {
		_, _ = fmt.Fprintf(w, "  Npm package:  %s\n", p.NpmPackage)
	}
	if p.StateContainerPath != "" {
		_, _ = fmt.Fprintf(w, "  State path:   %s\n", p.StateContainerPath)
	}
	for _, k := range sortedStringKeys(p.RequiredEnv) {
		_, _ = fmt.Fprintf(w, "  Required env: %s=%s\n", k, p.RequiredEnv[k])
	}
	for _, k := range sortedStringKeys(p.Env) {
		_, _ = fmt.Fprintf(w, "  Default env:  %s=%s\n", k, p.Env[k])
	}
	if p.AuthConfigured {
		_, _ = fmt.Fprintf(w, "  Auth:         configured\n")
	}
}

func writeInspectRuntime(w io.Writer, rt *inspectRuntime) {
	_, _ = fmt.Fprintf(w, "  Status:       %s\n", rt.Status)
	if rt.MemoryLimit != "" {
		limit := rt.MemoryLimit + " bytes"
		if rt.MemoryLimit == "0" {
			limit = "shared (no per-box cap)"
		}
		_, _ = fmt.Fprintf(w, "  Memory limit: %s\n", limit)
	}
	if m := rt.WorkloadMemory; m != nil {
		_, _ = fmt.Fprintf(w, "  VM workload pool (all boxes and builds): %.0f/%.0f MiB, peak %.0f MiB; OOM kills since pool creation: %d\n", float64(m.Current)/(1<<20), float64(m.Max)/(1<<20), float64(m.Peak)/(1<<20), m.Events["oom_kill"])
	} else if rt.WorkloadMemoryError != "" {
		_, _ = fmt.Fprintf(w, "  Memory:       %s\n", rt.WorkloadMemoryError)
	}
	if rt.Image != "" {
		_, _ = fmt.Fprintf(w, "  Image:        %s\n", rt.Image)
	}
	switch {
	case rt.RuntimeMode != "":
		_, _ = fmt.Fprintf(w, "  Launch mode:  %s\n", rt.RuntimeMode)
	case rt.RuntimeModeReason != "":
		_, _ = fmt.Fprintf(w, "  Launch mode:  unknown (%s)\n", rt.RuntimeModeReason)
	}
	if rt.OpenShellHelper != "" {
		_, _ = fmt.Fprintf(w, "  Installed OpenShell helper: %s (sha256:%s)\n  OpenShell qualification: sha256:%s\n",
			rt.OpenShellHelper, rt.HelperSHA256, rt.QualificationSHA256)
	}
	if rt.Launcher != "" {
		_, _ = fmt.Fprintf(w, "  Launcher:     %s  (binary sha256:%s at creation)\n", rt.Launcher, dash(rt.LauncherSHA256))
	}
	if rt.ActivePolicySHA256 != "" {
		match := ""
		if rt.ActivePolicyMatches != nil {
			if *rt.ActivePolicyMatches {
				match = "  (matches computed)"
			} else {
				match = "  (DIFFERS from computed)"
			}
		}
		_, _ = fmt.Fprintf(w, "  Active policy:%s%s\n", " "+rt.ActivePolicySHA256, match)
	}
	for _, p := range rt.Ports {
		_, _ = fmt.Fprintf(w, "  Port:         %s:%d -> %d/%s\n", p.HostIP, p.Published, p.Target, p.Protocol)
	}
	if len(rt.EnvKeys) > 0 {
		_, _ = fmt.Fprintf(w, "  Env keys:     %s\n", strings.Join(rt.EnvKeys, ", "))
	}
	if len(rt.Mounts) > 0 {
		_, _ = fmt.Fprintln(w, "  Mounts:")
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		header := false
		for _, m := range rt.Mounts {
			if m.Type == agentbox.MountTypeTmpfs {
				continue
			}
			if !header {
				_, _ = fmt.Fprintln(tw, "    SOURCE\tDESTINATION\tMODE")
				header = true
			}
			mode := "rw"
			if m.ReadOnly {
				mode = "ro"
			}
			_, _ = fmt.Fprintf(tw, "    %s\t%s\t%s\n", m.Source, m.Destination, mode)
		}
		_ = tw.Flush()
		for _, m := range rt.Mounts {
			if m.Type == agentbox.MountTypeTmpfs {
				_, _ = fmt.Fprintf(w, "    %s\n", tmpfsMountLine(m.SizeBytes, m.Destination))
			}
		}
	}
	if len(rt.Labels) > 0 {
		_, _ = fmt.Fprintln(w, "  Labels:")
		for _, k := range sortedStringKeys(rt.Labels) {
			_, _ = fmt.Fprintf(w, "    %s=%s\n", k, rt.Labels[k])
		}
	}
}

func sortedStringKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
