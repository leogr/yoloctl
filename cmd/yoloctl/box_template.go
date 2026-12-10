package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
)

const templatePreviewMethod = "box.create-preview"

type templateCreateFlags struct {
	Reference, Expect, Role string
	Preview, JSON, NoRole   bool
}

type resolvedCreateTemplate struct {
	source         boxtemplate.Template
	expect         string
	role           *boxrole.Snapshot
	roleMode       string
	origins        map[string]string
	featureOrigins map[string][]string
}

func registerTemplateCreateFlags(cmd *cobra.Command, opts *templateCreateFlags) {
	flags := cmd.Flags()
	flags.StringVar(&opts.Reference, "template", "", "Use a qualified box template (builtin/NAME or user/NAME)")
	flags.BoolVar(&opts.Preview, "preview", false, "Show resolved template settings without creating a box")
	flags.BoolVar(&opts.JSON, "json", false, "Print the template preview as JSON")
	flags.StringVar(&opts.Expect, "expect-preview", "", "Create from the reviewed template preview digest")
	flags.StringVar(&opts.Role, "role", "", "Replace the template's role with a qualified role reference")
	flags.BoolVar(&opts.NoRole, "no-role", false, "Clear the template's role")
}

func templateCatalogRoot() (string, error) {
	if current := spaceenv.Current(); current != nil {
		return current.CatalogDir, nil
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		return "", err
	}
	canonical, err := filepath.EvalSymlinks(root)
	if errors.Is(err, fs.ErrNotExist) {
		return root, nil
	}
	return canonical, err
}

func catalogLookupError(root, kind, reference string, err error) error {
	if spaceenv.Native() && strings.HasPrefix(reference, "user/") && errors.Is(err, fs.ErrNotExist) {
		dir, openErr := boxtemplate.OpenCatalog(root, kind)
		if openErr == nil {
			_ = dir.Close()
		} else if errors.Is(openErr, fs.ErrNotExist) {
			return asUserError(fmt.Errorf("space has no %s catalog mount; use yoloctl space start --update-controller after stopping the space", kind))
		}
	}
	return asUserError(err)
}

func resolveCreateTemplate(cmd *cobra.Command, opts *agentboxCreateOptions, flags templateCreateFlags) error {
	if flags.Reference == "" {
		if flags.Preview || flags.JSON || flags.NoRole || flags.Role != "" || flags.Expect != "" || flagChanged(cmd, "template") {
			return asUserError(errors.New("template creation options require --template builtin/NAME or user/NAME"))
		}
		return nil
	}
	if flags.Preview == (flags.Expect != "") {
		return asUserError(errors.New("use --preview to review a template, then --expect-preview DIGEST to create it"))
	}
	if flags.JSON && !flags.Preview {
		return asUserError(errors.New("--json is only supported with --preview"))
	}
	if flags.NoRole && flags.Role != "" {
		return asUserError(errors.New("select --role or --no-role"))
	}
	root, err := templateCatalogRoot()
	if err != nil {
		return err
	}
	source, err := boxtemplate.Load(root, flags.Reference)
	if err != nil {
		return catalogLookupError(root, boxtemplate.TemplateKind, flags.Reference, err)
	}
	template := &resolvedCreateTemplate{
		source:         source,
		expect:         flags.Expect,
		role:           source.Role,
		roleMode:       "keep",
		origins:        make(map[string]string),
		featureOrigins: make(map[string][]string),
	}
	switch {
	case flags.NoRole:
		template.role, template.roleMode = nil, "clear"
	case flags.Role != "":
		template.role, err = boxtemplate.LoadRole(root, flags.Role)
		if err != nil {
			return catalogLookupError(root, boxtemplate.RoleKind, flags.Role, err)
		}
		template.roleMode = "replace"
	}
	opts.template = template
	applyTemplateSettings(cmd, opts, source.Settings)
	return nil
}

func createSettingSupplied(cmd *cobra.Command, opts *agentboxCreateOptions, flag string) bool {
	return flagChanged(cmd, flag) || opts.template != nil && opts.template.origins[flag] == "template"
}

func templateSetting[T any](cmd *cobra.Command, template *resolvedCreateTemplate, flag string, present bool, target *T, value T) {
	switch {
	case flagChanged(cmd, flag):
		template.origins[flag] = "override"
	case present:
		template.origins[flag] = "template"
		*target = value
	default:
		template.origins[flag] = "default"
	}
}

func applyTemplateSettings(cmd *cobra.Command, opts *agentboxCreateOptions, s boxtemplate.Settings) {
	t := opts.template
	templateSetting(cmd, t, "agent", s.Has("agent"), &opts.Agent, s.Agent)
	templateSetting(cmd, t, "account", s.Has("account"), &opts.Account, s.Account)
	templateSetting(cmd, t, "image", s.Has("image"), &opts.Image, s.Image)
	templateSetting(cmd, t, "agent-extra-args", s.Has("agent_extra_args"), &opts.AgentExtraArgs, s.AgentExtraArgs)
	templateSetting(cmd, t, "no-team-skill", s.Has("no_team_skill"), &opts.NoTeamSkill, s.NoTeamSkill)
	templateSetting(cmd, t, "no-default-prompt", s.Has("no_default_prompt"), &opts.NoDefaultPrompt, s.NoDefaultPrompt)
	if len(opts.SessionCommand) == 1 && opts.SessionCommand[0] == "" {
		opts.SessionCommand = nil
	}
	templateSetting(cmd, t, "session-command", s.Has("session_command"), &opts.SessionCommand, s.SessionCommand)
	if s.AgentSession != nil {
		templateSetting(cmd, t, "agent-session-resume", true, &opts.AgentSessionResume, s.AgentSession.Resume)
	}
	templateSetting(cmd, t, "workdir", s.Workdir.Source != "" && !flagChanged(cmd, "workdir-mode"), &opts.Workdir, s.Workdir.Source)
	templateSetting(cmd, t, "workdir-mode", s.Workdir.Mode != "" && !flagChanged(cmd, "workdir"), &opts.WorkdirMode, s.Workdir.Mode)
	templateSetting(cmd, t, "cpus", s.Resources.CPUs != "", &opts.CPUs, s.Resources.CPUs)
	templateSetting(cmd, t, "memory", s.Resources.Memory != "", &opts.Memory, s.Resources.Memory)
	templateSetting(cmd, t, "features", s.Has("features"), &opts.Features, s.Features)
	t.noteFeatureOrigins(opts.Features, t.origins["features"])
	t.noteFeatureOrigins(opts.ExtraFeatures, "override")
	if !flagChanged(cmd, "features") {
		opts.FeatureOptions = s.FeatureOptions
	}
	templateSetting(cmd, t, "capability", s.Has("capabilities"), &opts.Capabilities, s.Capabilities)
	templateSetting(cmd, t, "mount", s.Has("mounts"), &opts.Mounts, s.Mounts)
	opts.DataMounts = s.DataMounts
	templateSetting(cmd, t, "triggers", s.Has("triggers"), &opts.Triggers, s.Triggers)
	templateSetting(cmd, t, "port", s.Has("ports"), &opts.Ports, s.Ports)
	templateSetting(cmd, t, "env", s.Has("env"), &opts.Env, s.Env)
	templateSetting(cmd, t, "secret", s.Has("secret_injection"), &opts.SecretInjection, s.SecretInjection)
	templateSetting(cmd, t, "read-only", s.Has("read_only"), &opts.ReadOnly, s.ReadOnly)
	templateSetting(cmd, t, "unconfined-network", s.Has("unconfined_network"), &opts.UnconfinedNetwork, s.UnconfinedNetwork)
	templateSetting(cmd, t, "openshell-helper", s.Has("openshell_helper"), &opts.OpenShellHelper, s.OpenShellHelper)
	templateSetting(cmd, t, "privileged", s.Has("privileged"), &opts.Privileged, s.Privileged)
}

func (t *resolvedCreateTemplate) noteFeatureOrigins(names []string, origin string) {
	for _, name := range names {
		if !slices.Contains(t.featureOrigins[name], origin) {
			t.featureOrigins[name] = append(t.featureOrigins[name], origin)
		}
	}
}

type templatePreviewTarget struct {
	Space string `json:"space"`
	Disk  string `json:"disk_id"`
	Box   string `json:"box"`
}

type templatePreviewSource struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
}

type templatePreviewRole struct {
	Mode string            `json:"mode"`
	Role *boxrole.Snapshot `json:"snapshot,omitempty"`
}

type templatePreviewWorkdir struct {
	Mode     string `json:"mode"`
	Source   string `json:"source"`
	Writable bool   `json:"writable"`
}

type templatePreviewMount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

type templatePreviewNetwork struct {
	Mode   string                  `json:"mode"`
	Egress []templatePreviewEgress `json:"egress"`
}

type templatePreviewEgress struct {
	Capability string                    `json:"capability"`
	Policy     string                    `json:"policy"`
	Endpoints  []templatePreviewEndpoint `json:"endpoints"`
	Binaries   []string                  `json:"binaries"`
}

type templatePreviewEndpoint struct {
	Host              string `json:"host"`
	Ports             []int  `json:"ports"`
	AllowEncodedSlash bool   `json:"allow_encoded_slash,omitempty"`
}

func previewNetworkGrant(capability string, grant capabilities.NetworkGrant) templatePreviewEgress {
	endpoints := make([]templatePreviewEndpoint, 0, len(grant.Endpoints))
	for _, endpoint := range grant.Endpoints {
		endpoints = append(endpoints, templatePreviewEndpoint{
			Host: endpoint.Host, Ports: endpoint.Ports, AllowEncodedSlash: endpoint.AllowEncodedSlash,
		})
	}
	return templatePreviewEgress{
		Capability: capability, Policy: grant.PolicyName, Endpoints: endpoints, Binaries: grant.Binaries,
	}
}

type templatePreviewFeature struct {
	Name    string   `json:"name"`
	Origins []string `json:"origins"`
}

type templatePreviewResources struct {
	CPUs   string `json:"cpus"`
	Memory string `json:"memory"`
}

type templatePreviewSkill struct {
	NoTeamSkill     bool `json:"no_team_skill"`
	NoDefaultPrompt bool `json:"no_default_prompt"`
}

type templatePreview struct {
	Target          templatePreviewTarget    `json:"target"`
	Template        templatePreviewSource    `json:"template"`
	Digest          string                   `json:"preview_digest"`
	ManifestOnly    bool                     `json:"manifest_only"`
	Agent           string                   `json:"agent"`
	Account         string                   `json:"account"`
	Image           string                   `json:"image"`
	Workdir         templatePreviewWorkdir   `json:"workdir"`
	Resources       templatePreviewResources `json:"resources"`
	Features        []templatePreviewFeature `json:"features"`
	Capabilities    []inspectEffectiveCap    `json:"capabilities"`
	Mounts          []templatePreviewMount   `json:"mounts"`
	DataMounts      []agentbox.DataMount     `json:"data_mounts,omitempty"`
	Triggers        trigger.List             `json:"triggers,omitempty"`
	Network         templatePreviewNetwork   `json:"network"`
	Operator        bool                     `json:"operator"`
	OpenShellHelper *agentbox.HelperFamily   `json:"openshell_helper,omitempty"`
	Privileged      bool                     `json:"privileged"`
	Skill           templatePreviewSkill     `json:"skill"`
	Role            templatePreviewRole      `json:"role"`
	Origins         map[string]string        `json:"origins"`
}

func showTemplatePreview(cmd *cobra.Command, opts agentboxCreateOptions, asJSON bool) error {
	if err := ensureAgentboxAbsent(cmd.Context(), opts.Space, opts.Name); err != nil {
		return err
	}
	cfg, _, err := buildAgentboxConfig(cmd.Context(), opts)
	if err != nil {
		return err
	}
	preview, err := buildTemplatePreview(cmd.Context(), opts, cfg)
	if err != nil {
		return err
	}
	return printTemplatePreview(cmd.OutOrStdout(), preview, asJSON)
}

func printTemplatePreview(out io.Writer, p templatePreview, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(p)
	}
	var helper string
	if p.OpenShellHelper != nil {
		helper = "OpenShell helper " + p.OpenShellHelper.String()
		if p.Origins["openshell-helper"] == "default" {
			helper += " (default)"
		}
		helper += "\n"
	}
	_, err := fmt.Fprintf(out, "%s → %s in %s\nAgent %s, account %s, image %s\nWorkdir %s (%s, writable=%t)\nNetwork %s, operator=%t, privileged=%t\n%sPreview digest %s\nUse --preview --json for grants, origins and role instructions.\n",
		p.Template.Reference, p.Target.Box, p.Target.Space, p.Agent, p.Account, p.Image, p.Workdir.Source, p.Workdir.Mode,
		p.Workdir.Writable, p.Network.Mode, p.Operator, p.Privileged, helper, p.Digest)
	writeDataMountView(out, p.DataMounts)
	writeTriggerView(out, p.Triggers)
	return err
}

func buildTemplatePreview(ctx context.Context, opts agentboxCreateOptions, cfg *agentbox.Config) (templatePreview, error) {
	if err := cfg.Validate(); err != nil {
		return templatePreview{}, asUserError(err)
	}
	if !opts.ManifestOnly {
		if err := guardOperatorPrivilegedCreate(ctx, cfg); err != nil {
			return templatePreview{}, err
		}
	}
	if _, err := validateAgentboxRuntime(ctx, container.New(cfg.Space), cfg, false); err != nil {
		return templatePreview{}, err
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		return templatePreview{}, err
	}
	featureNames, err := agentbox.EffectiveFeaturesStrict(cfg)
	if err != nil {
		return templatePreview{}, err
	}
	effective, err := agentbox.EffectiveCapabilities(cfg)
	if err != nil {
		return templatePreview{}, err
	}
	p := templatePreview{
		Target:          templatePreviewTarget{Space: cfg.Space, Box: cfg.Name},
		Template:        templatePreviewSource{Reference: opts.template.source.Reference, Digest: opts.template.source.Digest},
		ManifestOnly:    opts.ManifestOnly,
		Agent:           cfg.Agent,
		Account:         cfg.Account,
		Image:           cfg.Image,
		Workdir:         templatePreviewWorkdir{Mode: cfg.Workdir.Mode, Source: cfg.Workdir.MountSource()},
		Resources:       templatePreviewResources{CPUs: cfg.Resources.CPUs, Memory: cfg.Resources.Memory},
		Features:        []templatePreviewFeature{},
		Capabilities:    []inspectEffectiveCap{},
		Mounts:          []templatePreviewMount{},
		Network:         templatePreviewNetwork{Mode: "confined", Egress: []templatePreviewEgress{}},
		Operator:        effective.Has(operator.Capability),
		OpenShellHelper: cfg.OpenShellHelper,
		Privileged:      cfg.Privileged,
		Skill:           templatePreviewSkill{NoTeamSkill: cfg.NoTeamSkill, NoDefaultPrompt: cfg.NoDefaultPrompt},
		Role:            templatePreviewRole{Mode: opts.template.roleMode, Role: cfg.DefaultRole},
		Origins:         opts.template.origins,
	}
	p.Triggers = cfg.Triggers
	p.DataMounts, err = agentbox.ResolveDataMounts(cfg)
	if err != nil {
		return templatePreview{}, err
	}
	// Bind the reviewed effective default in the preview digest. The saved
	// declaration still omits the field.
	if p.OpenShellHelper == nil && !p.Privileged {
		p.OpenShellHelper = new(agentbox.HelperFamily(agentbox.DefaultOpenShellHelper))
	}
	if current := spaceenv.Current(); current != nil {
		p.Target.Disk = current.DiskID
	}
	if cfg.Privileged || cfg.UnconfinedNetwork {
		p.Network.Mode = "open"
	}
	requiredBy := make(map[string][]string)
	for _, name := range featureNames {
		feature, err := features.Lookup(name)
		if err != nil {
			return templatePreview{}, err
		}
		for _, cap := range feature.RequiresCapabilities {
			requiredBy[cap] = append(requiredBy[cap], "feature/"+name)
		}
	}
	for _, grant := range effective.Effective() {
		cap := grant.Capability
		entry := inspectEffectiveCap{Name: cap.Name}
		for _, origin := range grant.Origins {
			if origin == capabilities.OriginFeature {
				entry.Origins = append(entry.Origins, requiredBy[cap.Name]...)
			} else {
				entry.Origins = append(entry.Origins, string(origin))
			}
		}
		p.Capabilities = append(p.Capabilities, entry)
		if cap.Name == capabilities.WorkdirWriteCapability {
			p.Workdir.Writable = true
		}
		if p.Network.Mode == "confined" {
			for _, rule := range cap.Network {
				p.Network.Egress = append(p.Network.Egress, previewNetworkGrant(cap.Name, rule))
			}
		}
	}
	var profileFeatures []string
	if cfg.HasAgent() {
		profile, err := lookupAgentProfile(cfg.Agent)
		if err != nil {
			return templatePreview{}, err
		}
		profileFeatures = profile.RequiresFeatures
	}
	for _, name := range featureNames {
		feature := templatePreviewFeature{Name: name, Origins: slices.Clone(opts.template.featureOrigins[name])}
		if cfg.HasAgent() && name == boxskills.TeamFeature {
			feature.Origins = append(feature.Origins, "default")
		}
		if slices.Contains(profileFeatures, name) {
			feature.Origins = append(feature.Origins, "profile/"+cfg.Agent)
		}
		p.Features = append(p.Features, feature)
	}
	stateDest := managedStateDest(cfg)
	for _, mount := range cfg.Mounts {
		if stateDest != "" && mount.Target == stateDest {
			continue
		}
		p.Mounts = append(p.Mounts, templatePreviewMount{Source: mount.Source, Target: mount.Target, ReadOnly: mount.ReadOnly})
	}
	// Include resolved inputs that are omitted from the visible summary,
	// such as literal environment values and account secret references.
	binding, err := json.Marshal(struct {
		Preview      templatePreview
		Config       *agentbox.Config
		Policy       []byte
		NoAutoupdate bool
		NoAttach     bool
	}{p, cfg, policy, opts.NoAutoupdate, opts.NoAttach})
	if err != nil {
		return templatePreview{}, err
	}
	sum := sha256.Sum256(binding)
	p.Digest = hex.EncodeToString(sum[:])
	return p, nil
}

func requireTemplatePreview(expected string, current templatePreview) error {
	if current.Digest != expected {
		return asUserError(&staleTemplatePreview{current: current})
	}
	return nil
}

type staleTemplatePreview struct{ current templatePreview }

func (*staleTemplatePreview) Error() string {
	return "template preview changed; review the new preview before creating"
}

func (s *agentboxCreateSpecs) clearExplicitEmptyCollections() {
	for _, list := range []*[]string{&s.Mounts, &s.Ports, &s.Envs, &s.Secrets} {
		if len(*list) == 1 && (*list)[0] == "" {
			*list = nil
		}
	}
}
