#!/usr/bin/env python3
"""
Compare two plans written by "bundle plan -o json": they must name the same resources, and
each resource must have the same action, the same "gone" and "state_only" flags, and the same
changed field paths with the same per-field actions (changes whose action is not "skip").

Usage: compare_plans.py A.json B.json
"""

import json
import sys


def load(path):
    with open(path) as f:
        data = json.load(f)
    result = {}
    for key, value in data["plan"].items():
        changes = value.get("changes") or {}
        fields = sorted(
            (p, c.get("action")) for p, c in changes.items() if (c or {}).get("action") not in (None, "skip")
        )
        flags = {"gone": bool(value.get("gone")), "state_only": bool(value.get("state_only"))}
        result[key] = (value.get("action"), fields, flags)
    return result


def main():
    a_path, b_path = sys.argv[1], sys.argv[2]
    a = load(a_path)
    b = load(b_path)
    diffs = 0
    for key in sorted(set(a) | set(b)):
        if key not in a or key not in b:
            print(f"{key}: only in {a_path if key in a else b_path}")
            diffs += 1
            continue
        if a[key][0] != b[key][0]:
            print(f"{key}: action {a[key][0]} in {a_path}, {b[key][0]} in {b_path}")
            diffs += 1
        if a[key][1] != b[key][1]:
            print(f"{key}: changed fields {a[key][1]} in {a_path}, {b[key][1]} in {b_path}")
            diffs += 1
        if a[key][2] != b[key][2]:
            print(f"{key}: flags {a[key][2]} in {a_path}, {b[key][2]} in {b_path}")
            diffs += 1
    if diffs:
        sys.exit(1)


if __name__ == "__main__":
    main()
