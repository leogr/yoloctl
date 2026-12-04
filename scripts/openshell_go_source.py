"""Materialize the shipping OpenShell Go module for builds and producer tests."""
from contextlib import contextmanager
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / "helpers/openshell-go/_src"


@contextmanager
def staged_source(source=SOURCE):
    with tempfile.TemporaryDirectory(prefix="yoloctl-openshell-go-") as work:
        module = Path(work).resolve() / "source"
        shutil.copytree(source, module)
        for declaration in module.rglob("go.mod.in"):
            declaration.rename(declaration.with_name("go.mod"))
        yield module


if __name__ == "__main__":
    with staged_source() as root:
        sys.exit(subprocess.run(sys.argv[1:], cwd=root, env=dict(os.environ, GOWORK="off")).returncode)
