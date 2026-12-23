import json
import os
import subprocess
import sysconfig

print("DATABRICKS_RUNTIME_VERSION:", os.environ.get("DATABRICKS_RUNTIME_VERSION"))
print("DATABRICKS_* variables:", sorted(k for k in os.environ if k.startswith("DATABRICKS_")))

with open("/Workspace/.proc/self/host") as f:
    print("host:", f.read())
with open("/Workspace/.proc/self/token") as f:
    token = json.load(f)
print("token status:", token["status"], "with a token:", bool(token["pat_token"]))

# The environment installs its wheels: here, the CLI one.
cli = os.path.join(sysconfig.get_path("scripts"), "databricks")
print(subprocess.run([cli, "--version"], capture_output=True, text=True, check=True).stdout.strip())
