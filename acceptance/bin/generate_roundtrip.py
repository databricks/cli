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


def resolve(value, config, state):
    def reference(match):
        parts = match[1].split(".")
        if parts[0] == "resources":
            node = ".".join(parts[1:3])
            entry = state[node]
            if parts[3:] == ["id"]:
                return entry["id"]
            current = entry["state"]
            for part in parts[3:]:
                if part not in current:
                    current = config
                    for config_part in parts:
                        current = current[config_part]
                    return resolve(current, config, state)
                current = current[part]
            return str(current)
        current = config
        for part in parts:
            current = current[part]
        return str(current)

    if isinstance(value, dict):
        return {key: resolve(item, config, state) for key, item in value.items()}
    if isinstance(value, list):
        return [resolve(item, config, state) for item in value]
    if isinstance(value, str):
        return re.sub(r"(?<!\$)\$\{([^{}]+)\}", reference, value).replace("$${", "${")
    return value


def file_contents(path):
    contents = path.read_bytes()
    if path.suffix == ".json":
        return json.loads(contents)
    return contents.replace(b"\r\n", b"\n")


def compare(expected, actual, path, original_dir, generated_dir):
    if isinstance(expected, dict):
        if not isinstance(actual, dict):
            raise AssertionError(f"Generated configuration loses object {path}")
        for key, value in expected.items():
            if key in {"id", "url", "modified_status", "lifecycle"} and path.count(".") == 2:
                continue
            if key not in actual and value in (None, [], {}):
                continue
            if key not in actual:
                raise AssertionError(f"Generated configuration loses {path}.{key}")
            compare(value, actual[key], f"{path}.{key}", original_dir, generated_dir)
    elif isinstance(expected, list):
        if path.endswith((".permissions", ".grants", ".privileges")):
            for entry in expected:
                if entry not in actual:
                    raise AssertionError(f"Generated configuration loses access control at {path}")
        else:
            if not isinstance(actual, list) or len(expected) != len(actual):
                raise AssertionError(f"Generated configuration changes list {path}")
            for index, (expected_item, actual_item) in enumerate(zip(expected, actual, strict=True)):
                compare(expected_item, actual_item, f"{path}[{index}]", original_dir, generated_dir)
    elif isinstance(expected, str) and isinstance(actual, str) and path.endswith(
        (".file_path", ".notebook_path", ".python_file", ".source_code_path", ".root_path", ".file.path", ".notebook.path")
    ):
        expected_path = original_dir / expected
        actual_path = generated_dir / actual
        if expected_path.is_file():
            if not actual_path.is_file() or file_contents(expected_path) != file_contents(actual_path):
                raise AssertionError(f"Generated configuration changes source contents at {path}")
        elif expected_path.is_dir():
            expected_files = {file.relative_to(expected_path) for file in expected_path.rglob("*") if file.is_file()}
            actual_files = {file.relative_to(actual_path) for file in actual_path.rglob("*") if file.is_file()}
            if expected_files != actual_files:
                raise AssertionError(f"Generated configuration changes source inventory at {path}")
            for filename in expected_files:
                if file_contents(expected_path / filename) != file_contents(actual_path / filename):
                    raise AssertionError(f"Generated configuration changes source contents at {path}/{filename}")
        elif expected != actual:
            raise AssertionError(f"Generated configuration changes remote source {path}")
    elif expected != actual:
        raise AssertionError(f"Generated configuration changes {path}")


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
        args = ["bundle", "generate", group, "--existing-id", resource_id, "--key", key]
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
        )

    for node, resource_id in sorted(identities.items()):
        run("bundle", "deployment", "bind", node, resource_id, "--auto-approve", cwd=generated_dir)
    run("bundle", "deploy", cwd=generated_dir)
    plan_file = original_dir / "LOG.generated-plan.json"
    plan_file.write_text(run("bundle", "plan", "-o", "json", cwd=generated_dir))
    check_plan(plan_file)

    os.chdir(generated_dir)
    generated_state = get_file_resources(None)
    actual_identities = {node: generated_state[node]["id"] for node in identities}
    if identities != actual_identities:
        raise AssertionError("Generated deployment replaces resource identities")


if __name__ == "__main__":
    main()
