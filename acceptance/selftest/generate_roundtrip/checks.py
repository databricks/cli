#!/usr/bin/env python3

import os
import sys
from pathlib import Path

sys.path.insert(0, str(Path(os.environ["TESTROOT"]) / "bin"))
from generate_roundtrip import check_plan_resources, compare, file_contents, input_only_fields, resolve

config = {
    "workspace": {"root_path": "/Workspace/root", "file_path": "/Workspace/root/files"},
    "resources": {"jobs": {"foo": {"permissions": [{"level": "${var.level}", "group_name": "users"}]}}},
    "var": {"level": "CAN_READ", "items": ["one", {"value": "${var.level}"}]},
}
state = {
    "jobs.foo": {"id": "123", "state": {}},
    "postgres_projects.project": {"id": "projects/project-1", "state": {}},
    "postgres_branches.branch": {"id": "projects/project-1/branches/production", "state": {}},
}


def rejects(function, expected):
    try:
        function()
    except AssertionError as error:
        assert expected in str(error), str(error)
    else:
        raise AssertionError(f"Expected failure containing {expected}")


assert resolve("${resources.jobs.foo.permissions[0].level}", config, state) == "CAN_READ"
assert resolve("${resources.jobs.foo.permissions[0]}", config, state) == {"level": "CAN_READ", "group_name": "users"}
assert resolve("${resources.jobs.foo.permissions}", config, state) == [{"level": "CAN_READ", "group_name": "users"}]
assert resolve("${var.items}", config, state) == ["one", {"value": "CAN_READ"}]
assert resolve("${resources.postgres_projects.project.name}", config, state) == "projects/project-1"
assert resolve("${resources.postgres_branches.branch.name}", config, state) == "projects/project-1/branches/production"
assert resolve("$${literal}", config, state) == "${literal}"
rejects(
    lambda: resolve('${resources.jobs.foo.permissions["0"]}', config, state),
    "Unsupported configuration reference syntax",
)
rejects(lambda: resolve("prefix-${var.items}", config, state), "Cannot interpolate structured configuration reference")
print("Reference resolution passed")

root = Path.cwd()
original = root / "original"
generated = root / "generated"


def check(expected, actual, path):
    compare(expected, actual, path, original, generated, config, config)


space = "resources.genie_spaces.foo.serialized_space"
check('{"version":1,"data_sources":{"tables":[1]}}', '{"data_sources":{"tables":[1]},"version":2}', space)
check('{"version":1}', '{"version":2,"data_sources":{}}', space)
rejects(
    lambda: check('{"version":1,"data_sources":{"tables":[1]}}', '{"version":2,"data_sources":{"tables":[]}}', space),
    "changes JSON content",
)
schema = "resources.vector_search_indexes.foo.direct_access_index_spec.schema_json"
check(
    '{"a":"integer","b":"array<long>","c":"short","d":"byte"}',
    '{"d":"tinyint","c":"smallint","b":"array<bigint>","a":"int"}',
    schema,
)
rejects(lambda: check('{"a":"integer"}', '{"a":"bigint"}', schema), "changes JSON content")
serialized_dashboard = "resources.dashboards.foo.serialized_dashboard"
check('{"pages":[{"name":"page"}]}', '{"pages":[{"pageType":"PAGE_TYPE_CANVAS","name":"page"}]}', serialized_dashboard)
rejects(
    lambda: check(
        '{"pages":[{"name":"page"}]}', '{"pages":[{"pageType":"PAGE_TYPE_GRID","name":"page"}]}', serialized_dashboard
    ),
    "changes JSON content",
)
rejects(
    lambda: check('{"pages":[{"name":"page"}]}', '{"pages":[{"name":"changed"}]}', serialized_dashboard),
    "changes JSON content",
)
print("JSON comparison passed")

assert input_only_fields("postgres_branches", {"parent": "projects/project", "replace_existing": False}) == {
    "replace_existing": False
}
assert input_only_fields("catalogs", {"name": "catalog", "comment": "readable"}) == {}
assert input_only_fields(
    "jobs",
    {
        "trigger": {"table_update": {"condition": "ALL_UPDATED", "table_names": ["source"]}},
        "triggers": [{"table_update": {"condition": "ANY_UPDATED", "table_names": ["other"]}}],
    },
) == {"trigger.table_update.condition": "ALL_UPDATED", "triggers[0].table_update.condition": "ANY_UPDATED"}
assert input_only_fields(
    "model_provider_services",
    {"config": {"custom": {"direct": {"api_key": {"plaintext": "actual-authored-value"}}}}},
) == {"config.custom.direct.api_key.plaintext": "actual-authored-value"}
assert (
    input_only_fields(
        "model_provider_services",
        {"config": {"custom": {"direct": {"api_key": {"secret_reference": {"name": "secrets/main.default.key"}}}}}},
    )
    == {}
)
assert input_only_fields(
    "materialization_sets",
    {"materialized_features": [{"feature_name": "feature", "offline_store_config": {"catalog_name": "cat"}}]},
) == {"materialized_features[0].offline_store_config": {"catalog_name": "cat"}}
assert input_only_fields(
    "apps",
    {
        "config": {
            "command": ["python", "app.py"],
            "env": [
                {"name": "GREETING", "value": "actual-authored-greeting"},
                {"name": "API_TOKEN", "value_from": "authored-resource"},
            ],
        }
    },
) == {"config.env[0].value": "actual-authored-greeting", "config.env[1].value_from": "authored-resource"}
print("Input-only selection passed")

dashboard = "resources.dashboards.foo.file_path"
check("dashboard.json", "dashboard.json", dashboard)
rejects(lambda: check("dashboard.json", "bad-dashboard.json", dashboard), "changes source contents")
check("explicit-dashboard.json", "bad-dashboard.json", dashboard)
rejects(lambda: check("explicit-dashboard.json", "dashboard.json", dashboard), "changes source contents")
app = "resources.apps.foo.source_code_path"
check("/Workspace/root/files/app", "/Workspace/root/files/app", app)
rejects(lambda: check("/Workspace/root/files/app", "/Workspace/root/files/bad-app", app), "changes source contents")
rejects(
    lambda: check("/Workspace/root/files/app", "/Workspace/root/files/missing-app", app), "changes source inventory"
)
binary = Path(os.environ["TESTROOT"]) / "bundle/resources/apps/thumbnail/red.png"
contents = binary.read_bytes()
assert contents.startswith(b"\x89PNG\r\n\x1a\n")
assert file_contents(binary) == contents
print("Source comparison passed")

check_plan_resources({"resources.jobs.foo": {"action": "skip"}}, ["jobs.foo"])
rejects(lambda: check_plan_resources({}, ["jobs.foo"]), "omits declared resources")
rejects(
    lambda: check_plan_resources({"resources.jobs.foo": {"action": "skip"}}, ["jobs.foo", "jobs.bar"]),
    "resources.jobs.bar",
)
print("Plan coverage passed")
