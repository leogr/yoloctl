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

func codexResumeEligible(ctx context.Context, cfg *agentbox.Config, newSession bool, thread string) bool {
	owner, _ := ctx.Value(newSessionListenerOwnerKey{}).(string)
	return agentprofile.BuiltinAIRCResume(cfg.Agent) && !cfg.Privileged && !newSession && owner != cfg.Name &&
		agentsession.ValidID(thread) && cfg.Env["YOLOCTL_CODEX_AIRC_AUTOSTART"].Literal != "0"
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
func planCodexResumeListener(ctx context.Context, c *container.Client, cfg *agentbox.Config, run session.RunIdentity, newSession bool, thread string) *session.CodexResumeListener {
	if !codexResumeEligible(ctx, cfg, newSession, thread) || !run.Valid() {
		return nil
	}
	// VerifyChatServerStart has refreshed the native room projection. An
	// unenrolled box has no projected account and needs no listener checks.
	account, err := agentbox.ChatParticipantAccount(cfg)
	if err != nil {
		cliWarn(logging.Chat, "Codex chat listener for %s: %v; inspect the box's chat enrollment", cfg.Name, err)
	}
	if account == "" {
		return nil
	}
	wake, valid := codexResumeWake(cfg)
	if !valid {
		cliWarn(logging.Chat, "Codex chat listener for %s: set AIRC_DELIVERY_WAKE to mentions, messages or all in the box declaration", cfg.Name)
		return nil
	}
	details, err := c.Inspect(ctx, cfg.Name)
	if err != nil || runIdentityOf(details) != run {
		cliWarn(logging.Chat, "Codex chat listener for %s: could not verify the selected running container; check airc status space in the attached box", cfg.Name)
		return nil
	}
	if agentbox.ClassifyRuntime(details).Mode != agentbox.RuntimeModeConfined {
		return nil
	}
	if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
		cliWarn(logging.Chat, "Codex chat listener for %s: %v; inspect the box's chat enrollment", cfg.Name, err)
		return nil
	}
	if verified, err := agentbox.ChatParticipantAccount(cfg); err != nil || verified != account {
		return nil
	}
	available, err := agentbox.CodexResumeListenerAvailable(details)
	var damage browserbridge.DamagedCurrentSet
	switch {
	case errors.As(err, &damage):
		cliWarn(logging.Chat, "%s", agentbox.ProgramSetDamage{Space: cfg.Space, Cause: damage})
	case err != nil:
		cliWarn(logging.Chat, "Codex chat listener for %s: %v; check airc status space and follow the installed Codex listener recipe", cfg.Name, err)
	case available:
		_, state := agentbox.ChatClientPaths(cfg)
		return &session.CodexResumeListener{Thread: thread, Wake: wake, Account: account, StateDir: state}
	default:
		if damage := damagedProgramSetFn(cfg.Space); damage != nil {
			cliWarn(logging.Chat, "%s", damage)
		} else {
			cliWarn(logging.Chat, "Codex chat listener for %s: the box has an older program set. Run yoloctl box recreate %s --space %s to use automatic listening. Recreation removes files stored only in the container", cfg.Name, cfg.Name, cfg.Space)
		}
	}
	return nil
}
