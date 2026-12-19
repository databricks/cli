#!/usr/bin/env python3
"""
Package a Linux CLI binary as a wheel like the `databricks` package on PyPI, so a
job environment can install it.

Usage: cli_wheel.py OUT_DIR ARCH SOURCE

ARCH is amd64, arm64, or host (the architecture of this machine). SOURCE is the
CLI binary, or a release archive (databricks_cli_linux_<arch>.zip) holding it.
"""

import platform
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO_ROOT / "tools"))

import build_cli_wheels  # noqa: E402

HOST_ARCH = {"x86_64": "amd64", "aarch64": "arm64"}


def main():
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    out_dir, arch, source = Path(sys.argv[1]), sys.argv[2], Path(sys.argv[3])
    if arch == "host":
        arch = HOST_ARCH[platform.machine()]
    if source.suffix == ".zip":
        binary = build_cli_wheels.extract_binary(source, "databricks")
    else:
        binary = source.read_bytes()
    out_dir.mkdir(parents=True, exist_ok=True)
    build_cli_wheels.build_wheel(
        out_dir,
        "0.0.0",
        build_cli_wheels.PLATFORMS[("linux", arch)],
        "databricks",
        binary,
        (REPO_ROOT / "LICENSE").read_bytes(),
    )


if __name__ == "__main__":
    main()
