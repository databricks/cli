import os
import re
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

with open(TEMPLATE) as f:
    template = f.read()

for section in SECTIONS:
    os.environ["SECTION"] = section
    # Like envsubst (not installed on DBR): unset variables become empty.
    with open("databricks.yml", "w") as f:
        f.write(re.sub(r"\$(\w+)", lambda m: os.environ.get(m.group(1), ""), template))
    print(f"\n=== resources.{section}.rname ===", flush=True)

    ret = os.system(CLI + " bundle validate -o json | jq .resources")
    if ret != 0:
        print(f"Exit code: {ret}", flush=True)

os.unlink("databricks.yml")
