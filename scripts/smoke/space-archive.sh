#!/usr/bin/env bash
# Portable backups and duplication through the normal isolated CLI lifecycle.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
smoke_init
IMPORT_BACKEND="${SMOKE_IMPORT_BACKEND:-$SMOKE_BACKEND}"
smoke_require_backend "$IMPORT_BACKEND"
IMPORT_VM_ARGS=(--backend "$IMPORT_BACKEND")
if [[ "$IMPORT_BACKEND" == firecracker && -n "${SMOKE_VM_IMAGE:-}" ]]; then
    IMPORT_VM_ARGS+=(--vm-image "$SMOKE_VM_IMAGE")
fi
# New space names have 1–16 characters (layout.ValidateName): restore into a
# short name that differs from the source space, also case-insensitively (a
# case-insensitive macOS volume would address both as one bundle).
RESTORED="${SMOKE_SPACE:0:14}-r"
case "${SMOKE_SPACE:14}" in -[rR]) RESTORED="${SMOKE_SPACE:0:14}-s" ;; esac
ARCHIVE="${SMOKE_ROOT}/space-backup.tar.gz"
ACCOUNT=archive-fixture
BOX=archive-declaration
cleanup() {
    local status=$?
    set +e
    if [[ "$status" != 0 && "${SMOKE_KEEP_ON_FAILURE:-0}" == 1 ]]; then
        printf 'Archive smoke failed; isolated spaces and logs retained at %s\n' "$SMOKE_ROOT" >&2
        exit "$status"
    fi
    if ! "$YOLOCTL" space destroy "$RESTORED" --force >/dev/null 2>&1; then
        SMOKE_CLEANUP_FAILED=1
        status=1
        printf 'Cleanup incomplete; isolated recovery state retained at %s\n' "$SMOKE_ROOT" >&2
    fi
    if [[ "${SMOKE_PRESERVE_SPACE:-0}" != 1 ]]; then
        smoke_destroy_space || status=1
        smoke_remove_owned_root
    fi
    if [[ "$status" == 0 ]]; then
        smoke_info 'PASS: archive round trip, private backup, remapped workdir, independent identity/state, recreate and stopped-space export'
    fi
    exit "$status"
}
trap cleanup EXIT
smoke_ensure_space
smoke_destroy_box "$BOX"
smoke_destroy_account "$ACCOUNT"
"$YOLOCTL" account create "$ACCOUNT" --space "$SMOKE_SPACE"
printf '%s\n' '{"synthetic":"archive native sentinel"}' >"${SMOKE_ROOT}/archive-auth.json"
"$YOLOCTL" account auth import "$ACCOUNT" codex --space "$SMOKE_SPACE" --file "${SMOKE_ROOT}/archive-auth.json"
"$YOLOCTL" box create "$BOX" --space "$SMOKE_SPACE" --agent none --account none \
    --workdir "$SMOKE_WORKDIR" --manifest-only
native="/var/lib/yoloctl/account-state/${ACCOUNT}/codex/auth.json"
native_leaf="${native%/auth.json}"
smoke_info 'archive: native daemon links, sockets and helper scratch state'
"$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- bash -s "$native_leaf" <<'SH'
set -euo pipefail
p="$1"
for name in packages/app-server-daemon/releases/fixture app-server-control app-server-daemon tmp/arg0/codex-fixture sessions; do
    mkdir -p "$p/$name"
done
printf %s 'fixture executable' >"$p/packages/app-server-daemon/releases/fixture/codex"
ln -s /home/sandbox/.codex/packages/app-server-daemon/releases/fixture "$p/packages/app-server-daemon/current"
ln -s /tmp/codex-daemon-fixture/control "$p/app-server-control/app-server-control.sock"
ln -s /home/sandbox/.npm-global/bin/codex "$p/tmp/arg0/codex-fixture/apply_patch"
printf %s 12345 >"$p/app-server-daemon/daemon.pid"
printf %s '{"fixture":true}' >"$p/app-server-daemon/settings.json"
printf 'saved history fixture\n' >"$p/sessions/history.jsonl"
# Leave a stale socket, as stopping a container can do: socat binds it and is
# stopped without removing it.
sock="$p/app-server-daemon/daemon-updater.sock"
socat -u "UNIX-LISTEN:${sock},unlink-close=0" /dev/null &
listener=$!
while [[ ! -S "$sock" ]] && kill -0 "$listener" 2>/dev/null; do sleep 0.1; done
kill "$listener" 2>/dev/null || true
wait "$listener" 2>/dev/null || true
[[ -S "$sock" ]] || { echo 'stale socket fixture was not created' >&2; exit 1; }
ln -s /etc/../passwd "$p/unsupported-external-link"
SH
if "$YOLOCTL" space export "$SMOKE_SPACE" "${SMOKE_ROOT}/unsafe-backup.tar.gz" --stop >"${SMOKE_ROOT}/unsafe-export.log" 2>&1; then
    smoke_fail 'export accepted an unclean absolute link'
fi
[[ ! -e "${SMOKE_ROOT}/unsafe-backup.tar.gz" ]] || smoke_fail 'failed export published an archive'
grep -F "accounts/${ACCOUNT}/codex/unsupported-external-link" "${SMOKE_ROOT}/unsafe-export.log" >/dev/null || smoke_fail 'export error did not name the rejected entry'
"$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- rm -- "${native_leaf}/unsupported-external-link"
before="$("$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- sha256sum "$native")"
source_uuid="$("$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- findmnt -n -o UUID --mountpoint /var/lib/yoloctl/account-state)"
"$YOLOCTL" space export "$SMOKE_SPACE" "$ARCHIVE" --stop
"$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- bash -s "$native_leaf" <<'SH'
set -euo pipefail
p="$1"
[[ "$(readlink "$p/packages/app-server-daemon/current")" == /home/sandbox/.codex/packages/app-server-daemon/releases/fixture ]]
[[ "$(readlink "$p/app-server-control/app-server-control.sock")" == /tmp/codex-daemon-fixture/control ]]
[[ -L "$p/tmp/arg0/codex-fixture/apply_patch" ]]
printf %s 12345 | cmp -s - "$p/app-server-daemon/daemon.pid"
[[ -S "$p/app-server-daemon/daemon-updater.sock" && ! -L "$p/app-server-daemon/daemon-updater.sock" ]]
SH
if "$YOLOCTL" space export "$SMOKE_SPACE" "$ARCHIVE" --stop >"${SMOKE_ROOT}/overwrite.log" 2>&1; then
    smoke_fail 'export overwrote an existing backup'
fi
python3 - "$ARCHIVE" <<'PY'
import os, stat, sys, tarfile
p=sys.argv[1]
assert stat.S_IMODE(os.stat(p).st_mode)==0o600
with tarfile.open(p,'r:gz') as t:
    assert t.getnames()==['manifest.json','state.tar','host-definitions.tar']
PY
mkdir -p "${SMOKE_ROOT}/restored-project"
"$YOLOCTL" space import "$RESTORED" "$ARCHIVE" "${IMPORT_VM_ARGS[@]}" --workdir "${SMOKE_ROOT}/restored-project"
"$YOLOCTL" account show "$ACCOUNT" --space "$RESTORED" >/dev/null
"$YOLOCTL" box show "$BOX" --space "$RESTORED" >/dev/null
after="$("$YOLOCTL" space ssh "$RESTORED" --root -- sha256sum "$native")"
[[ "$before" == "$after" ]] || smoke_fail 'native account bytes changed during restore'
"$YOLOCTL" space ssh "$RESTORED" --root -- bash -s "$native_leaf" <<'SH'
set -euo pipefail
p="$1"
[[ "$(readlink "$p/packages/app-server-daemon/current")" == releases/fixture ]]
printf %s 'fixture executable' | cmp -s - "$p/packages/app-server-daemon/current/codex"
printf %s '{"fixture":true}' | cmp -s - "$p/app-server-daemon/settings.json"
printf 'saved history fixture\n' | cmp -s - "$p/sessions/history.jsonl"
for name in tmp/arg0 app-server-control/app-server-control.sock app-server-daemon/daemon.pid app-server-daemon/daemon-updater.sock; do
    if [[ -e "$p/$name" || -L "$p/$name" ]]; then echo "runtime artifact restored: $name" >&2; exit 1; fi
done
SH
restored_uuid="$("$YOLOCTL" space ssh "$RESTORED" --root -- findmnt -n -o UUID --mountpoint /var/lib/yoloctl/account-state)"
[[ -n "$restored_uuid" && "$source_uuid" != "$restored_uuid" ]] || smoke_fail 'restored space reused source disk identity'
"$YOLOCTL" space recreate "$RESTORED" --force
[[ "$before" == "$("$YOLOCTL" space ssh "$RESTORED" --root -- sha256sum "$native")" ]] || smoke_fail 'restored native state did not survive recreate'
"$YOLOCTL" space ssh "$RESTORED" --root -- sh -c 'printf %s "independent destination" >"$1"' write "$native"
[[ "$before" == "$("$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- sha256sum "$native")" ]] || smoke_fail 'duplicate changed source account state'
"$YOLOCTL" space stop "$RESTORED"
"$YOLOCTL" space export "$RESTORED" "${SMOKE_ROOT}/stopped-backup.tar.gz"
if "$YOLOCTL" account list --space "$RESTORED" >"${SMOKE_ROOT}/offline-read.log" 2>&1; then
    smoke_fail 'export left a previously stopped VM running'
fi
smoke_destroy_box "$BOX"
smoke_destroy_account "$ACCOUNT"
