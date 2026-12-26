#!/usr/bin/env python3
"""
Print selected attributes from the bundle state.

Usage: <group> <name> [attr...]
"""

import json
import os
import sys

sys.path.insert(0, os.path.dirname(__file__))
from print_state import get_direct_state_file, get_resources, use_file_state


def print_resource_direct(filename, group, name, *attrs):
    # A missing state file (e.g. after destroy removes it) means the resource's
    # state is not there, same as a missing entry within the file.
    if not os.path.exists(filename):
        print(f"State not found for {group}.{name} in {filename}")
        return
    raw = open(filename).read()
    data = json.loads(raw)
    state_map = data["state"]
    result = state_map.get(f"resources.{group}.{name}")

    if result is None:
        print(f"State not found for {group}.{name} in {filename}")
        return

    state = result.get("state", {})
    state.setdefault("id", result.get("__id__"))
    values = [f"{x}={state.get(x)!r}" for x in attrs]
    print(group, name, " ".join(values))


def print_resource_recorded(group, name, *attrs):
    result = get_resources(None).get(f"{group}.{name}")
    if result is None:
        # Recorded state lives in deployment history, not on disk, so name that rather than a
        # file (the Repl normalizes it to match the file-based variants).
        print(f"State not found for {group}.{name} in deployment history")
        return

    state = dict(result["state"])
    state.setdefault("id", result["id"])
    values = [f"{x}={state.get(x)!r}" for x in attrs]
    print(group, name, " ".join(values))


DEFAULT_STATE_FILE = ".databricks/bundle/default/resources.json"

if os.environ.get("DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY") != "true":
    print_resource_direct(DEFAULT_STATE_FILE, *sys.argv[1:])
elif use_file_state(None):
    # The file use_file_state checked, which is not the default one when the only target has another name.
    print_resource_direct(get_direct_state_file(None), *sys.argv[1:])
else:
    print_resource_recorded(*sys.argv[1:])
