#!/usr/bin/env bash
# Option C proof for the sign-in reply: from the VM, after the person chose
# Receive in the real TUI, can the session holder check that the program that
# opened the page holds the callback port and the very connection? Synthetic
# data; the Linux desktop opener is a stand-in, so no browser opens.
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
rm -f "${HOST_WORKDIR}/oauth-callback-audit.jsonl"
smoke_info "generic shell box: the stand-in runs in its shell session, like an agent's tools"
"$YOLOCTL" box create "$BOX" --space "$SMOKE_SPACE" --workdir "$HOST_WORKDIR" --no-attach --no-autoupdate
python3 "${HERE}/oauth-callback.py" --yoloctl "$YOLOCTL" --space "$SMOKE_SPACE" --box "$BOX" \
	--output "$OUT" --workdir "$HOST_WORKDIR"

# The holder's whole unit log (it rotates at 1 MiB): a file in a Firecracker
# guest, the journal in Lima. The default would print only the last 100 lines.
"$YOLOCTL" space logs "$SMOKE_SPACE" --unit "yoloctl-session-${BOX}.service" -n 100000 >"${OUT}/holder.log" 2>"${OUT}/holder.err" ||
	smoke_fail "could not read the holder log; see ${OUT}/holder.err"
grep -E 'browser callback (decision|check)' "${OUT}/holder.log" >"${OUT}/holder-callback.log" || true
KERNEL="$("$YOLOCTL" space ssh "$SMOKE_SPACE" -- uname -r 2>/dev/null || echo unknown)"
CANDIDATE="$("$YOLOCTL" version 2>/dev/null | tr '\n' ' ' || echo unknown)"
if command -v sha256sum >/dev/null 2>&1; then SUM=(sha256sum); else SUM=(shasum -a 256); fi
DRIVER="$(cd "$HERE" && cat oauth-callback.sh oauth-callback.py oauth-callback-eval.py oauth-callback-fixture.py | "${SUM[@]}")"
python3 "${HERE}/oauth-callback-eval.py" --result "${OUT}/fixture-result.json" --holder-log "${OUT}/holder-callback.log" \
	--output "$OUT" --backend "${SMOKE_BACKEND:-unknown}" --candidate "$CANDIDATE" --kernel "$KERNEL" \
	--opened "$(cat "${OUT}/opened-count.txt")" \
	--driver "sha256 ${DRIVER%% *} (oauth-callback.sh + .py + -eval.py + -fixture.py)"
