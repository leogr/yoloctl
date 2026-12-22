#!/usr/bin/env python3
"""Reproduce the pinned Markdown parser and its nested-TAB column fix."""

import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
DEST = ROOT / "third_party/goldmark"
PATCH = ROOT / "third_party/goldmark.patch"
VERSION = "v2.1.17"
MODULE = "github.com/yuin/goldmark/v2"
SUM = "h1:UyfV65k2LHWe8ba737yfr9+p4v7LAOxQ2G61p9U6qjA="


def files(root):
    return {p.relative_to(root): p.read_bytes() for p in root.rglob("*") if p.is_file()}


def production(rel):
    """Production sources only: no tests, test data, tools or benchmarks."""
    if any(part.startswith(("_", ".")) or part in ("testdata", "fuzz", "testutil") for part in rel.parts[:-1]):
        return False
    return (rel.suffix == ".go" and not rel.name.endswith("_test.go")) or rel.name in ("go.mod", "go.sum", "LICENSE")


def copy_tree(source, work, keep):
    for path in source.rglob("*"):
        rel = path.relative_to(source)
        if path.is_file() and keep(rel):
            target = work / rel
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(path, target)
    subprocess.run(["patch", "-s", "-t", "-p1", "-i", str(PATCH)], cwd=work, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Compare every file without modifying the repository")
    parser.add_argument("--test", action="store_true", help="Also run the upstream test suite, CommonMark included, on the patched module")
    args = parser.parse_args()
    module = json.loads(subprocess.check_output(
        ["go", "mod", "download", "-json", f"{MODULE}@{VERSION}"], cwd=ROOT,
    ))
    if module.get("Sum") != SUM:
        parser.error("upstream module checksum mismatch")
    source = Path(module["Dir"])
    with tempfile.TemporaryDirectory(prefix="yoloctl-goldmark-") as temp:
        work = Path(temp) / "vendor"
        copy_tree(source, work, production)
        expected = files(work)
        if args.check:
            if files(DEST) != expected:
                parser.error("local Markdown parser differs from the pinned source plus patch")
            print("Markdown parser reproduced byte for byte")
        else:
            if DEST.exists():
                shutil.rmtree(DEST)
            shutil.copytree(work, DEST)
            print(f"Markdown parser: {MODULE}@{VERSION} plus the nested-TAB column fix")
        if args.test:
            full = Path(temp) / "full"
            copy_tree(source, full, lambda rel: True)
            env = dict(os.environ, GOWORK="off", GOFLAGS="-mod=mod")
            subprocess.run(["go", "test", "-count=1", "./..."], cwd=full, env=env, check=True)
            print("Upstream test suite passed on the patched module")


if __name__ == "__main__":
    main()
