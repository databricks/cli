#!/usr/bin/env python3
# /// script
# requires-python = ">=3.12"
# ///
"""Check pending sdk-go changelog versions or refresh them for a bump PR."""

import argparse
import json
import re
import subprocess
from pathlib import Path

from validate_nextchanges import TRAILING_GROUP_RE

PREFIX = "github.com/databricks/sdk-go/"
NAME = r"`[^`\s]+`"
NAMES = rf"{NAME}(?:(?:,\s+|,?\s+and\s+){NAME})*"
VERSION = r"v\d+\.\d+\.\d+(?:[-+][\w.+-]+)?\b"
VERSION_REF = rf"(?:{VERSION}|\[{VERSION}\](?:\([^)]+\))?)"
# Keep the source version in the label so only the target tracks go.mod.
CHANGE = rf"(?:(?:from\s+)?{VERSION_REF}\s+)?to\s+"
PIN = re.compile(rf"(({NAMES})\s+(?:modules?\s+)?(?:{CHANGE})?)({VERSION_REF})")
REMOVAL = re.compile(r"^\s*\*\s+(?:remove[ds]?|drop(?:s|ped)?)\b", re.IGNORECASE)


def refresh(text, versions, pr):
    r"""Return the fragment with updated versions.

    With pr=None (--check), print diagnostics to stdout and return the corrected
    text without adding a PR link. Otherwise, link the PR only if a version changes.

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
      other: unmatched version v0.1.0
    >>> corrected == short.replace("v0.1.0", "v0.2.0", 1)
    True
    >>> refresh(short, versions, 9) == f"{corrected} ({bump})"
    True
    >>> history = "* Bump `jobs` v0.1.0 to v0.2.0."
    >>> refresh(history, versions, 9) == history
    True
    >>> versions["jobs"] = "v0.3.0"
    >>> refresh(history, versions, None)
      jobs: fragment v0.2.0, go.mod v0.3.0
    '* Bump `jobs` v0.1.0 to v0.3.0.'
    >>> refresh(history, versions, 9) == f"* Bump `jobs` v0.1.0 to v0.3.0. ({bump})"
    True
    >>> entry = "* Bump `uc/credentials` from v0.1.0 to v0.2.0."
    >>> fixed = refresh(entry, versions, 9)
    >>> fixed == f"* Bump `uc/credentials` from v0.1.0 to v0.3.0. ({bump})"
    True
    >>> refresh(fixed, versions, 9) == fixed
    True
    >>> update = f"* Update `{PREFIX}jobs` to v0.2.0."
    >>> refresh(update, versions, 9) == update.replace("v0.2.0", "v0.3.0") + f" ({bump})"
    True
    >>> module = f"* Bump the `{PREFIX}jobs` module to v0.2.0."
    >>> refresh(module, versions, None)
      github.com/databricks/sdk-go/jobs: fragment v0.2.0, go.mod v0.3.0
    '* Bump the `github.com/databricks/sdk-go/jobs` module to v0.3.0.'
    >>> refresh("* Update the SDK.", versions, None)
      Warning: no version matched. Review this entry manually.
    '* Update the SDK.'
    >>> url = "https://example.test/releases"
    >>> linked = f"* Add `jobs` [v0.1.0]({url}). ({old})"
    >>> refresh(linked, versions, 9) == f"* Add `jobs` [v0.3.0]({url}). ({old}, {bump})"
    True
    >>> pinned = f"* Add `jobs` [v0.1.0]({url}/v0.1.0)."
    >>> refresh(pinned, versions, 9)
    Traceback (most recent call last):
        ...
    ValueError: `jobs` links to v0.1.0 but go.mod requires v0.3.0. Review the link.
    >>> current = pinned.replace("v0.1.0", "v0.3.0")
    >>> refresh(current, versions, 9) == current
    True
    >>> source = f"* Update `jobs` from [v0.1.0]({url}/v0.1.0) to "
    >>> refresh(source + "v0.2.0.", versions, 9) == source + f"v0.3.0. ({bump})"
    True
    >>> shared = "* Bump `jobs` and `pipelines` from v0.1.0 to v0.2.0."
    >>> versions["pipelines"] = "v0.3.0"
    >>> refresh(shared, versions, None)
      jobs: fragment v0.2.0, go.mod v0.3.0
      pipelines: fragment v0.2.0, go.mod v0.3.0
    '* Bump `jobs` and `pipelines` from v0.1.0 to v0.3.0.'
    >>> versions["pipelines"] = "v0.2.0"
    >>> refresh(shared, versions, 9)
    Traceback (most recent call last):
        ...
    ValueError: `jobs` and `pipelines` require different versions. List each separately.
    >>> removed = f"* Remove `{PREFIX}missing` v0.1.0. ({old})"
    >>> refresh(removed, versions, 9) == removed
    True
    >>> refresh(removed, versions, None) == removed
      github.com/databricks/sdk-go/missing: skipped removed version v0.1.0
    True
    >>> dropped = removed.replace("Remove", "Drop")
    >>> refresh(dropped, versions, 9) == dropped
    True
    >>> for verb in ("Removed", "Dropped", "Removes", "Drops", "remove", "DROP"):
    ...     entry = removed.replace("Remove", verb)
    ...     assert refresh(entry, versions, 9) == entry
    >>> entry = f"* Remove the direct dependency on `{PREFIX}jobs` v0.1.0. ({old})"
    >>> refresh(entry, versions, 9) == entry
    True
    >>> refresh(entry, versions, None) == entry
      github.com/databricks/sdk-go/jobs: skipped removed version v0.1.0
    True
    >>> refresh(f"* Add `{PREFIX}missing` v0.1.0.", versions, None)
    Traceback (most recent call last):
        ...
    ValueError: github.com/databricks/sdk-go/missing v0.1.0 has no requirement in go.mod
    """

    # A removed direct dependency can still appear in go.mod as an indirect one.
    removal = REMOVAL.match(text)

    def replace(match):
        label, names, target = match.groups()
        version, *linked_versions = re.findall(VERSION, target)
        requirements = set()
        for token in re.findall(NAME, names):
            name = token[1:-1]
            if removal:
                if pr is None:
                    print(f"  {name}: skipped removed version {version}")
                continue
            expected = versions.get(name.removeprefix(PREFIX))
            if expected is None:
                if name.startswith(PREFIX):
                    raise ValueError(f"{name} {version} has no requirement in go.mod")
                if pr is None:
                    print(f"  {name}: unmatched version {version}")
                continue
            if pr is None:
                print(f"  {name}: fragment {version}, go.mod {expected}")
            requirements.add(expected)

        if not requirements:
            return match[0]
        if len(requirements) > 1:
            raise ValueError(f"{names} require different versions. List each separately.")
        expected = requirements.pop()
        for linked in linked_versions:
            if linked != expected:
                error = f"{names} links to {linked} but go.mod requires {expected}."
                raise ValueError(f"{error} Review the link.")
        return label + target.replace(version, expected, 1)

    updated, matches = PIN.subn(replace, text)
    if pr is None and not matches:
        print("  Warning: no version matched. Review this entry manually.")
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

    changes = {}
    for path in paths:
        if args.check:
            print(path)
        # Preserve the original line endings, including CRLF.
        text = path.read_bytes().decode()
        try:
            updated = refresh(text, versions, args.pr)
        except ValueError as err:
            raise SystemExit(f"{path}: {err}") from err
        if updated != text:
            changes[path] = updated

    if args.check:
        return int(bool(changes))
    for path, updated in changes.items():
        path.write_bytes(updated.encode())
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
