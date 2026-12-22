package main

import (
	"context"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

func init() { agentsession.ReadSelectionCatalog = readSelectionCatalog }

// The current applicable installation is read with the same scope as its
// launch resolver. A view never waits for a list and never publishes one. For
// agy it passes the run that reported a conversation; the controller decides.
func readSelectionCatalog(ctx context.Context, cfg *agentbox.Config, profile *agentprofile.Profile) agentsession.SelectionCatalog {
	var evidence agentsession.SelectionCatalog
	adapter := agentprofile.ModelAdapterFor(profile.Adapter)
	var source string
	var independent []string
	switch adapter {
	case agentprofile.ModelClaude:
		if s := profile.Session; s != nil && s.ResumeCarry != nil && s.ResumeCarry.Effort != nil {
			independent = s.ResumeCarry.Effort.Values
		}
	case agentprofile.ModelPi:
		source = "pi-ai"
		independent = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	case agentprofile.ModelCodex:
		source = "Codex"
	case agentprofile.ModelOpenCode:
		source = "OpenCode"
	case agentprofile.ModelAgy:
		evidence.Table = modelcatalog.AgyCatalog(nil).Table("")
		evidence.Saved = modelcatalog.AgyCatalog(nil).Resolve("", cfg.Model, cfg.Effort)
	default:
		return evidence
	}
	if spaceenv.Native() && adapter != agentprofile.ModelClaude && ctx.Err() == nil {
		readCtx, cancel, err := observationReadContext(ctx)
		if err != nil {
			if adapter != agentprofile.ModelAgy {
				evidence.Saved = savedSelection(adapter, evidence.Table, source, cfg, independent)
			}
			return evidence
		}
		defer cancel()
		ctx = readCtx
		c := container.New(cfg.Space)
		details, err := c.Inspect(ctx, cfg.Name)
		expected := agentsession.SelectionRun(ctx)
		if expected.ID != "" && (details == nil || container.ValidateContainerID(details.ID) != nil || !strings.HasPrefix(details.ID, expected.ID) || expected.StartedAt != "" && details.StartedAt != expected.StartedAt || expected.PID != 0 && details.PID != expected.PID) {
			details = nil
		}
		if err == nil && details != nil && details.Labels[agentbox.LabelSpace] == cfg.Space && details.Labels[agentbox.LabelAgentbox] == cfg.Name && details.Labels[agentbox.LabelAccount] == cfg.Account && details.Labels[agentbox.LabelAgent] == cfg.Agent {
			switch adapter {
			case agentprofile.ModelCodex:
				evidence.Table, _ = cfg.InstalledCodexCatalog(details)
			case agentprofile.ModelPi:
				evidence.Table, _ = installedPiModels(details)
			case agentprofile.ModelOpenCode:
				evidence.Table, _ = installedOpenCodeModels(details)
			case agentprofile.ModelAgy:
				var reported *container.Run
				// A restart keeps the container's ID, so a view that knows only
				// the ID can't say that this run made the report.
				if run := container.RunOf(details); agentsession.ConversationReported(ctx) && container.SameRun(expected, run) {
					reported = &run
				}
				install, catalog := readAgySelection(ctx, cfg, details.ID, reported)
				if len(catalog) != 0 {
					evidence.Table = catalog.Table(install.Version)
				}
				// The seed proves only its base keys; captured account labels and
				// fixed levels come from the matching installation.
				evidence.Saved = catalog.Resolve(install.Version, cfg.Model, cfg.Effort)
				if evidence.Table == nil {
					evidence.Table = modelcatalog.AgyCatalog(nil).Table("")
				}
				return evidence
			}
		}
	}
	if adapter != agentprofile.ModelAgy {
		evidence.Saved = savedSelection(adapter, evidence.Table, source, cfg, independent)
	}
	return evidence
}

func savedSelection(adapter agentprofile.ModelAdapter, table *modelcatalog.Catalog, source string, cfg *agentbox.Config, independent []string) modelcatalog.Resolution {
	saved := table.Resolve(source, cfg.Model, cfg.Effort, independent...)
	if adapter == agentprofile.ModelOpenCode {
		saved = openCodeComparable(saved)
	}
	return saved
}
