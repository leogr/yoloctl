#!/usr/bin/env bash
# Sign-in callback ownership check (design step 0): through the real holder
# bridge in an isolated confined box, can the bridge see which program holds
# the callback port? Synthetic data only; no host browser is opened (a plain
# attach accepts no browser requests). Firecracker on Linux, Lima on macOS.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
smoke_init
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
BOX="smoke-oauth-callback"
OUT="${OAUTH_CALLBACK_OUT:-${SMOKE_ROOT}/oauth-callback}"
mkdir -p "$OUT"
cleanup() {
	local status=$?
	set +e
	if [[ "$status" != 0 && "${SMOKE_KEEP_ON_FAILURE:-0}" == 1 ]]; then
		printf 'Smoke failed; isolated VM and captures retained at %s\n' "$SMOKE_ROOT" >&2
		return
	fi
	if [[ "${SMOKE_PRESERVE_SPACE:-0}" != 1 ]]; then
		smoke_destroy_box "$BOX"
		smoke_destroy_space
		smoke_remove_owned_root
	fi
}
trap cleanup EXIT
smoke_ensure_space
smoke_destroy_box "$BOX"

HOST_WORKDIR="$(cd "$SMOKE_WORKDIR" && pwd -P)"
GUEST_WORKDIR="/workdir${HOST_WORKDIR}"
RESULT="${HOST_WORKDIR}/oauth-callback-result.json"
rm -f "$RESULT"
cp "${HERE}/oauth-callback-fixture.py" "${HOST_WORKDIR}/oauth-callback-fixture.py"

smoke_info "agentless box whose session command is the sign-in program stand-in"
"$YOLOCTL" box create "$BOX" --space "$SMOKE_SPACE" --agent none --workdir "$HOST_WORKDIR" \
	--no-attach --no-autoupdate \
	--session-command python3 --session-command "${GUEST_WORKDIR}/oauth-callback-fixture.py" \
	--session-command "${GUEST_WORKDIR}/oauth-callback-result.json"
# The attach starts the session; it ends when the fixture exits.
"$YOLOCTL" box attach "$BOX" --space "$SMOKE_SPACE" --no-autoupdate \
	</dev/null >"${OUT}/attach.out" 2>"${OUT}/attach.err" || true
[[ -f "$RESULT" ]] || smoke_fail "fixture wrote no result; see ${OUT}/attach.err"
cp "$RESULT" "${OUT}/fixture-result.json"

# The holder's whole unit log (it rotates at 1 MiB): a file in a Firecracker
# guest, the journal in Lima. The default would print only the last 100 lines.
"$YOLOCTL" space logs "$SMOKE_SPACE" --unit "yoloctl-session-${BOX}.service" -n 100000 >"${OUT}/holder.log" 2>"${OUT}/holder.err" ||
	smoke_fail "could not read the holder log; see ${OUT}/holder.err"
grep -F 'browser caller check' "${OUT}/holder.log" >"${OUT}/holder-caller.log" || true
KERNEL="$("$YOLOCTL" space ssh "$SMOKE_SPACE" -- uname -r 2>/dev/null || echo unknown)"
CANDIDATE="$("$YOLOCTL" version 2>/dev/null | tr '\n' ' ' || echo unknown)"
if command -v sha256sum >/dev/null 2>&1; then SUM=(sha256sum); else SUM=(shasum -a 256); fi
DRIVER="$(cd "$HERE" && cat oauth-callback.sh oauth-callback.py oauth-callback-fixture.py | "${SUM[@]}")"
python3 "${HERE}/oauth-callback.py" --result "${OUT}/fixture-result.json" --holder-log "${OUT}/holder-caller.log" \
	--output "$OUT" --backend "${SMOKE_BACKEND:-unknown}" --candidate "$CANDIDATE" --kernel "$KERNEL" \
	--driver "sha256 ${DRIVER%% *} (oauth-callback.sh + .py + -fixture.py)"
