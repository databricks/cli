import os
import subprocess
import sys

SECTIONS = [
    "jobs",
    "pipelines",
    "models",
    "experiments",
    "registered_models",
    "quality_monitors",
    "schemas",
    "volumes",
    "clusters",
    "dashboards",
    "apps",
    "sql_warehouses",
    "secret_scopes",
    "alerts",
]

CLI = os.environ["CLI"]
TEMPLATE = os.path.join(os.path.dirname(__file__), "databricks.yml.tmpl")
assert os.path.exists(TEMPLATE), TEMPLATE

# The envsubst binary is not installed on DBR, so use the helper from acceptance/bin.
ENVSUBST = os.path.join(os.environ["TESTROOT"], "bin", "envsubst.py")

for section in SECTIONS:
    os.environ["SECTION"] = section
    with open(TEMPLATE) as src, open("databricks.yml", "w") as dst:
        subprocess.run([sys.executable, ENVSUBST], stdin=src, stdout=dst, check=True)
    print(f"\n=== resources.{section}.rname ===", flush=True)

    ret = os.system(CLI + " bundle validate -o json | jq .resources")
    if ret != 0:
        print(f"Exit code: {ret}", flush=True)

os.unlink("databricks.yml")
