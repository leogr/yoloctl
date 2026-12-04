#!/usr/bin/env python3
"""Build both static release commands in a caller-owned private directory."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

CRATE = Path(__file__).resolve().parent
ROOT = CRATE.parents[1]
LAUNCHER = Path("launcher/launcher.sh")


def build(work):
    pins = json.loads((ROOT / "third_party/openshell/pins.json").read_bytes())
    source = work / "source" / CRATE.relative_to(ROOT)
    source.mkdir(parents=True)
    shutil.copytree(CRATE / "src", source / "src")
    for name in ("Cargo.toml", "Cargo.lock", "build.rs", "build-release.py", "rustc-remap.py"):
        shutil.copy(CRATE / name, source / name)
    launcher = source / LAUNCHER
    launcher.parent.mkdir(parents=True)
    shutil.copyfile(CRATE / LAUNCHER, launcher)

    env = os.environ.copy()
    for key in list(env):
        if key.startswith(("CARGO_PROFILE_", "CARGO_TARGET_")) or key in {
            "RUSTFLAGS", "CARGO_ENCODED_RUSTFLAGS", "CARGO_BUILD_RUSTFLAGS",
            "RUSTC_WORKSPACE_WRAPPER", "CARGO_BUILD_RUSTC_WORKSPACE_WRAPPER",
            "CARGO_BUILD_TARGET", "CARGO_BUILD_DIR",
        }:
            del env[key]
    # Cargo can place intermediates outside the target directory via build.build-dir.
    target_dir = str(work / "target")
    env.update(RUSTUP_TOOLCHAIN=pins["rust"], CARGO_TARGET_DIR=target_dir,
               CARGO_BUILD_BUILD_DIR=target_dir,
               CARGO_INCREMENTAL="0", RUSTC_WRAPPER=str(source / "rustc-remap.py"),
               RUSTC_WORKSPACE_WRAPPER="", CARGO_ENCODED_RUSTFLAGS="",
               YOLOCTL_HELPER_BUILD_ROOT=str(work))
    compiler = subprocess.check_output(["rustup", "which", "rustc"], env=env, text=True).strip()
    cargo = subprocess.check_output(["rustup", "which", "cargo"], env=env, text=True).strip()
    env["RUSTC"] = compiler
    version = subprocess.check_output([compiler, "-V"], env=env, text=True).strip()
    if version.split()[:2] != ["rustc", pins["rust"]]:
        raise ValueError(f"expected rustc {pins['rust']}, got {version}")
    args = [cargo, "build", "--release", "--locked", "--bin", "yoloctl-openshell-helper"]
    for arch in ("amd64", "arm64"):
        target = pins["targets"][arch]
        args.extend(["--target", target, "--config", f'target.{target}.linker="rust-lld"'])
    subprocess.run(args, cwd=source, env=env, stdout=sys.stderr, check=True)
    return version


if __name__ == "__main__":
    print(build(Path(sys.argv[1]).resolve(strict=True)))
