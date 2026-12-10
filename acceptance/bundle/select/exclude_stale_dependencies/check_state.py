#!/usr/bin/env python3

import json
import os
from pathlib import Path
import shutil
import sys

sys.path.insert(0, str(Path(shutil.which("print_state.py")).parent))
from print_state import get_file_resources, get_resources_for_lookup

if os.environ.get("DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY") == "true":
    resources = get_resources_for_lookup(None)
else:
    resources = get_file_resources(None)

entry = resources["jobs.deferred"]
state = entry["state"]
assert state["tasks"][0]["run_job_task"]["job_id"] == int(sys.argv[2]), state
path = Path("saved-state.json")
if sys.argv[1] == "save":
    path.write_text(json.dumps(state))
else:
    saved = json.loads(path.read_text())
    assert state == saved, {"before": saved, "after": state}

expected = []
if sys.argv[1] == "edge":
    expected = [{"node": "resources.jobs.prerequisite", "label": "${resources.jobs.prerequisite.id}"}]
assert entry["depends_on"] == expected, f"unexpected saved dependencies: {entry['depends_on']}"
print("OK: saved resource values and dependency edges match")
