#!/usr/bin/env bash
# Invoked by scripts/vm/firecracker/linux7.py after it checks the bundled kernel.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null && pwd)"
source "${SCRIPT_DIR}/common.sh"
[[ -n "${SMOKE_EXPECT_KERNEL_RELEASE:-}" && -n "${SMOKE_EXPECT_KERNEL_SHA256:-}" ]] ||
    smoke_fail 'use scripts/vm/firecracker/linux7.py smoke to check the bundled kernel first'
# The CLI under test assembles every image of the gate with the kernel it embeds.
[[ -z "${SMOKE_VM_IMAGE:-}" && -z "${SMOKE_UPDATE_VM_IMAGE:-}" ]] ||
    smoke_fail 'the gate selects no image; run scripts/vm/firecracker/linux7.py smoke, which drops SMOKE_VM_IMAGE and SMOKE_UPDATE_VM_IMAGE'
smoke_init

cleanup() {
    local status=$?
    trap - EXIT
    if [[ "$status" != 0 ]]; then
        printf 'Linux 7 gate failed; private fixture and logs retained at %s\n' "$SMOKE_ROOT" >&2
    fi
    exit "$status"
}
trap cleanup EXIT

smoke_ensure_space
# The private roots start empty, so every image of the run comes from the same
# CLI: one comparison covers the gate.
kernel_image="$(smoke_expect_image_kernel)"
smoke_info "Linux 7: space boots the checked kernel, from image ${kernel_image}"
smoke_info "Linux 7: checking guest kernel, confinement support and memory telemetry"
"$YOLOCTL" space ssh "$SMOKE_SPACE" --root -- bash -s "$SMOKE_EXPECT_KERNEL_RELEASE" <<'SH' >"${SMOKE_ROOT}/kernel-check.txt"
set -euo pipefail
fail() { printf 'kernel check: %s\n' "$*" >&2; exit 1; }
release="$(uname -r)"
[[ "$release" == "$1" ]] || fail "release $release, want $1"
[[ "$(uname -m)" == x86_64 ]] || fail "machine $(uname -m)"
config="$(zcat /proc/config.gz)"
for name in SECURITY_LANDLOCK SECCOMP_FILTER MEMCG CGROUP_PIDS CFS_BANDWIDTH OVERLAY_FS FUSE_FS NF_TABLES PSI; do
    grep -qx "CONFIG_${name}=y" <<<"$config" || fail "CONFIG_${name} is not built in"
done
controllers="$(cat /sys/fs/cgroup/cgroup.controllers)"
for controller in cpu memory pids; do
    [[ " $controllers " == *" $controller "* ]] || fail "cgroup controller $controller missing: $controllers"
done
pressure="$(cat /proc/pressure/memory)"
[[ "$pressure" == *"some avg10="* && "$pressure" == *"full avg10="* ]] || fail "memory pressure: $pressure"
for pair in nerdctl:2.4.2 containerd:2.4.2 runc:1.5.2 buildctl:0.34.1 buildkitd:0.34.1; do
    tool="${pair%%:*}" version="${pair#*:}"
    raw="$("$tool" --version)"
    grep -Eq "(^|[^0-9.])v?${version//./\\.}([^0-9.]|$)" <<<"$raw" || fail "$tool $raw, want $version"
done
if [[ -e /usr/local/bin/buildg || -L /usr/local/bin/buildg ]] || command -v buildg >/dev/null; then fail 'buildg is present'; fi
printf '%s\n' "$release" "$controllers" "$(nproc)" "$pressure"
SH
# The VM has no Python to ask the kernel for the Landlock ABI. Its init asks
# before it reports ready, refuses an ABI older than 3, and prints the ABI in
# its ready line in the VM log.
landlock_abi="$("$YOLOCTL" space logs "$SMOKE_SPACE" -n 100000 | { grep -ao 'YOLOCTL_VM_READY landlock_abi=[0-9]*' || true; } | tail -n 1 | cut -d= -f2)"
[[ "$landlock_abi" =~ ^[0-9]+$ && "$landlock_abi" -gt 0 ]] || smoke_fail "no Landlock ABI in the VM's ready line"
python3 - "$landlock_abi" "${SMOKE_ROOT}/kernel-check.txt" <<'PY' | tee "${SMOKE_ROOT}/kernel-check.json"
import json, pathlib, sys
release, controllers, cpus, *pressure = pathlib.Path(sys.argv[2]).read_text().split('\n')
print(json.dumps({'kernel': release, 'landlock_abi': int(sys.argv[1]), 'controllers': controllers.split(),
                  'memory_pressure': '\n'.join(pressure), 'cpus': int(cpus),
                  'container_tools': {'nerdctl': '2.4.2', 'containerd': '2.4.2', 'runc': '1.5.2',
                                      'buildctl': '0.34.1', 'buildkitd': '0.34.1'},
                  'buildg_absent': True}, indent=2))
PY

# Existing gate exercises builds, confined egress, PTYs, policy changes, shares,
# restarts, storage cleanup, image replacement and native-account persistence.
bash "${SCRIPT_DIR}/live-vm.sh"
smoke_info "PASS: Linux ${SMOKE_EXPECT_KERNEL_RELEASE} isolated compatibility gate"
