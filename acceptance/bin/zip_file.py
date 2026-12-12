#!/usr/bin/env python3
"""
Write a zip archive with a single file, keeping its permissions.

Usage: zip_file.py ARCHIVE FILE NAME_IN_ARCHIVE
"""

import os
import sys
import zipfile


def main():
    archive, path, name = sys.argv[1:]
    tmp = f"{archive}.{os.getpid()}.tmp"
    with zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as z:
        z.write(path, name)
    os.replace(tmp, archive)


if __name__ == "__main__":
    main()
