#!/usr/bin/env python3
"""
List files in zip archive
"""

import argparse
import zipfile

parser = argparse.ArgumentParser()
parser.add_argument("zip_paths", nargs="*")
parser.add_argument("--modes", action="store_true", help="prefix each entry with its unix file mode (octal)")
args = parser.parse_args()

for zip_path in args.zip_paths:
    with zipfile.ZipFile(zip_path.strip()) as z:
        for info in z.infolist():
            if args.modes:
                print(f"{info.external_attr >> 16:o} {info.filename}")
            else:
                print(info.filename)
