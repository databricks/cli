#!/usr/bin/env python3
"""
Extract a zip archive, or print its members, like a subset of Info-ZIP unzip.
Windows runners don't ship unzip.

  unzip.py -p ARCHIVE PATTERN...   print members matching any pattern (fnmatch, * matches /)
  unzip.py -d DIR ARCHIVE          extract everything into DIR
"""

import argparse
import fnmatch
import sys
import zipfile

parser = argparse.ArgumentParser()
group = parser.add_mutually_exclusive_group(required=True)
group.add_argument("-p", action="store_true", help="print matching members to stdout")
group.add_argument("-d", metavar="DIR", help="extract into DIR")
parser.add_argument("archive")
parser.add_argument("patterns", nargs="*")
args = parser.parse_args()

with zipfile.ZipFile(args.archive) as z:
    if args.d:
        if args.patterns:
            parser.error("-d extracts the whole archive; patterns are not supported")
        z.extractall(args.d)
    else:
        if not args.patterns:
            parser.error("-p needs at least one pattern")
        matched = [name for name in z.namelist() if any(fnmatch.fnmatchcase(name, p) for p in args.patterns)]
        if not matched:
            sys.exit(f"{args.archive}: no members match {args.patterns}")
        for name in matched:
            sys.stdout.buffer.write(z.read(name))
        sys.stdout.buffer.flush()
