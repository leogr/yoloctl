#!/usr/bin/env python3
"""Build the pinned static Linux box programs (the browser peers and the agent
reporter) and record their exact identities."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

CRATE = Path(__file__).resolve().parent
ROOT = CRATE.parents[1]
# The agent reporter is its own crate; it joins the same program set.
OBSERVE = ROOT / "helpers/agent-observe"
PACKAGED = ROOT / "internal/browserbridge/embedded"
PINS = ROOT / "third_party/openshell/pins.json"
REMAP = ROOT / "helpers/openshell-rust/rustc-remap.py"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def source_inputs():
    paths = [CRATE / name for name in ("Cargo.toml", "Cargo.lock", "build.py")]
    paths += [OBSERVE / name for name in ("Cargo.toml", "Cargo.lock")]
    return {str(path.relative_to(ROOT)): digest(path.read_bytes())
            for path in sorted([*paths, *CRATE.glob("src/**/*.rs"), *OBSERVE.glob("src/**/*.rs"), PINS, REMAP])}


def build(work, fixture_out=None):
    pins = json.loads(PINS.read_bytes())
    source = work / "source"
    shutil.copytree(CRATE / "src", source / "src")
    observe = work / "observe"
    shutil.copytree(OBSERVE / "src", observe / "src")
    for name in ("Cargo.toml", "Cargo.lock"):
        shutil.copyfile(CRATE / name, source / name)
        shutil.copyfile(OBSERVE / name, observe / name)
    env = os.environ.copy()
    for key in list(env):
        if key.startswith(("CARGO_PROFILE_", "CARGO_TARGET_")) or key in {
            "RUSTFLAGS", "CARGO_ENCODED_RUSTFLAGS", "CARGO_BUILD_RUSTFLAGS",
            "RUSTC_WORKSPACE_WRAPPER", "CARGO_BUILD_RUSTC_WORKSPACE_WRAPPER",
            "CARGO_BUILD_TARGET", "CARGO_BUILD_DIR",
        }:
            del env[key]
    target_dir = work / "target"
    env.update(RUSTUP_TOOLCHAIN=pins["rust"], CARGO_TARGET_DIR=str(target_dir),
               CARGO_BUILD_BUILD_DIR=str(target_dir), CARGO_INCREMENTAL="0",
               RUSTC_WRAPPER=str(REMAP), RUSTC_WORKSPACE_WRAPPER="",
               CARGO_ENCODED_RUSTFLAGS="", YOLOCTL_HELPER_BUILD_ROOT=str(work))
    compiler = subprocess.check_output(["rustup", "which", "rustc"], env=env, text=True).strip()
    cargo = subprocess.check_output(["rustup", "which", "cargo"], env=env, text=True).strip()
    env["RUSTC"] = compiler
    version = subprocess.check_output([compiler, "-V"], env=env, text=True).strip()
    if version.split()[:2] != ["rustc", pins["rust"]]:
        raise ValueError(f"expected rustc {pins['rust']}, got {version}")
    receipt = {"compiler": version, "sources": source_inputs(), "artifacts": {}}
    payloads = {}
    arches = ("amd64", "arm64")
    if fixture_out is not None:
        native = {"x86_64": "amd64", "aarch64": "arm64"}[os.uname().machine]
        arches = (native,)
    for arch in arches:
        target = pins["targets"][arch]
        stage = target_dir / target / "release"
        command = [cargo, "build", "--release", "--locked", "--target", target,
                   "--config", f'target.{target}.linker="rust-lld"', "--bins"]
        if fixture_out is not None:
            command.extend(["--features", "fixture"])
        subprocess.run(command, cwd=source, env=env, stdout=sys.stderr, check=True)
        if fixture_out is not None:
            for name in ("open-url", "browser-bridge"):
                shutil.copy2(stage / name, fixture_out / name)
            return
        subprocess.run([cargo, "build", "--release", "--locked", "--target", target,
                        "--config", f'target.{target}.linker="rust-lld"', "--bin", "agent-observe"],
                       cwd=observe, env=env, stdout=sys.stderr, check=True)
        shim, bridge = (stage / "open-url").read_bytes(), (stage / "browser-bridge").read_bytes()
        reporter = (stage / "agent-observe").read_bytes()
        receipt["artifacts"][arch] = {"target": target, "shim_sha256": digest(shim),
                                      "bridge_sha256": digest(bridge),
                                      "observe_sha256": digest(reporter)}
        payloads[f"{arch}/browser-bridge"] = bridge
        payloads[f"{arch}/open-url"] = shim
        payloads[f"{arch}/agent-observe"] = reporter
    return receipt, payloads


def publish(receipt, payloads):
    # Rename completed files into the embed directory. The producer's build
    # directories are private and separate from the Go package's inputs.
    record = json.dumps(receipt, indent=2, sort_keys=True).encode() + b"\n"
    outputs = {**payloads, **{f"{arch}/manifest.json": record for arch in receipt["artifacts"]}}
    with tempfile.TemporaryDirectory(dir=PACKAGED.parent) as temp:
        staging = Path(temp)
        for name, data in outputs.items():
            path = staging / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            destination = PACKAGED / name
            destination.parent.mkdir(parents=True, exist_ok=True)
            path.replace(destination)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--check", action="store_true", help="compare two independent builds")
    mode.add_argument("--fixture-out", type=Path, help="build the native Linux test pair into this directory")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="yoloctl-browser-build-") as temp:
        if args.fixture_out is not None:
            build(Path(temp), args.fixture_out)
            return
        receipt, payloads = build(Path(temp))
    if args.check:
        with tempfile.TemporaryDirectory(prefix="yoloctl-browser-repro-") as temp:
            if build(Path(temp)) != (receipt, payloads):
                raise ValueError("a box program differs across independent builds")
    else:
        publish(receipt, payloads)
    print(json.dumps(receipt, indent=2, sort_keys=True))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        sys.exit(f"browser bridge build: {err}")
