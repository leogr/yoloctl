package features

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/browserbridge"
)

// AgentObserveProgram is the reporter: one static program in the box's
// read-only program set (browserbridge.Mount), which every box mounts. Each
// observe feature links only its own entry points to it; the name a link is
// called by selects the mode. The image runs nothing and needs no interpreter.
const AgentObserveProgram = "/opt/yoloctl/box-programs/agent-observe"

const agentPromptHook = "/usr/local/libexec/yoloctl/agent-prompt"

// teamFactsHook is the team file reminder: the yolo-team program in the box's
// program set, run synchronously on SessionStart (any source resets the
// conversation's memory) and UserPromptSubmit (its JSON output adds the
// reminder). It is inert unless the launch selected a manager or coordinator
// through YOLOCTL_TEAM_SELECTOR, so retained boxes and other roles see nothing.
func teamFactsHook(agent string) string {
	return browserbridge.Mount + "/" + browserbridge.TeamToolName + " facts --hook " + agent
}

// teamFactsEvents are the events the reminder registers for Claude and Codex.
var teamFactsEvents = []string{"SessionStart", "UserPromptSubmit"}

// Claude Code runs the reporter from an image-level managed-settings
// drop-in, never through the shared account leaf: as its status line (model,
// effort, context and version, after each assistant message and at start or
// resume) and as async hooks (conversation identity, plus model on a startup
// and effort on each Stop, plus working, idle and attention states, and the
// question and permission correlation). The reporter is inert unless the
// controller passed a launch generation.
const (
	agentObserveHook       = "/usr/local/libexec/yoloctl/agent-observe"
	agentObserveStatusLine = "/usr/local/libexec/yoloctl/agent-statusline"
	agentObserveSettings   = "/etc/claude-code/managed-settings.d/40-yoloctl-agent.json"
)

// Codex runs the same writer from System-layer hooks in /etc/codex/config.toml,
// which Codex loads as managed hooks with no per-hook trust prompt. The account's
// own ~/.codex/config.toml and hooks.json are never touched. The launcher is
// separate because the name selects the mode.
const (
	agentObserveCodexHook   = "/usr/local/libexec/yoloctl/agent-observe-codex"
	agentObserveCodexConfig = "/etc/codex/config.toml"
	// AgentObserveCodexQuery is the controller's refresh read of a Codex box:
	// `agent-observe-codex-query GEN THREAD [TURN]`, run through the confined exec.
	AgentObserveCodexQuery = "/usr/local/libexec/yoloctl/agent-observe-codex-query"
)

// agy has no system settings layer: its status line is the account's own
// (~/.gemini/antigravity-cli/settings.json). This feature installs only the
// link that statusLine names; the agy launcher seeds it in
// a new account's settings, and `yoloctl account observe` adds it to an
// existing one, keeping the command it replaces to run after recording.
const AgentObserveAgyStatusLine = "/usr/local/libexec/yoloctl/agent-statusline-agy"

func agentObserveAgyInstallDockerfile() string {
	return agentObserveLinks(nil, []string{AgentObserveAgyStatusLine}, "")
}

// agentObserveCodexEvents are the Codex hooks the contract keeps: identity,
// model, working and idle, permission waits and the tokens used per model
// request. Codex runs an async SessionEnd hook synchronously, so that one is
// bounded instead.
var agentObserveCodexEvents = []string{"SessionStart", "Stop", "SessionEnd", "SubagentStart", "UserPromptSubmit", "PostModelRequest", "PermissionRequest"}

// agentObserveCodexTOML is the System-layer config: only the [hooks] table
// (Codex config/src/hook_config.rs), no feature flags or model keys.
func agentObserveCodexTOML() string {
	var b strings.Builder
	b.WriteString("# yolo.agent.observe-codex: session and model reports for this launch.\n")
	for _, event := range agentObserveCodexEvents {
		fmt.Fprintf(&b, "\n[[hooks.%s]]\n[[hooks.%s.hooks]]\ntype = \"command\"\ncommand = %q\n", event, event, agentObserveCodexHook)
		if event == "SessionEnd" {
			b.WriteString("timeout = 2\n")
		} else {
			b.WriteString("async = true\n")
		}
		if event == "SessionStart" {
			fmt.Fprintf(&b, "[[hooks.SessionStart.hooks]]\ntype = \"command\"\ncommand = %q\n", agentPromptHook)
		}
		if slices.Contains(teamFactsEvents, event) {
			fmt.Fprintf(&b, "[[hooks.%s.hooks]]\ntype = \"command\"\ncommand = %q\n", event, teamFactsHook("codex"))
		}
	}
	return b.String()
}

func agentObserveCodexInstallDockerfile() string {
	return agentObserveLinks([]string{"/etc/codex"}, []string{agentObserveCodexHook, AgentObserveCodexQuery, agentPromptHook},
		fmt.Sprintf("cat > %s <<'AGENT_OBSERVE_CODEX'\n%sAGENT_OBSERVE_CODEX", agentObserveCodexConfig, agentObserveCodexTOML()))
}

// agentObserveEvents are the hooks the contract keeps. Stop fires for the
// main agent only; subagent-tagged events never update box values.
var agentObserveEvents = []string{"SessionStart", "SessionEnd", "PostModelSwitch", "Stop", "UserPromptSubmit", "Notification", "StopFailure"}

// agentObserveQuestionEvents correlate a question with its permission notice:
// a permission request, and the end of an AskUserQuestion tool use.
var (
	agentObservePermissionEvent = "PermissionRequest"
	agentObserveQuestionEnd     = []string{"PermissionDenied", "PostToolUse", "PostToolUseFailure"}
)

const agentObserveQuestionMatcher = "^AskUserQuestion$"

// agentObserveSettingsJSON is the drop-in. The managed statusLine wins over
// the user's own, which the reporter then runs itself (D2). Report hooks are async, so
// Claude neither waits for nor times them out; the reporter bounds itself (a
// 0.5 s lock wait, one append). The status line has no refreshInterval: it
// runs only on Claude's own triggers.
func agentObserveSettingsJSON() string {
	type command struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Async   bool   `json:"async,omitempty"`
	}
	type matcher struct {
		Hooks   []command `json:"hooks"`
		Matcher string    `json:"matcher,omitempty"`
	}
	hook := []command{{Type: "command", Command: agentObserveHook, Async: true}}
	hooks := map[string][]matcher{}
	for _, event := range agentObserveEvents {
		hooks[event] = []matcher{{Hooks: hook}}
	}
	facts := command{Type: "command", Command: teamFactsHook("claude")}
	hooks["SessionStart"] = []matcher{{Hooks: []command{
		hook[0], {Type: "command", Command: agentPromptHook}, facts,
	}}}
	hooks["UserPromptSubmit"] = []matcher{{Hooks: []command{hook[0], facts}}}
	hooks[agentObservePermissionEvent] = []matcher{{Hooks: hook}}
	for _, event := range agentObserveQuestionEnd {
		hooks[event] = []matcher{{Hooks: hook, Matcher: agentObserveQuestionMatcher}}
	}
	settings, err := json.Marshal(map[string]any{
		"statusLine": command{Type: "command", Command: agentObserveStatusLine},
		"hooks":      hooks,
	})
	if err != nil {
		panic(err)
	}
	return string(settings)
}

// agentObserveLinks installs one observe feature: its directories, a link to
// the reporter for each of its own entry points, and the files in tail.
func agentObserveLinks(dirs []string, links []string, tail string) string {
	var b strings.Builder
	for _, link := range links {
		fmt.Fprintf(&b, "ln -sfn %s %s\n", AgentObserveProgram, link)
	}
	return fmt.Sprintf(`RUN <<'AGENT_OBSERVE_INSTALL'
#!/bin/sh
set -eu
install -d %s
%s%s
AGENT_OBSERVE_INSTALL`, strings.Join(append([]string{"/usr/local/libexec/yoloctl"}, dirs...), " "), b.String(), tail)
}

func agentObserveInstallDockerfile() string {
	return agentObserveLinks([]string{"/etc/claude-code/managed-settings.d"}, []string{agentObserveHook, agentObserveStatusLine, agentPromptHook},
		fmt.Sprintf("printf '%%s\\n' '%s' > %s", agentObserveSettingsJSON(), agentObserveSettings))
}
