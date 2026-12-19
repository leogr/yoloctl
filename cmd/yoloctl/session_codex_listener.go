package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/session"
)

// Native projection and mounted program reads at holder startup.
var (
	listenerIdentityFn       = agentbox.ChatParticipantIdentity
	listenerAccountFn        = agentbox.ChatParticipantAccount
	verifyListenerRuntimeFn  = agentbox.VerifyChatRuntime
	codexListenerAvailableFn = agentbox.CodexResumeListenerAvailable
)

func codexResumeEligible(ctx context.Context, cfg *agentbox.Config, newSession bool, thread string) bool {
	owner, _ := ctx.Value(newSessionListenerOwnerKey{}).(string)
	return codexTrackedResume(cfg, newSession, thread) && owner != cfg.Name &&
		cfg.Env["YOLOCTL_CODEX_AIRC_AUTOSTART"].Literal != "0"
}

func codexTrackedResume(cfg *agentbox.Config, newSession bool, thread string) bool {
	return agentprofile.BuiltinAIRCResume(agentprofile.AdapterOf(cfg.Agent)) && !cfg.Privileged && !newSession && agentsession.ValidID(thread)
}

func codexResumeWake(cfg *agentbox.Config) (string, bool) {
	wake, present := cfg.Env[aircDeliveryWakeEnv]
	if !present {
		return chatWakeForRole(cfg.Role), true
	}
	switch wake.Literal {
	case "mentions", "messages", "all":
		return wake.Literal, true
	default:
		return "", false
	}
}

// planCodexResumeListener runs under the same controller locks as the
// tracked launch. The holder receives only the exact requested resume ID and
// the client selected by the declaration and its verified live binds.
func planCodexResumeListener(ctx context.Context, cfg *agentbox.Config, details *container.Details, newSession bool, thread string) (*session.CodexResumeListener, error) {
	if !codexResumeEligible(ctx, cfg, newSession, thread) {
		return nil, nil
	}
	// VerifyChatServerStart has refreshed the native room projection. An
	// unenrolled box has no projected account and needs no listener checks.
	account, err := listenerAccountFn(cfg)
	if err != nil {
		cliWarn(logging.Chat, "Box %s: Codex listener setup was skipped. %v", cfg.Name, err)
	}
	if account == "" {
		return nil, nil
	}
	if !runIdentityOf(details).Valid() {
		return nil, &container.RunUnknown{Box: cfg.Name, Next: "the session start"}
	}
	wake, valid := codexResumeWake(cfg)
	if !valid {
		cliWarn(logging.Chat, "Codex chat listener for %s: set AIRC_DELIVERY_WAKE to mentions, messages or all in the box declaration", cfg.Name)
		return nil, nil
	}
	if agentbox.ClassifyRuntime(details).Mode != agentbox.RuntimeModeConfined {
		return nil, nil
	}
	if err := verifyListenerRuntimeFn(cfg, details); err != nil {
		cliWarn(logging.Chat, "Box %s: Codex listener setup was skipped. %v", cfg.Name, err)
		return nil, nil
	}
	if verified, err := listenerAccountFn(cfg); err != nil {
		cliWarn(logging.Chat, "Box %s: Codex listener setup was skipped. %v", cfg.Name, err)
		return nil, nil
	} else if verified != account {
		cliWarn(logging.Chat, "Box %s: Codex listener setup was skipped. The projected chat account changed.", cfg.Name)
		return nil, nil
	}
	available, err := codexListenerAvailableFn(details)
	var damage browserbridge.DamagedCurrentSet
	switch {
	case errors.As(err, &damage):
		cliWarn(logging.Chat, "%s", agentbox.ProgramSetDamage{Space: cfg.Space, Cause: damage})
	case err != nil:
		cliWarn(logging.Chat, "Box %s: Codex listener setup was skipped. %v", cfg.Name, err)
	case available:
		_, state := agentbox.ChatClientPaths(cfg)
		return &session.CodexResumeListener{Thread: thread, Wake: wake, Account: account, StateDir: state}, nil
	default:
		if damage := damagedProgramSetFn(cfg.Space); damage != nil {
			cliWarn(logging.Chat, "%s", damage)
		} else {
			cliWarn(logging.Chat, "Codex chat listener for %s: the box has an older program set. Run yoloctl box recreate %s --space %s to use automatic listening. Recreation removes files stored only in the container", cfg.Name, cfg.Name, cfg.Space)
		}
	}
	return nil, nil
}
