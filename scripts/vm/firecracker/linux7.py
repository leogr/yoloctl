#!/usr/bin/env python3
"""Build the Linux 7 kernel recipe and qualify the kernel bundled in the tree.

The starting Firecracker configuration targets Amazon's 6.18 tree. olddefconfig
adapts it to upstream Linux; the effective diff and required-feature checks are
part of this recipe, not a claim of upstream Firecracker support.
"""
import argparse
import gzip
import hashlib
import importlib.util
import json
import os
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[2]
# The kernel files the CLI embeds (assets/kernel_linux_amd64.go) and the recipe.
BUNDLE = REPO / "assets/vm/firecracker"
VERSION = "7.3.6"
SOURCE = f"linux-{VERSION}.tar.xz"
# https://cdn.kernel.org/pub/linux/kernel/v7.x/sha256sums.asc (2026-11-24)
SOURCE_PIN = {
    "url": f"https://cdn.kernel.org/pub/linux/kernel/v7.x/{SOURCE}",
    "sha256": "8183d475a76a0faffa92d6cd500af421f589dfd0300a0f1060bb875e11d45723",
}
CONFIG = "kernel-6.18.config"
REQUIRED = [
    "64BIT", "X86_64", "ACPI", "PCI", "KVM_GUEST", "SERIAL_8250_CONSOLE",
    "VIRTIO_MMIO", "VIRTIO_BLK", "VIRTIO_NET", "VIRTIO_VSOCKETS",
    "DEVTMPFS", "PROC_FS", "SYSFS", "TMPFS", "UNIX", "EXT4_FS", "BLK_DEV_LOOP",
    "OVERLAY_FS", "FUSE_FS", "TUN", "NAMESPACES", "USER_NS", "PID_NS", "NET_NS",
    "VETH", "BRIDGE", "NF_TABLES", "CGROUPS", "MEMCG", "CGROUP_PIDS",
    "CGROUP_SCHED", "FAIR_GROUP_SCHED", "CFS_BANDWIDTH", "BLK_CGROUP", "PSI",
    "SECCOMP", "SECCOMP_FILTER", "SECURITY", "SECURITY_LANDLOCK",
]


def load_inputs():
    spec = importlib.util.spec_from_file_location("linux7_inputs", BUNDLE / "inputs.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def validate_config(config, inputs):
    inputs.validate_config(config)


def check_recipe(manifest, kernel_sha256, config, inputs):
    if (manifest.get("inputs") != {name: inputs.PINS[name] for name in sorted(inputs.KERNEL_INPUTS)}
            or manifest.get("enabled") != inputs.KERNEL_EXTRAS
            or manifest.get("disabled") != inputs.KERNEL_DISABLED
            or manifest.get("kernel_sha256") != kernel_sha256
            or manifest.get("config_sha256") != inputs.digest(config)):
        raise RuntimeError("kernel does not match the pinned Linux 7 recipe")
    validate_config(config.read_text(), inputs)


def verify_kernel(path, inputs):
    check_recipe(json.loads((path / "kernel.json").read_text()), inputs.digest(path / "kernel"),
                 path / "kernel.config", inputs)


def verify_bundled(inputs, root=BUNDLE):
    # The manifest records the hash of the kernel itself, not of its gzip file.
    with gzip.open(root / "kernel-linux-amd64.gz") as stream:
        kernel_sha256 = hashlib.file_digest(stream, "sha256").hexdigest()
    check_recipe(json.loads((root / "kernel.json").read_text()), kernel_sha256, root / "kernel.config", inputs)
    return kernel_sha256


def kernel(args, inputs):
    inputs.kernel(args)
    verify_kernel(Path(args.output), inputs)


def smoke(args, inputs, bundle=BUNDLE):
    inputs.require_platform()
    kernel_sha256 = verify_bundled(inputs, bundle)
    executable = Path(args.yoloctl).resolve(strict=True)
    out = inputs.new_directory(args.output)
    env = {k: v for k, v in os.environ.items() if not k.startswith("SMOKE_")}
    env.update(YOLOCTL=str(executable), SMOKE_ROOT=str(out),
               SMOKE_SPACE="smoke-linux7", SMOKE_WORKDIR=str(out / "workdir"),
               SMOKE_BACKEND="firecracker", SMOKE_IMPORT_BACKEND="firecracker",
               SMOKE_EXPECT_KERNEL_RELEASE=VERSION, SMOKE_EXPECT_KERNEL_SHA256=kernel_sha256,
               SMOKE_KEEP_ON_FAILURE="1")
    # No image selector: the CLI under test assembles every image of the gate,
    # first use, replacement and import, with the kernel it embeds. linux7.sh
    # checks that the space's image holds the kernel checked here.
    inputs.run(["bash", REPO / "scripts/smoke/linux7.sh"], cwd=REPO, env=env)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    compile_cmd = commands.add_parser("kernel", help="compile the pinned candidate without installing it")
    compile_cmd.add_argument("--jobs", type=int, default=2)
    compile_cmd.add_argument("--output", required=True, help="new build directory")
    compile_cmd.add_argument("--cache", help="optional shared checksum-addressed download cache")
    compile_cmd.add_argument("--cc", help="explicit GCC 13.3.0 executable")
    compile_cmd.add_argument("--cross-compile", default="", help="x86_64 cross-tool prefix for non-x86 Linux hosts")
    compile_cmd.add_argument("--reproduce", action="store_true", help="two object directories must produce identical kernel/config")
    smoke_cmd = commands.add_parser("smoke", help="qualify the kernel bundled in the tree in a fresh isolated host VM")
    smoke_cmd.add_argument("--output", required=True, help="new persistent fixture/report directory")
    smoke_cmd.add_argument("--yoloctl", default=str(REPO / "bin/yoloctl"),
                           help="a CLI built from this tree, so that it embeds the bundled kernel")
    args = parser.parse_args()
    inputs = load_inputs()
    if args.command == "kernel":
        kernel(args, inputs)
    else:
        smoke(args, inputs)


if __name__ == "__main__":
    main()
