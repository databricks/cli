#!/usr/bin/env python3

import sys
from pathlib import Path

phase = sys.argv[1]
overrides = Path("generated/.databricks/bundle/default/variable-overrides.json")
assert not list(Path("generated/resources").glob("*.secret.yml")), "collision must not create generated YAML"
if phase == "overrides":
    assert overrides.read_bytes() == Path("collision-overrides.json").read_bytes(), "existing overrides changed"
    log = Path("LOG.override-collision").read_text()
else:
    assert not overrides.exists(), "collision must not create variable overrides"
    assert Path("generated/resources/collision.yml").read_bytes() == Path("collision-variables.yml").read_bytes()
    log = Path("LOG.definition-collision").read_text()
assert 'variable "generated_secret_value" already exists' in log
assert "choose a different --key or use --force" in log
assert "fidelity-sentinel" not in log, "secret value leaked into diagnostic"
print("Existing variable and override bytes are unchanged; no generated secret file was written.")
