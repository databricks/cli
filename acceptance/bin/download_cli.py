#!/usr/bin/env python3
"""
Download a released CLI into DIR, unless it is there already, and print the path of its executable.

Usage: download_cli.py VERSION DIR
"""

import io
import os
import platform
import sys
import urllib.request
import zipfile
from pathlib import Path

GOOS = {"linux": "linux", "darwin": "darwin", "win32": "windows"}
GOARCH = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}


def main():
    version, directory = sys.argv[1:]
    goos = GOOS[sys.platform]
    name = "databricks.exe" if goos == "windows" else "databricks"
    path = Path(directory) / name
    if not path.exists():
        arch = GOARCH[platform.machine().lower()]
        url = (
            f"https://github.com/databricks/cli/releases/download/v{version}/databricks_cli_{version}_{goos}_{arch}.zip"
        )
        with urllib.request.urlopen(url) as response:
            archive = zipfile.ZipFile(io.BytesIO(response.read()))
        path.parent.mkdir(parents=True, exist_ok=True)
        # Written next to the target and renamed, so an interrupted download is never mistaken for a complete one.
        tmp = path.with_name(f"{name}.{os.getpid()}.tmp")
        tmp.write_bytes(archive.read(name))
        tmp.chmod(0o755)
        os.replace(tmp, path)
    # No newline: on Windows it would be "\r\n", and bash's $(...) strips only the "\n".
    sys.stdout.write(path.as_posix())


if __name__ == "__main__":
    main()
