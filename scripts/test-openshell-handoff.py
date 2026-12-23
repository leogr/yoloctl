"""Run the Linux tests of the Rust helper: the crate's own, and the Go tests with
peers built from this checkout.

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
MEMFD_TEST = "child_channel::tests::exact_bytes_survive_seek_and_refuse_foreign_files"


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
    # The crate's own tests are in the library's program.
    own = [peers["yoloctl_openshell_helper"]]
    try:
        os.close(os.memfd_create("yoloctl-test"))
    except OSError as err:
        print(f"skipping {MEMFD_TEST}: it needs memfd_create, which this system refuses: {err.strerror}", flush=True)
        own += ["--skip", MEMFD_TEST]
    subprocess.run(own, cwd=CRATE, env=env, check=True)
    env.update(YOLOCTL_RUST_LIBRARY_TEST=peers["yoloctl_openshell_helper"],
               YOLOCTL_RUST_SPAWN_TEST=peers["spawn_peer"],
               YOLOCTL_RUST_ACTIVATION_TEST=peers["activation_peer"])
    subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestRust",
                    "./internal/openshell"], cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    main()
