#!/usr/bin/env python3

import json
import os
import sys
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(os.environ["TESTROOT"]) / "bin"))
from generate_roundtrip import (
    check_identities,
    check_plan_resources,
    check_resource_set,
    compare,
    file_contents,
    input_only_fields,
    read_baselines,
    readable_resource,
    resolve,
    resource_nodes,
)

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


def check(expected, actual, path, readable=None):
    compare(expected, actual, path, original, generated, config, config, readable=readable)


job = "resources.jobs.foo"
authored_job = {"tags": {"perm_group": "users"}}
rejects(
    lambda: check(authored_job, {"tags": {"perm_group": "users", "injected": "changed"}}, job),
    "adds resources.jobs.foo.tags.injected",
)
rejects(lambda: check(authored_job, {"tags": {}}, job), "loses resources.jobs.foo.tags.perm_group")
rejects(
    lambda: check(authored_job, {"tags": {"perm_group": "changed"}}, job, {"tags": {"perm_group": "changed"}}),
    "changes resources.jobs.foo.tags.perm_group",
)
rejects(
    lambda: check(authored_job, {"tags": {}}, job, authored_job),
    "loses resources.jobs.foo.tags.perm_group",
)
readable_job = {**authored_job, "max_concurrent_runs": 1}
check(authored_job, readable_job, job, readable_job)
check(authored_job, authored_job, job, readable_job)
rejects(
    lambda: check(authored_job, {**readable_job, "max_concurrent_runs": 2}, job, readable_job),
    "changes resources.jobs.foo.max_concurrent_runs",
)
rejects(
    lambda: check(authored_job, {"tags": {"perm_group": "users", "injected": "changed"}}, job, readable_job),
    "adds resources.jobs.foo.tags.injected",
)
rejects(
    lambda: check({"tasks": [{"task_key": "task"}]}, {"tasks": [{"task_key": "task", "injected": "changed"}]}, job),
    "adds resources.jobs.foo.tasks[0].injected",
)
check({"name": "job", "id": "old"}, {"name": "job", "id": "new"}, job)
rejects(
    lambda: check({"tags": {"id": "old"}}, {"tags": {"id": "new"}}, job),
    "changes resources.jobs.foo.tags.id",
)

permissions = job + ".permissions"
reader = {"level": "CAN_VIEW", "group_name": "users"}
owner = {"level": "IS_OWNER", "user_name": "owner@example.test"}
injected = {"level": "CAN_MANAGE", "group_name": "extra"}
check([reader, owner], [owner, reader], permissions)
rejects(lambda: check([reader], [reader, injected], permissions), "changes access control")
rejects(lambda: check([reader], [{**reader, "level": "CAN_MANAGE"}], permissions), "loses access control")
rejects(lambda: check([reader], [reader, reader], permissions), "changes access control")
check([reader], [owner, reader], permissions, [reader, owner])
rejects(lambda: check([reader], [reader], permissions, [reader, owner]), "changes access control")
rejects(lambda: check([reader], [owner, reader, injected], permissions, [reader, owner]), "changes access control")
rejects(lambda: check([reader], [owner, reader, owner], permissions, [reader, owner]), "changes access control")
check({}, {"permissions": [reader, owner]}, job, {"permissions": [owner, reader]})
rejects(lambda: check({}, {}, job, {"permissions": [owner]}), "loses resources.jobs.foo.permissions")

grants = "resources.schemas.foo.grants"
grant = {"principal": "users", "privileges": ["USE_SCHEMA", "CREATE_TABLE"]}
check([grant], [{**grant, "privileges": ["CREATE_TABLE", "USE_SCHEMA"]}], grants)
rejects(
    lambda: check([grant], [grant, {"principal": "extra", "privileges": ["MANAGE"]}], grants),
    "changes access control",
)
check(
    [{"principal": "users", "privileges": ["ALL_PRIVILEGES"]}],
    [{"principal": "users", "privileges": ["SELECT", "ALL_PRIVILEGES"]}],
    grants,
)
for excluded in ("EXTERNAL_USE_LOCATION", "EXTERNAL_USE_SCHEMA", "MANAGE", "READ_METADATA"):
    rejects(
        lambda excluded=excluded: check(
            [{"principal": "users", "privileges": ["ALL_PRIVILEGES"]}],
            [{"principal": "users", "privileges": ["ALL_PRIVILEGES", excluded]}],
            grants,
        ),
        "loses access control",
    )

secret_permissions = "resources.secret_scopes.foo.permissions"
secret_reader = {"group_name": "users", "level": "READ"}
secret_baseline = [{"principal": "users", "level": "READ"}, {"principal": "owner@example.test", "level": "MANAGE"}]
check(
    [secret_reader],
    [secret_reader, {"user_name": "owner@example.test", "level": "MANAGE"}],
    secret_permissions,
    secret_baseline,
)
rejects(
    lambda: check(
        [secret_reader],
        [{"user_name": "users", "level": "READ"}, {"user_name": "owner@example.test", "level": "MANAGE"}],
        secret_permissions,
        secret_baseline,
    ),
    "loses access control",
)

with patch(
    "generate_roundtrip.run",
    return_value=json.dumps(
        {
            "access_control_list": [
                {"group_name": "users", "all_permissions": [{"permission_level": "CAN_VIEW"}]},
                {"user_name": "owner@example.test", "all_permissions": [{"permission_level": "IS_OWNER"}]},
                {"group_name": "inherited", "all_permissions": [{"permission_level": "CAN_MANAGE", "inherited": True}]},
            ]
        }
    ),
) as read:
    baseline = read_baselines({job: {"remote_state": readable_job}}, {"jobs.foo": "123"})["jobs.foo"]
    assert baseline == {**readable_job, "permissions": [reader, owner]}
    read.assert_called_once_with("-o", "json", "permissions", "get", "jobs", "123")
with patch(
    "generate_roundtrip.run",
    side_effect=[
        '{"privilege_assignments":[],"next_page_token":"next"}',
        json.dumps({"privilege_assignments": [grant]}),
    ],
) as read:
    baseline = read_baselines(
        {"resources.schemas.foo": {"remote_state": {"name": "schema"}}}, {"schemas.foo": "catalog.schema"}
    )["schemas.foo"]
    assert baseline["grants"] == [grant]
    assert read.call_count == 2
    assert read.call_args.args == ("-o", "json", "grants", "get", "schema", "catalog.schema", "--page-token", "next")
with patch("generate_roundtrip.run", return_value='[{"principal":"users","permission":"READ"}]'):
    baseline = read_baselines(
        {"resources.secret_scopes.foo": {"remote_state": {"scope": "scope", "scope_backend_type": "DATABRICKS"}}},
        {"secret_scopes.foo": "scope"},
    )["secret_scopes.foo"]
    assert baseline["backend_type"] == "DATABRICKS"
    assert baseline["permissions"] == [{"principal": "users", "level": "READ"}]
rejects(lambda: read_baselines({job: {}}, {"jobs.foo": "123"}), "no readable baseline")
rejects(lambda: read_baselines({}, {"jobs.foo": "123"}), "omits declared resources")
remote_instance = {"effective_stopped": True, "parent_instance_ref": {"effective_lsn": "live-lsn"}}
instance_baseline = readable_resource("database_instances", remote_instance)
assert instance_baseline["stopped"] is True
assert instance_baseline["enable_pg_native_login"] is False
assert instance_baseline["parent_instance_ref"]["lsn"] == "live-lsn"
assert "lsn" not in remote_instance["parent_instance_ref"]
assert readable_resource("data_quality_monitors", {"data_profiling_config": None}) == {"data_profiling_config": None}


space = "resources.genie_spaces.foo.serialized_space"
check('{"version":1,"data_sources":{"tables":[1]}}', '{"data_sources":{"tables":[1]},"version":2}', space)
check('{"version":1}', '{"version":2,"data_sources":{}}', space)
rejects(
    lambda: check('{"version":1,"data_sources":{"tables":[1]}}', '{"version":2,"data_sources":{"tables":[]}}', space),
    "changes JSON content",
)
inline_space = {"serialized_space": '{"version":1,"data_sources":{"tables":[1]}}'}
generated_space = {"serialized_space": '{"version":2,"data_sources":{"tables":[1]}}', "file_path": "space.json"}
check(inline_space, generated_space, "resources.genie_spaces.foo")
rejects(
    lambda: check(inline_space, {**generated_space, "file_path": "bad-space.json"}, "resources.genie_spaces.foo"),
    "changes JSON content",
)
for invalid_sidecar in ("missing-space.json", "../original/dashboard.json"):
    rejects(
        lambda invalid_sidecar=invalid_sidecar: check(
            inline_space, {**generated_space, "file_path": invalid_sidecar}, "resources.genie_spaces.foo"
        ),
        "Generated sidecar is missing or outside",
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
declared = resource_nodes(config)
check_resource_set(declared, {"jobs.foo": {"name": "generated"}})
rejects(lambda: check_resource_set(declared, {}), "changes the declared resource set")
rejects(lambda: check_resource_set(declared, {"jobs.bar": {}}), "changes the declared resource set")
rejects(lambda: check_resource_set(declared, {**declared, "jobs.injected": {}}), "changes the declared resource set")
check_identities({"jobs.foo": "123"}, {"jobs.foo": "123"})
rejects(lambda: check_identities({"jobs.foo": "123"}, {"jobs.foo": "456"}), "replaces resource identities")
rejects(lambda: check_identities({"jobs.foo": "123"}, {}), "replaces resource identities")
print("Plan coverage passed")
