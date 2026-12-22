#!/usr/bin/env bash
# Isolated OpenCode image, policy and account smoke. No provider credentials are
# needed for the default path. SMOKE_OPENCODE_OPENAI_API_KEY opts into a real API/tool
# request; it is delivered as an account secret and never printed.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
smoke_init
BOX=smoke-opencode
ACCOUNT=smoke-opencode

cleanup() {
	set +e
	if [[ "${SMOKE_PRESERVE_SPACE:-0}" != 1 ]]; then
		smoke_destroy_space
		smoke_remove_owned_root
	fi
}
trap cleanup EXIT
smoke_ensure_space
smoke_destroy_box "$BOX"
smoke_destroy_account "$ACCOUNT"
"$YOLOCTL" account create "$ACCOUNT" --space "$SMOKE_SPACE"

smoke_info "checking the OpenCode 2 file import and status refusals"
fixture="${SMOKE_ROOT}/auth.json"
printf '%s\n' '{}' >"$fixture"
expect_file_refusal() {
    local output
    if output=$("$YOLOCTL" account auth "$1" "$ACCOUNT" opencode --space "$SMOKE_SPACE" "${@:2}" 2>&1); then
        smoke_fail "OpenCode account auth $1 unexpectedly accepted"
    fi
    [[ "$output" == *"OpenCode 2 stores sign-ins in its database. Sign in inside OpenCode or save a supported API key as an account secret."* ]] ||
        smoke_fail "OpenCode account auth $1 did not give the database sign-in advice"
}
expect_file_refusal import --file "$fixture"
expect_file_refusal status
printf '%s' 'synthetic-first' | "$YOLOCTL" account secret set "$ACCOUNT" OPENAI_API_KEY --space "$SMOKE_SPACE"

smoke_info "building OpenCode latest and checking auth delivery and search tools"
"$YOLOCTL" box create "$BOX" --space "$SMOKE_SPACE" --agent opencode --account "$ACCOUNT" \
	--workdir-mode ephemeral --features yolo.space.operator --no-attach --no-autoupdate
in_box() { "$YOLOCTL" box exec "$BOX" --space "$SMOKE_SPACE" -- "$@"; }
in_opencode() {
 in_box env XDG_DATA_HOME=/home/sandbox/.local/share \
  XDG_CONFIG_HOME=/home/sandbox/.local/share/opencode/config \
  XDG_CACHE_HOME=/home/sandbox/.local/share/opencode/cache \
  XDG_STATE_HOME=/home/sandbox/.local/share/opencode/state \
  NPM_CONFIG_CACHE=/home/sandbox/.local/share/opencode/cache/npm \
  OPENCODE_DISABLE_AUTOUPDATE=true OPENCODE_DISABLE_MODELS_FETCH=true \
  OPENCODE_CONFIG_CONTENT='{"share":"disabled"}' \
  NO_PROXY=localhost,127.0.0.1,::1 opencode "$@"
}
version="$(in_box opencode --version)"
smoke_info "installed $version"
in_box rg --version
in_opencode auth --standalone list >/dev/null
in_box node -e '
const fs = require("node:fs");
const assert = require("node:assert/strict");
const pkg = JSON.parse(fs.readFileSync("/opt/yoloctl/npm/lib/node_modules/@opencode/cli/package.json"));
assert.equal(pkg.name, "@opencode/cli");
assert.match(pkg.version, /^2\./);
assert.equal(process.argv[1], "opencode v" + pkg.version);
if (process.env.OPENAI_API_KEY !== "synthetic-first") process.exit(1);
' "$version"
diff_output="$("$YOLOCTL" box diff "$BOX" --space "$SMOKE_SPACE")"
[[ "$diff_output" == "PLAN: no changes" ]] || smoke_fail "OpenCode box has drift: $diff_output"

smoke_info "checking OpenCode 2 plugin loading, shell execution, operator skills and saved sessions"
in_box node --input-type=module <"$(dirname "${BASH_SOURCE[0]}")/opencode-runtime.mjs"

smoke_info "checking the saved OpenCode request and fresh holder inputs"
# The local provider exists only in this account. The installed model list
# can supply a source and version, but cannot map this fixture's model.
check_opencode_launch() {
	"$YOLOCTL" box inspect "$BOX" --space "$SMOKE_SPACE" --json | python3 -c '
import json, sys
selection = json.load(sys.stdin)["model_resolution"]
requested = (selection.get("requested_model"), selection.get("requested_effort"))
assert requested == (("yolo-smoke/smoke-model", "high") if sys.argv[1] == "saved" else (None, None))
launch = selection["launch"]
assert (launch["model"], launch["effort"]) == ("yolo-smoke/smoke-model", "high")
assert "Model yolo-smoke/smoke-model is not mapped." in launch["reason"]
assert "Effort high is not mapped." in launch["reason"]
if launch["source"] == "OpenCode":
    assert "opencode v" + launch["version"] == sys.argv[2]
else:
    assert launch["source"] == "opencode config" and "version" not in launch
assert selection["launch_policy"] == "new"
print(launch["source"])
' "$1" "$version"
}
"$YOLOCTL" box set "$BOX" --space "$SMOKE_SPACE" --model yolo-smoke/smoke-model --effort high
"$YOLOCTL" box restart "$BOX" --space "$SMOKE_SPACE" --agent-session=new --no-attach --no-autoupdate
saved_source="$(check_opencode_launch saved)"
"$YOLOCTL" box set "$BOX" --space "$SMOKE_SPACE" --model= --effort=
cleared_source="$(check_opencode_launch cleared)"
[[ "$saved_source" == "$cleared_source" ]]

smoke_info "checking native executable attribution and HTTPS endpoints"
in_box env BUN_BE_BUN=1 opencode -e '
const fs = require("node:fs");
if (fs.realpathSync(process.execPath) !== "/opt/yoloctl/npm/lib/node_modules/@opencode/cli/bin/opencode.exe") process.exit(1);
'
hosts=(opencode.ai api.anthropic.com api.openai.com auth.openai.com chatgpt.com generativelanguage.googleapis.com openrouter.ai)
for host in "${hosts[@]}"; do
 smoke_info "probing HTTPS ${host}"
 status="$(in_box env BUN_BE_BUN=1 opencode -e '
const res = await fetch("https://" + process.argv[1] + "/", {signal: AbortSignal.timeout(15000), redirect: "manual"});
console.log(res.status);
await res.body?.cancel();
' "$host")"
 smoke_check_https_status "$host" "$status"
done
in_box env BUN_BE_BUN=1 opencode -e '
const res = await fetch("https://registry.npmjs.org/@opencode%2Fcli", {signal: AbortSignal.timeout(15000)});
if (!res.ok || (await res.json()).name !== "@opencode/cli") process.exit(1);
'
denied_hosts=(generativelanguage.googleapis.com registry.npmjs.org)
for host in "${denied_hosts[@]}"; do
if in_box curl -sS --max-time 5 -o /dev/null "https://$host/" 2>/dev/null; then
 smoke_fail "curl borrowed OpenCode egress"
fi
if in_box node -e '
const https = require("node:https");
const req = https.get("https://" + process.argv[1] + "/", res => {res.resume()});
req.setTimeout(5000, () => req.destroy(new Error("timeout")));
req.on("error", () => {process.exitCode = 1});
' "$host" 2>/dev/null; then
 smoke_fail "Node borrowed OpenCode egress"
fi
done
# Each program must be refused on at least one of the hosts it tried.
opencode_denied() {
 local host
 for host in "${denied_hosts[@]}"; do
  smoke_denied_egress "$log_output" opencode "/usr/bin/$1" "$host" && return 0
 done
 return 1
}
for _attempt in {1..10}; do
 log_output="$("$YOLOCTL" box logs "$BOX" --space "$SMOKE_SPACE" 2>&1)"
 if opencode_denied curl && opencode_denied node; then
  break
 fi
 sleep 1
done
for binary in curl node; do
 opencode_denied "$binary" ||
  smoke_fail "missing attributed OpenCode egress denial for $binary"
done
smoke_require_allowed_egress "$log_output" opencode \
 /opt/yoloctl/npm/lib/node_modules/@opencode/cli/bin/opencode.exe "${hosts[@]}" registry.npmjs.org

smoke_info "checking the running account and create-time secret replacement"
expect_file_refusal import --file "$fixture"
expect_file_refusal status
printf '%s' 'synthetic-replacement' | "$YOLOCTL" account secret set "$ACCOUNT" OPENAI_API_KEY --space "$SMOKE_SPACE"
in_box node -e '
const fs = require("node:fs");
fs.mkdirSync("/home/sandbox/.local/share/opencode/history", {recursive:true});
fs.writeFileSync("/home/sandbox/.local/share/opencode/history/yoloctl-smoke", "persistent-history");
'
"$YOLOCTL" box restart "$BOX" --space "$SMOKE_SPACE" --no-attach --no-autoupdate
in_box node -e 'if (process.env.OPENAI_API_KEY !== "synthetic-first") process.exit(1)'
"$YOLOCTL" box recreate "$BOX" --space "$SMOKE_SPACE" --force --no-attach --no-autoupdate
in_box node -e 'if (process.env.OPENAI_API_KEY !== "synthetic-replacement") process.exit(1)'
assert_native_state() {
	in_box node -e '
const fs = require("node:fs");
const assert = require("node:assert/strict");
assert.equal(fs.readFileSync("/home/sandbox/.local/share/opencode/history/yoloctl-smoke", "utf8"), "persistent-history");
assert.ok(fs.statSync("/home/sandbox/.local/share/opencode/opencode.db").size > 0);
assert.ok(fs.readFileSync("/home/sandbox/.local/share/opencode/yoloctl-smoke-session", "utf8").startsWith("ses_"));
'
}
assert_native_state

smoke_info "checking OpenCode state across isolated VM replacement"
"$YOLOCTL" space recreate "$SMOKE_SPACE" --force
"$YOLOCTL" box start "$BOX" --space "$SMOKE_SPACE" --no-attach --no-autoupdate
assert_native_state
in_box node --input-type=module <"$(dirname "${BASH_SOURCE[0]}")/opencode-runtime.mjs"

if [[ -n "${SMOKE_OPENCODE_OPENAI_API_KEY:-}" ]]; then
	smoke_info "running the opted-in OpenAI API and shell-tool request"
	"$YOLOCTL" account secret set "$ACCOUNT" OPENAI_API_KEY --space "$SMOKE_SPACE" --from-env=SMOKE_OPENCODE_OPENAI_API_KEY
	"$YOLOCTL" box recreate "$BOX" --space "$SMOKE_SPACE" --force --no-attach --no-autoupdate
	: "${SMOKE_OPENCODE_MODEL:?set SMOKE_OPENCODE_MODEL to an OpenAI model available to your test key}"
	in_opencode run --standalone --auto --format json --model "openai/$SMOKE_OPENCODE_MODEL" 'Use the shell tool to execute: printf opencode-live-ok > /workdir/opencode-live-smoke. Then stop.' \
		>"${SMOKE_ROOT}/opencode-response.json"
	in_box grep -qx 'opencode-live-ok' /workdir/opencode-live-smoke
else
	smoke_info "SKIP: real provider request (set SMOKE_OPENCODE_OPENAI_API_KEY and SMOKE_OPENCODE_MODEL); OAuth and interactive TUI need manual validation"
fi
smoke_info "PASS: OpenCode image, endpoint policy, plugin SDK and hook, secret delivery, local tool/skill fixture and native-state persistence"
