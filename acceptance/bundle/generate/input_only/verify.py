#!/usr/bin/env python3

import json
import os
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(os.environ["TESTROOT"]) / "bin"))

from generate_roundtrip import resolve
from print_state import get_file_resources, get_resources_for_lookup


def configuration(directory, command):
    result = subprocess.run(
        [os.environ["CLI"], "bundle", command, "-o", "json"],
        cwd=directory,
        text=True,
        capture_output=True,
        check=True,
    )
    return json.loads(result.stdout)


if sys.argv[1] == "setup":
    assert json.loads(Path("LOG.create-source-table").read_text())["status"]["state"] == "SUCCEEDED"
elif sys.argv[1] == "errors":
    assert not list(Path("generated").glob("resources/*")), "failed generation wrote configuration"
    assert "supply their actual values with --input-only-fields" in Path("LOG.missing").read_text()
    assert "must be a JSON object" in Path("LOG.not-object").read_text()
    assert "is not an input-only field" in Path("LOG.readable").read_text()
    assert "invalid generated postgres_synced_tables configuration" in Path("LOG.invalid-type").read_text()
    assert "unknown field: invented" in Path("LOG.unknown-field").read_text()
    print("Invalid or missing inputs leave no generated resource files.")
else:
    source_config = configuration(".", "validate")
    state = (
        get_resources_for_lookup(None)
        if os.environ.get("DATABRICKS_BUNDLE_DEPLOYMENT_HISTORY") == "true"
        else get_file_resources(None)
    )
    source = resolve(
        source_config["resources"]["postgres_synced_tables"]["source_table"],
        source_config,
        state,
    )
    generated = configuration("generated", "validate")["resources"]["postgres_synced_tables"]["generated_table"]
    inputs = json.loads(Path("inputs.json").read_text())
    assert generated["synced_table_id"] == source["synced_table_id"]
    for field, expected in inputs.items():
        assert source[field] == expected, f"supplement differs from authored {field}"
        assert generated[field] == expected, f"generation changed authored {field}"
    print("Every supplied value matches the source before binding.")
