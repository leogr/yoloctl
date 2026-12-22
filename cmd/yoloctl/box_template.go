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
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/trigger"
	"github.com/spf13/cobra"
)

const templatePreviewMethod = "box.create-preview"

type templateCreateFlags struct {
	Reference, Expect, Variant string
	Preview, JSON              bool
}

type resolvedCreateTemplate struct {
	source         boxtemplate.Template
	expect         string
	variant        boxtemplate.Variant
	skipped        []templateSkippedChoice
	origins        map[string]string
	featureOrigins map[string][]string
}

func registerTemplateCreateFlags(cmd *cobra.Command, opts *templateCreateFlags) {
	flags := cmd.Flags()
	flags.StringVar(&opts.Reference, "template", "", "Use a box template (built-in NAME or user/NAME)")
	flags.BoolVar(&opts.Preview, "preview", false, "Show resolved template settings without creating a box")
	flags.BoolVar(&opts.JSON, "json", false, "Print the template preview as JSON")
	flags.StringVar(&opts.Expect, "expect-preview", "", "Create from the reviewed template preview digest")
	flags.StringVar(&opts.Variant, "variant", "", "Choose a named template variant")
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
			return asUserError(fmt.Errorf("space has no %s catalog mount. On the host, stop the space and run yoloctl space start %s --update-controller.", kind, spaceenv.Current().Space)) //nolint:staticcheck // approved sentence
		}
	}
	return asUserError(err)
}

func resolveCreateTemplate(cmd *cobra.Command, opts *agentboxCreateOptions, flags templateCreateFlags) error {
	if flags.Reference == "" {
		if flags.Preview || flags.JSON || flagChanged(cmd, "variant") || flags.Expect != "" || flagChanged(cmd, "template") {
			return asUserError(errors.New("template creation options require --template NAME or user/NAME"))
		}
		return nil
	}
	if flags.Preview == (flags.Expect != "") {
		return asUserError(errors.New("use --preview to review a template, then --expect-preview DIGEST to create it"))
	}
	if flags.JSON && !flags.Preview {
		return asUserError(errors.New("--json is only supported with --preview"))
	}
	root, err := templateCatalogRoot()
	if err != nil {
		return err
	}
	source, err := boxtemplate.Load(root, flags.Reference)
	if err != nil {
		return catalogLookupError(root, boxtemplate.TemplateKind, flags.Reference, err)
	}
	if flagChanged(cmd, "variant") && flags.Variant == "" {
		return asUserError(errors.New("give --variant a name or omit it to choose automatically"))
	}
	choice, skipped, err := selectTemplateVariant(cmd, opts, source, flags.Variant)
	if err != nil {
		return err
	}
	opts.template = &resolvedCreateTemplate{
		source:         source,
		expect:         flags.Expect,
		variant:        choice,
		skipped:        skipped,
		origins:        make(map[string]string),
		featureOrigins: make(map[string][]string),
	}
	applyTemplateSettings(cmd, opts, choice.Settings)
	return nil
}

func selectTemplateVariant(cmd *cobra.Command, opts *agentboxCreateOptions, source boxtemplate.Template, name string) (boxtemplate.Variant, []templateSkippedChoice, error) {
	def := boxtemplate.Variant{Settings: source.Settings}
	if len(source.Variants) == 0 {
		if name != "" {
			return def, nil, asUserError(fmt.Errorf("template %s has no variants; remove --variant", source.Reference))
		}
		return def, nil, nil
	}
	available := func(choice boxtemplate.Variant) error {
		agent, account := choice.Settings.Agent, choice.Settings.Account
		if flagChanged(cmd, "agent") {
			agent = opts.Agent
		}
		if flagChanged(cmd, "account") {
			account = opts.Account
		}
		agent, account, err := resolveAgentAndAccount(opts.Space, agent, account)
		if err != nil {
			return err
		}
		if hasRealAgent(agent) {
			if _, err := lookupAgentProfile(agent); err != nil {
				return err
			}
		}
		return requireAccountForCreate(opts.Space, account)
	}
	if name != "" {
		var names []string
		for _, variant := range source.Variants {
			if variant.Name == name {
				return variant, nil, available(variant)
			}
			names = append(names, variant.Name)
		}
		return def, nil, asUserError(fmt.Errorf("template %s has no variant %q; its variants are: %s", source.Reference, name, strings.Join(names, ", ")))
	}
	choices := source.Variants
	if source.Settings.Agent != "" {
		choices = append([]boxtemplate.Variant{def}, choices...)
	}
	var skipped []templateSkippedChoice
	for _, choice := range choices {
		if err := available(choice); err != nil {
			skipped = append(skipped, templateSkippedChoice{Variant: choice.Name, Reason: err.Error()})
			continue
		}
		return choice, skipped, nil
	}
	reasons := make([]string, 0, len(skipped))
	for _, choice := range skipped {
		reasons = append(reasons, choice.label()+": "+choice.Reason)
	}
	return def, nil, asUserError(fmt.Errorf("template %s cannot be used in space %s: %s", source.Reference, opts.Space, strings.Join(reasons, "; ")))
}

func createSettingSupplied(cmd *cobra.Command, opts *agentboxCreateOptions, flag string) bool {
	if flagChanged(cmd, flag) {
		return true
	}
	if opts.template == nil {
		return false
	}
	origin := opts.template.origins[flag]
	if origin == "replace" {
		return opts.template.variant.Settings.Has(strings.ReplaceAll(flag, "-", "_"))
	}
	return origin != "" && origin != "default"
}

func templateSetting[T any](cmd *cobra.Command, template *resolvedCreateTemplate, flag, field string, present bool, target *T, value T) {
	origin := template.variant.Origins[field]
	if group, _, subfield := strings.Cut(field, "."); subfield && template.variant.Origins[group] == "replace" {
		origin = "replace"
	}
	switch {
	case flagChanged(cmd, flag):
		template.origins[flag] = "override"
	case present:
		if origin == "" {
			origin = "template"
		}
		template.origins[flag] = origin
		*target = value
	default:
		template.origins[flag] = "default"
		if origin == "replace" {
			template.origins[flag] = "replace"
		}
	}
}

func applyTemplateSettings(cmd *cobra.Command, opts *agentboxCreateOptions, s boxtemplate.Settings) {
	t := opts.template
	if flagChanged(cmd, "read-only") {
		t.origins["read-only"] = "override"
	}
	templateSetting(cmd, t, "agent", "agent", s.Has("agent"), &opts.Agent, s.Agent)
	templateSetting(cmd, t, "account", "account", s.Has("account"), &opts.Account, s.Account)
	templateSetting(cmd, t, "image", "image", s.Has("image"), &opts.Image, s.Image)
	if s.Has("model") || flagChanged(cmd, "model") {
		templateSetting(cmd, t, "model", "model", s.Has("model"), &opts.Model, s.Model)
	}
	if s.Has("effort") || flagChanged(cmd, "effort") {
		templateSetting(cmd, t, "effort", "effort", s.Has("effort"), &opts.Effort, s.Effort)
	}
	templateSetting(cmd, t, "role", "role", s.Has("role"), &opts.Role, s.Role)
	templateSetting(cmd, t, "agent-extra-args", "agent_extra_args", s.Has("agent_extra_args"), &opts.AgentExtraArgs, s.AgentExtraArgs)
	if len(opts.SessionCommand) == 1 && opts.SessionCommand[0] == "" {
		opts.SessionCommand = nil
	}
	templateSetting(cmd, t, "session-command", "session_command", s.Has("session_command"), &opts.SessionCommand, s.SessionCommand)
	var resume string
	if s.AgentSession != nil {
		resume = s.AgentSession.Default
	}
	templateSetting(cmd, t, "agent-session-default", "agent_session.default", s.HasSubfield("agent_session", "default"), &opts.AgentSessionDefault, resume)
	templateSetting(cmd, t, "workdir", "workdir.source", s.HasSubfield("workdir", "source") && !flagChanged(cmd, "workdir-mode"), &opts.Workdir, s.Workdir.Source)
	templateSetting(cmd, t, "workdir-mode", "workdir.mode", s.HasSubfield("workdir", "mode") && !flagChanged(cmd, "workdir"), &opts.WorkdirMode, s.Workdir.Mode)
	templateSetting(cmd, t, "cpus", "resources.cpus", s.HasSubfield("resources", "cpus"), &opts.CPUs, s.Resources.CPUs)
	templateSetting(cmd, t, "memory", "resources.memory", s.HasSubfield("resources", "memory"), &opts.Memory, s.Resources.Memory)
	templateSetting(cmd, t, "features", "features", s.Has("features"), &opts.Features, s.Features)
	for _, name := range opts.Features {
		origins := t.variant.FeatureOrigins[name]
		if len(origins) == 0 || flagChanged(cmd, "features") {
			origins = []string{t.origins["features"]}
		}
		for _, origin := range origins {
			t.noteFeatureOrigins([]string{name}, origin)
		}
	}
	t.noteFeatureOrigins(opts.ExtraFeatures, "override")
	if flagChanged(cmd, "features") {
		t.origins["feature-option"] = "override"
	} else {
		templateSetting(cmd, t, "feature-option", "feature_options", s.Has("feature_options"), &opts.FeatureOptions, s.FeatureOptions)
		if flagChanged(cmd, "feature-option") {
			// Explicit option flags overlay the template values later.
			opts.FeatureOptions = s.FeatureOptions
		}
	}
	templateSetting(cmd, t, "capability", "capabilities", s.Has("capabilities"), &opts.Capabilities, s.Capabilities)
	templateSetting(cmd, t, "mount", "mounts", s.Has("mounts"), &opts.Mounts, s.Mounts)
	templateSetting(cmd, t, "data_mounts", "data_mounts", s.Has("data_mounts"), &opts.DataMounts, s.DataMounts)
	templateSetting(cmd, t, "triggers", "triggers", s.Has("triggers"), &opts.Triggers, s.Triggers)
	templateSetting(cmd, t, "port", "ports", s.Has("ports"), &opts.Ports, s.Ports)
	explicitEnv := opts.Env
	templateSetting(cmd, t, "env", "env", s.Has("env"), &opts.Env, s.Env)
	if flagChanged(cmd, "env") && len(s.Env) > 0 {
		opts.Env = maps.Clone(s.Env)
		maps.Copy(opts.Env, explicitEnv)
	}
	templateSetting(cmd, t, "secret", "secret_injection", s.Has("secret_injection"), &opts.SecretInjection, s.SecretInjection)
	templateSetting(cmd, t, "unconfined-network", "unconfined_network", s.Has("unconfined_network"), &opts.UnconfinedNetwork, s.UnconfinedNetwork)
	templateSetting(cmd, t, "openshell-helper", "openshell_helper", s.Has("openshell_helper"), &opts.OpenShellHelper, s.OpenShellHelper)
	templateSetting(cmd, t, "privileged", "privileged", s.Has("privileged"), &opts.Privileged, s.Privileged)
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
	Reference string                  `json:"reference"`
	Digest    string                  `json:"digest"`
	Variant   string                  `json:"variant,omitempty"`
	Skipped   []templateSkippedChoice `json:"skipped,omitempty"`
}

type templateSkippedChoice struct {
	Variant string `json:"variant,omitempty"`
	Reason  string `json:"reason"`
}

func (s templateSkippedChoice) label() string {
	if s.Variant == "" {
		return "default"
	}
	return "variant " + s.Variant
}

type templatePreviewWorkdir struct {
	Mode     string `json:"mode"`
	Source   string `json:"source"`
	Writable bool   `json:"writable"`
}

// templatePreviewMount is a bind, or a tmpfs with its type and size in bytes
// and no host source.
type templatePreviewMount struct {
	Type      string `json:"type,omitempty"`
	Source    string `json:"source,omitempty"`
	Target    string `json:"target"`
	ReadOnly  bool   `json:"read_only"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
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

type templatePreviewChat struct {
	Room       string `json:"room,omitempty"`
	Generation uint64 `json:"generation,omitempty"`
	NeedsRoom  bool   `json:"needs_room,omitempty"`
	Invitation string `json:"invitation,omitempty"`
}

type templatePreview struct {
	variantChoices   bool
	beforeRoomDigest string
	Chat             *templatePreviewChat                `json:"chat,omitempty"`
	Target           templatePreviewTarget               `json:"target"`
	Template         templatePreviewSource               `json:"template"`
	Digest           string                              `json:"preview_digest"`
	ManifestOnly     bool                                `json:"manifest_only"`
	Agent            string                              `json:"agent"`
	Account          string                              `json:"account"`
	Image            string                              `json:"image"`
	Workdir          templatePreviewWorkdir              `json:"workdir"`
	Resources        templatePreviewResources            `json:"resources"`
	Features         []templatePreviewFeature            `json:"features"`
	Capabilities     []inspectEffectiveCap               `json:"capabilities"`
	Mounts           []templatePreviewMount              `json:"mounts"`
	DataMounts       []agentbox.DataMount                `json:"data_mounts,omitempty"`
	ChatFolders      *managedchat.ParticipantFolderMoves `json:"chat_folders,omitempty"`
	Triggers         trigger.List                        `json:"triggers,omitempty"`
	Network          templatePreviewNetwork              `json:"network"`
	Operator         bool                                `json:"operator"`
	OpenShellHelper  *agentbox.HelperFamily              `json:"openshell_helper,omitempty"`
	Privileged       bool                                `json:"privileged"`
	Model            string                              `json:"model,omitempty"`
	Effort           string                              `json:"effort,omitempty"`
	Role             string                              `json:"role,omitempty"`
	RoleText         *string                             `json:"role_text,omitempty"`
	AgentExtraArgs   []string                            `json:"agent_extra_args,omitempty"`
	Warnings         []string                            `json:"warnings,omitempty"`
	Origins          map[string]string                   `json:"origins"`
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
	if !asJSON {
		warnTemplatePreview(preview)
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
	var request strings.Builder
	for _, setting := range []struct{ name, value string }{{"model", p.Model}, {"effort", p.Effort}} {
		if origin := p.Origins[setting.name]; origin != "" && origin != "default" {
			_, _ = fmt.Fprintf(&request, "Requested %s %q (%s)\n", setting.name, setting.value, origin)
		}
	}
	label := p.Template.Reference
	if p.Template.Variant != "" {
		label += " (variant " + p.Template.Variant + ")"
	} else if p.variantChoices {
		label += " (default)"
	}
	_, err := fmt.Fprintf(out, "%s → %s in %s\nAgent %s, account %s, image %s\nWorkdir %s (%s, writable=%t)\nNetwork %s, operator=%t, privileged=%t\n%s%sPreview digest %s\nUse --preview --json for grants, origins and role instructions.\n",
		label, p.Target.Box, p.Target.Space, p.Agent, p.Account, p.Image, p.Workdir.Source, p.Workdir.Mode,
		p.Workdir.Writable, p.Network.Mode, p.Operator, p.Privileged, request.String(), helper, p.Digest)
	if p.Chat != nil {
		if p.Chat.NeedsRoom {
			_, _ = fmt.Fprintln(out, "Chat: start managed chat before enrollment and invitation to #space")
		} else {
			_, _ = fmt.Fprintf(out, "Chat: enroll in room %s, invite to %s\n", p.Chat.Room, p.Chat.Invitation)
		}
	}
	writeDataMountView(out, p.DataMounts)
	if p.ChatFolders != nil {
		for _, move := range *p.ChatFolders {
			if move.Inode != 0 {
				_, _ = fmt.Fprintf(out, "Keep the existing contents of %s in %s.\n", move.Folder, move.Saved)
			}
		}
	}
	writeTriggerView(out, p.Triggers)
	for _, choice := range p.Template.Skipped {
		_, _ = fmt.Fprintf(out, "Skipped %s: %s\n", choice.label(), choice.Reason)
	}
	if p.Role != "" {
		_, _ = fmt.Fprintf(out, "Role %s (%s)\n", p.Role, p.Origins["role"])
	}
	if len(p.AgentExtraArgs) != 0 {
		_, _ = fmt.Fprintf(out, "Agent arguments %q (%s)\n", p.AgentExtraArgs, p.Origins["agent-extra-args"])
	}
	return err
}

func warnTemplatePreview(p templatePreview) {
	for _, warning := range p.Warnings {
		cliWarn(logging.Box, "%s", warning)
	}
}

func buildTemplatePreview(ctx context.Context, opts agentboxCreateOptions, cfg *agentbox.Config) (templatePreview, error) {
	if err := validateSessionSettings(cfg, true, true); err != nil {
		return templatePreview{}, err
	}
	if err := cfg.Validate(); err != nil {
		return templatePreview{}, asUserError(err)
	}
	if err := agentbox.CheckPortBindings(nil, cfg); err != nil {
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
	if err := agentbox.SelectRole(cfg); err != nil {
		return templatePreview{}, asUserError(err)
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
		Target: templatePreviewTarget{Space: cfg.Space, Box: cfg.Name},
		Template: templatePreviewSource{
			Reference: opts.template.source.Reference, Digest: opts.template.source.Digest,
			Variant: opts.template.variant.Name, Skipped: opts.template.skipped,
		},
		variantChoices:  len(opts.template.source.Variants) != 0,
		ManifestOnly:    opts.ManifestOnly,
		Agent:           cfg.Agent,
		Account:         cfg.Account,
		Image:           cfg.Image,
		Workdir:         templatePreviewWorkdir{Mode: cfg.Workdir.Mode, Source: cfg.WorkdirSource()},
		Resources:       templatePreviewResources{CPUs: cfg.Resources.CPUs, Memory: cfg.Resources.Memory},
		Features:        []templatePreviewFeature{},
		Capabilities:    []inspectEffectiveCap{},
		Mounts:          []templatePreviewMount{},
		Network:         templatePreviewNetwork{Mode: "confined", Egress: []templatePreviewEgress{}},
		Operator:        effective.Has(operator.Capability),
		OpenShellHelper: cfg.OpenShellHelper,
		Privileged:      cfg.Privileged,
		Model:           cfg.Model,
		Effort:          cfg.Effort,
		Role:            cfg.Role,
		RoleText:        cfg.RoleText,
		AgentExtraArgs:  cfg.AgentExtraArgs,
		Warnings:        slices.Clone(opts.template.variant.Warnings),
		Origins:         opts.template.origins,
	}
	if spaceenv.Native() && agentbox.Mode(cfg) == agentbox.ModeTeam {
		store, err := nativeChatStoreFn()
		if err != nil {
			return templatePreview{}, err
		}
		room, err := store.Load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return templatePreview{}, err
		}
		p.Chat = &templatePreviewChat{NeedsRoom: room == nil, Invitation: managedchat.DefaultChannel}
		if room != nil {
			p.Chat.Room = room.ID
			p.Chat.Generation = room.Generation
		}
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
		moves, err := agentbox.PreviewChatFolderPreservation(cfg)
		if err != nil {
			return templatePreview{}, err
		}
		if moves != (managedchat.ParticipantFolderMoves{}) {
			p.ChatFolders = &moves
		}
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
		if name == features.ChatFeature && slices.Contains(featureNames, boxskills.TeamFeature) {
			feature.Origins = append(feature.Origins, "feature/"+boxskills.TeamFeature)
		}
		if slices.Contains(profileFeatures, name) {
			feature.Origins = append(feature.Origins, "profile/"+cfg.Agent)
		}
		p.Features = append(p.Features, feature)
	}
	stateDest := managedStateDest(cfg)
	for _, mount := range cfg.Mounts {
		if mount.IsTmpfs() {
			p.Mounts = append(p.Mounts, templatePreviewMount{Type: agentbox.MountTypeTmpfs, Target: mount.Target, SizeBytes: declaredTmpfsSize(mount)})
			continue
		}
		if stateDest != "" && mount.Target == stateDest {
			continue
		}
		p.Mounts = append(p.Mounts, templatePreviewMount{Source: mount.Source, Target: mount.Target, ReadOnly: mount.ReadOnly})
	}
	// Include resolved inputs that are omitted from the visible summary,
	// such as literal environment values and account secret references.
	digest := func(p templatePreview) (string, error) {
		binding, err := json.Marshal(struct {
			Preview      templatePreview
			Config       *agentbox.Config
			Policy       []byte
			NoAutoupdate bool
			NoAttach     bool
		}{p, cfg, policy, opts.NoAutoupdate, opts.NoAttach})
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(binding)
		return hex.EncodeToString(sum[:]), nil
	}
	p.Digest, err = digest(p)
	if err != nil {
		return templatePreview{}, err
	}
	if binding := teamBinding(ctx); binding != nil && p.Chat != nil && p.Chat.Room == binding.Room && p.Chat.Generation == binding.Generation {
		prior := p
		prior.Digest = ""
		prior.Chat = &templatePreviewChat{NeedsRoom: true, Invitation: managedchat.DefaultChannel}
		p.beforeRoomDigest, err = digest(prior)
		if err != nil {
			return templatePreview{}, err
		}
	}
	return p, nil
}

func requireTemplatePreview(expected string, current templatePreview) error {
	if current.Digest != expected && (current.beforeRoomDigest == "" || current.beforeRoomDigest != expected) {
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
