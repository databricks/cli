#!/usr/bin/env python3
"""
Print id of the resource from the state. Update ACC_REPLS for a given ID.

 Example: read_id.py foo
 Output job_id, e.g. "5555" and update ACC_REPLS to replace "5555" with [FOO_ID]

Usage: <group> <name> [attr...]
"""

import argparse
import json
import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from add_repl import add_repl, id_repl_name
from print_requests import read_json_many
from print_state import get_resources_for_lookup, get_state_file


def get_id_terraform(filename, name):
    raw = open(filename).read()
    data = json.loads(raw)
    available = []
    for r in data["resources"]:
        r_name = r["name"]
        available.append(r_name)
        if r_name == name:
            for inst in r["instances"]:
                attribute_values = inst.get("attributes") or {}
                # Try "id" first, fall back to "name" for postgres resources
                return attribute_values.get("id") or attribute_values.get("name")

    print(f"Cannot find resource with {name=}. Available: {available}", file=sys.stderr)


def get_id_recorded(target, name):
    """Find a recorded resource's id by its bare name ("foo"), scanning the resource list.

    The GET resource API would be the direct lookup, but it needs the full resource key
    ("jobs.foo"), and callers pass only the leaf name - matching how user-visible commands
    take a bare name ("bundle run my_job"), which DABs allows because it enforces name
    uniqueness across types. So list and match on the leaf instead. Switching to GET is a
    reasonable follow-up; it likely needs the service to key resources by name as well.
    """
    resources = get_resources_for_lookup(target)
    for key, value in resources.items():
        if key.split(".")[1] == name:
            return value["id"]

    print(f"Cannot find recorded resource with {name=}. Available: {list(resources)}", file=sys.stderr)


def get_id_direct(filename, name):
    raw = open(filename).read()
    if filename.endswith(".wal"):
        state_map = {entry["k"]: entry.get("v") for entry in read_json_many(raw) if "k" in entry}
    else:
        state_map = json.loads(raw)["state"]

    for key, value in state_map.items():
        if key.split(".")[2] == name:
            return (value or {}).get("__id__")

    print(f"Cannot find resource with {name=}. Available: {list(state_map.keys())}", file=sys.stderr)


def main():
    parser = argparse.ArgumentParser()
    source = parser.add_mutually_exclusive_group()
    source.add_argument("-t", "--target")
    source.add_argument("--state-file", help="Read an exact state or WAL file, including an entrypoint's cache")
    parser.add_argument("--backup", action="store_true")
    parser.add_argument("name")
    args = parser.parse_args()

    if args.state_file and args.backup:
        parser.error("--state-file cannot be combined with --backup")

    if not args.state_file and os.environ.get("DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY") == "true":
        id = get_id_recorded(args.target, args.name)
    else:
        filename = args.state_file or get_state_file(args.target, args.backup)
        if filename.endswith(".tfstate"):
            id = get_id_terraform(filename, args.name)
        else:
            id = get_id_direct(filename, args.name)

    if id:
        print(id)
        add_repl(str(id), id_repl_name(args.name))


if __name__ == "__main__":
    main()
