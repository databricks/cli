import os

from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    names = os.environ["RESOURCE_NAMES"].split("|")
    # One add_job call per name, on its own line, so each job has its own location.
    if "daily job" in names:
        resources.add_job(resource_name="daily job", job={"name": "space"})
    if "a'b" in names:
        resources.add_job(resource_name="a'b", job={"name": "single-quote"})
    if 'a"b' in names:
        resources.add_job(resource_name='a"b', job={"name": "double-quote"})
    if "x]" in names:
        resources.add_job(resource_name="x]", job={"name": "close-bracket"})
    if "a,b" in names:
        resources.add_job(resource_name="a,b", job={"name": "comma"})
    if "reports[" in names:
        resources.add_job(resource_name="reports[", job={"name": "open-bracket"})
    if "ünï" in names:
        resources.add_job(resource_name="ünï", job={"name": "unicode"})
    if "a.b" in names:
        resources.add_job(resource_name="a.b", job={"name": "dot"})
    if "x[0]" in names:
        resources.add_job(resource_name="x[0]", job={"name": "index"})
    if "[0]" in names:
        resources.add_job(resource_name="[0]", job={"name": "index-only"})
    if "a." in names:
        resources.add_job(resource_name="a.", job={"name": "trailing-dot"})
    if ".hidden" in names:
        resources.add_job(resource_name=".hidden", job={"name": "leading-dot"})
    if "" in names:
        resources.add_job(resource_name="", job={"name": "empty"})
    if "foo[bar]" in names:
        resources.add_job(resource_name="foo[bar]", job={"name": "brackets"})

    return resources
