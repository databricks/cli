import json
import os
import subprocess
import sysconfig

# The wheel installs the CLI into the environment's scripts directory. Run it by
# that path: PATH on Databricks compute also has a `databricks` of its own.
cli = os.path.join(sysconfig.get_path("scripts"), "databricks")

# No DATABRICKS_* settings: the CLI must find the notebook user's credential itself.
env = {k: v for k, v in os.environ.items() if not k.startswith("DATABRICKS_") or k == "DATABRICKS_RUNTIME_VERSION"}


def cli_json(*args):
    out = subprocess.run([cli, *args, "-o", "json"], env=env, capture_output=True, text=True)
    if out.returncode != 0:
        raise SystemExit(f"databricks {' '.join(args)} failed:\n{out.stderr}")
    return json.loads(out.stdout)


print("auth type:", cli_json("auth", "describe")["details"]["auth_type"])
print("user:", cli_json("current-user", "me")["userName"])
