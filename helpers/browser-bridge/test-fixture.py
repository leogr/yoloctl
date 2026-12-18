#!/usr/bin/env python3
"""Build the native Linux test programs of build.py with a kept Cargo directory.

Test-only. The builder's own bytes enter the shipped receipt, so it stays
unchanged: each run stages fresh sources in a new work directory whose only
link, `target`, points at the kept Cargo directory.

build.py links its cargo-zigbuild builds with the zig wrapper and its other
builds with rust-lld. Cargo fingerprints the target linker but does not name
files by it, so in one build directory each group would rebuild the other's
shared dependencies on every run. The cargo-zigbuild builds therefore keep
their intermediates in the kept directory's `zigbuild-build`; their programs
still land in `target`, where build.py copies them from.
"""

import argparse
import os
from pathlib import Path
import subprocess
import sys
import tempfile

import build


class ZigbuildIntermediates:
    """The subprocess module for build.py, with cargo-zigbuild in its own build directory."""

    def __init__(self, directory):
        self.directory = str(directory)

    def __getattr__(self, name):
        return getattr(subprocess, name)

    def _options(self, command, options):
        if list(command[1:2]) == ["zigbuild"]:
            env = dict(options.get("env") or os.environ, CARGO_BUILD_BUILD_DIR=self.directory)
            options = dict(options, env=env)
        return options

    def run(self, command, **options):
        return subprocess.run(command, **self._options(command, options))

    def check_output(self, command, **options):
        return subprocess.check_output(command, **self._options(command, options))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", type=Path, required=True, help="Cargo directory kept between runs")
    parser.add_argument("--fixture-out", type=Path, required=True, help="directory for the test programs")
    args = parser.parse_args()
    cache = args.target.absolute()
    zigbuild = cache / "zigbuild-build"
    zigbuild.mkdir(parents=True, exist_ok=True)
    build.subprocess = ZigbuildIntermediates(zigbuild)
    with tempfile.TemporaryDirectory(prefix="yoloctl-browser-fixture-") as temp:
        work = Path(temp)
        (work / "target").symlink_to(cache, target_is_directory=True)
        build.build(work, fixture_out=args.fixture_out)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as err:
        sys.exit(f"browser bridge test build: {err}")
