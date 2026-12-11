package main

import (
	"slices"
	"sort"
	"strings"

	"github.com/leogr/yoloctl/internal/agentprofile"
)

// applyRequiredEnv prepends the profile's required_env as an `env K=V … <argv>`
// command prefix, expanding the {{state_dir}} token to the profile's
// StateContainerPath. Selected unsets also remove the profile's assignment
// and precede the remaining assignments, even when none remain.
//
// Why a command prefix and not `nerdctl -e`: the openshell-sandbox russh
// session resets the agent's environment to a fixed allowlist, so -e
// injection is invisible to the agent; an env prefix on the launched command
// survives. The motivating use is
// CLAUDE_CONFIG_DIR, which relocates claude's stray ~/.claude.json into the
// persisted state mount so it survives `box recreate`.
//
// required_env carries NON-SECRET config only (paths): the command line is
// visible in /proc/*/cmdline, so secrets must never be delivered this way
// (see userEnvironmentJSON for secret delivery). Keys are emitted in sorted
// order so the rendered command line is deterministic.
func applyRequiredEnv(profile *agentprofile.Profile, argv []string, unset ...string) []string {
	var env map[string]string
	if profile != nil {
		env = profile.RequiredEnv
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		if !slices.Contains(unset, k) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 && len(unset) == 0 {
		return argv
	}
	sort.Strings(keys)
	prefixed := make([]string, 0, 1+2*len(unset)+len(keys)+len(argv))
	prefixed = append(prefixed, "env")
	for _, key := range unset {
		prefixed = append(prefixed, "-u", key)
	}
	for _, k := range keys {
		v := strings.ReplaceAll(env[k], "{{state_dir}}", profile.StateContainerPath)
		prefixed = append(prefixed, k+"="+v)
	}
	return append(prefixed, argv...)
}
