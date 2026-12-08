#!/usr/bin/env python3

import json
from pathlib import Path

resources = json.loads(Path("LOG.config").read_text())["resources"]
assert set(resources) == {"jobs", "sql_warehouses", "secret_scopes"}
for group, key in (("jobs", "job"), ("sql_warehouses", "sql_warehouse"), ("secret_scopes", "secret_scope")):
    assert set(resources[group]) == {key}
    assert "permissions" not in resources[group][key]
assert {filename.name for filename in Path("resources").glob("*.yml")} == {
    "job.job.yml",
    "sql_warehouse.sql_warehouse.yml",
    "secret_scope.secret_scope.yml",
}, "failed reads must not write configuration"
print("Portable ACL and principal read failures warn; strict adoption and resource failures leave no output.")
