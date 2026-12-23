"""Run the Linux tests of the Rust helper with peers built from this checkout.

The only argument is the Cargo directory, kept between runs so Cargo reuses
compiled work.
"""
import argparse
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
CRATE = ROOT / "helpers/openshell-rust"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cargo_dir", type=Path, help="Cargo directory for the peers")
    work = str(parser.parse_args().cargo_dir.absolute())
    pins = json.loads((ROOT / "third_party/openshell/pins.json").read_bytes())
    arch = subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip()
    target = pins["targets"][arch]
    env = dict(os.environ, CARGO_TARGET_DIR=work, CARGO_BUILD_BUILD_DIR=work)
    result = subprocess.run(
        ["rustup", "run", pins["rust"], "cargo", "test", "--locked", "--no-run",
         "--lib", "--test", "spawn_peer", "--test", "activation_peer", "--target", target,
         "--config", f'target.{target}.linker="rust-lld"', "--message-format=json-render-diagnostics"],
        cwd=CRATE, env=env, stdout=subprocess.PIPE, text=True, check=True,
    )
    peers = {}
    for line in result.stdout.splitlines():
        artifact = json.loads(line)
        if artifact.get("executable") and artifact["profile"]["test"]:
            peers[artifact["target"]["name"]] = artifact["executable"]
    env.update(YOLOCTL_RUST_LIBRARY_TEST=peers["yoloctl_openshell_helper"],
               YOLOCTL_RUST_SPAWN_TEST=peers["spawn_peer"],
               YOLOCTL_RUST_ACTIVATION_TEST=peers["activation_peer"])
    subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestRust",
                    "./internal/openshell"], cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    main()
