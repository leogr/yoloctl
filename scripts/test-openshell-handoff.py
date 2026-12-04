"""Run the Linux handoff tests with Rust peers built from this checkout."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
CRATE = ROOT / "helpers/openshell-rust"


def main():
    pins = json.loads((ROOT / "third_party/openshell/pins.json").read_bytes())
    arch = subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip()
    target = pins["targets"][arch]
    with tempfile.TemporaryDirectory(prefix="yoloctl-handoff-") as work:
        env = dict(os.environ, CARGO_TARGET_DIR=work, CARGO_BUILD_BUILD_DIR=work)
        result = subprocess.run(
            ["rustup", "run", pins["rust"], "cargo", "test", "--locked", "--no-run",
             "--lib", "--test", "spawn_peer", "--target", target,
             "--config", f'target.{target}.linker="rust-lld"', "--message-format=json-render-diagnostics"],
            cwd=CRATE, env=env, stdout=subprocess.PIPE, text=True, check=True,
        )
        peers = {}
        for line in result.stdout.splitlines():
            artifact = json.loads(line)
            if artifact.get("executable") and artifact["profile"]["test"]:
                peers[artifact["target"]["name"]] = artifact["executable"]
        env.update(YOLOCTL_RUST_LIBRARY_TEST=peers["yoloctl_openshell_helper"],
                   YOLOCTL_RUST_SPAWN_TEST=peers["spawn_peer"])
        subprocess.run(["go", "test", "-count=1", "-v", "-run",
                        "^TestRust(SharedDirectories|ChildSources|PrivateSpawn|PID1PassesRuntimePairFDToBothChildren)$",
                        "./internal/openshell"], cwd=ROOT, env=env, check=True)


if __name__ == "__main__":
    main()
