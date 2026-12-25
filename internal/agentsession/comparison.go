package agentsession

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
)

// ModelInputs describes the structured fields a view can attribute to the
// saved declaration, originating request or verified launch contribution.
type ModelInputs struct {
	Model    string `yaml:"model,omitempty" json:"model,omitempty"`
	Effort   string `yaml:"effort,omitempty" json:"effort,omitempty"`
	Provider string `yaml:"provider,omitempty" json:"provider,omitempty"`
	Source   string `yaml:"source,omitempty" json:"source,omitempty"`
}

func modelInputs(model, effort, provider, source string) *ModelInputs {
	if !observe.ValidModel(model) {
		model = ""
	}
	if !observe.ValidModel(effort) {
		effort = ""
	}
	if !observe.ValidModel(provider) {
		provider = ""
	}
	if !observe.ValidModel(source) {
		source = ""
	}
	if model == "" && effort == "" {
		return nil
	}
	return &ModelInputs{Model: model, Effort: effort, Provider: provider, Source: source}
}

func requestInputs(r modelcatalog.Resolution, adapter agentprofile.ModelAdapter) *ModelInputs {
	provider := ""
	if adapter == agentprofile.ModelPi || adapter == agentprofile.ModelOpenCode {
		if p, id, ok := strings.Cut(r.Model, "/"); ok && id != "" {
			provider = p
		}
	}
	return modelInputs(r.Model, r.Effort, provider, r.Source)
}

func launchInputs(selection *session.ModelSelection) *ModelInputs {
	if selection == nil {
		return nil
	}
	return modelInputs(selection.Model, selection.Effort, selection.Provider, selection.Source)
}

// SelectionCatalog is the applicable installation's read-only model table
// and the independently resolved saved inputs. No view changes publication.
type SelectionCatalog struct {
	Table *modelcatalog.Catalog
	Saved modelcatalog.Resolution
}

// ReadSelectionCatalog is supplied by the controller command. A missing
// source is absence of comparison evidence, never a launch restriction.
var ReadSelectionCatalog func(context.Context, *agentbox.Config, *agentprofile.Profile) SelectionCatalog

type selectionRunKey struct{}

// WithSelectionRun keeps a catalog read scoped to the container whose holder
// or historical report the view already inspected.
func WithSelectionRun(ctx context.Context, run container.Run) context.Context {
	return context.WithValue(ctx, selectionRunKey{}, run)
}

func SelectionRun(ctx context.Context) container.Run {
	run, _ := ctx.Value(selectionRunKey{}).(container.Run)
	return run
}

type conversationReportKey struct{}

// WithConversationReport tells ReadSelectionCatalog that the view read a
// current report naming a conversation. agy names one with its first answer,
// so its account is signed in.
func WithConversationReport(ctx context.Context) context.Context {
	return context.WithValue(ctx, conversationReportKey{}, true)
}

func ConversationReported(ctx context.Context) bool {
	reported, _ := ctx.Value(conversationReportKey{}).(bool)
	return reported
}

const (
	ReasonModelDiffers = "model_differs"
	ReasonModelDrift   = "model_drift"
)

type ComparisonReason struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Comparisons are output facts, independent of lifecycle drift and actions.
func (s *Status) Comparisons() []ComparisonReason {
	if s == nil {
		return nil
	}
	return s.comparisons
}

// reportedSelection identifies a comparable model from the same complete
// read, then the effort independently. A producer's native key can remain
// exact even when the current catalogue omits it. agy labels require a
// unique lookup and provider-scoped Pi keys require the reported provider.
func reportedSelection(o *ObservedView, adapter agentprofile.ModelAdapter, catalog SelectionCatalog, allowList bool) (key, level string) {
	table := catalog.Table
	if o == nil || o.Model == nil || o.Effort == nil {
		return "", ""
	}
	model, provider := o.Model.Value, o.Model.Provider
	if o.Effort.Kind != observe.EffortDefault && o.Effort.Kind != observe.EffortUnreported {
		level = o.Effort.Value
	}
	var m modelcatalog.Model
	var known bool
	switch adapter {
	case agentprofile.ModelPi:
		if provider != "" && model != "" {
			key = provider + "/" + model
			m, known = table.Report(provider, key, "")
		}
	case agentprofile.ModelOpenCode:
		// Its list can lack a signed-in provider, but the reported name is
		// exact. A variant and the list's own default prove no level.
		if provider != "" && model != "" {
			key = provider + "/" + model
			m, known = table.Report(provider, key, "")
		}
		if o.Effort.Kind != "" {
			level = ""
		}
	case agentprofile.ModelCodex, agentprofile.ModelClaude:
		key = model
		m, known = table.Report("", key, "")
	case agentprofile.ModelAgy:
		m, known = table.Report("", model, "")
		if !known {
			m, known = table.Report("", "", model)
		}
	}
	if known {
		if adapter == agentprofile.ModelCodex || adapter == agentprofile.ModelOpenCode {
			if label := table.Display(m.ID); label != o.Model.ModelText() {
				o.Model.Label = label
			}
		}
		key = m.ID
		if m.Base != "" {
			key = m.Base
		}
		// A model with a fixed, catalogued level is a complete selection
		// even when the producer had no separate chosen level.
		if allowList && adapter != agentprofile.ModelOpenCode && o.Effort.Kind == observe.EffortDefault && observe.ValidEffort(m.Level) &&
			observe.ValidVersion(table.Version) && observe.ValidModel(catalog.Saved.Source) && (o.Version == nil || o.Version.Value == table.Version) {
			level = m.Level
			o.Effort.Value, o.Effort.Kind, o.Effort.ListVersion, o.Effort.ListSource = level, effortList, table.Version, catalog.Saved.Source
		}
	} else if adapter == agentprofile.ModelAgy || table != nil && (adapter == agentprofile.ModelCodex || adapter == agentprofile.ModelPi || adapter == agentprofile.ModelOpenCode) {
		o.Model.Label = o.Model.ModelText() + " (not mapped)"
	}
	return key, level
}

func differs(r modelcatalog.Resolution, key, level string) bool {
	return r.Key != "" && key != "" && r.Key != key || r.Level != "" && level != "" && r.Level != level
}

// openCodeRequest compares a request for a model its list lacks by the name
// yoloctl passed unchanged. OpenCode reports the same provider/model form.
func openCodeRequest(r modelcatalog.Resolution) modelcatalog.Resolution {
	if r.Key == "" {
		r.Key = r.Model
	}
	return r
}

// claudeRequest gives a request for the name that started the conversation the
// ID that name means. Another saved name says nothing about its model.
func (o *ObservedView) claudeRequest(r modelcatalog.Resolution) modelcatalog.Resolution {
	if r.Key == "" && r.Model == o.requested {
		r.Key = o.meaning
	}
	return r
}

func (s *Status) finishComparison(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile, origin *modelcatalog.Resolution, live bool) {
	adapter := agentprofile.ModelAdapterFor(profile.Adapter)
	s.Saved = requestInputs(modelcatalog.Resolution{Model: cfg.Model, Effort: cfg.Effort}, adapter)
	if origin != nil {
		s.OriginRequest = requestInputs(*origin, adapter)
	}
	o := s.Observed
	comparable := o != nil && (o.Health == string(observe.HealthOK) || o.Health == string(observe.HealthGap) && o.brought.selection)
	if !comparable || o.Model == nil || o.Effort == nil || live && o.Live != "current" || adapter == agentprofile.ModelNative {
		return
	}
	var catalog SelectionCatalog
	if ReadSelectionCatalog != nil {
		if live && o.ID != "" {
			ctx = WithConversationReport(ctx)
		}
		catalog = ReadSelectionCatalog(ctx, cfg, profile)
	}
	key, level := reportedSelection(o, adapter, catalog, live)
	if adapter == agentprofile.ModelOpenCode {
		if origin != nil {
			request := openCodeRequest(*origin)
			origin = &request
		}
		// Without a list the saved name may be a family.
		if catalog.Table != nil {
			catalog.Saved = openCodeRequest(catalog.Saved)
		}
	}
	if adapter == agentprofile.ModelClaude {
		if origin != nil {
			request := o.claudeRequest(*origin)
			origin = &request
		}
		catalog.Saved = o.claudeRequest(catalog.Saved)
	}
	at := o.Model.At.UTC().Format(time.RFC3339)
	add := func(code, current, historical string) {
		message := current
		if !live {
			message = fmt.Sprintf(historical, at)
		}
		s.comparisons = append(s.comparisons, ComparisonReason{Code: code, Message: message})
	}
	if origin != nil && differs(*origin, key, level) {
		add(ReasonModelDiffers, "The reported model or effort differs from the request that started this conversation.", "At %s the agent last reported a model or effort different from the request that started this conversation.")
	}
	if differs(catalog.Saved, key, level) {
		add(ReasonModelDrift, "The reported model or effort differs from the saved box settings.", "At %s the agent last reported a model or effort different from the saved box settings.")
	}
}

// ModelText preserves the reported provider and value, using a verified
// display label where the applicable catalog supplies one.
func (v *ObservedValueView) ModelText() string {
	if v == nil {
		return ""
	}
	if v.Label != "" {
		return v.Label
	}
	if v.Provider != "" {
		return v.Provider + "/" + v.Value
	}
	return v.Value
}

func (m *ModelInputs) text() string {
	if m == nil {
		return ""
	}
	var fields []string
	if m.Model != "" {
		model := m.Model
		if m.Provider != "" && !strings.HasPrefix(model, m.Provider+"/") {
			model = m.Provider + "/" + model
		}
		fields = append(fields, "model "+model)
	}
	if m.Effort != "" {
		fields = append(fields, "effort "+m.Effort)
	}
	return strings.Join(fields, ", ")
}

// InputLines displays the saved and effective modes, and the independent
// structured inputs. A missing declaration's default stays unavailable.
func (s *Status) InputLines(mode string, live bool) []string {
	if s == nil {
		return nil
	}
	defaultLabel := s.Policy
	switch defaultLabel {
	case "keep (default)":
		defaultLabel = "keep (not set)"
	case "", "unknown", "invalid":
		defaultLabel = "unavailable"
	}
	lines := []string{"Agent session default: " + defaultLabel}
	if mode == "" {
		mode = s.LaunchPolicy
	}
	if mode != "" {
		if live {
			lines = append(lines, "Agent session for this launch: "+mode)
		} else {
			lines = append(lines, "Agent session at last launch: "+mode)
		}
	}
	for _, v := range []struct {
		label string
		input *ModelInputs
	}{
		{"Saved: ", s.Saved}, {"Requested when this conversation started: ", s.OriginRequest}, {"Passed at launch: ", s.LaunchInputs},
	} {
		if value := v.input.text(); value != "" {
			lines = append(lines, v.label+value)
		}
	}
	return lines
}

// ReportLines renders attributable report groups with their own timestamps.
// A historical wait remains an activity report and is never a live wait.
func (s *Status) ReportLines(live bool, mode ...string) []string {
	if s == nil {
		return nil
	}
	if s.Observed == nil {
		policy := s.LaunchPolicy
		if len(mode) > 0 && mode[0] != "" {
			policy = mode[0]
		}
		if live && policy == "" {
			return []string{"yoloctl could not verify the current launch."}
		}
		if live {
			return []string{"yoloctl has no complete model and effort report for this launch."}
		}
		if policy != "" {
			return []string{"No report from the last launch."}
		}
		return nil
	}
	lines := s.Observed.ReportLines(live)
	return append(lines, s.Observed.notes()...)
}

// CatalogLine attributes a verified catalog to its source and version.
func CatalogLine(source, version string) string {
	return fmt.Sprintf("Catalog: %s · Version: %s", source, version)
}

func (o *ObservedView) ReportLines(live bool) []string {
	if o == nil {
		return nil
	}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	var lines []string
	if live && strings.HasPrefix(o.Live, "unavailable") {
		lines = append(lines, ReportReadFailureNote)
	} else if o.Model != nil && o.Effort != nil {
		if live {
			lines = append(lines, "Reported selection", fmt.Sprintf("Model: %s · Effort: %s", o.Model.ModelText(), o.Effort.Value))
		} else {
			lines = append(lines, fmt.Sprintf("Last report at %s · Model: %s · Effort: %s", at(o.Model.At), o.Model.ModelText(), o.Effort.Value))
		}
		lines = append(lines, fmt.Sprintf("Source: %s · Reported at: %s", sourceOr(o.Model.Source), at(o.Model.At)))
		if v := o.Effort; v.Kind == effortList && v.ListSource != "" && v.ListVersion != "" {
			lines = append(lines, CatalogLine(v.ListSource, v.ListVersion))
		}
	} else if live {
		lines = append(lines, "yoloctl has no complete model and effort report for this launch.")
	}
	add := func(text, source string, t time.Time) {
		if text == "" {
			return
		}
		if live {
			lines = append(lines, fmt.Sprintf("%s (%s at %s)", text, sourceOr(source), at(t)))
		} else {
			lines = append(lines, fmt.Sprintf("Last reported %s at %s", text, at(t)))
		}
	}
	if v := o.LastTurn; v != nil {
		if live {
			add("Last reported turn "+v.ModelText(), v.Source, v.At)
		} else {
			add("turn "+v.ModelText(), v.Source, v.At)
		}
	}
	if v := o.Version; v != nil {
		add("version "+v.Value, v.Source, v.At)
	}
	if c := o.Context; c != nil {
		add("context "+c.text(), c.Source, c.At)
	}
	if state := o.State; state != nil && state.Text() != "" {
		add("state "+state.Text(), state.Source, state.At)
	}
	if plan := o.Plan; plan != nil {
		if value := plan.Line(time.Now(), true); value != "" {
			add("plan "+value, plan.Source, plan.At)
		}
	}
	if usage := o.Session; usage != nil {
		var parts []string
		if usage.CostUSD != nil {
			cost := fmt.Sprintf("$%.2f", *usage.CostUSD)
			if usage.CostEstimate == nil || *usage.CostEstimate {
				cost = "≈ " + cost + " at API prices"
			}
			parts = append(parts, cost)
		}
		if usage.LinesAdded != nil {
			parts = append(parts, fmt.Sprintf("+%d lines", *usage.LinesAdded))
		}
		if usage.LinesRemoved != nil {
			parts = append(parts, fmt.Sprintf("−%d lines", *usage.LinesRemoved))
		}
		if usage.CacheWarm != nil {
			if *usage.CacheWarm {
				parts = append(parts, "cache warm")
			} else {
				parts = append(parts, "cache cold")
			}
		}
		if len(parts) != 0 {
			add("session "+strings.Join(parts, " · "), usage.Source, usage.At)
		}
	}
	if live && o.Live == "current" {
		lines = append(lines, "live reports read by this view")
	}
	if !live && len(lines) == 0 {
		lines = append(lines, "No report from the last launch.")
	}
	return lines
}
