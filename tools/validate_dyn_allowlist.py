#!/usr/bin/env python3
"""Keep the no-libs-dyn list of .golangci.yaml equal to the packages that import libs/dyn.

depguard stops a package outside the list from importing libs/dyn. This check stops
the list from keeping a package that no longer imports it, which could then import it
again unnoticed.
"""

import re
import subprocess
import sys
from pathlib import Path

IMPORT = '"github.com/databricks/cli/libs/dyn'
ENTRY = re.compile(r'^\s*- "!\$\{config-path\}/(.+)/(\*\.go|\*_test\.go)"$')


def listed(config):
    """Return {directory: pattern} for the entries of the no-libs-dyn rule."""
    entries = {}
    in_rule = False
    for line in config.splitlines():
        if line.strip() == "no-libs-dyn:":
            in_rule = True
        elif in_rule and line.strip() == "deny:":
            break
        elif in_rule and (m := ENTRY.match(line)):
            entries[m.group(1)] = m.group(2)
    return entries


def importers(files):
    """Return {directory: pattern} for the Go files that import libs/dyn."""
    entries = {}
    for file in files:
        directory = str(Path(file).parent.as_posix())
        if not file.endswith("_test.go"):
            entries[directory] = "*.go"
        else:
            entries.setdefault(directory, "*_test.go")
    return entries


def main():
    files = subprocess.run(
        ["git", "grep", "-l", "--fixed-strings", IMPORT, "--", "*.go", ":!libs/dyn"],
        capture_output=True,
        text=True,
    ).stdout.split()
    want = importers(files)
    have = listed(Path(".golangci.yaml").read_text())

    errors = []
    for directory in sorted(have.keys() - want.keys()):
        errors.append(f"{directory}: no longer imports libs/dyn; remove its entry")
    for directory in sorted(want.keys() - have.keys()):
        errors.append(f"{directory}: imports libs/dyn but has no entry; see .agents/rules/libs-dyn.md")
    for directory in sorted(want.keys() & have.keys()):
        if want[directory] != have[directory]:
            errors.append(f"{directory}: entry is {have[directory]}, the importing files need {want[directory]}")
    if list(have) != sorted(have):
        errors.append("entries are not sorted")

    for error in errors:
        print(f".golangci.yaml no-libs-dyn: {error}", file=sys.stderr)
    return 1 if errors else 0


if __name__ == "__main__":
    sys.exit(main())
