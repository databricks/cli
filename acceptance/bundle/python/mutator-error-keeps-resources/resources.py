import os

from databricks.bundles.core import Resources
from databricks.bundles.jobs import Job


def load_resources() -> Resources:
    resources = Resources()

    if os.environ.get("BAD_ADDED_JOB"):
        # Added resources are normalized by NormalizeAndInitializeResources,
        # which fails on the unknown variable.
        resources.add_job("job_c", Job(name="job c", description="${var.missing}"))

    return resources
