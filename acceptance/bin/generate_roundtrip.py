#!/usr/bin/env python3

import json
import os
import re
import subprocess
from pathlib import Path

from print_state import CLI, get_file_resources, get_resources_for_lookup
from verify_no_drift import check_plan


def run(*args, cwd=None):
    result = subprocess.run([CLI, *args], cwd=cwd, text=True, capture_output=True)
    print(f"bundle {' '.join(args[1:])}", flush=True)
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


def compare(expected, actual, path, original_dir, generated_dir, original, generated):
    if isinstance(expected, dict):
        if not isinstance(actual, dict):
            raise AssertionError(f"Generated configuration loses object {path}")
        for key, value in expected.items():
            if path.count(".") == 2 and (
                key in {"id", "modified_status"}
                or (key == "url" and not path.startswith("resources.external_locations."))
            ):
                continue
            if key == "metadata_file_path" and re.fullmatch(r"resources\.(jobs|pipelines)\.[^.]+\.deployment", path):
                continue
            if key not in actual:
                raise AssertionError(f"Generated configuration loses {path}.{key}")
            compare(value, actual[key], f"{path}.{key}", original_dir, generated_dir, original, generated)
    elif isinstance(expected, list):
        if path.endswith((".permissions", ".grants", ".privileges")):
            if not isinstance(actual, list):
                raise AssertionError(f"Generated configuration changes list {path}")
            for entry in expected:
                if entry not in actual:
                    raise AssertionError(f"Generated configuration loses access control at {path}")
        else:
            if not isinstance(actual, list) or len(expected) != len(actual):
                raise AssertionError(f"Generated configuration changes list {path}")
            for index, (expected_item, actual_item) in enumerate(zip(expected, actual, strict=True)):
                compare(
                    expected_item, actual_item, f"{path}[{index}]", original_dir, generated_dir, original, generated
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


def main():
    original_dir = Path.cwd()
    original = json.loads(run("bundle", "validate", "-o", "json"))
    state = get_resources_for_lookup(None)
    expected = resource_nodes(original)
    identities = {node: state[node]["id"] for node in expected}
    if not identities:
        raise AssertionError("Round-trip fixture contains no declarative resources")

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
    if expected.keys() != generated_nodes.keys():
        raise AssertionError("Generation changes the declared resource set")
    for node, resource in expected.items():
        compare(
            resolve(resource, original, state),
            resolve(generated_nodes[node], generated, state),
            f"resources.{node}",
            original_dir,
            generated_dir,
            original,
            generated,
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
    if identities != actual_identities:
        raise AssertionError("Generated deployment replaces resource identities")
    receipt = {
        "compared_resources": sorted(expected),
        "preserved_identities": actual_identities,
        "plan_actions": {key: entry["action"] for key, entry in sorted(plan.items())},
    }
    (original_dir / "LOG.generation-assertions").write_text(json.dumps(receipt, indent=2) + "\n")


if __name__ == "__main__":
    main()
