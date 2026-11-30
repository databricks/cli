from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_job("my_job", {"name": "My Job"})
    return resources
