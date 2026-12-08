#!/usr/bin/env python3

import json
from pathlib import Path

resources = json.loads(Path("LOG.config").read_text())["resources"]
assert set(resources) == {"jobs", "sql_warehouses"}
for group, key in (("jobs", "job"), ("sql_warehouses", "sql_warehouse")):
    assert set(resources[group]) == {key}
    assert "permissions" not in resources[group][key]
assert {filename.name for filename in Path("resources").glob("*.yml")} == {
    "job.job.yml",
    "sql_warehouse.sql_warehouse.yml",
}, "failed reads must not write configuration"
print("Portable ACL denial succeeds; strict adoption and unrelated failures leave no output.")
