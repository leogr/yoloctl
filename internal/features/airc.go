package features

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/managedchat"
)

// ManagedAIRCStateDir is the box-local AIRC client store of an enrolled box:
// its named worker, socket, local history and delivery state. The controller
// names it when it connects or disconnects the box's client, and the image
// launcher names it for every airc command the box runs, so both reach the
// same worker whatever XDG_STATE_HOME an agent sets for itself. It lives on
// the box data mount and survives ordinary recreation.
const ManagedAIRCStateDir = managedchat.ClientDataMount

// AgentNewSessionListener is the confined probe for the enrolled listener.
const AgentNewSessionListener = "/usr/local/libexec/yoloctl/agent-clear-listener"

// The launcher comes first on the image PATH; the pinned client stays at
// aircBinary, where the controller calls it by its absolute path.
const (
	aircBinary      = "/usr/local/bin/airc"
	aircLauncherDir = "/usr/local/lib/airc/bin"
)

// aircLauncherScript runs binary with --state-dir ManagedAIRCStateDir in a box
// enrolled as a chat member, unless the caller chose a store itself. It reads
// only the arguments before the first literal --, as the client does, and
// passes every argument through unchanged, so a receiver's own arguments are
// never inspected. Elsewhere it runs binary as called.
func aircLauncherScript(binary string) string {
	return fmt.Sprintf(`#!/bin/sh
# yoloctl: in a box enrolled in managed chat every airc command uses the
# box-local client store, whatever XDG_STATE_HOME the agent sets.
case "${YOLOCTL_CHAT_CONFIG-}" in
    '%[1]s') state='%[3]s' ;;
    '%[4]s') state='%[5]s' ;;
    *) exec '%[2]s' "$@" ;;
esac

    for arg do
        case $arg in
            --) break ;;
            --state-dir|--state-dir=*) exec '%[2]s' "$@" ;;
        esac
    done
exec '%[2]s' --state-dir "$state" "$@"
`, managedchat.MemberDataMount+"/client.toml", binary, ManagedAIRCStateDir, managedchat.IdentityMount+"/client.toml", managedchat.LegacyClientState)
}

// selectedAIRCLauncherScript keeps a managed client on the store selected by
// the read-only credential mount. One invocation resolves it once. Adapters
// can query the selection and then hold it for a subscriber's lifetime.
// Without a membership, a call that starts with an option (--version, or
// --config FILE for a client of the person's own) runs as called.
func selectedAIRCLauncherScript(binary string) string {
	return fmt.Sprintf(`#!/bin/sh
explicit_state=
for arg do
    case $arg in
        --) break ;;
        --state-dir|--state-dir=*) explicit_state=yes; break ;;
    esac
done

config=${YOLOCTL_CHAT_CONFIG-}
state=
case "$config" in
    '%[1]s')
        route='%[5]s'
        if [ -r "$config" ] && [ -r "$route" ]; then
            {
                IFS= read -r space && IFS= read -r server
            } < "$route" && case "$space" in
                ''|*[!A-Za-z0-9_.-]*) ;;
                *) case "$server" in
                    '') export AIRC_UPLOAD_BACKEND=vm-service AIRC_UPLOAD_SPACE="$space"
                        unset AIRC_UPLOAD_SERVER_BOX ;;
                esac ;;
            esac
        fi
        if [ -n "$explicit_state" ]; then exec '%[2]s' "$@"; fi
        if [ -r "$config" ] && IFS= read -r selection < '%[3]s'; then
            case "$selection" in
                root) state='%[4]s' ;;
                .*) case "$selection" in
                    *[!A-Za-z0-9._-]*|.*.*) ;;
                    *) if [ "${#selection}" -eq 23 ]; then state='%[4]s'/"$selection"; fi ;;
                esac ;;
            esac
        fi
        ;;
    *) if [ "${1-}" != --managed-state-dir ]; then exec '%[2]s' "$@"; fi ;;
esac

if [ ! -r "$config" ]; then
    case "${1-}" in --managed-state-dir) ;; -*) exec '%[2]s' "$@" ;; esac
fi
if [ -z "${state-}" ]; then
    printf '%%s\n' '! This box has no current managed chat configuration. Enroll the box before connecting its space client. For a client of your own, add --state-dir DIR.' >&2
    exit 1
fi
if [ "$#" -eq 1 ] && [ "$1" = --managed-state-dir ]; then
    printf '%%s\n' "$state"
    exit 0
fi
exec '%[2]s' --state-dir "$state" "$@"
`, managedchat.MemberDataMount+"/client.toml", binary, managedchat.MemberDataMount+"/"+managedchat.ClientStoreFile,
		ManagedAIRCStateDir, managedchat.MemberDataMount+"/"+managedchat.ClientUploadRoute)
}

// Claude Code loads the upstream delivery plugin through an image-level
// managed-settings drop-in, never through the shared account leaf. Its monitor
// stays idle until the managed `space` client is connected.
const (
	aircClaudePlugin   = "/usr/local/share/airc/claude-plugin"
	aircClaudeSettings = "/etc/claude-code/managed-settings.d/50-airc-delivery.json"
)

func aircClaudeSettingsJSON() string {
	settings, err := json.Marshal(map[string]map[string]string{"env": {
		"CLAUDE_CODE_PLUGIN_DIRS": aircClaudePlugin,
		"AIRC_DELIVERY_SESSION":   "space",
	}})
	if err != nil {
		panic(err)
	}
	return string(settings)
}

// The pinned monitor ignores its positional argument. Give it only the
// non-secret session ID so the recipe can read the binding from the monitor's
// argv without reading another process's environment.
const aircClaudeMonitorsJSON = `[{"name":"airc-delivery","command":"\"${CLAUDE_PLUGIN_ROOT}\"/scripts/airc-delivery \"$CLAUDE_CODE_SESSION_ID\"","description":"AIRC chat delivery"}]`

func aircInstallDockerfile() string {
	return aircInstallRecipe(aircLauncherScript(aircBinary), openCodeDeliveryInstallDockerfile())
}

func aircInstallRecipe(launcher, openCode string) string {
	manifest := aircrelease.Pinned()
	amd64, arm64 := manifest.Assets["amd64"], manifest.Assets["arm64"]
	// The archive holds static bin/{airc,aircd,airc-codex}, LICENSE,
	// skills/airc and integrations/claude-plugin. The shebang makes BuildKit
	// execute a script file.
	install := fmt.Sprintf(`RUN <<'AIRC_INSTALL'
#!/bin/sh
set -eu
if [ "$(cat /usr/local/share/airc/revision 2>/dev/null)" != '%s' ]; then
    case "$(uname -m)" in
        x86_64) AIRC_URL='%s' AIRC_SHA256='%s' ;;
        aarch64) AIRC_URL='%s' AIRC_SHA256='%s' ;;
        *) echo "AIRC release has no archive for $(uname -m)" >&2; exit 1 ;;
    esac
    mkdir -p /tmp/yoloctl-airc/release /usr/local/share/airc
    curl -fsSL --proto '=https' --tlsv1.2 "$AIRC_URL" -o /tmp/yoloctl-airc/release.tar.gz
    printf '%%s  %%s\n' "$AIRC_SHA256" /tmp/yoloctl-airc/release.tar.gz | sha256sum -c -
    tar -xzf /tmp/yoloctl-airc/release.tar.gz --no-same-owner -C /tmp/yoloctl-airc/release
    install -m 0755 /tmp/yoloctl-airc/release/bin/airc /tmp/yoloctl-airc/release/bin/aircd /tmp/yoloctl-airc/release/bin/airc-codex /usr/local/bin/
    rm -rf /usr/local/share/airc/skill
    cp -R /tmp/yoloctl-airc/release/skills/airc /usr/local/share/airc/skill
    rm -rf %s
    cp -R /tmp/yoloctl-airc/release/integrations/claude-plugin %s
    test -x %s/scripts/airc-delivery
    install -m 0644 /tmp/yoloctl-airc/release/LICENSE /usr/local/share/airc/LICENSE
    install -d /etc/codex/skills /etc/claude-code/.claude/skills /etc/claude-code/managed-settings.d
    printf '%%s\n' '%s' > %s
    install -d -o sandbox -g sandbox /home/sandbox/.agents /home/sandbox/.agents/skills
    ln -sfn /usr/local/share/airc/skill /etc/codex/skills/airc
    ln -sfn /usr/local/share/airc/skill /etc/claude-code/.claude/skills/airc
    ln -sfn /usr/local/share/airc/skill /home/sandbox/.agents/skills/airc
    printf '%%s\n' '%s' > /usr/local/share/airc/revision
    rm -rf /tmp/yoloctl-airc
fi
# The launcher is installed on every base, also one that already holds the
# pinned release.
install -d -m 0755 %s
base64 -d > %s/airc <<'AIRC_LAUNCHER'
%sAIRC_LAUNCHER
chmod 0755 %s/airc
printf '%%s\n' '%s' > %s/monitors/monitors.json
AIRC_INSTALL
ENV PATH=%s:$PATH`, manifest.Revision, amd64.URL, amd64.SHA256, arm64.URL, arm64.SHA256,
		aircClaudePlugin, aircClaudePlugin, aircClaudePlugin, aircClaudeSettingsJSON(), aircClaudeSettings,
		manifest.Revision, aircLauncherDir, aircLauncherDir, aircBase64Lines([]byte(launcher)), aircLauncherDir,
		aircClaudeMonitorsJSON, aircClaudePlugin, aircLauncherDir)
	return install + "\n" + openCode + "\n" + agentObserveLinks(nil, []string{AgentNewSessionListener}, "")
}

// aircBase64Lines wraps embedded file bytes for a Dockerfile heredoc.
func aircBase64Lines(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(encoded) > 0 {
		n := min(76, len(encoded))
		b.WriteString(encoded[:n])
		b.WriteByte('\n')
		encoded = encoded[n:]
	}
	return b.String()
}
