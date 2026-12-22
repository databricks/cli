#!/usr/bin/env python3
"""List the rules of the spec that no test bundle fires.

    firing.py SPEC UNFIRED FIRED_JSON...

Each FIRED_JSON is the fired.json the corpus tool writes next to its report (a run with -side interp):
the rules of the stage by spec line, and how often each fired over the pairs of the run. A rule fires
when it applies: a check or an alias that reports, a drop whose guard holds, any other rule whose
expression gives the value of its field.

The rules that fire in none of the runs are compared with UNFIRED, the list of the rules that are
known not to fire, one rule id per line (`header#kind#n`, the n-th rule of that kind under the header)
followed by the reason. The exit status is 1 when a rule that is not listed never fires, or a listed
rule fires: add a test bundle for the first (bundle/spec/testdata), drop the entry of the second.
"""

import json
import sys
from pathlib import Path

import lint


def rule_ids(src):
    """spec line -> rule id."""
    count = {}
    ids = {}
    for line, head, kind in lint.headers(src):
        n = count.get((head, kind), 0) + 1
        count[(head, kind)] = n
        ids[line] = f"{head}#{kind}#{n}"
    return ids


def main():
    if len(sys.argv) < 4:
        print(__doc__, file=sys.stderr)
        return 2
    spec, unfired_file, runs = sys.argv[1], sys.argv[2], sys.argv[3:]
    ids = rule_ids(Path(spec).read_text(encoding="utf-8"))
    rules, fired = {}, {}
    for run in runs:
        data = json.loads(Path(run).read_text(encoding="utf-8"))
        rules.update(data["rules"])
        for line, n in data["fired"].items():
            fired[line] = fired.get(line, 0) + n
    listed = {}
    for ln in Path(unfired_file).read_text(encoding="utf-8").splitlines():
        ln = ln.strip()
        if ln and not ln.startswith("#"):
            rid, _, reason = ln.partition("  ")
            listed[rid.strip()] = reason.strip()
    unfired = {}
    for line in sorted(rules, key=int):
        if not fired.get(line):
            unfired[ids.get(int(line), f"line {line}")] = f"{line} {rules[line]}"
    bad = 0
    for rid, where in unfired.items():
        if rid not in listed:
            print(f"{spec}:{where.split()[0]}: never fires and is not in {unfired_file}: {rid}")
            bad += 1
    for rid in listed:
        if rid not in unfired:
            print(f"{unfired_file}: {rid} fires (or is no rule of the spec): drop the entry")
            bad += 1
    print(f"{len(rules)} rules, {len(unfired)} never fire, {len(listed)} listed in {unfired_file}, {bad} findings")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
