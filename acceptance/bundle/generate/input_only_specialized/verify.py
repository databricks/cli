#!/usr/bin/env python3

import json
from pathlib import Path

authored = json.loads(Path("job.json").read_text())["trigger"]["table_update"]
inputs = json.loads(Path("inputs.json").read_text())
generated = json.loads(Path("LOG.config").read_text())["resources"]["jobs"]["generated_job"]["trigger"]["table_update"]
assert inputs["trigger.table_update.condition"] == authored["condition"]
assert generated == authored, (generated, authored)
print("Generated job preserves the actual authored trigger, including its input-only condition.")
