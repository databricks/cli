"""Runs the CLI under test as a notebook user would, from a job task.

Usage: cli_in_task.py TASK_DIR UNIQUE_NAME TASK

TASK_DIR is the workspace path of this directory, which holds the inner bundle.
TASK names the task that runs this, so that each task deploys an
inner bundle of its own.
"""

import json
import os
import shutil
import subprocess
import sys
import sysconfig
import tempfile
from pathlib import Path


def find_cli():
    """Returns the CLI that the task's environment installed from the wheel.

    Databricks compute puts a `databricks` of its own first on PATH, so this looks
    where pip puts scripts: next to the interpreter, or beside the site-packages
    directory that cluster and notebook-scoped libraries use.
    """
    candidates = [Path(sysconfig.get_path("scripts"))]
    for entry in sys.path:
        site = Path(entry)
        candidates += [site / "bin", site.parent.parent.parent / "bin"]
    for directory in candidates:
        cli = directory / "databricks"
        if cli.is_file() and os.access(cli, os.X_OK) and str(directory) != "/usr/local/bin":
            return str(cli)
    raise SystemExit("the CLI from the wheel is not installed")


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


def runtime_auth_diagnostics(*args):
    """Returns why runtime auth declined, without the token: the CLI's debug log
    lines about it and what the workspace filesystem serves."""
    lines = []
    proc = Path("/Workspace/.proc/self")
    try:
        lines.append(f"{proc}: {sorted(p.name for p in proc.iterdir())}")
        lines.append(f"{proc}/host: {(proc / 'host').read_text().strip()!r}")
    except OSError as e:
        lines.append(f"{proc}: {e!r}")
    out = subprocess.run([CLI, *args, "--log-level", "debug"], env=ENV, capture_output=True, text=True)
    lines += [line for line in out.stderr.splitlines() if "runtime" in line.lower()]
    return "\n".join(lines)


def run_json(*args):
    out = subprocess.run([CLI, *args, "-o", "json"], env=ENV, capture_output=True, text=True)
    if out.returncode != 0:
        diagnostics = runtime_auth_diagnostics(*args)
        raise SystemExit(f"databricks {' '.join(args)} failed:\n{out.stderr}\n{diagnostics}")
    return json.loads(out.stdout)


def main(task_dir, unique_name, task):
    global CLI, ENV
    CLI = find_cli()
    ENV = cli_env(CLI)

    print("auth type:", run_json("auth", "describe")["details"]["auth_type"])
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
