#!/usr/bin/env python3
"""Check pending sdk-go changelog versions or refresh them for a bump PR."""

import argparse
import json
import re
import subprocess
from pathlib import Path

from validate_nextchanges import TRAILING_GROUP_RE

PREFIX = "github.com/databricks/sdk-go/"
PIN = re.compile(r"(`([^`\s]+)`[ \t]+)(v\d+\.\d+\.\d+(?:[-+][\w.+-]+)?\b)")


def refresh(text, versions, pr):
    r"""Update pinned versions and credit the bump only if a version changed.

    >>> versions = {"jobs": "v0.2.0", "uc/credentials": "v0.3.0"}
    >>> old = "[#5](https://github.com/databricks/cli/pull/5)"
    >>> bump = "[#9](https://github.com/databricks/cli/pull/9)"
    >>> entry = f"* Add `{PREFIX}jobs` v0.1.0 and `uc/credentials` v0.1.0."
    >>> want = f"* Add `{PREFIX}jobs` v0.2.0 and `uc/credentials` v0.3.0."
    >>> fixed = refresh(f"{entry} ({old})\n", versions, 9)
    >>> fixed == f"{want} ({old}, {bump})\n"
    True
    >>> refresh(fixed, versions, 10) == fixed
    True
    >>> refresh(f"{entry} ({old}, {bump})\n", versions, 9) == fixed
    True
    >>> short = "* Add `jobs` v0.1.0 and `uc/credentials` v0.3.0 for `other` v0.1.0."
    >>> corrected = refresh(short, versions, None)
      jobs: fragment v0.1.0, go.mod v0.2.0
      uc/credentials: fragment v0.3.0, go.mod v0.3.0
    >>> corrected == short.replace("v0.1.0", "v0.2.0", 1)
    True
    >>> refresh(short, versions, 9) == f"{corrected} ({bump})"
    True
    """

    def replace(match):
        label, name, version = match.groups()
        expected = versions.get(name.removeprefix(PREFIX))
        if expected is None:
            return match[0]
        if pr is None:
            print(f"  {name}: fragment {version}, go.mod {expected}")
        return label + expected

    updated = PIN.sub(replace, text)
    if updated == text or pr is None:
        return updated

    link = f"[#{pr}](https://github.com/databricks/cli/pull/{pr})"
    entry = updated.rstrip()
    group = TRAILING_GROUP_RE.search(entry)
    if group:
        if link in group["links"]:
            return updated
        end = group.end("links")
        return updated[:end] + f", {link}" + updated[end:]
    return entry + f" ({link})" + updated[len(entry) :]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--check", action="store_true", help="compare without writing")
    mode.add_argument("--pr", type=int, help="apply corrections and link this bump PR")
    args = parser.parse_args()
    if args.pr is not None and args.pr <= 0:
        parser.error("--pr must be a positive PR number")

    paths = sorted(Path(".nextchanges/dependency-updates").glob("sdk-go-*.md"))
    if not paths:
        return 0

    # Read pins without resolving dependencies (https://go.dev/ref/mod#go-mod-edit).
    mod = json.loads(subprocess.check_output(["go", "mod", "edit", "-json"]))
    versions = {}
    for dep in mod["Require"]:
        if dep["Path"].startswith(PREFIX):
            versions[dep["Path"].removeprefix(PREFIX)] = dep["Version"]

    stale = False
    for path in paths:
        if args.check:
            print(path)
        # Preserve the original line endings, including CRLF.
        text = path.read_bytes().decode()
        updated = refresh(text, versions, args.pr)
        if updated != text:
            stale = True
            if not args.check:
                path.write_bytes(updated.encode())
    return int(args.check and stale)


if __name__ == "__main__":
    raise SystemExit(main())
