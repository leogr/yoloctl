#!/usr/bin/env python3
"""Build the pinned static Linux box programs and record their exact identities."""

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
IMAGE_PASTE = ROOT / "helpers/image-paste"
RELAY = ROOT / "helpers/chat-artifact-relay"
OBSERVE = ROOT / "helpers/agent-observe"
AGY = ROOT / "helpers/agy-launch"
CHAT_LAUNCH = ROOT / "helpers/chat-client-launch"
TEAM_TOOL = ROOT / "helpers/yolo-team"
NATIVE_RELEASE = ROOT / "helpers/native-release-install"
PACKAGED = ROOT / "internal/browserbridge/embedded"
PINS = ROOT / "third_party/openshell/pins.json"
REMAP = ROOT / "helpers/openshell-rust/rustc-remap.py"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def source_inputs():
    paths = [CRATE / "build.py", PINS, REMAP]
    for crate in (CRATE, IMAGE_PASTE, OBSERVE, AGY, NATIVE_RELEASE, RELAY, CHAT_LAUNCH, TEAM_TOOL):
        paths.extend([crate / "Cargo.toml", crate / "Cargo.lock", *crate.glob("src/**/*.rs")])
    return {str(path.relative_to(ROOT)): digest(path.read_bytes()) for path in sorted(paths)}


def build(work, fixture_out=None):
    pins = json.loads(PINS.read_bytes())
    source = work / "source"
    paste = work / "paste"
    observe = work / "observe"
    agy = work / "agy"
    installer = work / "native-release-install"
    for crate, staged in ((CRATE, source), (IMAGE_PASTE, paste), (OBSERVE, observe),
                          (AGY, agy), (NATIVE_RELEASE, installer), (RELAY, work / "relay"),
                          (CHAT_LAUNCH, work / "chat-launch"), (TEAM_TOOL, work / "team-tool")):
        shutil.copytree(crate / "src", staged / "src")
        for name in ("Cargo.toml", "Cargo.lock"):
            shutil.copyfile(crate / name, staged / name)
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
        build_cmd = [cargo, "build", "--release", "--locked", "--target", target,
                     "--config", f'target.{target}.linker="rust-lld"']
        command = [*build_cmd, "--bins"]
        if fixture_out is not None:
            command.extend(["--features", "fixture"])
        subprocess.run(command, cwd=source, env=env, stdout=sys.stderr, check=True)
        subprocess.run(build_cmd, cwd=paste, env=env, stdout=sys.stderr, check=True)
        relay_cmd = build_cmd if fixture_out is None else [*build_cmd, "--features", "fixture"]
        subprocess.run(relay_cmd, cwd=work / "relay", env=env, stdout=sys.stderr, check=True)
        # TLS uses ring's C and assembly sources. Use the same pinned
        # cross-toolchain that builds the OpenShell Rust helper.
        native_build = [cargo, "zigbuild", "--release", "--locked", "--target", target]
        subprocess.run(native_build, cwd=installer, env=env, stdout=sys.stderr, check=True)
        if fixture_out is not None:
            for name in ("open-url", "browser-bridge", "image-paste", "native-release-install", "chat-artifact-relay"):
                shutil.copy2(stage / name, fixture_out / name)
            output = subprocess.check_output(
                [*native_build, "--tests", "--message-format=json"],
                cwd=installer, env=env, text=True)
            for line in output.splitlines():
                event = json.loads(line)
                if event.get("executable") and event["profile"]["test"]:
                    shutil.copy2(event["executable"], fixture_out / "native-release-install-tests")
            return
        subprocess.run([*build_cmd, "--bin", "agent-observe"],
                       cwd=observe, env=env, stdout=sys.stderr, check=True)
        subprocess.run(build_cmd, cwd=agy, env=env, stdout=sys.stderr, check=True)
        subprocess.run(build_cmd, cwd=work / "chat-launch", env=env, stdout=sys.stderr, check=True)
        subprocess.run(build_cmd, cwd=work / "team-tool", env=env, stdout=sys.stderr, check=True)
        team_tool = (stage / "yolo-team").read_bytes()
        native = (stage / "native-release-install").read_bytes()
        launcher = (stage / "agy-launch").read_bytes()
        chat_launch = (stage / "chat-client-launch").read_bytes()
        shim, bridge = (stage / "open-url").read_bytes(), (stage / "browser-bridge").read_bytes()
        image = (stage / "image-paste").read_bytes()
        reporter = (stage / "agent-observe").read_bytes()
        relay = (stage / "chat-artifact-relay").read_bytes()
        payloads[f"{arch}/chat-artifact-relay"] = relay
        receipt["artifacts"][arch] = {"target": target, "shim_sha256": digest(shim),
                                      "bridge_sha256": digest(bridge),
                                      "image_paste_sha256": digest(image),
                                      "chat_artifact_relay_sha256": digest(relay),
                                      "chat_artifact_relay_max_bytes": 8 << 20,
                                      "observe_sha256": digest(reporter),
                                      "codex_resume_listener": True,
                                      "agy_launch_sha256": digest(launcher),
                                      "chat_client_launch_sha256": digest(chat_launch),
                                      "yolo_team_sha256": digest(team_tool),
                                      "native_release_install_sha256": digest(native)}
        payloads[f"{arch}/browser-bridge"] = bridge
        payloads[f"{arch}/open-url"] = shim
        payloads[f"{arch}/image-paste"] = image
        payloads[f"{arch}/agent-observe"] = reporter
        payloads[f"{arch}/agy-launch"] = launcher
        payloads[f"{arch}/chat-client-launch"] = chat_launch
        payloads[f"{arch}/yolo-team"] = team_tool
        payloads[f"{arch}/native-release-install"] = native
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
    mode.add_argument("--fixture-out", type=Path, help="build the native Linux test programs into this directory")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="yoloctl-browser-build-") as temp:
        if args.fixture_out is not None:
            build(Path(temp), args.fixture_out)
            return
        receipt, payloads = build(Path(temp))
    if args.check:
        with tempfile.TemporaryDirectory(prefix="yoloctl-browser-repro-") as temp:
            if build(Path(temp)) != (receipt, payloads):
                raise ValueError("box program set differs across independent builds")
    else:
        publish(receipt, payloads)
    print(json.dumps(receipt, indent=2, sort_keys=True))


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        sys.exit(f"browser bridge build: {err}")
