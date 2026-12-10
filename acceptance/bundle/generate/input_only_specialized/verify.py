#!/usr/bin/env python3

import json
import os
import stat
import sys
from pathlib import Path

authored = json.loads(Path("job.json").read_text())["trigger"]["table_update"]
inputs = json.loads(Path("inputs.json").read_text())
resources = json.loads(Path("LOG.config").read_text())["resources"]
generated = resources["jobs"]["generated_job"]["trigger"]["table_update"]
assert inputs["trigger.table_update.condition"] == authored["condition"]
assert generated == authored, (generated, authored)
print("Generated job preserves the actual authored trigger, including its input-only condition.")

phase = sys.argv[1]
app = resources["apps"]["generated_app"]
if phase == "incomplete":
    assert "config" not in app, "incomplete inline config must not override the source app.yml"
else:
    assert app["config"] == {
        "command": ["python", "app.py"],
        "env": [
            {"name": "GREETING", "value": "actual-authored-greeting"},
            {"name": "API_TOKEN", "value_from": "authored-resource"},
        ],
    }
assert app["git_source"] == {"branch": "main", "source_code_path": "app"}
remote = json.loads(Path("LOG.remote").read_text())
assert "git_source" not in remote, "the read API must not echo input-only git_source"
assert remote["default_git_source"] == app["git_source"]
assert remote["active_deployment"]["env_vars"] == [{"name": "GREETING"}, {"name": "API_TOKEN"}]
if phase == "preserve":
    assert app["lifecycle"]["started"] is True
    assert app["compute_size"] == "MEDIUM"
    assert app["forward_user_access_token"] is True
else:
    assert "started" not in app.get("lifecycle", {})
    assert "compute_size" not in app
    assert "forward_user_access_token" not in app
if os.name != "nt":
    for filename in Path("resources").glob("*.yml"):
        assert stat.S_IMODE(filename.stat().st_mode) == 0o600, "generated YAML must be private"
        if phase == "portable":
            filename.chmod(0o644)
if phase == "incomplete":
    print("Portable app generation leaves incomplete config in the source and omits server defaults.")
else:
    print(
        "Generated app preserves actual env inputs, Git source, and the requested start-state policy in private YAML."
    )
