"""Runs the CLI under test as a notebook user would, from a job task.

Usage: cli_in_task.py TASK_DIR UNIQUE_NAME TASK

TASK_DIR is the workspace path of this directory, which holds the inner bundle.
TASK names the task that runs this, so that each task deploys an
inner bundle of its own.
"""

import importlib.metadata
import json
import os
import re
import shutil
import subprocess
import sys
import sysconfig
import tempfile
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


def runtime_auth_reasons(*args):
    """Returns why the CLI's runtime auth declined, from its debug log, without
    timestamps or process IDs so that the output is the same on every run."""
    out = subprocess.run([CLI, *args, "--log-level", "debug"], env=ENV, capture_output=True, text=True)
    reasons = []
    for line in out.stderr.splitlines():
        match = re.search(r"Debug: (runtime auth: .*?)(?: pid=\d+.*)?$", line)
        if match and match.group(1) not in reasons:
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


def run(*args, cwd=None):
    """Runs the CLI and prints what it printed, like `trace` in an acceptance script."""
    print(f"\n>>> databricks {' '.join(args)}")
    out = subprocess.run([CLI, *args], env=ENV, cwd=cwd, capture_output=True, text=True)
    print(out.stdout + out.stderr, end="")
    if out.returncode != 0:
        print(f"\nExit code: {out.returncode}")
    return out


def run_json(*args):
    out = subprocess.run([CLI, *args, "-o", "json"], env=ENV, capture_output=True, text=True)
    if out.returncode != 0:
        reasons = "\n".join(runtime_auth_reasons(*args))
        raise SystemExit(f"databricks {' '.join(args)} failed:\n{out.stderr}\n{reasons}")
    return json.loads(out.stdout)


def main(task_dir, unique_name, task):
    global CLI, ENV
    CLI = find_cli()
    ENV = cli_env(CLI)

    auth_type = run_json("auth", "describe")["details"]["auth_type"]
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
        run("bundle", "validate", *variables, cwd=inner)
        run("bundle", "plan", *variables, cwd=inner)
        run("bundle", "deploy", *variables, cwd=inner)
        # A script that `bundle run` runs gets the CLI's credentials passed down.
        run("bundle", "run", *variables, "whoami", cwd=inner)
        run("bundle", "destroy", "--auto-approve", *variables, cwd=inner)
    finally:
        shutil.rmtree(work)


if __name__ == "__main__":
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    main(*sys.argv[1:])
