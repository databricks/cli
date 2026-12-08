#!/usr/bin/env python3

import hashlib
import json
import os
import re
import stat
import subprocess
import sys
from pathlib import Path
from urllib.parse import quote


def cli(*arguments):
    result = subprocess.run([os.environ["CLI"], *arguments], cwd="generated", text=True, capture_output=True)
    if result.returncode:
        raise RuntimeError(f"CLI verification failed with exit code {result.returncode}")
    return result.stdout


phase, secret_id = sys.argv[1:]
config = Path("generated/resources/generated_secret.secret.yml")
overrides = Path("generated/.databricks/bundle/default/variable-overrides.json")
snapshot = Path("generated/.fidelity-before.json")
expected = os.environ["BUNDLE_VAR_secret_value"].replace("$${", "${")
configuration = config.read_text()
assert not Path("generated/resources/with.dots.secret.yml").exists(), (
    "invalid resource keys must not produce configuration"
)
assert [path.name for path in config.parent.glob("*.yml")] == [config.name], (
    "failed generation must not leave output files"
)
assert "--existing-id must not be empty" in Path("LOG.missing-id").read_text()
assert "must not contain path separators, dots, or brackets" in Path("LOG.invalid-key").read_text()
if phase == "unchanged":
    assert "already exists" in Path("LOG.no-force").read_text()
assert "fidelity-sentinel" not in configuration, "secret value leaked into generated YAML"
assert "default:" not in configuration, "generated secret variable must not have a default"
assert re.search(r"\$\{var\.[a-zA-Z0-9_]+\}", configuration), "secret must use a resolvable variable reference"
assert "*" in Path("generated/.databricks/.gitignore").read_text(), "secret overrides must be ignored by Git"
for logfile in Path(".").glob("LOG.*"):
    assert "fidelity-sentinel" not in logfile.read_text(errors="replace"), "secret value leaked into command logs"
if os.name != "nt":
    assert stat.S_IMODE(config.stat().st_mode) == 0o600, "generated YAML must be private"
    assert stat.S_IMODE(overrides.stat().st_mode) == 0o600, "secret overrides must be private"

digest = {str(path): hashlib.sha256(path.read_bytes()).hexdigest() for path in (config, overrides)}
if phase == "before":
    snapshot.write_text(json.dumps(digest))
elif phase == "unchanged":
    previous = json.loads(snapshot.read_text())
    changed = [path for path in digest if digest[path] != previous[path]]
    assert not changed, f"generation unexpectedly changed saved files: {changed}"

remote = json.loads(cli("api", "get", f"/api/2.1/unity-catalog/secrets/{quote(secret_id, safe='')}?include_value=true"))
assert remote["effective_value"] == expected, "round trip changed the actual remote secret value"
cli("bundle", "validate", "-o", "json")
if phase == "after":
    plan = json.loads(cli("bundle", "plan", "-o", "json"))
    assert all(entry["action"] == "skip" for entry in plan["plan"].values()), (
        "generated secret deployment must not drift"
    )
print("Secret configuration and actual value are preserved without plaintext YAML or logs.")
