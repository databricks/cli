from databricks.bundles.core import Resources, Bundle
from databricks.bundles.jobs import Job


def load_resources(bundle: Bundle) -> Resources:
    resources = Resources()
    resources.add_job(
        "py_job",
        Job.from_dict({"name": "py-job", "description": "defined in Python"}),
    )
    return resources
