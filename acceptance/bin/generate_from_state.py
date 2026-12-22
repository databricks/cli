#!/usr/bin/env python3
"""
Run `bundle generate` for every top-level resource recorded in the deployment state.

    generate_from_state.py [-t TARGET] --bundle-dir DIR

State is read from the current directory; each resource is generated into the bundle at DIR
under its own key with `--existing-id <id>`, so downloaded files land inside that bundle.
Resources of the generic generate command are also bound to the resource they were read from,
and a plan of that bundle must then leave them unchanged.
Prints nothing on success so the output is identical across configs; on failure prints the
command and its output and exits non-zero.
"""

import argparse
import json
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
from print_state import CLI, get_state_file

# Types with a generator of their own, which writes paths under the bundle it generates into
# (job deployment metadata, pipeline libraries, alert and dashboard parent paths): bound to the
# resources of another bundle, they plan an update by design.
OWN_GENERATORS = {"alerts", "apps", "dashboards", "genie_spaces", "jobs", "pipelines"}


def run(cmd, cwd):
    result = subprocess.run(cmd, cwd=cwd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, encoding="utf-8")
    if result.returncode != 0:
        print(
            f"{' '.join(cmd[1:])} failed with exit code {result.returncode}:\n{result.stdout}{result.stderr}",
            flush=True,
        )
        sys.exit(result.returncode)
    return result.stdout


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("-t", "--target")
    parser.add_argument("--bundle-dir", required=True)
    args = parser.parse_args()

    state = json.loads(Path(get_state_file(args.target, False)).read_text())["state"]
    bound = []
    for key in sorted(state):
        parts = key.split(".")
        # Sub-resources such as resources.jobs.foo.permissions and grants are not generated, only
        # their parent: generate reads the parent alone and its configuration has neither.
        if len(parts) != 3:
            continue
        _, group, name = parts
        id = state[key]["__id__"]
        cmd = [CLI, "bundle", "generate", group, "--existing-id", id, "--key", name]
        # Each app's files go to a directory of their own, so two apps do not collide.
        if group == "apps":
            cmd += ["--source-dir", f"src/{name}"]
        run(cmd, args.bundle_dir)
        if group not in OWN_GENERATORS:
            run([CLI, "bundle", "deployment", "bind", name, id, "--auto-approve"], args.bundle_dir)
            bound.append(key)

    if bound:
        plan = run([CLI, "bundle", "plan", "-o", "json"], args.bundle_dir)
        changed = [key for key in bound if json.loads(plan)["plan"][key]["action"] != "skip"]
        if changed:
            print(f"bundle plan changes generated {', '.join(changed)}:\n{plan}", flush=True)
            sys.exit(10)


if __name__ == "__main__":
    main()
