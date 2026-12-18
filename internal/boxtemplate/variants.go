package boxtemplate

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

type Variant struct {
	Name           string
	Settings       Settings
	Origins        map[string]string
	FeatureOrigins map[string][]string
	Warnings       []string
}

func parseManifest(raw []byte) (Settings, []Variant, error) {
	var fields map[string]any
	if err := strictyaml.Decode(raw, &fields); err != nil {
		return Settings{}, nil, err
	}
	if fields == nil {
		return Settings{}, nil, errors.New("template manifest must be a mapping")
	}
	rawVariants, hasVariants := fields["variants"]
	delete(fields, "variants")
	settings, err := decodeSettings(fields)
	if err != nil {
		return Settings{}, nil, err
	}
	if err := settings.validate(); err != nil {
		return Settings{}, nil, err
	}
	if !hasVariants {
		return settings, nil, nil
	}
	entries, ok := rawVariants.([]any)
	if !ok {
		return Settings{}, nil, errors.New("variants must be a list")
	}
	var variants []Variant
	seen := map[string]bool{}
	firstAgent, firstSource := settings.Agent, "the template"
	for index, rawVariant := range entries {
		fields, ok := rawVariant.(map[string]any)
		if !ok {
			return Settings{}, nil, fmt.Errorf("variant number %d must be a mapping", index+1)
		}
		name, ok := fields["name"].(string)
		if !ok || strings.TrimSpace(name) == "" {
			return Settings{}, nil, fmt.Errorf("variant number %d has no name; give it one", index+1)
		}
		if seen[name] {
			return Settings{}, nil, fmt.Errorf("two variants are named %q; rename one", name)
		}
		seen[name] = true
		if _, nested := fields["variants"]; nested {
			return Settings{}, nil, fmt.Errorf("variant %q has variants of its own; move them into the template's variants list", name)
		}
		replace, err := variantReplaceFields(name, fields["replace"])
		if err != nil {
			return Settings{}, nil, err
		}
		delete(fields, "name")
		delete(fields, "replace")
		overlay, err := decodeSettings(fields)
		if err != nil {
			return Settings{}, nil, fmt.Errorf("variant %q: %w", name, err)
		}
		v, err := mergeVariant(settings, overlay, name, replace)
		if err != nil {
			return Settings{}, nil, fmt.Errorf("variant %q: %w", name, err)
		}
		agent := v.Settings.Agent
		if agent == "" {
			return Settings{}, nil, fmt.Errorf("variant %q names no agent and the template names none; add agent to the variant or to the template", name)
		}
		source := fmt.Sprintf("variant %q", name)
		if firstAgent == "" {
			firstAgent, firstSource = agent, source
		}
		if (firstAgent == "none") != (agent == "none") {
			return Settings{}, nil, fmt.Errorf("%s names %s and %s names %s; a template cannot mix agents and agentless: use separate templates", firstSource, firstAgent, source, agent)
		}
		variants = append(variants, v)
	}
	return settings, variants, nil
}

func variantReplaceFields(name string, raw any) (map[string]bool, error) {
	replaced := map[string]bool{}
	if raw == nil {
		return replaced, nil
	}
	names, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("variant %q replace must be a list of template fields", name)
	}
	for _, entry := range names {
		field, ok := entry.(string)
		if !ok {
			return nil, fmt.Errorf("variant %q replace must be a list of template fields", name)
		}
		if _, err := decodeSettings(map[string]any{field: nil}); err != nil {
			return nil, fmt.Errorf("variant %q lists %q in replace, which is not a template field; correct or remove it", name, field)
		}
		replaced[field] = true
	}
	return replaced, nil
}

func mergeVariant(settings, overlay Settings, name string, replace map[string]bool) (Variant, error) {
	v := Variant{
		Name:           name,
		Origins:        map[string]string{},
		FeatureOrigins: map[string][]string{},
	}
	fields := maps.Clone(settings.fields)
	origin := "variant " + name
	for field := range replace {
		delete(fields, field)
		v.Origins[field] = "replace"
	}
	for _, feature := range settings.Features {
		if !replace["features"] {
			v.FeatureOrigins[feature] = append(v.FeatureOrigins[feature], "template")
		}
	}
	for _, feature := range overlay.Features {
		featureOrigin := origin
		if replace["features"] {
			featureOrigin = "replace"
		}
		if !slices.Contains(v.FeatureOrigins[feature], featureOrigin) {
			v.FeatureOrigins[feature] = append(v.FeatureOrigins[feature], featureOrigin)
		}
	}
	for field, value := range overlay.fields {
		if replace[field] {
			fields[field] = value
			continue
		}
		switch field {
		case "workdir", "resources", "agent_session":
			if entries, ok := value.(map[string]any); ok {
				for name := range entries {
					v.Origins[field+"."+name] = origin
				}
			}
		}
		before, overlap := fields[field]
		fields[field] = value
		v.Origins[field] = origin
		if !overlap {
			continue
		}
		switch field {
		case "workdir", "resources", "agent_session", "env", "feature_options", "data_mounts":
			if prior, ok := before.(map[string]any); ok {
				if next, ok := value.(map[string]any); ok {
					fields[field] = mergeFieldMap(prior, next, field == "feature_options")
					if len(prior) != 0 && len(next) != 0 {
						v.Origins[field] = "merged"
					}
				}
			}
		case "features":
			fields[field] = appendUnique(settings.Features, overlay.Features)
			if len(settings.Features) != 0 && len(overlay.Features) != 0 {
				v.Origins[field] = "merged"
			}
		case "capabilities":
			fields[field] = appendUnique(settings.Capabilities, overlay.Capabilities)
			if len(settings.Capabilities) != 0 && len(overlay.Capabilities) != 0 {
				v.Origins[field] = "merged"
			}
		case "agent_extra_args":
			fields[field] = append(slices.Clone(settings.AgentExtraArgs), overlay.AgentExtraArgs...)
			if len(settings.AgentExtraArgs) != 0 && len(overlay.AgentExtraArgs) != 0 {
				v.Origins[field] = "merged"
			}
		case "session_command":
			if len(settings.SessionCommand) != 0 && len(overlay.SessionCommand) != 0 &&
				!slices.Equal(settings.SessionCommand, overlay.SessionCommand) {
				v.warn("session_command", formatArguments(settings.SessionCommand), formatArguments(overlay.SessionCommand))
			}
		}
	}
	if settings.Has("mounts") && overlay.Has("mounts") && !replace["mounts"] {
		fields["mounts"] = mergeEntries(&v, "mounts", settings.Mounts, overlay.Mounts,
			func(m agentbox.Mount) string { return m.Target }, "mount at ", formatVariantMount, normalizeVariantMount)
	}
	if settings.Has("ports") && overlay.Has("ports") && !replace["ports"] {
		fields["ports"] = mergeEntries(&v, "ports", settings.Ports, overlay.Ports,
			func(p agentbox.Port) string { return fmt.Sprintf("%d/%s", p.Target, p.ResolvedProtocol()) }, "box port ", formatVariantPort, normalizeVariantPort)
	}
	if settings.Has("secret_injection") && overlay.Has("secret_injection") && !replace["secret_injection"] {
		fields["secret_injection"] = mergeEntries(&v, "secret_injection", settings.SecretInjection, overlay.SecretInjection,
			agentprofile.SecretInjection.EnvName, "secret for ", func(s agentprofile.SecretInjection) string { return s.Secret },
			func(s agentprofile.SecretInjection) agentprofile.SecretInjection { s.Env = s.EnvName(); return s })
	}
	merged, err := decodeSettings(fields)
	if err != nil {
		return Variant{}, err
	}
	if err := merged.validate(); err != nil {
		return Variant{}, err
	}
	v.Settings = merged
	return v, nil
}

func appendUnique(template, variant []string) []string {
	var result []string
	for _, name := range slices.Concat(template, variant) {
		if !slices.Contains(result, name) {
			result = append(result, name)
		}
	}
	return result
}

func mergeFieldMap(template, variant map[string]any, mergeChildren bool) map[string]any {
	out := maps.Clone(template)
	for name, next := range variant {
		if mergeChildren {
			priorOptions, priorOK := out[name].(map[string]any)
			nextOptions, nextOK := next.(map[string]any)
			if priorOK && nextOK {
				next = mergeFieldMap(priorOptions, nextOptions, false)
			}
		}
		out[name] = next
	}
	return out
}

func mergeEntries[T comparable](v *Variant, field string, template, variant []T, key func(T) string, description string, value func(T) string, normalize func(T) T) []T {
	overrides := make(map[string][]T, len(variant))
	variantEntries := make([]T, 0, len(variant))
	variantSeen := make(map[T]bool, len(variant))
	for _, entry := range variant {
		full := normalize(entry)
		if variantSeen[full] {
			continue
		}
		variantSeen[full] = true
		name := key(entry)
		overrides[name] = append(overrides[name], entry)
		variantEntries = append(variantEntries, entry)
	}

	merged := make([]T, 0, len(template)+len(variantEntries))
	templateEntries := make(map[T]bool, len(template))
	for _, entry := range template {
		templateEntries[normalize(entry)] = true
	}
	templateSeen := make(map[T]bool, len(template))
	retained := make(map[T]bool, len(template))
	for _, entry := range template {
		full := normalize(entry)
		if templateSeen[full] {
			continue
		}
		templateSeen[full] = true
		name := key(entry)
		matches := overrides[name]
		for _, next := range matches {
			nextFull := normalize(next)
			if nextFull == full || variantSeen[full] && templateEntries[nextFull] {
				continue
			}
			v.warn(description+name, value(entry), value(next))
		}
		if len(matches) == 0 || variantSeen[full] {
			merged = append(merged, entry)
			retained[full] = true
		}
	}
	hasTemplate := len(merged) != 0
	for _, entry := range variantEntries {
		if !retained[normalize(entry)] {
			merged = append(merged, entry)
		}
	}
	if hasTemplate && len(variant) != 0 {
		v.Origins[field] = "merged"
	} else if hasTemplate {
		v.Origins[field] = "template"
	}
	return merged
}

func (v *Variant) warn(what, before, after string) {
	v.Warnings = append(v.Warnings, fmt.Sprintf("variant %q overrides the template's %s (%s → %s)", v.Name, what, before, after))
}

func formatArguments(args []string) string {
	display := make([]string, len(args))
	for i, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\r\n\"'") {
			arg = strconv.Quote(arg)
		}
		display[i] = arg
	}
	return strings.Join(display, " ")
}

func formatVariantMount(m agentbox.Mount) string {
	if m.IsTmpfs() {
		if size, err := m.SizeBytes(); err == nil {
			return "tmpfs (" + agentbox.FormatSize(size) + ")"
		}
		return "tmpfs (size " + strconv.Quote(m.Size) + ")"
	}
	if m.ReadOnly {
		return m.Source + " read-only"
	}
	return m.Source
}

// normalizeVariantMount compares mounts by effective kind and tmpfs bytes, so
// an explicit bind or another spelling of the same size is the same entry.
func normalizeVariantMount(m agentbox.Mount) agentbox.Mount {
	if !m.IsTmpfs() {
		m.Type = ""
	} else if size, err := m.SizeBytes(); err == nil {
		m.Size = strconv.FormatInt(size, 10)
	}
	return m
}

func formatVariantPort(p agentbox.Port) string {
	published := fmt.Sprintf("published %d", p.Published)
	if p.HostIP != "" {
		published += " at " + p.HostIP
	}
	return published
}

func normalizeVariantPort(p agentbox.Port) agentbox.Port {
	p.HostIP, p.Protocol = p.ResolvedHostIP(), p.ResolvedProtocol()
	return p
}
