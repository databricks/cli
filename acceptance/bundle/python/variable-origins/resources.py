from databricks.bundles.core import Resources


def load_resources() -> Resources:
    resources = Resources()
    resources.add_job(resource_name="python_job", job={"name": "Python job"})
    return resources
