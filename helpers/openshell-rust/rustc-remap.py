#!/usr/bin/env python3
"""Remap host paths after Cargo computes the crate metadata for the release."""
import os
from pathlib import Path
import sys

compiler, *arguments = sys.argv[1:]
if "--crate-name" in arguments:
    for source, target in [
        (os.environ["YOLOCTL_HELPER_BUILD_ROOT"], "/yoloctl-build"),
        (os.environ.get("CARGO_HOME", Path.home() / ".cargo"), "/cargo"),
        (os.environ.get("RUSTUP_HOME", Path.home() / ".rustup"), "/rustup"),
    ]:
        arguments.append(f"--remap-path-prefix={Path(source).resolve()}={target}")
os.execv(compiler, [compiler, *arguments])
