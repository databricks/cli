#!/usr/bin/env python3

import json
import os
import re
import subprocess
from collections import Counter
from copy import deepcopy
from pathlib import Path

from print_state import CLI, get_file_resources, get_resources_for_lookup
from verify_no_drift import check_plan


def run(*args, cwd=None):
    result = subprocess.run([CLI, *args], cwd=cwd, text=True, capture_output=True)
    print(f"databricks {' '.join(args)}", flush=True)
    print(result.stdout, end="", flush=True)
    print(result.stderr, end="", flush=True)
    result.check_returncode()
    return result.stdout


def resource_nodes(config):
    return {
        f"{group}.{key}": value
        for group, entries in config.get("resources", {}).items()
        if group not in {"job_runs", "internal_immutable_snapshots"}
        for key, value in entries.items()
    }


def input_only_fields(group, resource):
    fields = {
        "database_catalogs": ["create_database_if_not_exists"],
        "postgres_catalogs": ["create_database_if_missing"],
        "postgres_branches": ["replace_existing"],
        "postgres_databases": ["replace_existing"],
        "postgres_endpoints": ["replace_existing"],
        "postgres_roles": ["replace_existing"],
        "postgres_synced_tables": [
            "accelerated_sync",
            "branch",
            "create_database_objects_if_missing",
            "existing_pipeline_id",
            "extra_columns",
            "new_pipeline_spec",
            "postgres_database",
            "primary_key_columns",
            "scheduling_policy",
            "source_table_full_name",
            "timeseries_key",
            "type_overrides",
        ],
    }.get(group, [])
    inputs = {field: resource[field] for field in fields if field in resource}
    if group == "jobs":
        table_update = resource.get("trigger", {}).get("table_update", {})
        if "condition" in table_update:
            inputs["trigger.table_update.condition"] = table_update["condition"]
        for index, trigger in enumerate(resource.get("triggers", [])):
            if "condition" in trigger.get("table_update", {}):
                inputs[f"triggers[{index}].table_update.condition"] = trigger["table_update"]["condition"]
    if group == "apps":
        for index, entry in enumerate(resource.get("config", {}).get("env", [])):
            for field in ("value", "value_from"):
                if field in entry:
                    inputs[f"config.env[{index}].{field}"] = entry[field]
    if group == "model_provider_services":
        for path in (
            "config.amazon_bedrock.direct.aws_access_key.secret_access_key",
            "config.anthropic.direct.api_key",
            "config.azure_openai.direct.api_key",
            "config.azure_openai.direct.entra_service_principal.client_secret",
            "config.bedrock_mantle.direct.aws_access_key.secret_access_key",
            "config.custom.direct.api_key",
            "config.custom.direct.header_auth.api_key_value",
            "config.gemini_enterprise.direct.api_key",
            "config.microsoft_foundry.direct.api_key",
            "config.microsoft_foundry.direct.entra_service_principal.client_secret",
            "config.openai.direct.api_key",
        ):
            secret = resource
            for part in path.split("."):
                secret = secret.get(part, {})
            if "plaintext" in secret:
                inputs[f"{path}.plaintext"] = secret["plaintext"]
    if group == "materialization_sets":
        for index, feature in enumerate(resource["materialized_features"]):
            if "offline_store_config" in feature:
                inputs[f"materialized_features[{index}].offline_store_config"] = feature["offline_store_config"]
            for field in ("catalog_name", "schema_name", "table_name_prefix"):
                if field in feature.get("online_store_config", {}):
                    inputs[f"materialized_features[{index}].online_store_config.{field}"] = feature[
                        "online_store_config"
                    ][field]
    return inputs


def resolve(value, config, state, resolving=()):
    def reference(match):
        expression = match[1]
        if expression in resolving:
            raise AssertionError(f"Circular configuration reference: {expression}")
        if not re.fullmatch(r"""[^.\[\]'"\\]+(?:\[\d+\]|\.[^.\[\]'"\\]+)*""", expression):
            raise AssertionError(f"Unsupported configuration reference syntax: {expression}")
        parts = re.findall(r"[^.\[\]]+|\[\d+\]", expression)
        parts = [int(part[1:-1]) if part.startswith("[") else part for part in parts]
        if parts[0] == "resources":
            node = ".".join(parts[1:3])
            entry = state[node]
            if parts[3:] == ["id"]:
                return entry["id"]
            current = entry["state"]
            try:
                for part in parts[3:]:
                    current = current[part]
            except (KeyError, IndexError, TypeError):
                if parts[1].startswith("postgres_") and parts[3:] == ["name"]:
                    return entry["id"]
                current = config
                try:
                    for part in parts:
                        current = current[part]
                except (KeyError, IndexError, TypeError) as error:
                    raise AssertionError(f"Cannot resolve configuration reference: {expression}") from error
        else:
            current = config
            try:
                for part in parts:
                    current = current[part]
            except (KeyError, IndexError, TypeError) as error:
                raise AssertionError(f"Cannot resolve configuration reference: {expression}") from error
        return resolve(current, config, state, (*resolving, expression))

    if isinstance(value, dict):
        return {key: resolve(item, config, state, resolving) for key, item in value.items()}
    if isinstance(value, list):
        return [resolve(item, config, state, resolving) for item in value]
    if isinstance(value, str):
        pattern = r"(?<!\$)\$\{([^{}]+)\}"
        match = re.fullmatch(pattern, value)
        if match:
            return reference(match)

        def interpolate(match):
            result = reference(match)
            if isinstance(result, (dict, list)):
                raise AssertionError(f"Cannot interpolate structured configuration reference: {match[1]}")
            return str(result)

        return re.sub(pattern, interpolate, value).replace("$${", "${")
    return value


def normalize_dashboard(contents):
    if isinstance(contents, dict):
        for page in contents.get("pages", []):
            page.setdefault("pageType", "PAGE_TYPE_CANVAS")
    return contents


def file_contents(path, dashboard=False):
    contents = path.read_bytes()
    if path.suffix == ".json":
        contents = json.loads(contents)
        return normalize_dashboard(contents) if dashboard else contents
    if path.suffix.lower() in {".py", ".sql", ".scala", ".r"}:
        return contents.replace(b"\r\n", b"\n")
    return contents


def local_path(value, directory, config):
    workspace = config["workspace"]
    value = value.removeprefix("/Workspace") if value.startswith("/Workspace/") else value
    for prefix in (workspace["file_path"], workspace["root_path"] + "/files"):
        prefix = prefix.removeprefix("/Workspace") if prefix.startswith("/Workspace/") else prefix
        if value == prefix or value.startswith(prefix + "/"):
            return directory / value[len(prefix) :].lstrip("/")
    return directory / value


def readable_resource(group, remote):
    value = deepcopy(remote)
    if group == "secret_scopes":
        for target, source in {
            "backend_type": "scope_backend_type",
            "keyvault_metadata": "backend_azure_keyvault",
        }.items():
            if source in remote:
                value[target] = remote[source]
    if group == "database_instances":
        for field in ("enable_pg_native_login", "enable_readable_secondaries", "stopped"):
            value[field] = remote.get(f"effective_{field}", False)
        for field in ("node_count", "retention_window_in_days", "custom_tags", "usage_policy_id"):
            if f"effective_{field}" in remote:
                value[field] = remote[f"effective_{field}"]
        if remote.get("parent_instance_ref") and "effective_lsn" in remote["parent_instance_ref"]:
            value["parent_instance_ref"]["lsn"] = remote["parent_instance_ref"]["effective_lsn"]
    if group == "synced_database_tables":
        for field in ("database_instance_name", "logical_database_name"):
            if f"effective_{field}" in remote:
                value[field] = remote[f"effective_{field}"]
    if group == "data_quality_monitors":
        profiling = value.get("data_profiling_config") or {}
        if "effective_warehouse_id" in profiling:
            profiling["warehouse_id"] = profiling["effective_warehouse_id"]
    if group in {"postgres_catalogs", "postgres_roles"}:
        fields = (
            ("branch", "postgres_database")
            if group == "postgres_catalogs"
            else ("attributes", "auth_method", "identity_type", "membership_roles", "postgres_role")
        )
        for field in fields:
            if field in (remote.get("status") or {}):
                value[field] = remote["status"][field]
    return value


def read_baselines(plan, identities):
    permission_objects = {
        "alerts": "alertsv2",
        "apps": "apps",
        "clusters": "clusters",
        "cluster_policies": "cluster-policies",
        "instance_pools": "instance-pools",
        "dashboards": "dashboards",
        "genie_spaces": "genie",
        "genie_agents": "genie",
        "database_instances": "database-instances",
        "postgres_projects": "database-projects",
        "jobs": "jobs",
        "experiments": "experiments",
        "models": "registered-models",
        "model_serving_endpoints": "serving-endpoints",
        "pipelines": "pipelines",
        "sql_warehouses": "sql/warehouses",
        "vector_search_endpoints": "vector-search-endpoints",
    }
    permission_ids = {
        "model_serving_endpoints": "endpoint_id",
        "models": "model_id",
        "postgres_projects": "project_id",
        "vector_search_endpoints": "endpoint_uuid",
    }
    grant_types = {
        "catalogs": "catalog",
        "schemas": "schema",
        "external_locations": "external_location",
        "volumes": "volume",
        "registered_models": "function",
        "feature_specs": "function",
        "secrets": "secret",
        "vector_search_indexes": "table",
        "model_services": "model_service",
        "mcp_services": "mcp_service",
        "model_provider_services": "model_provider_service",
    }
    check_plan_resources(plan, identities)
    baselines = {}
    for node, resource_id in sorted(identities.items()):
        group = node.split(".", 1)[0]
        remote = plan[f"resources.{node}"].get("remote_state")
        if not isinstance(remote, dict):
            raise AssertionError(f"Original plan has no readable baseline for {node}")
        value = readable_resource(group, remote)
        if group in permission_objects:
            object_id = str(remote[permission_ids[group]]) if group in permission_ids else resource_id
            access = json.loads(run("-o", "json", "permissions", "get", permission_objects[group], object_id))
            value["permissions"] = [
                {
                    **{
                        key: entry[key]
                        for key in ("user_name", "group_name", "service_principal_name")
                        if entry.get(key)
                    },
                    "level": permission["permission_level"],
                }
                for entry in access.get("access_control_list", [])
                for permission in entry.get("all_permissions", [])
                if not permission.get("inherited", False)
            ]
        if group in grant_types:
            value["grants"] = []
            page_token = ""
            while True:
                args = ["-o", "json", "grants", "get", grant_types[group], resource_id]
                if page_token:
                    args += ["--page-token", page_token]
                access = json.loads(run(*args))
                value["grants"].extend(
                    {"principal": entry["principal"], "privileges": entry.get("privileges", [])}
                    for entry in access.get("privilege_assignments", [])
                    if entry.get("principal")
                )
                page_token = access.get("next_page_token")
                if not page_token:
                    break
        if group == "secret_scopes":
            access = json.loads(run("-o", "json", "secrets", "list-acls", resource_id))
            value["permissions"] = [{"principal": entry["principal"], "level": entry["permission"]} for entry in access]
        baselines[node] = value
    return baselines


def normalize_privileges(privileges):
    if "ALL_PRIVILEGES" in privileges:
        return sorted(
            {"ALL_PRIVILEGES"}
            | (set(privileges) & {"EXTERNAL_USE_LOCATION", "EXTERNAL_USE_SCHEMA", "MANAGE", "READ_METADATA"})
        )
    return sorted(privileges)


def access_control_entries(entries, path, principal_names=False):
    result = []
    for entry in entries:
        value = deepcopy(entry)
        if "privileges" in value:
            value["privileges"] = normalize_privileges(value["privileges"])
        if principal_names and path.startswith("resources.secret_scopes.") and "principal" not in value:
            principal_fields = [
                field for field in ("user_name", "group_name", "service_principal_name") if field in value
            ]
            if len(principal_fields) != 1:
                raise AssertionError(f"Invalid secret scope principal at {path}")
            value["principal"] = value.pop(principal_fields[0])
        result.append(json.dumps(value, sort_keys=True))
    return Counter(result)


def compare(expected, actual, path, original_dir, generated_dir, original, generated, readable=None, authored=True):
    if isinstance(expected, dict):
        if not isinstance(actual, dict):
            raise AssertionError(f"Generated configuration loses object {path}")
        baseline = readable if isinstance(readable, dict) else {}
        if (
            path.startswith("resources.genie_spaces.")
            and path.count(".") == 2
            and "serialized_space" in expected
            and "file_path" not in expected
            and "file_path" in actual
        ):
            actual = actual.copy()
            sidecar = local_path(actual.pop("file_path"), generated_dir, generated).resolve()
            if not sidecar.is_relative_to(generated_dir.resolve()) or not sidecar.is_file():
                raise AssertionError(
                    f"Generated sidecar is missing or outside the generated bundle at {path}.file_path"
                )
            compare(
                expected["serialized_space"],
                sidecar.read_text(encoding="utf-8"),
                f"{path}.serialized_space",
                original_dir,
                generated_dir,
                original,
                generated,
                readable=baseline.get("serialized_space"),
                authored=authored,
            )
        keys = expected.keys() | actual.keys()
        if path.count(".") == 2:
            keys |= {key for key in ("permissions", "grants") if baseline.get(key)}
        for key in sorted(keys):
            if path.count(".") == 2 and (
                key in {"id", "modified_status"}
                or (key == "url" and not path.startswith("resources.external_locations."))
            ):
                continue
            if key == "metadata_file_path" and re.fullmatch(r"resources\.(jobs|pipelines)\.[^.]+\.deployment", path):
                continue
            if key not in actual:
                if (key in expected and authored) or (key in {"permissions", "grants"} and baseline.get(key)):
                    raise AssertionError(f"Generated configuration loses {path}.{key}")
                continue
            if key not in expected and key not in baseline:
                raise AssertionError(f"Generated configuration adds {path}.{key}")
            compare(
                expected[key] if key in expected else baseline[key],
                actual[key],
                f"{path}.{key}",
                original_dir,
                generated_dir,
                original,
                generated,
                readable=baseline.get(key),
                authored=authored and key in expected,
            )
    elif isinstance(expected, list):
        if path.endswith((".permissions", ".grants", ".privileges")):
            if not isinstance(actual, list):
                raise AssertionError(f"Generated configuration changes list {path}")
            if path.endswith(".privileges"):
                if normalize_privileges(expected) != normalize_privileges(actual):
                    raise AssertionError(f"Generated configuration changes access control at {path}")
            else:
                if authored and access_control_entries(expected, path) - access_control_entries(actual, path):
                    raise AssertionError(f"Generated configuration loses access control at {path}")
                baseline = expected if readable is None else readable
                if access_control_entries(baseline, path, True) != access_control_entries(actual, path, True):
                    raise AssertionError(f"Generated configuration changes access control at {path}")
        else:
            if not isinstance(actual, list) or len(expected) != len(actual):
                raise AssertionError(f"Generated configuration changes list {path}")
            for index, (expected_item, actual_item) in enumerate(zip(expected, actual, strict=True)):
                compare(
                    expected_item,
                    actual_item,
                    f"{path}[{index}]",
                    original_dir,
                    generated_dir,
                    original,
                    generated,
                    readable=readable[index] if isinstance(readable, list) and index < len(readable) else None,
                    authored=authored,
                )
    elif (
        isinstance(expected, str)
        and isinstance(actual, str)
        and path.endswith((".schema_json", ".serialized_space", ".serialized_dashboard"))
    ):
        expected_json, actual_json = json.loads(expected), json.loads(actual)
        if path.endswith(".serialized_dashboard"):
            expected_json, actual_json = normalize_dashboard(expected_json), normalize_dashboard(actual_json)
        if path.endswith(".serialized_space") and isinstance(expected_json, dict) and expected_json.get("version") == 1:
            expected_json["version"] = 2
            expected_json.setdefault("data_sources", {})
        if (
            path.endswith(".schema_json")
            and isinstance(expected_json, dict)
            and all(isinstance(value, str) for value in expected_json.values())
        ):
            aliases = {"integer": "int", "long": "bigint", "short": "smallint", "byte": "tinyint"}

            def normalize_type(value):
                if value.startswith("array<") and value.endswith(">"):
                    return "array<" + normalize_type(value[6:-1]) + ">"
                return aliases.get(value, value)

            expected_json = {key: normalize_type(value) for key, value in expected_json.items()}
        if expected_json != actual_json:
            raise AssertionError(f"Generated configuration changes JSON content at {path}")
    elif (
        isinstance(expected, str)
        and isinstance(actual, str)
        and path.endswith(
            (
                ".file_path",
                ".notebook_path",
                ".python_file",
                ".source_code_path",
                ".root_path",
                ".file.path",
                ".notebook.path",
            )
        )
    ):
        expected_path = local_path(expected, original_dir, original)
        actual_path = local_path(actual, generated_dir, generated)
        if path.endswith(".notebook_path"):
            for extension in (".py", ".sql", ".scala", ".r", ".ipynb"):
                if not expected_path.exists() and Path(str(expected_path) + extension).is_file():
                    expected_path = Path(str(expected_path) + extension)
                if not actual_path.exists() and Path(str(actual_path) + extension).is_file():
                    actual_path = Path(str(actual_path) + extension)
        dashboard = path.startswith("resources.dashboards.") and path.endswith(".file_path")
        if expected_path.is_file():
            if not actual_path.is_file() or file_contents(expected_path, dashboard) != file_contents(actual_path):
                raise AssertionError(f"Generated configuration changes source contents at {path}")
        elif expected_path.is_dir():
            expected_files = {file.relative_to(expected_path) for file in expected_path.rglob("*") if file.is_file()}
            actual_files = {file.relative_to(actual_path) for file in actual_path.rglob("*") if file.is_file()}
            if expected_files != actual_files:
                missing = sorted(str(file) for file in expected_files - actual_files)
                extra = sorted(str(file) for file in actual_files - expected_files)
                raise AssertionError(
                    f"Generated configuration changes source inventory at {path}: missing {missing}, extra {extra}"
                )
            for filename in expected_files:
                if file_contents(expected_path / filename) != file_contents(actual_path / filename):
                    raise AssertionError(f"Generated configuration changes source contents at {path}/{filename}")
        elif expected_path.is_relative_to(original_dir):
            raise AssertionError(f"Original local source is missing at {path}")
        elif expected != actual:
            raise AssertionError(f"Generated configuration changes remote source {path}")
    elif expected != actual:
        raise AssertionError(f"Generated configuration changes {path}")


def check_plan_resources(plan, resources):
    missing = sorted({f"resources.{node}" for node in resources} - plan.keys())
    if missing:
        raise AssertionError(f"Generated plan omits declared resources: {missing}")


def check_resource_set(expected, actual):
    if expected.keys() != actual.keys():
        raise AssertionError("Generation changes the declared resource set")


def check_identities(expected, actual):
    if expected != actual:
        raise AssertionError("Generated deployment replaces resource identities")


def main():
    original_dir = Path.cwd()
    original = json.loads(run("bundle", "validate", "-o", "json"))
    state = get_resources_for_lookup(None)
    expected = resource_nodes(original)
    identities = {node: state[node]["id"] for node in expected}
    if not identities:
        raise AssertionError("Round-trip fixture contains no declarative resources")

    baseline_file = original_dir / "LOG.generation-baseline"
    baseline_file.write_text(run("bundle", "plan", "-o", "json"))
    baselines = read_baselines(json.loads(baseline_file.read_text())["plan"], identities)

    generated_dir = original_dir / "generated"
    generated_dir.mkdir()
    generated_bundle = {
        "bundle": {"name": original["bundle"]["name"] + "-generated", "engine": "direct"},
        "workspace": {"root_path": original["workspace"]["root_path"] + "/generated"},
        "include": ["resources/*.yml"],
    }
    (generated_dir / "databricks.yml").write_text(json.dumps(generated_bundle, indent=2))

    for node, resource_id in sorted(identities.items()):
        group, key = node.split(".", 1)
        args = ["bundle", "generate", group, "--existing-id", resource_id, "--key", key, "--preserve-existing"]
        inputs = input_only_fields(group, resolve(expected[node], original, state))
        if inputs:
            args += ["--input-only-fields", json.dumps(inputs)]
        if group in {"jobs", "pipelines", "apps"}:
            args += ["--source-dir", f"src/{group}/{key}"]
        if group == "jobs":
            args += ["--download-spark-python-files"]
        run(*args, cwd=generated_dir)

    generated = json.loads(run("bundle", "validate", "-o", "json", cwd=generated_dir))
    generated_nodes = resource_nodes(generated)
    check_resource_set(expected, generated_nodes)
    for node, resource in expected.items():
        compare(
            resolve(resource, original, state),
            resolve(generated_nodes[node], generated, state),
            f"resources.{node}",
            original_dir,
            generated_dir,
            original,
            generated,
            readable=baselines[node],
        )

    for node, resource_id in sorted(identities.items()):
        run("bundle", "deployment", "bind", node, resource_id, "--auto-approve", cwd=generated_dir)
    run("bundle", "deploy", cwd=generated_dir)
    plan_file = original_dir / "LOG.generated-plan"
    plan_file.write_text(run("bundle", "plan", "-o", "json", cwd=generated_dir))
    check_plan(plan_file)
    plan = json.loads(plan_file.read_text())["plan"]
    check_plan_resources(plan, identities)

    os.chdir(generated_dir)
    generated_state = get_file_resources(None)
    actual_identities = {node: generated_state[node]["id"] for node in identities}
    check_identities(identities, actual_identities)
    receipt = {
        "compared_resources": sorted(expected),
        "preserved_identities": actual_identities,
        "plan_actions": {key: entry["action"] for key, entry in sorted(plan.items())},
    }
    (original_dir / "LOG.generation-assertions").write_text(json.dumps(receipt, indent=2) + "\n")


if __name__ == "__main__":
    main()
