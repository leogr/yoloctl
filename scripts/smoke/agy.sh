#!/usr/bin/env bash
# Isolated native installer/policy/account smoke. Optional OAuth file enables
# real personal-account acceptance; credentials are never printed.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
smoke_init
BOX=smoke-agy
ACCOUNT=smoke-agy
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
fixture="${SMOKE_ROOT}/agy-oauth-token"
printf '%s\n' '{"auth_method":"consumer","token":{"access_token":"synthetic-agy","token_type":"Bearer","refresh_token":"synthetic-agy","expiry":"2099-01-01T00:00:00Z"}}' >"$fixture"
chmod 0600 "$fixture"
"$YOLOCTL" account auth import "$ACCOUNT" agy --space "$SMOKE_SPACE" --file "$fixture"
printf '%s' 'synthetic-key' | "$YOLOCTL" account secret set "$ACCOUNT" GEMINI_API_KEY --space "$SMOKE_SPACE"

smoke_info "building latest native agy and inspecting managed version metadata"
"$YOLOCTL" box create "$BOX" --space "$SMOKE_SPACE" --agent agy --account "$ACCOUNT" \
	--features yolo.space.operator --workdir-mode ephemeral --no-attach --no-autoupdate
in_box() { "$YOLOCTL" box exec "$BOX" --space "$SMOKE_SPACE" -- "$@"; }
version="$(in_box agy --version)"
"$YOLOCTL" agent update agy --space "$SMOKE_SPACE" --agentbox "$BOX" --force
version="$(in_box agy --version)"
in_box python3 -c '
import json, os, pathlib, sys
p = pathlib.Path("/home/sandbox/.local/share/yoloctl/agy/agy.json")
assert json.loads(p.read_text())["version"] == sys.argv[1]
assert os.environ["GEMINI_API_KEY"] == "synthetic-key"
' "$version"
"$YOLOCTL" agent status --space "$SMOKE_SPACE" --no-check-latest --json >"${SMOKE_ROOT}/agy-status.json"
python3 - "$version" "${SMOKE_ROOT}/agy-status.json" <<'PY'
import json, sys
rows = json.load(open(sys.argv[2]))
assert any(r["agent"] == "agy" and r["installed_version"] == sys.argv[1] for r in rows)
PY

smoke_info "checking launcher defaults and read-only operator guidance before native startup"
# Temporarily replace the native executable in this disposable box. Observe
# setup before native agy can rewrite its settings, then restore its binary.
# The session of this box has already started agy, so its account has settings.
# The launcher gets an empty home of its own.
in_box python3 -I -c '
import json, os, pathlib, shutil, subprocess, tempfile
native = pathlib.Path("/home/sandbox/.local/share/yoloctl/agy/agy")
temp = pathlib.Path(tempfile.mkdtemp(prefix=".launch-fixture-", dir=native.parent))
saved = temp / "agy"
native.rename(saved)
try:
    # A Python stand-in observes the arguments, inherited environment and
    # cwd at exec. The launcher keeps the native program’s exit code.
    native.write_text("""#!/usr/bin/python3 -I
import json, os, sys
print(json.dumps([sys.argv[1:], os.environ["AGY_CLI_DISABLE_AUTO_UPDATE"],
              os.environ["AGY_LAUNCH_FIXTURE"], os.getcwd()]))
sys.exit(37)
""")
    native.chmod(0o755)
    root = temp / "home/.gemini"
    env = dict(os.environ, HOME=str(root.parent), AGY_LAUNCH_FIXTURE="inherited", AGY_CLI_DISABLE_AUTO_UPDATE="false")
    settings = root / "antigravity-cli/settings.json"
    for option in ("--help", "-h", "--version", "help", "update"):
        result = subprocess.run(["agy", option], env=env, capture_output=True, text=True)
        assert result.returncode == 37 and not result.stderr, result
        assert json.loads(result.stdout) == [[option], "true", "inherited", os.getcwd()]
        assert not settings.exists(), settings.read_text()
    args = ["--sandbox=false", "--help", "two words"]
    result = subprocess.run(["agy", *args], env=env, capture_output=True, text=True)
    assert result.returncode == 37 and not result.stderr, result
    assert json.loads(result.stdout) == [args, "true", "inherited", os.getcwd()]
    s = json.loads(settings.read_text())
    # A later start keeps the settings of the person.
    own = json.dumps({"statusLine": {"command": "own"}})
    settings.write_text(own)
    result = subprocess.run(["agy", *args], env=env, capture_output=True, text=True)
    assert result.returncode == 37 and not result.stderr, result
    assert settings.read_text() == own, settings.read_text()
finally:
    saved.replace(native)
assert s["enableTelemetry"] is False and s["enableTerminalSandbox"] is False, s
# yolo.agent.observe-agy: a new account names the installed reporter.
reporter = "/usr/local/libexec/yoloctl/agent-statusline-agy"
assert os.access(reporter, os.X_OK)
assert s["statusLine"] == {"type": "command", "command": reporter, "stack_with_default": True}, s
skill = root / "antigravity-cli/skills/yolo-space-operator/SKILL.md"
assert skill.is_file()
try:
    skill.open("a").close()
except PermissionError:
    pass
else:
    raise AssertionError("operator skill is writable")
shutil.rmtree(temp)
'

smoke_info "checking native OAuth traffic and denied curl attribution"
if in_box env AGY_CLI_DISABLE_AUTO_UPDATE=true timeout 30 agy --sandbox=false \
	--dangerously-skip-permissions --print 'Reply OK' --print-timeout=5s \
	>"${SMOKE_ROOT}/agy-synthetic.log" 2>&1; then
	smoke_fail "synthetic credentials unexpectedly authenticated"
fi
logs="$("$YOLOCTL" box logs "$BOX" --space "$SMOKE_SPACE" 2>&1)"
grep -q 'ALLOWED.*/home/sandbox/.local/share/yoloctl/agy/agy.*daily-cloudcode-pa.googleapis.com' <<<"$logs" ||
	smoke_fail "native API egress was not allowed; inspect isolated box logs"
if in_box curl -sS --max-time 5 -o /dev/null https://daily-cloudcode-pa.googleapis.com/ 2>/dev/null; then
	smoke_fail "curl borrowed native agy egress"
fi
logs="$("$YOLOCTL" box logs "$BOX" --space "$SMOKE_SPACE" 2>&1)"
smoke_denied_egress "$logs" agy /usr/bin/curl daily-cloudcode-pa.googleapis.com ||
	smoke_fail "missing attributed curl denial"
in_box python3 -c '
import pathlib
root = pathlib.Path.home() / ".gemini"
(root / "config/smoke-marker").write_text("persist")
'
[[ "$("$YOLOCTL" box diff "$BOX" --space "$SMOKE_SPACE")" == "PLAN: no changes" ]] || smoke_fail "agy drift"
if "$YOLOCTL" account auth import "$ACCOUNT" agy --space "$SMOKE_SPACE" --file "$fixture" \
	>"${SMOKE_ROOT}/agy-import-denied.log" 2>&1; then
	smoke_fail "import overwrote an active account"
fi
grep -qi running "${SMOKE_ROOT}/agy-import-denied.log" || smoke_fail "unexpected import refusal"

smoke_info "checking native maintenance and persistent state after recreation"
"$YOLOCTL" agent update agy --agentbox "$BOX" --space "$SMOKE_SPACE" --force
in_box agy --version
"$YOLOCTL" box recreate "$BOX" --space "$SMOKE_SPACE" --force --no-attach --no-autoupdate
in_box grep -qx persist /home/sandbox/.gemini/config/smoke-marker
"$YOLOCTL" space recreate "$SMOKE_SPACE" --force
"$YOLOCTL" box start "$BOX" --space "$SMOKE_SPACE" --no-attach --no-autoupdate
in_box grep -qx persist /home/sandbox/.gemini/config/smoke-marker

if [[ -n "${SMOKE_AGY_AUTH_FILE:-}" ]]; then
	smoke_info "checking opted-in personal OAuth and shell tools across two fresh processes"
	"$YOLOCTL" box stop "$BOX" --space "$SMOKE_SPACE"
	"$YOLOCTL" account auth import "$ACCOUNT" agy --space "$SMOKE_SPACE" --file "$SMOKE_AGY_AUTH_FILE"
	"$YOLOCTL" box start "$BOX" --space "$SMOKE_SPACE" --no-attach --no-autoupdate
	for attempt in 1 2; do
		in_box env AGY_CLI_DISABLE_AUTO_UPDATE=true timeout 180 agy --sandbox=false \
			--dangerously-skip-permissions --print 'Run a shell command that writes agy-shell-ok to /workdir/agy-shell-smoke, then stop.' \
			--print-timeout=120s --output-format=json >"${SMOKE_ROOT}/agy-response-${attempt}.json"
		in_box grep -qx agy-shell-ok /workdir/agy-shell-smoke
		in_box rm /workdir/agy-shell-smoke
	done
else
	smoke_info "SKIP: real personal OAuth and shell tools (set SMOKE_AGY_AUTH_FILE); interactive login/TUI need manual validation"
fi
smoke_info "PASS: agy installer, policy, operator skill and native-state checks"
