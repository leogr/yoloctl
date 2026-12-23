package main

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// resolveEditedWorkdir resolves a host workdir that an edit changed on the
// host, whose links and aliases the controller's Linux VM cannot follow. It
// returns "" when nothing is left to resolve and for text the controller refuses.
func resolveEditedWorkdir(before, after []byte, diskID string, grants ...spaceconfig.Mount) (string, error) {
	previous, err := agentbox.ReadCorrectiveWorkdir(before)
	if err != nil {
		previous = &agentbox.Config{}
	}
	edited, err := agentbox.ReadCorrectiveWorkdir(after)
	if err != nil || !edited.Workdir.Unresolved(previous.Workdir) || !filepath.IsAbs(edited.Workdir.Source) {
		return "", nil
	}
	path, _, err := canonicalizeTypedPath(edited.Workdir.Source, grants...)
	if err != nil {
		return "", err
	}
	return path, rejectSpaceHostPath(path, &spaceconfig.Config{AccountDiskID: diskID})
}

// settleEditedBinds completes what an edit changed about a box's binds before
// anything previews, checks or saves them. previous is the saved declaration, nil
// when it cannot be read. workdir is what resolveEditedWorkdir returned on the host.
func settleEditedBinds(previous, cfg *agentbox.Config, workdir string) error {
	if previous == nil {
		previous = &agentbox.Config{}
	}
	if cfg.Workdir.Unresolved(previous.Workdir) {
		if workdir == "" {
			workdir = cfg.Workdir.Source
		}
		canonical, _, err := agentbox.CanonicalizeWorkdir(workdir)
		if err != nil {
			return asUserError(fmt.Errorf("canonicalize workdir %s: %w", cfg.Workdir.Source, err))
		}
		cfg.Workdir.Canonical = canonical
	}
	// The next agent has its own state folder: the last one's mount would stay
	// as an ordinary bind of account storage, which no box may have.
	if own, ok := generatedStateMount(previous); ok && previous.Agent != cfg.Agent {
		isOwn := func(m agentbox.Mount) bool {
			if m.Type == agentbox.MountTypeBind {
				m.Type = "" // the omitted type, spelled out
			}
			return m == own
		}
		if slices.ContainsFunc(previous.Mounts, isOwn) {
			cfg.Mounts = slices.DeleteFunc(cfg.Mounts, isOwn)
		}
	}
	// The box's own mount may be at its state folder. So may what the same
	// agent's declaration already had there, such as the last account's.
	var kept []agentbox.Mount
	if previous.Agent == cfg.Agent {
		kept = slices.Clone(previous.Mounts)
	}
	if own, ok := generatedStateMount(cfg); ok {
		kept = append(kept, own)
	}
	if err := agentbox.ValidateBindTarget(cfg.Mounts, kept, managedStateDest(cfg)); err != nil {
		return asUserError(err)
	}
	return nil
}

// generatedStateMount is the mount applyAgentStateMount gives cfg, if any.
func generatedStateMount(cfg *agentbox.Config) (agentbox.Mount, bool) {
	profile, err := agentprofile.Lookup(cfg.Agent)
	if err != nil && cfg.Agent == "gemini" {
		// The agent is gone, but the declarations of old boxes keep its mount.
		profile, err = &agentprofile.Profile{StateContainerPath: "/home/sandbox/.gemini"}, nil
	}
	if !cfg.HasAgent() || err != nil {
		return agentbox.Mount{}, false
	}
	mount, err := resolveAgentStateMount(profile, cfg)
	return agentbox.Mount{Source: mount.Source, Target: mount.Destination}, err == nil && mount.Enabled
}
