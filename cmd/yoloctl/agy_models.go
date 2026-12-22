package main

import (
	"context"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

type agyLaunchCatalogKey struct{}
type stopAgyStateKey struct{}
type agyCatalogLookup func() (modelcatalog.AgyCatalog, string)

func agyLaunchCatalog(ctx context.Context) (modelcatalog.AgyCatalog, string) {
	if lookup, ok := ctx.Value(agyLaunchCatalogKey{}).(agyCatalogLookup); ok {
		return lookup()
	}
	return nil, ""
}

// readAgySelection reads the installed version and the account's list. A run
// that reported a conversation lets the controller list the models in the
// background when the account has no list yet.
func readAgySelection(ctx context.Context, cfg *agentbox.Config, cid string, reported *container.Run) (modelcatalog.AgyInstall, modelcatalog.AgyCatalog) {
	target := modelcatalog.AgyInstall{Box: cfg.Name, Declaration: cfg.ID, Container: cid, Account: cfg.Account}
	if lookup, ok := ctx.Value(stopAgyStateKey{}).(func() (*modelcatalog.AgyState, error)); ok {
		state, err := lookup()
		if err != nil {
			return modelcatalog.AgyInstall{}, nil
		}
		return state.Selection(target)
	}
	reply, err := callAgySelection(ctx, "agy-selection", target, reported)
	if err != nil || reply.Agy == nil {
		return modelcatalog.AgyInstall{}, nil
	}
	return *reply.Agy, reply.AgyCatalog
}

func callAgySelection(ctx context.Context, action string, target modelcatalog.AgyInstall, run *container.Run) (controller.ImageReply, error) {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil || state.call == nil || target.Box == "" || target.Container == "" {
		return controller.ImageReply{}, nil
	}
	return state.call(ctx, controller.ImageRequest{Action: action, Agy: &target, AgyRun: run})
}

// The maintenance paths already know the native installation's container.
// Reuse that observation, with the live account verified against the
// declaration, before publishing any account-scoped catalog evidence.
func verifiedAgyInstall(ctx context.Context, c *container.Client, name string, profile *agentprofile.Profile, details *container.Details) modelcatalog.AgyInstall {
	state, _ := ctx.Value(warmKey{}).(*imageWarmState)
	if state == nil || state.call == nil || details == nil || details.ID == "" ||
		agentprofile.ModelAdapterFor(profile.Adapter) != agentprofile.ModelAgy {
		return modelcatalog.AgyInstall{}
	}
	cfg, err := agentbox.Load(c.Env(), name)
	if err != nil || details.Labels[agentbox.LabelAccount] != cfg.Account {
		return modelcatalog.AgyInstall{}
	}
	return modelcatalog.AgyInstall{Box: cfg.Name, Declaration: cfg.ID, Container: details.ID, Account: cfg.Account}
}
