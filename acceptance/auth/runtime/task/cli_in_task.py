"""Runs the CLI under test as a notebook user would, from a job task.

Usage: cli_in_task.py TASK_DIR UNIQUE_NAME TASK [spog]

TASK_DIR is the workspace path of this directory, which holds the inner bundle.
TASK names the task that runs this, so that each task deploys an
inner bundle of its own. With spog, it only validates the inner bundle with a
target that names a SPOG host and this workspace's ID.
"""

import importlib.metadata
import ipaddress
import json
import os
import re
import shutil
import subprocess
import sys
import sysconfig
import tempfile
import urllib.parse
from pathlib import Path


def find_cli():
    """Returns the CLI that the task's environment installed from the wheel.

    Databricks compute puts a `databricks` of its own first on PATH, so this asks
    pip's record of the wheel where it put the script, and otherwise looks where pip
    puts scripts: next to the interpreter, or beside the site-packages directory
    that cluster and notebook-scoped libraries use.
    """
    candidates = []
    try:
        dist = importlib.metadata.distribution("databricks")
        candidates += [Path(dist.locate_file(f)) for f in dist.files or [] if f.name == "databricks"]
    except importlib.metadata.PackageNotFoundError:
        pass
    directories = [Path(sysconfig.get_path("scripts"))]
    for entry in sys.path:
        site = Path(entry)
        directories += [site / "bin", site.parent.parent.parent / "bin"]
    candidates += [d / "databricks" for d in directories if str(d) != "/usr/local/bin"]
    for cli in candidates:
        if cli.is_file() and runs(cli):
            return str(cli.resolve())
    raise SystemExit("the CLI from the wheel is not installed")


def runs(cli):
    """Reports whether this user can run cli: in standard access mode, the
    runtime's own copies are on sys.path but not executable by the task's user."""
    try:
        return subprocess.run([cli, "--version"], capture_output=True).returncode == 0
    except OSError:
        return False


def runtime_auth_reasons(*args, cwd=None):
    """Returns why the CLI's runtime auth declined or failed, from its debug log,
    without timestamps or process IDs so that the output is the same on every run.
    The credentials chain logs a strategy's error there and moves on."""
    out = subprocess.run([CLI, *args, "--log-level", "debug"], env=ENV, cwd=cwd, capture_output=True, text=True)
    reasons = []
    for line in out.stderr.splitlines():
        match = re.search(r'Debug: (runtime auth: .*?|Failed to configure auth "runtime": .*?)(?: pid=\d+.*)?$', line)
        if match and not match.group(1).endswith("<nil>") and match.group(1) not in reasons:
            reasons.append(match.group(1))
    return reasons


def cli_env(cli):
    """Returns the environment to run the CLI with.

    No DATABRICKS_* settings: the CLI must find the notebook user's credential itself.
    Its directory comes first on PATH, so that scripts the CLI runs find it too.
    """
    env = {k: v for k, v in os.environ.items() if not k.startswith("DATABRICKS_") or k == "DATABRICKS_RUNTIME_VERSION"}
    env["PATH"] = os.path.dirname(cli) + os.pathsep + env.get("PATH", "")
    return env


CLI = ""
ENV = {}

# A host that a bundle target names in place of this workspace.
OTHER_WORKSPACE_HOST = "https://other-workspace.cloud.databricks.com"


def host_file_kind():
    """Returns what /Workspace/.proc/self/host names, without the address itself,
    which differs between runs."""
    try:
        raw = Path("/Workspace/.proc/self/host").read_text().strip()
    except FileNotFoundError:
        return "missing"
    except PermissionError:
        return "permission denied"
    u = urllib.parse.urlparse(raw if "://" in raw else "https://" + raw)
    try:
        ip = ipaddress.ip_address(u.hostname or "")
    except ValueError:
        return f"{u.scheme} URL on a name"
    if ip.is_loopback:
        return f"{u.scheme} loopback address"
    if ip.is_private:
        return f"{u.scheme} private address"
    return f"{u.scheme} address"


# The runtime logs Python's connection to Spark with a timestamp.
PY4J_LOG_LINE = re.compile(r"\w{3} \w{3} +\d+ \d\d:\d\d:\d\d \d{4} ")
# Some serverless environment versions print these when the Python SDK is imported.
PYTHON_ENVIRONMENT_NOISE = ("Selected implementation upb is not available", "Failed to initialize spark connection")
PYTHON_EXCEPTION_LINE = re.compile(r"[A-Za-z_][\w.]*(Error|Exception)\b")


def stable_output(text):
    """Returns text without what differs between runs and computes: the SDK's warning
    about host metadata, which depends on what an earlier process cached, where the
    CLI is installed, Py4J log lines, warnings some Python environments print, and Python tracebacks, whose line numbers
    differ between Python SDK versions. A chain of tracebacks is reduced to its last
    exception."""
    lines = []
    exception = None
    in_traceback = False
    for line in text.splitlines(keepends=True):
        if line.startswith("Warn: [hostmetadata]") or PY4J_LOG_LINE.match(line):
            continue
        if any(noise in line for noise in PYTHON_ENVIRONMENT_NOISE):
            continue
        if line.startswith("Traceback (most recent call last):"):
            in_traceback = True
            continue
        if in_traceback:
            if PYTHON_EXCEPTION_LINE.match(line):
                # The configuration it lists differs between Python SDK versions.
                exception, in_traceback = re.sub(r"\. Config: .*", "", line), False
            continue
        if exception is not None:
            if not line.strip() or line.startswith("The above exception was the direct cause"):
                continue
            lines.append(exception)
            exception = None
        lines.append(line)
    if exception is not None:
        lines.append(exception)
    text = "".join(lines)
    return re.sub(r"databricks_cli_path=\S+?(?=,|\. Env)", "databricks_cli_path=[TASK_CLI]", text)


def run(*args, cwd=None):
    """Runs the CLI and prints what it printed, like `trace` in an acceptance script."""
    print(f"\n>>> databricks {' '.join(args)}")
    out = subprocess.run([CLI, *args], env=ENV, cwd=cwd, capture_output=True, text=True)
    print(stable_output(out.stdout + out.stderr), end="")
    if out.returncode != 0:
        print(f"\nExit code: {out.returncode}")
    return out


def run_json(*args):
    out = subprocess.run([CLI, *args, "-o", "json"], env=ENV, capture_output=True, text=True)
    if out.returncode != 0:
        reasons = "\n".join(runtime_auth_reasons(*args))
        raise SystemExit(f"databricks {' '.join(args)} failed:\n{out.stderr}\n{reasons}")
    return json.loads(out.stdout)


def main(task_dir, unique_name, task, scenario="hosts"):
    global CLI, ENV
    CLI = find_cli()
    ENV = cli_env(CLI)

    print("host file:", host_file_kind())
    describe = run_json("auth", "describe")["details"]
    auth_type = describe["auth_type"]
    print("auth type:", auth_type or "none")
    if not auth_type:
        # Compute that serves no credential: report why, and stop.
        for reason in runtime_auth_reasons("current-user", "me"):
            print(reason)
        return
    print("user:", run_json("current-user", "me")["userName"])

    # Bundle commands write state next to databricks.yml, so work on a copy of the
    # inner bundle. Exporting it also exercises the workspace commands.
    work = Path(tempfile.mkdtemp())
    try:
        inner = work / "inner"
        run("workspace", "export-dir", task_dir + "/inner", "inner", cwd=work)
        variables = [f"--var=unique_name={unique_name}-{task}"]
        host = describe["configuration"]["host"]["value"]
        workspace_id = run_json("api", "get", "/.well-known/databricks-config")["workspace_id"]
        if scenario == "pydabs":
            run_pydabs(task_dir, variables, work)
            return
        if scenario == "spog":
            # The test workspaces have no SPOG host, so only the local test server's
            # stands in for one. Runtime auth only sends the token to one on a
            # Databricks domain, with this workspace's ID.
            spog = os.environ["TESTSERVER_SPOG_HOST"]
            targets = {
                "spog_host_and_id": {"host": spog, "workspace_id": workspace_id},
                "spog_host_other_id": {"host": spog, "workspace_id": "1"},
                "spog_host_without_id": {"host": spog},
                "spog_host_elsewhere": {"host": "https://unified.example.com", "workspace_id": workspace_id},
            }
            write_targets(inner / "databricks.yml", targets)
            validate_targets(targets, variables, inner)
            run("bundle", "deploy", "-t", "spog_host_and_id", *variables, cwd=inner)
            run("bundle", "destroy", "--auto-approve", "-t", "spog_host_and_id", *variables, cwd=inner)
            return
        run("bundle", "validate", *variables, cwd=inner)
        run("bundle", "plan", *variables, cwd=inner)
        run("bundle", "deploy", *variables, cwd=inner)
        # A script that `bundle run` runs gets the CLI's credentials passed down.
        run("bundle", "run", *variables, "whoami", cwd=inner)
        run("bundle", "destroy", "--auto-approve", *variables, cwd=inner)

        # A bundle's target can name the workspace itself. Runtime auth only applies
        # where that is this workspace.
        targets = {
            "this_host": {"host": host},
            "this_host_and_id": {"host": host, "workspace_id": workspace_id},
            "other_workspace_id": {"host": host, "workspace_id": "1"},
            "other_host": {"host": OTHER_WORKSPACE_HOST},
        }
        write_targets(inner / "databricks.yml", targets)
        validate_targets(targets, variables, inner)
    finally:
        shutil.rmtree(work)


def python_sdk(*env_overrides):
    """Runs the Python SDK in a subprocess of this task, with ENV and env_overrides,
    and prints the user it authenticates as, or its error."""
    env = {**ENV, **dict(env_overrides)}
    code = "from databricks.sdk import WorkspaceClient; print('user:', WorkspaceClient().current_user.me().user_name)"
    out = subprocess.run([sys.executable, "-c", code], env=env, capture_output=True, text=True)
    print(f"\n>>> python3 -c <Python SDK current_user.me> {' '.join(k + '=' + v for k, v in env_overrides)}".rstrip())
    print(stable_output(out.stdout + out.stderr), end="")
    if out.returncode != 0:
        print(f"\nExit code: {out.returncode}")


def run_pydabs(task_dir, variables, work):
    """Runs a bundle with Python-defined resources, and the Python SDK the way the
    CLI starts it for them."""
    run("workspace", "export-dir", task_dir + "/python_bundle", "python_bundle", cwd=work)
    pydabs = work / "python_bundle"
    python_sdk()
    # What the CLI passes to the Python processes it runs for a bundle.
    host = run_json("auth", "describe")["details"]["configuration"]["host"]["value"]
    python_sdk(("DATABRICKS_AUTH_TYPE", "runtime"), ("DATABRICKS_HOST", host))
    run("bundle", "validate", *variables, cwd=pydabs)
    run("bundle", "deploy", *variables, cwd=pydabs)
    run("bundle", "run", *variables, "python_sdk", cwd=pydabs)
    run("bundle", "validate", "-t", "python_sdk", *variables, cwd=pydabs)
    run("bundle", "destroy", "--auto-approve", *variables, cwd=pydabs)


def write_targets(bundle_file, targets):
    """Adds targets, a map from a target's name to its workspace settings, to
    bundle_file, keeping its default target."""
    lines = ["", "targets:", "  default:", "    default: true"]
    for name, workspace in targets.items():
        lines += [f"  {name}:", "    workspace:"]
        lines += [f'      {k}: "{v}"' for k, v in workspace.items()]
    with open(bundle_file, "a") as f:
        f.write("\n".join(lines) + "\n")


def validate_targets(targets, variables, inner):
    """Validates the bundle in inner with each of targets. Where runtime auth
    doesn't apply, the CLI's error says why."""
    for target in targets:
        run("bundle", "validate", "-t", target, *variables, cwd=inner)


if __name__ == "__main__":
    if len(sys.argv) not in (4, 5):
        sys.exit(__doc__)
    main(*sys.argv[1:])
