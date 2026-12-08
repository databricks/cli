#!/usr/bin/env python3

import json
import sys
from pathlib import Path

authored = json.loads(Path("job.json").read_text())["trigger"]["table_update"]
inputs = json.loads(Path("inputs.json").read_text())
resources = json.loads(Path("LOG.config").read_text())["resources"]
generated = resources["jobs"]["generated_job"]["trigger"]["table_update"]
assert inputs["trigger.table_update.condition"] == authored["condition"]
assert generated == authored, (generated, authored)
print("Generated job preserves the actual authored trigger, including its input-only condition.")

app = resources["apps"]["generated_app"]
assert app["config"] == {
    "command": ["python", "app.py"],
    "env": [
        {"name": "GREETING", "value": "actual-authored-greeting"},
        {"name": "API_TOKEN", "value_from": "authored-resource"},
    ],
}
if sys.argv[1] == "preserve":
    assert app["lifecycle"]["started"] is True
else:
    assert "started" not in app.get("lifecycle", {})
print("Generated app preserves the command and actual authored env inputs with the requested start-state policy.")
